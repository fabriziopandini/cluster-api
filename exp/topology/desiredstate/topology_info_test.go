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
	"testing"

	. "github.com/onsi/gomega"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/cluster-api/exp/topology/scope"
	"sigs.k8s.io/cluster-api/util/test/builder"
)

func Test_ComputeTopologyInfo(t *testing.T) {
	g := NewWithT(t)

	s := scope.New(&clusterv1.Cluster{})
	s.Blueprint.Topology = clusterv1.Topology{
		Version: "v1.36.0",
		Workers: clusterv1.WorkersTopology{
			MachineDeployments: []clusterv1.MachineDeploymentTopology{
				{Name: "md-follows"},
				{Name: "md-ahead"},
				{Name: "md-pinned", Version: "v1.34.0"},
				{Name: "md-pinned-to-topology-version", Version: "v1.36.0"},
				{Name: "md-not-created"},
			},
			MachinePools: []clusterv1.MachinePoolTopology{
				{Name: "mp-follows"},
				{Name: "mp-pinned", Version: "v1.35.0"},
			},
		},
	}
	s.Current.MachineDeployments = map[string]*scope.MachineDeploymentState{
		"md-follows":                    {Object: builder.MachineDeployment("ns", "md-follows").WithVersion("v1.34.0").Build()},
		"md-ahead":                      {Object: builder.MachineDeployment("ns", "md-ahead").WithVersion("v1.35.0").Build()},
		"md-pinned":                     {Object: builder.MachineDeployment("ns", "md-pinned").WithVersion("v1.34.0").Build()},
		"md-pinned-to-topology-version": {Object: builder.MachineDeployment("ns", "md-pinned-to-topology-version").WithVersion("v1.35.0").Build()},
	}
	s.Current.MachinePools = map[string]*scope.MachinePoolState{
		"mp-follows": {Object: builder.MachinePool("ns", "mp-follows").WithVersion("v1.34.0").Build()},
		"mp-pinned":  {Object: builder.MachinePool("ns", "mp-pinned").WithVersion("v1.35.0").Build()},
	}
	s.UpgradeTracker.ControlPlane.UpgradePlan = []string{"v1.36.0"}
	s.UpgradeTracker.MachineDeployments.UpgradePlan = []string{"v1.34.0", "v1.35.0", "v1.36.0"}

	got := ComputeTopologyInfo(s, "v1.35.0")

	steps := func(versions ...string) []runtimehooksv1.UpgradeStepInfo {
		var res []runtimehooksv1.UpgradeStepInfo
		for _, v := range versions {
			res = append(res, runtimehooksv1.UpgradeStepInfo{Version: v})
		}
		return res
	}
	g.Expect(got).To(BeComparableTo(runtimehooksv1.TopologyInfo{
		ControlPlane: runtimehooksv1.ControlPlaneTopologyInfo{
			Version:        "v1.36.0",
			CurrentVersion: "v1.35.0",
			UpgradePlan:    steps("v1.36.0"),
		},
		Workers: runtimehooksv1.WorkersTopologyInfo{
			MachineDeployments: []runtimehooksv1.WorkerTopologyInfo{
				// Note: Workers following the Cluster get the steps of the workers plan after their current version.
				{Name: "md-follows", Version: "v1.36.0", CurrentVersion: "v1.34.0", UpgradePlan: steps("v1.35.0", "v1.36.0")},
				{Name: "md-ahead", Version: "v1.36.0", CurrentVersion: "v1.35.0", UpgradePlan: steps("v1.36.0")},
				// Note: Pinned workers never have an upgrade plan, even if they are behind the Cluster version.
				{Name: "md-pinned", Version: "v1.34.0", VersionPinned: true, CurrentVersion: "v1.34.0"},
				{Name: "md-pinned-to-topology-version", Version: "v1.36.0", VersionPinned: true, CurrentVersion: "v1.35.0"},
				// Note: Workers not created yet will be created at the desired version, so there is no plan.
				{Name: "md-not-created", Version: "v1.36.0"},
			},
			MachinePools: []runtimehooksv1.WorkerTopologyInfo{
				{Name: "mp-follows", Version: "v1.36.0", CurrentVersion: "v1.34.0", UpgradePlan: steps("v1.35.0", "v1.36.0")},
				{Name: "mp-pinned", Version: "v1.35.0", VersionPinned: true, CurrentVersion: "v1.35.0"},
			},
		},
	}))
}

func Test_ComputeTopologyInfo_noUpgradePlan(t *testing.T) {
	g := NewWithT(t)

	// Note: When the plans are not computed yet (e.g. in the GenerateUpgradePlan hook) the info is still returned, without plans.
	s := scope.New(&clusterv1.Cluster{})
	s.Blueprint.Topology = clusterv1.Topology{
		Version: "v1.36.0",
		Workers: clusterv1.WorkersTopology{MachineDeployments: []clusterv1.MachineDeploymentTopology{{Name: "md-1"}}},
	}
	s.Current.MachineDeployments = map[string]*scope.MachineDeploymentState{
		"md-1": {Object: builder.MachineDeployment("ns", "md-1").WithVersion("v1.34.0").Build()},
	}

	got := ComputeTopologyInfo(s, "v1.34.0")

	g.Expect(got.ControlPlane.UpgradePlan).To(BeEmpty())
	g.Expect(got.Workers.MachineDeployments).To(HaveLen(1))
	g.Expect(got.Workers.MachineDeployments[0].UpgradePlan).To(BeEmpty())
	g.Expect(got.Workers.MachinePools).To(BeEmpty())
}

func Test_ComputeTopologyInfo_upgradeCompleted(t *testing.T) {
	g := NewWithT(t)

	// Note: When the upgrade is completed (e.g. AfterClusterUpgrade hook) the plans are empty, but a pinned worker can still be behind.
	s := scope.New(&clusterv1.Cluster{})
	s.Blueprint.Topology = clusterv1.Topology{
		Version: "v1.36.0",
		Workers: clusterv1.WorkersTopology{
			MachineDeployments: []clusterv1.MachineDeploymentTopology{{Name: "md-follows"}, {Name: "md-pinned", Version: "v1.34.0"}},
		},
	}
	s.Current.MachineDeployments = map[string]*scope.MachineDeploymentState{
		"md-follows": {Object: builder.MachineDeployment("ns", "md-follows").WithVersion("v1.36.0").Build()},
		"md-pinned":  {Object: builder.MachineDeployment("ns", "md-pinned").WithVersion("v1.34.0").Build()},
	}

	got := ComputeTopologyInfo(s, "v1.36.0")

	g.Expect(got).To(BeComparableTo(runtimehooksv1.TopologyInfo{
		ControlPlane: runtimehooksv1.ControlPlaneTopologyInfo{Version: "v1.36.0", CurrentVersion: "v1.36.0"},
		Workers: runtimehooksv1.WorkersTopologyInfo{
			MachineDeployments: []runtimehooksv1.WorkerTopologyInfo{
				{Name: "md-follows", Version: "v1.36.0", CurrentVersion: "v1.36.0"},
				{Name: "md-pinned", Version: "v1.34.0", VersionPinned: true, CurrentVersion: "v1.34.0"},
			},
		},
	}))
}
