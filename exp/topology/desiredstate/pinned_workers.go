/*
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
	"slices"

	"k8s.io/apimachinery/pkg/util/sets"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/exp/topology/scope"
)

// A MachineDeployment/MachinePool topology with the version field set is "pinned": its version changes only when the
// version field changes, and it is excluded from the upgrade sequence of the Cluster (upgrade plans, upgrade
// tracker, Workers lifecycle hooks). The pin is honored regardless of the ClusterTopologyWorkerVersionPinning
// feature gate, the gate only controls whether it can be set.

// pinnedMachineDeploymentTopologyNames returns the names of the MachineDeployment topologies with the version field set.
func pinnedMachineDeploymentTopologyNames(topology clusterv1.Topology) sets.Set[string] {
	pinned := sets.New[string]()
	for _, md := range topology.Workers.MachineDeployments {
		if md.Version != "" {
			pinned.Insert(md.Name)
		}
	}
	return pinned
}

// pinnedMachinePoolTopologyNames returns the names of the MachinePool topologies with the version field set.
func pinnedMachinePoolTopologyNames(topology clusterv1.Topology) sets.Set[string] {
	pinned := sets.New[string]()
	for _, mp := range topology.Workers.MachinePools {
		if mp.Version != "" {
			pinned.Insert(mp.Name)
		}
	}
	return pinned
}

// followerMachineDeployments removes from machineDeploymentNames the names of the MachineDeployment objects
// that belong to a pinned topology.
// Note: the upgrade tracker works with MachineDeployment object names, while the topology works with topology names.
func followerMachineDeployments(s *scope.Scope, machineDeploymentNames []string) []string {
	pinnedTopologyNames := pinnedMachineDeploymentTopologyNames(s.Blueprint.Topology)
	pinnedObjectNames := sets.New[string]()
	for topologyName := range pinnedTopologyNames {
		if md := s.Current.MachineDeployments[topologyName]; md != nil && md.Object != nil {
			pinnedObjectNames.Insert(md.Object.Name)
		}
	}
	// Note: Clone because DeleteFunc modifies the slice it is given, and the caller still owns machineDeploymentNames.
	return slices.DeleteFunc(slices.Clone(machineDeploymentNames), pinnedObjectNames.Has)
}

// followerMachinePools removes from machinePoolNames the names of the MachinePool objects
// that belong to a pinned topology.
// Note: the upgrade tracker works with MachinePool object names, while the topology works with topology names.
func followerMachinePools(s *scope.Scope, machinePoolNames []string) []string {
	pinnedTopologyNames := pinnedMachinePoolTopologyNames(s.Blueprint.Topology)
	pinnedObjectNames := sets.New[string]()
	for topologyName := range pinnedTopologyNames {
		if mp := s.Current.MachinePools[topologyName]; mp != nil && mp.Object != nil {
			pinnedObjectNames.Insert(mp.Object.Name)
		}
	}
	// Note: Clone because DeleteFunc modifies the slice it is given, and the caller still owns machinePoolNames.
	return slices.DeleteFunc(slices.Clone(machinePoolNames), pinnedObjectNames.Has)
}
