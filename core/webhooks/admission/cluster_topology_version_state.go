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

	"github.com/blang/semver/v4"
	pkgerrors "github.com/pkg/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/external"
	"sigs.k8s.io/cluster-api/internal/contract"
	"sigs.k8s.io/cluster-api/internal/topology/check"
)

const (
	machineDeploymentKind = "MachineDeployment"
	machinePoolKind       = "MachinePool"
)

// worker is a MachineDeployment or a MachinePool managed by the topology of a Cluster.
type worker struct {
	kind         string
	name         string
	topologyName string
	// version is the version of the MachineDeployment/MachinePool, as written in its spec.
	version       string
	parsedVersion semver.Version
	// topologyVersion is the version set on its topology in the Cluster, nil if not set or invalid.
	topologyVersion *semver.Version
	// isUpgrading returns true if the Machines/Nodes of the MachineDeployment/MachinePool don't run its version yet.
	isUpgrading func(context.Context) (bool, error)
}

// topologyState reads the objects managed by the topology of a Cluster: the control plane, the MachineDeployments
// and the MachinePools. Each object is read at most once, so that all the rules of an admission request see the same state.
type topologyState struct {
	client             client.Reader
	clusterCacheReader ClusterCacheReader
	cluster            *clusterv1.Cluster
	versions           clusterTopologyVersions

	controlPlane        *unstructured.Unstructured
	controlPlaneVersion *semver.Version
	machineDeployments  *[]worker
	machinePools        *[]worker
	workloadClient      client.Reader
}

func newTopologyState(c client.Reader, clusterCacheReader ClusterCacheReader, cluster *clusterv1.Cluster, versions clusterTopologyVersions) *topologyState {
	return &topologyState{client: c, clusterCacheReader: clusterCacheReader, cluster: cluster, versions: versions}
}

func (s *topologyState) getControlPlane(ctx context.Context) (*unstructured.Unstructured, error) {
	if s.controlPlane == nil {
		controlPlane, err := external.GetObjectFromContractVersionedRef(ctx, s.client, s.cluster.Spec.ControlPlaneRef, s.cluster.Namespace)
		if err != nil {
			return nil, err
		}
		s.controlPlane = controlPlane
	}
	return s.controlPlane, nil
}

func (s *topologyState) getControlPlaneVersion(ctx context.Context) (semver.Version, error) {
	if s.controlPlaneVersion == nil {
		cp, err := s.getControlPlane(ctx)
		if err != nil {
			return semver.Version{}, pkgerrors.Wrap(err, "failed to get control plane object")
		}

		cpVersionString, err := contract.ControlPlane().Version().Get(cp)
		if err != nil {
			return semver.Version{}, pkgerrors.Wrap(err, "failed to get control plane version")
		}

		cpVersion, err := semver.ParseTolerant(*cpVersionString)
		if err != nil {
			// NOTE: this should never happen. Nevertheless, handling this for extra caution.
			return semver.Version{}, pkgerrors.Wrapf(err, "failed to parse control plane version %s", *cpVersionString)
		}
		s.controlPlaneVersion = &cpVersion
	}
	return *s.controlPlaneVersion, nil
}

func (s *topologyState) getMachineDeployments(ctx context.Context) ([]worker, error) {
	if s.machineDeployments == nil {
		mds := &clusterv1.MachineDeploymentList{}
		if err := s.client.List(ctx, mds, s.topologyOwnedObjects()...); err != nil {
			return nil, pkgerrors.Wrap(err, "failed to get MachineDeployments")
		}
		workers := make([]worker, 0, len(mds.Items))
		for i := range mds.Items {
			md := &mds.Items[i]
			topologyName := md.Labels[clusterv1.ClusterTopologyMachineDeploymentNameLabel]
			parsedVersion, err := parseWorkerVersion(machineDeploymentKind, md.Name, md.Spec.Template.Spec.Version)
			if err != nil {
				return nil, err
			}
			workers = append(workers, worker{
				kind:            machineDeploymentKind,
				name:            md.Name,
				topologyName:    topologyName,
				version:         md.Spec.Template.Spec.Version,
				parsedVersion:   parsedVersion,
				topologyVersion: s.topologyVersion(machineDeploymentKind, topologyName),
				isUpgrading: func(ctx context.Context) (bool, error) {
					return check.IsMachineDeploymentUpgrading(ctx, s.client, md)
				},
			})
		}
		s.machineDeployments = &workers
	}
	return *s.machineDeployments, nil
}

