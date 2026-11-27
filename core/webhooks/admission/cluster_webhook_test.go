/*
Copyright 2021 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package admission

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	pkgerrors "github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/component-base/featuregate"
	utilfeature "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimev1 "sigs.k8s.io/cluster-api/api/runtime/v1beta2"
	"sigs.k8s.io/cluster-api/core/reconcilers/machinehealthcheck/cel"
	"sigs.k8s.io/cluster-api/pkg/features"
	"sigs.k8s.io/cluster-api/util/cache"
	"sigs.k8s.io/cluster-api/util/test/builder"
)

// The TestClusterWebhook* tests are a black-box test suite for the Cluster validating webhook: they only call
// ValidateCreate and ValidateUpdate, and they check every error and every warning.
// There is one test per functional concern, in the test file of the concern (e.g. TestClusterWebhookTopologyVersion
// in cluster_topology_version_test.go); this file has the shared test helpers.
// The name of each test case starts with the ID of the rule it tests, see cluster_rules.md.

// clusterWebhookTest is a test case for the Cluster validating webhook.
type clusterWebhookTest struct {
	name         string
	featureGates map[featuregate.Feature]bool
	// oldCluster is nil for a create.
	oldCluster *clusterv1.Cluster
	cluster    *clusterv1.Cluster
	// objects are the objects in the management cluster, e.g. ClusterClasses, the control plane or MachineDeployments.
	objects []client.Object
	// workloadObjects are the objects in the workload cluster, e.g. the Nodes of MachinePools.
	workloadObjects []client.Object
	workloadErr     error
	// interceptorFuncs inject errors when reading objects from the management cluster.
	interceptorFuncs interceptor.Funcs
	// wantErrs are the expected field errors, formatted like field.Error.Error().
	wantErrs     []string
	wantWarnings []string
}

func runClusterWebhookTests(t *testing.T, tests []clusterWebhookTest) {
	t.Helper()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			for feature, enabled := range tt.featureGates {
				utilfeature.SetFeatureGateDuringTest(t, features.Gates, feature, enabled)
			}

			webhook := &Cluster{
				Client: fake.NewClientBuilder().
					WithScheme(fakeScheme).
					// Note: the CRD is needed to look up the apiVersion of the control plane from its contract label.
					WithObjects(builder.GenericControlPlaneCRD.DeepCopy()).
					WithObjects(tt.objects...).
					WithInterceptorFuncs(tt.interceptorFuncs).
					Build(),
				ClusterCacheReader: &fakeClusterCache{
					client: fake.NewClientBuilder().WithObjects(tt.workloadObjects...).Build(),
					err:    tt.workloadErr,
				},
				MHCProgramCache: cache.New[cel.ProgramEntry](ctx, time.Hour),
			}

			var warnings admission.Warnings
			var err error
			if tt.oldCluster == nil {
				warnings, err = webhook.ValidateCreate(ctx, tt.cluster)
			} else {
				warnings, err = webhook.ValidateUpdate(ctx, tt.oldCluster, tt.cluster)
			}

			g.Expect(fieldErrors(err)).To(ConsistOf(tt.wantErrs))
			g.Expect(warnings).To(ConsistOf(tt.wantWarnings))
		})
	}
}

// fieldErrors returns the field errors of an Invalid API error, formatted like field.Error.Error().
func fieldErrors(err error) []string {
	if err == nil {
		return nil
	}
	var statusErr *apierrors.StatusError
	if !errors.As(err, &statusErr) || statusErr.ErrStatus.Details == nil {
		return []string{err.Error()}
	}
	var fieldErrs []string
	for _, cause := range statusErr.ErrStatus.Details.Causes {
		fieldErrs = append(fieldErrs, fmt.Sprintf("%s: %s", cause.Field, cause.Message))
	}
	return fieldErrs
}

var withWorkerVersionPinning = map[featuregate.Feature]bool{features.ClusterTopologyWorkerVersionPinning: true}

const (
	unsafeUpdateVersionWarning  = `Skipping version validation for Cluster because annotation "unsafe.topology.cluster.x-k8s.io/disable-update-version-check" is set.`
	clusterClassNotFoundWarning = "Cluster refers to ClusterClass ns/class1, but this ClusterClass does not exist. " +
		"Cluster topology has not been fully validated. The ClusterClass must be created to reconcile the Cluster"
	clusterClassNotReconciledWarning = "Cluster refers to ClusterClass ns/class1, but this ClusterClass hasn't been successfully reconciled. " +
		"Cluster topology has not been fully validated. Please take a look at the ClusterClass status"
)

// newCluster returns a Cluster in namespace "ns", modified by the options.
func newCluster(name string, options ...func(*clusterv1.Cluster)) *clusterv1.Cluster {
	cluster := builder.Cluster("ns", name).Build()
	for _, option := range options {
		option(cluster)
	}
	return cluster
}

// newTopologyCluster returns the Cluster "ns/cluster1" with a control plane and a managed topology with the
// given version, using the ClusterClass "class1", modified by the options.
func newTopologyCluster(version string, options ...func(*clusterv1.Cluster)) *clusterv1.Cluster {
	cluster := newCluster("cluster1", withControlPlaneRef)
	cluster.Spec.Topology = *builder.ClusterTopology().WithClass("class1").WithVersion(version).Build()
	for _, option := range options {
		option(cluster)
	}
	return cluster
}

// withControlPlaneRef sets the reference to the control plane "ns/cluster1-cp", see newControlPlane.
func withControlPlaneRef(c *clusterv1.Cluster) {
	c.Spec.ControlPlaneRef = clusterv1.ContractVersionedObjectReference{
		APIGroup: builder.ControlPlaneGroupVersion.Group,
		Kind:     builder.GenericControlPlaneKind,
		Name:     "cluster1-cp",
	}
}

func withInfrastructureRef(c *clusterv1.Cluster) {
	c.Spec.InfrastructureRef = clusterv1.ContractVersionedObjectReference{
		APIGroup: builder.InfrastructureGroupVersion.Group,
		Kind:     builder.GenericInfrastructureClusterKind,
		Name:     "cluster1-infra",
	}
}

func withClusterNetwork(podCIDRs, serviceCIDRs []string) func(*clusterv1.Cluster) {
	return func(c *clusterv1.Cluster) {
		c.Spec.ClusterNetwork.Pods.CIDRBlocks = podCIDRs
		c.Spec.ClusterNetwork.Services.CIDRBlocks = serviceCIDRs
	}
}

func withAnnotations(annotations map[string]string) func(*clusterv1.Cluster) {
	return func(c *clusterv1.Cluster) {
		c.Annotations = annotations
	}
}

func withClassRef(name string) func(*clusterv1.Cluster) {
	return func(c *clusterv1.Cluster) {
		c.Spec.Topology.ClassRef.Name = name
	}
}

func withMachineDeployments(machineDeployments ...clusterv1.MachineDeploymentTopology) func(*clusterv1.Cluster) {
	return func(c *clusterv1.Cluster) {
		c.Spec.Topology.Workers.MachineDeployments = machineDeployments
	}
}

func withMachinePools(machinePools ...clusterv1.MachinePoolTopology) func(*clusterv1.Cluster) {
	return func(c *clusterv1.Cluster) {
		c.Spec.Topology.Workers.MachinePools = machinePools
	}
}

func withPendingAfterClusterUpgradeHook(c *clusterv1.Cluster) {
	c.Annotations = map[string]string{runtimev1.PendingHooksAnnotation: "AfterClusterUpgrade"}
}

func withControlPlaneHealthCheck(healthCheck clusterv1.ControlPlaneTopologyHealthCheck) func(*clusterv1.Cluster) {
	return func(c *clusterv1.Cluster) {
		c.Spec.Topology.ControlPlane.HealthCheck = healthCheck
	}
}

func validControlPlaneHealthCheck() clusterv1.ControlPlaneTopologyHealthCheck {
	return clusterv1.ControlPlaneTopologyHealthCheck{
		Checks: clusterv1.ControlPlaneTopologyHealthCheckChecks{NodeStartupTimeoutSeconds: ptr.To[int32](30)},
	}
}

// machineDeploymentTopology returns a MachineDeploymentTopology using the MachineDeploymentClass "md-class".
func machineDeploymentTopology(name, version string) clusterv1.MachineDeploymentTopology {
	return builder.MachineDeploymentTopology(name).WithClass("md-class").WithVersion(version).Build()
}

// machinePoolTopology returns a MachinePoolTopology using the MachinePoolClass "mp-class".
func machinePoolTopology(name, version string) clusterv1.MachinePoolTopology {
	return builder.MachinePoolTopology(name).WithClass("mp-class").WithVersion(version).Build()
}

// newClusterClass returns a reconciled ClusterClass in namespace "ns" with the MachineDeploymentClass "md-class"
// and the MachinePoolClass "mp-class", modified by the options.
func newClusterClass(name string, options ...func(*clusterv1.ClusterClass)) *clusterv1.ClusterClass {
	clusterClass := builder.ClusterClass("ns", name).
		WithInfrastructureClusterTemplate(builder.InfrastructureClusterTemplate("ns", "infra-cluster-template").Build()).
		WithControlPlaneTemplate(builder.ControlPlaneTemplate("ns", "control-plane-template").Build()).
		WithWorkerMachineDeploymentClasses(*builder.MachineDeploymentClass("md-class").
			WithInfrastructureTemplate(builder.InfrastructureMachineTemplate("ns", "md-infra-template").Build()).
			WithBootstrapTemplate(builder.BootstrapTemplate("ns", "md-bootstrap-template").Build()).
			Build()).
		WithWorkerMachinePoolClasses(*builder.MachinePoolClass("mp-class").
			WithInfrastructureTemplate(builder.InfrastructureMachinePoolTemplate("ns", "mp-infra-template").Build()).
			WithBootstrapTemplate(builder.BootstrapTemplate("ns", "mp-bootstrap-template").Build()).
			Build()).
		WithConditions(metav1.Condition{
			Type:   clusterv1.ClusterClassVariablesReadyCondition,
			Status: metav1.ConditionTrue,
			Reason: clusterv1.ClusterClassVariablesReadyReason,
		}).
		Build()
	for _, option := range options {
		option(clusterClass)
	}
	return clusterClass
}

func withInfrastructureClusterTemplateKind(kind string) func(*clusterv1.ClusterClass) {
	return func(cc *clusterv1.ClusterClass) {
		cc.Spec.Infrastructure.TemplateRef.Kind = kind
	}
}

func withKubernetesVersions(versions ...string) func(*clusterv1.ClusterClass) {
	return func(cc *clusterv1.ClusterClass) {
		cc.Spec.KubernetesVersions = versions
	}
}

func withControlPlaneMachineInfrastructure(cc *clusterv1.ClusterClass) {
	cc.Spec.ControlPlane.MachineInfrastructure.TemplateRef = clusterv1.ClusterClassTemplateReference{
		APIVersion: builder.InfrastructureGroupVersion.String(),
		Kind:       builder.GenericInfrastructureMachineTemplateKind,
		Name:       "control-plane-infra-template",
	}
}

// newControlPlane returns the control plane "ns/cluster1-cp" with the given spec and status version.
// The control plane is provisioning if the status version is empty, and upgrading if it is older than the spec version.
func newControlPlane(specVersion, statusVersion string) *unstructured.Unstructured {
	controlPlane := builder.ControlPlane("ns", "cluster1-cp").WithVersion(specVersion)
	if statusVersion != "" {
		controlPlane = controlPlane.WithStatusFields(map[string]any{"status.version": statusVersion})
	}
	return controlPlane.Build()
}

// newMachineDeployment returns the MachineDeployment of the MachineDeployment topology with the given name.
func newMachineDeployment(topologyName, version string) *clusterv1.MachineDeployment {
	return builder.MachineDeployment("ns", "cluster1-"+topologyName).
		WithLabels(map[string]string{
			clusterv1.ClusterNameLabel:                          "cluster1",
			clusterv1.ClusterTopologyOwnedLabel:                 "",
			clusterv1.ClusterTopologyMachineDeploymentNameLabel: topologyName,
		}).
		WithSelector(*metav1.SetAsLabelSelector(labels.Set{clusterv1.ClusterTopologyMachineDeploymentNameLabel: topologyName})).
		WithVersion(version).
		Build()
}

// newMachineDeploymentMachine returns a Machine of the MachineDeployment topology with the given name.
// The MachineDeployment is upgrading if the Machine has a version other than the MachineDeployment.
func newMachineDeploymentMachine(topologyName, version string) *clusterv1.Machine {
	return builder.Machine("ns", "cluster1-"+topologyName+"-machine").
		WithLabels(map[string]string{
			clusterv1.ClusterNameLabel:                          "cluster1",
			clusterv1.ClusterTopologyMachineDeploymentNameLabel: topologyName,
		}).
		WithVersion(version).
		Build()
}

// newMachinePool returns the MachinePool of the MachinePool topology with the given name.
// The MachinePool is upgrading if one of its Nodes has a version other than the MachinePool, see newNode.
func newMachinePool(topologyName, version string, nodeNames ...string) *clusterv1.MachinePool {
	var nodeRefs []corev1.ObjectReference
	for _, nodeName := range nodeNames {
		nodeRefs = append(nodeRefs, corev1.ObjectReference{Name: nodeName})
	}
	return builder.MachinePool("ns", "cluster1-"+topologyName).
		WithLabels(map[string]string{
			clusterv1.ClusterNameLabel:                    "cluster1",
			clusterv1.ClusterTopologyOwnedLabel:           "",
			clusterv1.ClusterTopologyMachinePoolNameLabel: topologyName,
		}).
		WithVersion(version).
		WithStatus(clusterv1.MachinePoolStatus{NodeRefs: nodeRefs}).
		Build()
}

// newNode returns a Node of the workload cluster with the given kubelet version.
func newNode(name, kubeletVersion string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status:     corev1.NodeStatus{NodeInfo: corev1.NodeSystemInfo{KubeletVersion: kubeletVersion}},
	}
}

// failList returns interceptor funcs that fail to list objects of type T.
func failList[T client.ObjectList]() interceptor.Funcs {
	return interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(T); ok {
				return pkgerrors.New("connection error")
			}
			return c.List(ctx, list, opts...)
		},
	}
}

// failGet returns interceptor funcs that fail to get the object with the given name.
func failGet(name string) interceptor.Funcs {
	return interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Name == name {
				return pkgerrors.New("connection error")
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}
}
