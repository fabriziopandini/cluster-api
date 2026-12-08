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
	"testing"

	. "github.com/onsi/gomega"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/exp/topology/scope"
	"sigs.k8s.io/cluster-api/util/test/builder"
)

func TestWithoutPinnedWorkers(t *testing.T) {
	// Note: the state maps are keyed by topology name, while the upgrade tracker works with object names.
	s := &scope.Scope{
		Blueprint: &scope.ClusterBlueprint{Topology: clusterv1.Topology{
			Workers: clusterv1.WorkersTopology{
				MachineDeployments: []clusterv1.MachineDeploymentTopology{
					{Name: "md-topology-pinned", Version: "v1.2.2"},
					{Name: "md-topology-following"},
				},
				MachinePools: []clusterv1.MachinePoolTopology{
					{Name: "mp-topology-pinned", Version: "v1.2.2"},
					{Name: "mp-topology-following"},
				},
			},
		}},
		Current: &scope.ClusterState{
			MachineDeployments: scope.MachineDeploymentsStateMap{
				"md-topology-pinned":    {Object: builder.MachineDeployment("test1", "md-pinned-abcde").Build()},
				"md-topology-following": {Object: builder.MachineDeployment("test1", "md-following-fghij").Build()},
			},
			MachinePools: scope.MachinePoolsStateMap{
				"mp-topology-pinned":    {Object: builder.MachinePool("test1", "mp-pinned-abcde").Build()},
				"mp-topology-following": {Object: builder.MachinePool("test1", "mp-following-fghij").Build()},
			},
		},
	}

	t.Run("MachineDeployments", func(t *testing.T) {
		g := NewWithT(t)
		g.Expect(withoutPinnedMachineDeployments(s, []string{"md-pinned-abcde", "md-following-fghij"})).To(Equal([]string{"md-following-fghij"}))
		g.Expect(withoutPinnedMachineDeployments(s, []string{})).To(BeEmpty())
	})
	t.Run("MachinePools", func(t *testing.T) {
		g := NewWithT(t)
		g.Expect(withoutPinnedMachinePools(s, []string{"mp-pinned-abcde", "mp-following-fghij"})).To(Equal([]string{"mp-following-fghij"}))
		g.Expect(withoutPinnedMachinePools(s, []string{})).To(BeEmpty())
	})
	t.Run("Pinned topology without a current object is ignored", func(t *testing.T) {
		g := NewWithT(t)
		s := &scope.Scope{
			Blueprint: s.Blueprint,
			Current:   &scope.ClusterState{},
		}
		g.Expect(withoutPinnedMachineDeployments(s, []string{"md-following-fghij"})).To(Equal([]string{"md-following-fghij"}))
		g.Expect(withoutPinnedMachinePools(s, []string{"mp-following-fghij"})).To(Equal([]string{"mp-following-fghij"}))
	})
}