func (s *topologyState) getMachinePools(ctx context.Context) ([]worker, error) {
	if s.machinePools == nil {
		mps := &clusterv1.MachinePoolList{}
		if err := s.client.List(ctx, mps, s.topologyOwnedObjects()...); err != nil {
			return nil, pkgerrors.Wrap(err, "failed to get MachinePools")
		}
		workers := make([]worker, 0, len(mps.Items))
		for i := range mps.Items {
			mp := &mps.Items[i]
			topologyName := mp.Labels[clusterv1.ClusterTopologyMachinePoolNameLabel]
			parsedVersion, err := parseWorkerVersion(machinePoolKind, mp.Name, mp.Spec.Template.Spec.Version)
			if err != nil {
				return nil, err
			}
			workers = append(workers, worker{
				kind:            machinePoolKind,
				name:            mp.Name,
				topologyName:    topologyName,
				version:         mp.Spec.Template.Spec.Version,
				parsedVersion:   parsedVersion,
				topologyVersion: s.topologyVersion(machinePoolKind, topologyName),
				isUpgrading: func(ctx context.Context) (bool, error) {
					// Note: The Nodes of a MachinePool are in the workload cluster.
					workloadClient, err := s.getWorkloadClient(ctx)
					if err != nil {
						return false, err
					}
					return check.IsMachinePoolUpgrading(ctx, workloadClient, mp)
				},
			})
		}
		s.machinePools = &workers
	}
	return *s.machinePools, nil
}

// getWorkers returns the MachineDeployments or the MachinePools, depending on kind.
func (s *topologyState) getWorkers(ctx context.Context, kind string) ([]worker, error) {
	if kind == machinePoolKind {
		return s.getMachinePools(ctx)
	}
	return s.getMachineDeployments(ctx)
}

func (s *topologyState) getWorkloadClient(ctx context.Context) (client.Reader, error) {
	if s.workloadClient == nil {
		workloadClient, err := s.clusterCacheReader.GetReader(ctx, client.ObjectKeyFromObject(s.cluster))
		if err != nil {
			return nil, pkgerrors.Wrap(err, "unable to get client for workload cluster")
		}
		s.workloadClient = workloadClient
	}
	return s.workloadClient, nil
}

// topologyOwnedObjects selects the objects owned by the topology of the Cluster.
func (s *topologyState) topologyOwnedObjects() []client.ListOption {
	return []client.ListOption{
		client.MatchingLabels{
			clusterv1.ClusterNameLabel:          s.cluster.Name,
			clusterv1.ClusterTopologyOwnedLabel: "",
		},
		client.InNamespace(s.cluster.Namespace),
	}
}

// topologyVersion returns the version set on the MachineDeployment/MachinePool topology with the given kind and name
// in the Cluster of the topologyState, or nil if the topology doesn't exist or doesn't set a valid version.
func (s *topologyState) topologyVersion(kind, topologyName string) *semver.Version {
	return s.versions.worker(workerKey{kind: kind, name: topologyName}).parsedOldVersion
}

// parseWorkerVersion parses the version of a MachineDeployment/MachinePool.
func parseWorkerVersion(kind, name, v string) (semver.Version, error) {
	parsed, err := semver.ParseTolerant(v)
	if err != nil {
		// NOTE: this should never happen. Nevertheless, handling this for extra caution.
		return semver.Version{}, pkgerrors.Wrapf(err, "failed to parse version %s of %s %s", v, kind, name)
	}
	return parsed, nil
}
