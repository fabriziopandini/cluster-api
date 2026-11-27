/*
Copyright The Kubernetes Authors.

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
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/internal/util/taints"
	"sigs.k8s.io/cluster-api/pkg/features"
	validationutil "sigs.k8s.io/cluster-api/util/validation"
)

// validateClusterTopology validates the managed topology of a Cluster, on create (oldCluster is nil) and on update.
// It first resolves the inputs shared by the concerns (the ClusterClass, the previous Cluster, the parsed versions and
// the objects managed by the topology), then runs each concern once: every concern validates both create and update.
func (webhook *Cluster) validateClusterTopology(ctx context.Context, oldCluster, newCluster *clusterv1.Cluster) (admission.Warnings, field.ErrorList) {
	fldPath := field.NewPath("spec", "topology")

	// TOPO-1: spec.topology requires the ClusterTopology feature gate.
	if !features.Gates.Enabled(features.ClusterTopology) {
		return nil, field.ErrorList{field.Forbidden(fldPath, "can be set only if the ClusterTopology feature flag is enabled")}
	}

	// Note: The ClusterClass is nil if it doesn't exist. In this case the rules that need it are skipped, because on
	// create the Cluster and its ClusterClass can be created at the same time.
	clusterClass, allWarnings, allErrs := webhook.getClusterClass(ctx, newCluster, fldPath)
	if len(allErrs) > 0 {
		// Note: The topology is not validated if the ClusterClass reference is not set or the ClusterClass can't be read.
		return allWarnings, allErrs
	}
	previous := previousCluster(oldCluster, clusterClass)

	// Note: The versions are parsed once, and a version that can't be parsed is reported once: the rules that need it
	// are skipped.
	versions, versionErrs := parseClusterTopologyVersions(previous, newCluster, fldPath)
	allErrs = append(allErrs, versionErrs...)
	// VER-9: with the unsafe-update-version annotation the versions are not compared with the old Cluster.
	previousVersions := previous
	if _, ok := newCluster.GetAnnotations()[clusterv1.ClusterTopologyUnsafeUpdateVersionAnnotation]; ok && previous != nil {
		warningMsg := fmt.Sprintf("Skipping version validation for Cluster because annotation %q is set.", clusterv1.ClusterTopologyUnsafeUpdateVersionAnnotation)
		ctrl.LoggerFrom(ctx).Info(warningMsg)
		allWarnings = append(allWarnings, warningMsg)
		previousVersions = nil
	}
	// Note: The rules on version changes read the control plane and the MachineDeployments/MachinePools at most once.
	state := newTopologyState(webhook.Client, webhook.ClusterCacheReader, previous, versions)

	allErrs = append(allErrs, webhook.validateClusterTopologyClassRef(ctx, previous, oldCluster, newCluster, clusterClass, fldPath)...)
	if err := validateClusterTopologyVersion(ctx, state, previousVersions, newCluster, versions, clusterClass, fldPath); err != nil {
		allErrs = append(allErrs, err)
	}
	allErrs = append(allErrs, validateClusterTopologyWorkersVersion(ctx, state, previousVersions, newCluster, versions, clusterClass, fldPath)...)
	healthCheckWarnings, healthCheckErrs := validateClusterTopologyHealthChecks(webhook.MHCProgramCache, newCluster, clusterClass, fldPath)
	allWarnings = append(allWarnings, healthCheckWarnings...)
	allErrs = append(allErrs, healthCheckErrs...)
	allErrs = append(allErrs, validateClusterTopologyAutoscaler(newCluster, clusterClass, fldPath)...)
	// TOPO-2: MachinePools require the MachinePool feature gate.
	allErrs = append(allErrs, validateMachinePoolsFeatureGate(newCluster.Spec.Topology.Workers.MachinePools, fldPath.Child("workers", "machinePools"))...)
	allErrs = append(allErrs, validateClusterTopologyMetadata(newCluster.Spec.Topology, fldPath)...)
	allErrs = append(allErrs, validateClusterTopologyWorkersRollout(newCluster.Spec.Topology, fldPath)...)
	allErrs = append(allErrs, validateClusterTopologyTaints(newCluster.Spec.Topology, fldPath)...)

	return allWarnings, allErrs
}

// previousCluster returns the old Cluster whose topology the rules on update compare with, or nil if there is none:
// on create, if the ClusterClass doesn't exist, or if the old Cluster doesn't use a ClusterClass.
// Note: In the last two cases the update is rejected by CLASS-5 or CLASS-6 (or allowed by the
// ClusterTopologyUnsafeUpdateClassNameAnnotation); the rules that compare topologies are skipped either way.
func previousCluster(oldCluster *clusterv1.Cluster, clusterClass *clusterv1.ClusterClass) *clusterv1.Cluster {
	if oldCluster == nil || clusterClass == nil || !oldCluster.Spec.Topology.IsDefined() || oldCluster.GetClassKey().Name == "" {
		return nil
	}
	return oldCluster
}

// validateClusterTopologyMetadata validates the metadata of the control plane, MachineDeployments and MachinePools (TOPO-3).
func validateClusterTopologyMetadata(topology clusterv1.Topology, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList //nolint:prealloc // Not all paths append
	allErrs = append(allErrs, validationutil.ValidateObjectMeta(topology.ControlPlane.Metadata, fldPath.Child("controlPlane", "metadata"))...)
	for _, md := range topology.Workers.MachineDeployments {
		allErrs = append(allErrs, validationutil.ValidateObjectMeta(md.Metadata,
			fldPath.Child("workers", "machineDeployments").Key(md.Name).Child("metadata"),
		)...)
	}
	for _, mp := range topology.Workers.MachinePools {
		allErrs = append(allErrs, validationutil.ValidateObjectMeta(mp.Metadata,
			fldPath.Child("workers", "machinePools").Key(mp.Name).Child("metadata"),
		)...)
	}
	return allErrs
}

// validateClusterTopologyWorkersRollout validates the rollout of the MachineDeployments (TOPO-4).
func validateClusterTopologyWorkersRollout(topology clusterv1.Topology, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList //nolint:prealloc // Not all paths append

	for _, md := range topology.Workers.MachineDeployments {
		fldPath := fldPath.Child("workers", "machineDeployments").Key(md.Name).Child("rollout")
		allErrs = append(allErrs, validateRolloutStrategy(fldPath.Child("strategy"), md.Rollout.Strategy.RollingUpdate.MaxUnavailable, md.Rollout.Strategy.RollingUpdate.MaxSurge)...)
	}

	return allErrs
}

// validateClusterTopologyTaints validates the taints of the control plane, MachineDeployments and MachinePools
// (TOPO-5, TOPO-6).
func validateClusterTopologyTaints(topology clusterv1.Topology, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList //nolint:prealloc // Not all paths append

	allErrs = append(allErrs, taints.ValidateMachineTaints(topology.ControlPlane.Taints, fldPath.Child("controlPlane", "taints"))...)

	for _, md := range topology.Workers.MachineDeployments {
		fldPath := fldPath.Child("workers", "machineDeployments").Key(md.Name).Child("taints")
		allErrs = append(allErrs, taints.ValidateMachineTaints(md.Taints, fldPath)...)
		allErrs = append(allErrs, validateMachineTaintsForWorkers(md.Taints, nil, fldPath)...)
	}

	for _, mp := range topology.Workers.MachinePools {
		fldPath := fldPath.Child("workers", "machinePools").Key(mp.Name).Child("taints")
		allErrs = append(allErrs, validateMachinePoolTaints(mp.Taints, fldPath)...)
	}

	return allErrs
}
