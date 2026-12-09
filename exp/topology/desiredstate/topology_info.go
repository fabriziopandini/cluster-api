/*
Copyright 2026 The Kubernetes Authors.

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

package desiredstate

import (
	"cmp"

	"github.com/blang/semver/v4"

	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/cluster-api/exp/topology/scope"
	"sigs.k8s.io/cluster-api/internal/contract"
)

// currentControlPlaneVersion returns the current version of the control plane, or an empty string if the control plane
// does not exist yet or its version is not set.
func currentControlPlaneVersion(s *scope.Scope) string {
	if s.Current.ControlPlane == nil || s.Current.ControlPlane.Object == nil {
		return ""
	}
	// Note: Errors are intentionally ignored, the info is informational and the version is validated when computing the upgrade plan.
	version, err := contract.ControlPlane().Version().Get(s.Current.ControlPlane.Object)
	if err != nil {
		return ""
	}
	return *version
}

// ComputeTopologyInfo computes the TopologyInfo sent to the runtime extensions, using the current state, the blueprint
// and the upgrade plans tracked in the scope.
// Note: It is exported because the AfterClusterUpgrade hook is called from the topology reconciler.
// Note: The upgrade plans are read from the UpgradeTracker, so when the info is computed before the plans exist (e.g. while
// calling GenerateUpgradePlan) the upgrade plans in the result are empty.
func ComputeTopologyInfo(s *scope.Scope, controlPlaneCurrentVersion string) runtimehooksv1.TopologyInfo {
	topology := s.Blueprint.Topology
	workersUpgradePlan := firstNotEmpty(s.UpgradeTracker.MachineDeployments.UpgradePlan, s.UpgradeTracker.MachinePools.UpgradePlan)

	info := runtimehooksv1.TopologyInfo{
		ControlPlane: runtimehooksv1.ControlPlaneTopologyInfo{
			Version:        topology.Version,
			CurrentVersion: controlPlaneCurrentVersion,
			UpgradePlan:    toUpgradeStep(s.UpgradeTracker.ControlPlane.UpgradePlan),
		},
	}

	for _, md := range topology.Workers.MachineDeployments {
		currentVersion := ""
		if current := s.Current.MachineDeployments[md.Name]; current != nil && current.Object != nil {
			currentVersion = current.Object.Spec.Template.Spec.Version
		}
		info.Workers.MachineDeployments = append(info.Workers.MachineDeployments,
			computeWorkerTopologyInfo(md.Name, md.Version, topology.Version, currentVersion, workersUpgradePlan))
	}
	for _, mp := range topology.Workers.MachinePools {
		currentVersion := ""
		if current := s.Current.MachinePools[mp.Name]; current != nil && current.Object != nil {
			currentVersion = current.Object.Spec.Template.Spec.Version
		}
		info.Workers.MachinePools = append(info.Workers.MachinePools,
			computeWorkerTopologyInfo(mp.Name, mp.Version, topology.Version, currentVersion, workersUpgradePlan))
	}
	return info
}

func computeWorkerTopologyInfo(name, pinnedVersion, topologyVersion, currentVersion string, workersUpgradePlan []string) runtimehooksv1.WorkerTopologyInfo {
	info := runtimehooksv1.WorkerTopologyInfo{
		Name:           name,
		Version:        cmp.Or(pinnedVersion, topologyVersion),
		VersionPinned:  pinnedVersion != "",
		CurrentVersion: currentVersion,
	}
	// Note: Pinned workers don't follow the upgrade plan of the Cluster, and workers not created yet
	// will be created directly at the desired version.
	if !info.VersionPinned && currentVersion != "" {
		info.UpgradePlan = toUpgradeStep(stepsAfterVersion(workersUpgradePlan, currentVersion))
	}
	return info
}

// stepsAfterVersion returns the steps of the upgrade plan that are greater than the given version.
// Note: The workers upgrade plan starts from the min version of all the workers, so for the workers
// ahead of it the steps they already went through must be dropped.
func stepsAfterVersion(upgradePlan []string, version string) []string {
	current, err := semver.ParseTolerant(version)
	if err != nil {
		// Note: Versions are validated when computing the upgrade plan, so this should never happen; surface the full plan.
		return upgradePlan
	}
	var steps []string
	for _, step := range upgradePlan {
		stepVersion, err := semver.ParseTolerant(step)
		if err != nil || stepVersion.GT(current) {
			steps = append(steps, step)
		}
	}
	return steps
}

func firstNotEmpty(plans ...[]string) []string {
	for _, plan := range plans {
		if len(plan) != 0 {
			return plan
		}
	}
	return nil
}
