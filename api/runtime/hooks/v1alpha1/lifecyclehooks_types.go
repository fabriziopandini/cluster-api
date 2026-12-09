/*
Copyright 2022 The Kubernetes Authors.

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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimecatalog "sigs.k8s.io/cluster-api/api/runtime/catalog"
)

// BeforeClusterCreateRequest is the request of the BeforeClusterCreate hook.
// +kubebuilder:object:root=true
type BeforeClusterCreateRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`
}

var _ RetryResponseObject = &BeforeClusterCreateResponse{}

// BeforeClusterCreateResponse is the response of the BeforeClusterCreate hook.
// +kubebuilder:object:root=true
type BeforeClusterCreateResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// BeforeClusterCreate is the hook that will be called right before the topology of the Cluster is created.
func BeforeClusterCreate(*BeforeClusterCreateRequest, *BeforeClusterCreateResponse) {}

// AfterControlPlaneInitializedRequest is the request of the AfterControlPlaneInitialized hook.
// +kubebuilder:object:root=true
type AfterControlPlaneInitializedRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`
}

var _ ResponseObject = &AfterControlPlaneInitializedResponse{}

// AfterControlPlaneInitializedResponse is the response of the AfterControlPlaneInitialized hook.
// +kubebuilder:object:root=true
type AfterControlPlaneInitializedResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonResponse contains Status and Message fields common to all response types.
	CommonResponse `json:",inline"`
}

// AfterControlPlaneInitialized is the hook that will be called after the control plane is initialized for the first time.
func AfterControlPlaneInitialized(*AfterControlPlaneInitializedRequest, *AfterControlPlaneInitializedResponse) {
}

// BeforeClusterUpgradeRequest is the request of the BeforeClusterUpgrade hook.
// +kubebuilder:object:root=true
type BeforeClusterUpgradeRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`

	// fromKubernetesVersion is the current Kubernetes version of the cluster.
	// +required
	FromKubernetesVersion string `json:"fromKubernetesVersion"`

	// toKubernetesVersion is the target Kubernetes version of the upgrade.
	// +required
	ToKubernetesVersion string `json:"toKubernetesVersion"`

	// controlPlaneUpgrades is the list of version upgrade steps for the control plane.
	// +optional
	ControlPlaneUpgrades []UpgradeStepInfo `json:"controlPlaneUpgrades,omitempty"`

	// workersUpgrades is the list of version upgrade steps for the workers.
	// +optional
	WorkersUpgrades []UpgradeStepInfo `json:"workersUpgrades,omitempty"`

	// topologyInfo provides info about the control plane, the MachineDeployments and the MachinePools of the Cluster topology,
	// including the ones pinned to a version different from the control plane.
	// +optional
	TopologyInfo TopologyInfo `json:"topologyInfo,omitempty,omitzero"`
}

// TopologyInfo mirrors Cluster.spec.topology, enriched with the current version and the upgrade plan of each component.
// Note: The info is a snapshot taken when the hook is called.
type TopologyInfo struct {
	// controlPlane provides info about the control plane of the Cluster topology.
	// +optional
	ControlPlane ControlPlaneTopologyInfo `json:"controlPlane,omitempty,omitzero"`

	// workers provides info about the MachineDeployments and the MachinePools of the Cluster topology.
	// +optional
	Workers WorkersTopologyInfo `json:"workers,omitempty,omitzero"`
}

// ControlPlaneTopologyInfo provides info about the control plane of the Cluster topology.
type ControlPlaneTopologyInfo struct {
	// version is the desired Kubernetes version of the control plane, i.e. Cluster.spec.topology.version.
	// +optional
	// +kubebuilder:validation:MinLength=1
	Version string `json:"version,omitempty"`

	// currentVersion is the current Kubernetes version of the control plane.
	// +optional
	// +kubebuilder:validation:MinLength=1
	CurrentVersion string `json:"currentVersion,omitempty"`

	// upgradePlan is the list of the remaining version upgrade steps for the control plane, if any.
	// +optional
	UpgradePlan []UpgradeStepInfo `json:"upgradePlan,omitempty"`
}

// WorkersTopologyInfo provides info about the MachineDeployments and the MachinePools of the Cluster topology.
type WorkersTopologyInfo struct {
	// machineDeployments provides info about the MachineDeployments of the Cluster topology.
	// +optional
	MachineDeployments []WorkerTopologyInfo `json:"machineDeployments,omitempty"`

	// machinePools provides info about the MachinePools of the Cluster topology.
	// +optional
	MachinePools []WorkerTopologyInfo `json:"machinePools,omitempty"`
}

// WorkerTopologyInfo provides info about a MachineDeployment or a MachinePool of the Cluster topology.
type WorkerTopologyInfo struct {
	// name is the name of the MachineDeployment or MachinePool in the Cluster topology.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name,omitempty"`

	// version is the desired Kubernetes version: the pinned version if versionPinned is true,
	// Cluster.spec.topology.version otherwise.
	// +required
	// +kubebuilder:validation:MinLength=1
	Version string `json:"version,omitempty"`

	// versionPinned is true if the version field is set in the MachineDeployment or MachinePool topology, even if it is
	// equal to Cluster.spec.topology.version. A pinned worker doesn't follow the upgrade plan of the Cluster.
	// +optional
	VersionPinned bool `json:"versionPinned,omitempty"`

	// currentVersion is the current Kubernetes version of the MachineDeployment or MachinePool.
	// It is empty if the MachineDeployment or MachinePool does not exist yet.
	// +optional
	// +kubebuilder:validation:MinLength=1
	CurrentVersion string `json:"currentVersion,omitempty"`

	// upgradePlan is the list of the remaining version upgrade steps for the MachineDeployment or MachinePool, if any.
	// It is always empty if versionPinned is true.
	// +optional
	UpgradePlan []UpgradeStepInfo `json:"upgradePlan,omitempty"`
}

// UpgradeStepInfo provide info about a single version upgrade step.
type UpgradeStepInfo struct {
	// version is the Kubernetes version for this upgrade step.
	// +required
	// +kubebuilder:validation:MinLength=1
	Version string `json:"version,omitempty"`
}

var _ RetryResponseObject = &BeforeClusterUpgradeResponse{}

// BeforeClusterUpgradeResponse is the response of the BeforeClusterUpgrade hook.
// +kubebuilder:object:root=true
type BeforeClusterUpgradeResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// BeforeClusterUpgrade is the hook that will be called after a Cluster.spec.version is upgraded and
// before the updated version is propagated to the underlying objects.
func BeforeClusterUpgrade(*BeforeClusterUpgradeRequest, *BeforeClusterUpgradeResponse) {}

// BeforeControlPlaneUpgradeRequest is the request of the BeforeControlPlane hook.
// +kubebuilder:object:root=true
type BeforeControlPlaneUpgradeRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`

	// fromKubernetesVersion is the current Kubernetes version of the control plane for the next upgrade step.
	// +required
	FromKubernetesVersion string `json:"fromKubernetesVersion"`

	// toKubernetesVersion is the target Kubernetes version of the control plane for the next upgrade step.
	// +required
	ToKubernetesVersion string `json:"toKubernetesVersion"`

	// controlPlaneUpgrades is the list of the remaining version upgrade steps for the control plane, if any.
	// +optional
	ControlPlaneUpgrades []UpgradeStepInfo `json:"controlPlaneUpgrades,omitempty"`

	// workersUpgrades is the list of the remaining version upgrade steps for workers, if any.
	// +optional
	WorkersUpgrades []UpgradeStepInfo `json:"workersUpgrades,omitempty"`

	// topologyInfo provides info about the control plane, the MachineDeployments and the MachinePools of the Cluster topology,
	// including the ones pinned to a version different from the control plane.
	// +optional
	TopologyInfo TopologyInfo `json:"topologyInfo,omitempty,omitzero"`
}

var _ RetryResponseObject = &BeforeControlPlaneUpgradeResponse{}

// BeforeControlPlaneUpgradeResponse is the response of the BeforeControlPlaneUpgrade hook.
// +kubebuilder:object:root=true
type BeforeControlPlaneUpgradeResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// BeforeControlPlaneUpgrade is the hook that will be called before a new version is propagated to the control plane object.
func BeforeControlPlaneUpgrade(*BeforeControlPlaneUpgradeRequest, *BeforeControlPlaneUpgradeResponse) {
}

// AfterControlPlaneUpgradeRequest is the request of the AfterControlPlaneUpgrade hook.
// +kubebuilder:object:root=true
type AfterControlPlaneUpgradeRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`

	// kubernetesVersion is the Kubernetes version of the control plane after an upgrade step.
	// +required
	KubernetesVersion string `json:"kubernetesVersion"`

	// controlPlaneUpgrades is the list of the remaining version upgrade steps for the control plane, if any.
	// +optional
	ControlPlaneUpgrades []UpgradeStepInfo `json:"controlPlaneUpgrades,omitempty"`

	// workersUpgrades is the list of the remaining version upgrade steps for workers, if any.
	// +optional
	WorkersUpgrades []UpgradeStepInfo `json:"workersUpgrades,omitempty"`

	// topologyInfo provides info about the control plane, the MachineDeployments and the MachinePools of the Cluster topology,
	// including the ones pinned to a version different from the control plane.
	// +optional
	TopologyInfo TopologyInfo `json:"topologyInfo,omitempty,omitzero"`
}

var _ RetryResponseObject = &AfterControlPlaneUpgradeResponse{}

// AfterControlPlaneUpgradeResponse is the response of the AfterControlPlaneUpgrade hook.
// +kubebuilder:object:root=true
type AfterControlPlaneUpgradeResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// AfterControlPlaneUpgrade is the hook called after the control plane is successfully upgraded to the target
// Kubernetes version and before the target version is propagated to the workload machines.
func AfterControlPlaneUpgrade(*AfterControlPlaneUpgradeRequest, *AfterControlPlaneUpgradeResponse) {}

// BeforeWorkersUpgradeRequest is the request of the BeforeWorkersUpgrade hook.
// +kubebuilder:object:root=true
type BeforeWorkersUpgradeRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`

	// fromKubernetesVersion is the current Kubernetes version of the workers for the next upgrade step.
	// +required
	FromKubernetesVersion string `json:"fromKubernetesVersion"`

	// toKubernetesVersion is the target Kubernetes version of the workers for the next upgrade step.
	// +required
	ToKubernetesVersion string `json:"toKubernetesVersion"`

	// controlPlaneUpgrades is the list of the remaining version upgrade steps for the control plane, if any.
	// +optional
	ControlPlaneUpgrades []UpgradeStepInfo `json:"controlPlaneUpgrades,omitempty"`

	// workersUpgrades is the list of the remaining version upgrade steps for workers, if any.
	// +optional
	WorkersUpgrades []UpgradeStepInfo `json:"workersUpgrades,omitempty"`

	// topologyInfo provides info about the control plane, the MachineDeployments and the MachinePools of the Cluster topology,
	// including the ones pinned to a version different from the control plane.
	// +optional
	TopologyInfo TopologyInfo `json:"topologyInfo,omitempty,omitzero"`
}

var _ RetryResponseObject = &BeforeWorkersUpgradeResponse{}

// BeforeWorkersUpgradeResponse is the response of the BeforeWorkersUpgrade hook.
// +kubebuilder:object:root=true
type BeforeWorkersUpgradeResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// BeforeWorkersUpgrade is the hook that will be called before a new version is propagated to workers.
func BeforeWorkersUpgrade(*BeforeWorkersUpgradeRequest, *BeforeWorkersUpgradeResponse) {
}

// AfterWorkersUpgradeRequest is the request of the AfterWorkersUpgrade hook.
// +kubebuilder:object:root=true
type AfterWorkersUpgradeRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`

	// kubernetesVersion is the Kubernetes version of the workers after an upgrade step.
	// +required
	KubernetesVersion string `json:"kubernetesVersion"`

	// controlPlaneUpgrades is the list of the remaining version upgrade steps for the control plane, if any.
	// +optional
	ControlPlaneUpgrades []UpgradeStepInfo `json:"controlPlaneUpgrades,omitempty"`

	// workersUpgrades is the list of the remaining version upgrade steps for workers, if any.
	// +optional
	WorkersUpgrades []UpgradeStepInfo `json:"workersUpgrades,omitempty"`

	// topologyInfo provides info about the control plane, the MachineDeployments and the MachinePools of the Cluster topology,
	// including the ones pinned to a version different from the control plane.
	// +optional
	TopologyInfo TopologyInfo `json:"topologyInfo,omitempty,omitzero"`
}

var _ RetryResponseObject = &AfterWorkersUpgradeResponse{}

// AfterWorkersUpgradeResponse is the response of the AfterWorkersUpgrade hook.
// +kubebuilder:object:root=true
type AfterWorkersUpgradeResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// AfterWorkersUpgrade is the hook called after the control plane is successfully upgraded to the target
// Kubernetes version and before the target version is propagated to the workload machines.
func AfterWorkersUpgrade(*AfterWorkersUpgradeRequest, *AfterWorkersUpgradeResponse) {}

// AfterClusterUpgradeRequest is the request of the AfterClusterUpgrade hook.
// +kubebuilder:object:root=true
type AfterClusterUpgradeRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`

	// kubernetesVersion is the Kubernetes version after upgrade.
	// +required
	KubernetesVersion string `json:"kubernetesVersion"`

	// topologyInfo provides info about the control plane, the MachineDeployments and the MachinePools of the Cluster topology,
	// including the ones pinned to a version different from the control plane.
	// Note: The upgrade plans are always empty, because the upgrade is completed.
	// +optional
	TopologyInfo TopologyInfo `json:"topologyInfo,omitempty,omitzero"`
}

var _ ResponseObject = &AfterClusterUpgradeResponse{}

// AfterClusterUpgradeResponse is the response of the AfterClusterUpgrade hook.
// +kubebuilder:object:root=true
type AfterClusterUpgradeResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// AfterClusterUpgrade is the hook that is called after the entire cluster is updated
// to the target Kubernetes version.
func AfterClusterUpgrade(*AfterClusterUpgradeRequest, *AfterClusterUpgradeResponse) {}

// BeforeClusterDeleteRequest is the request of the BeforeClusterDelete hook.
// +kubebuilder:object:root=true
type BeforeClusterDeleteRequest struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRequest contains fields common to all request types.
	CommonRequest `json:",inline"`

	// cluster is the cluster object the lifecycle hook corresponds to.
	// +required
	Cluster clusterv1.Cluster `json:"cluster"`
}

var _ RetryResponseObject = &BeforeClusterDeleteResponse{}

// BeforeClusterDeleteResponse is the response of the BeforeClusterDelete hook.
// +kubebuilder:object:root=true
type BeforeClusterDeleteResponse struct {
	metav1.TypeMeta `json:",inline"`

	// CommonRetryResponse contains Status, Message and RetryAfterSeconds fields.
	CommonRetryResponse `json:",inline"`
}

// BeforeClusterDelete is the hook that is called after delete is issued on a cluster
// and before the cluster and its underlying objects are deleted.
func BeforeClusterDelete(*BeforeClusterDeleteRequest, *BeforeClusterDeleteResponse) {}

func init() {
	catalogBuilder.RegisterHook(BeforeClusterCreate, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook before a Cluster's topology is created",
		Description: "Cluster API Runtime will call this hook after the Cluster is created by the user and immediately before " +
			"all the objects which are part of a Cluster's topology are going to be created.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- The call's request contains the Cluster object\n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to execute\n" +
			"tasks before the objects which are part of a Cluster's topology are created",
	})

	catalogBuilder.RegisterHook(AfterControlPlaneInitialized, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook after the control plane is reachable for the first time",
		Description: "Cluster API Runtime will call this hook after the control plane for the Cluster is reachable for the first time.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- This is a non-blocking hook",
	})

	catalogBuilder.RegisterHook(BeforeClusterUpgrade, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook before the Cluster is upgraded",
		Description: "Cluster API Runtime will call this hook after the Cluster object has been updated with a new spec.topology.version by the user, " +
			"and immediately before the new version is propagated to the control plane.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- The call's request contains the Cluster object, the current Kubernetes version and the Kubernetes version we are upgrading to\n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to execute " +
			"tasks before the new version is propagated to the control plane",
	})

	catalogBuilder.RegisterHook(BeforeControlPlaneUpgrade, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook before the control plane is upgraded",
		Description: "This hook is called before a new version is propagated to the control plane object.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- When an upgrade is starting, BeforeControlPlaneUpgrade will be called after BeforeClusterUpgrade is completed\n" +
			"- When an upgrade is in progress BeforeControlPlaneUpgrade will be called for each intermediate version that will be applied " +
			"to the control plane (instead BeforeClusterUpgrade will be called only once at the beginning of the upgrade)" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to execute " +
			"tasks before the new version is propagated to the control plane",
	})

	catalogBuilder.RegisterHook(AfterControlPlaneUpgrade, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook after the control plane is upgraded",
		Description: "Cluster API Runtime will call this hook after the a cluster's control plane has been upgraded to the version specified " +
			"in spec.topology.version or to an intermediate version in the upgrade plan." +
			"A control plane upgrade is completed when all the machines in the control plane have been upgraded.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- The call's request contains the Cluster object and the Kubernetes version we upgraded to\n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to execute " +
			"tasks before the new version is propagated to the MachineDeployments and Machine Pools",
	})

	catalogBuilder.RegisterHook(BeforeWorkersUpgrade, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook before the workers are upgraded",
		Description: "This hook is called before a new version is propagated to workers.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- This hook will be called only if workers upgrade must be performed for an intermediate version of " +
			"a chained upgrade or when upgrading to the target spec.topology.version.\n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to execute " +
			"tasks before the new version is propagated to the MachineDeployments and Machine Pools",
	})

	catalogBuilder.RegisterHook(AfterWorkersUpgrade, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook after workers are upgraded",
		Description: "This hook is called after all the workers have been upgraded to the version specified in spec.topology.version " +
			"or to an intermediate version in the upgrade plan.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- The call's request contains the Cluster object, the current Kubernetes version and the Kubernetes version we are upgrading to\n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to execute " +
			"tasks before the upgrade plan continues, or when already at the target spec.topology.version, before AfterClusterUpgrade is called.\n",
	})

	catalogBuilder.RegisterHook(AfterClusterUpgrade, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook after a Cluster is upgraded",
		Description: "Cluster API Runtime will call this hook after a Cluster has been upgraded to the version specified " +
			"in spec.topology.version. An upgrade is completed when all control plane and MachineDeployment's Machines have been upgraded.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- The call's request contains the Cluster object and the Kubernetes version we upgraded to \n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook to prevent the next upgrade to start.\n",
	})

	catalogBuilder.RegisterHook(BeforeClusterDelete, &runtimecatalog.HookMeta{
		Tags:    []string{"Lifecycle Hooks"},
		Summary: "Cluster API Runtime will call this hook before the Cluster is deleted",
		Description: "Cluster API Runtime will call this hook after the Cluster deletion has been triggered by the user, " +
			"and immediately before objects of the Cluster are going to be deleted.\n" +
			"\n" +
			"Notes:\n" +
			"- This hook will be called only for Clusters with a managed topology\n" +
			"- The call's request contains the Cluster object \n" +
			"- This is a blocking hook; Runtime Extension implementers can use this hook  to execute " +
			"tasks before objects of the Cluster are deleted",
	})
}
