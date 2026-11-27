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
	"slices"
	"strconv"
	"strings"

	"github.com/blang/semver/v4"
	pkgerrors "github.com/pkg/errors"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimecatalog "sigs.k8s.io/cluster-api/api/runtime/catalog"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/cluster-api/internal/contract"
	"sigs.k8s.io/cluster-api/pkg/features"
	"sigs.k8s.io/cluster-api/pkg/runtimesdk/hooks"
	"sigs.k8s.io/cluster-api/util/version"
)

// clusterTopologyVersions are the versions of the topology of a Cluster and, on update, of the old Cluster,
// parsed once per request.
type clusterTopologyVersions struct {
	// version is Cluster.spec.topology.version, nil if it is invalid.
	version *semver.Version
	// oldVersion is the version of the old Cluster, nil on create or if it is invalid.
	oldVersion *semver.Version
	// workers are the MachineDeployment topologies followed by the MachinePool topologies of the
	// Cluster and of the old Cluster.
	workers []workerVersion
}

// workerVersion is the version of a MachineDeployment/MachinePool topology in the Cluster and in the old Cluster.
type workerVersion struct {
	kind        string
	name        string
	annotations map[string]string

	// version and oldVersion are the versions as written, "" if not set or if the topology doesn't exist.
	// Note: They are used in error messages and compared with the versions in the ClusterClass.
	version    string
	oldVersion string
	// parsedVersion and parsedOldVersion are nil if the version is not set or is invalid.
	parsedVersion    *semver.Version
	parsedOldVersion *semver.Version
	// removed is true if the topology exists only in the old Cluster.
	removed bool
}

func (w workerVersion) key() workerKey {
	return workerKey{kind: w.kind, name: w.name}
}

func (w workerVersion) changed() bool {
	return w.version != w.oldVersion
}

// versionPath returns the path of the version of the MachineDeployment/MachinePool topology.
func (w workerVersion) versionPath(topologyPath *field.Path) *field.Path {
	workersPath := topologyPath.Child("workers", "machineDeployments")
	if w.kind == machinePoolKind {
		workersPath = topologyPath.Child("workers", "machinePools")
	}
	return workersPath.Key(w.name).Child("version")
}

// workerKey identifies a MachineDeployment/MachinePool topology.
type workerKey struct {
	kind string
	name string
}

// worker returns the version of the MachineDeployment/MachinePool topology with the given key, or an empty
// workerVersion if the topology doesn't exist.
func (v clusterTopologyVersions) worker(key workerKey) workerVersion {
	for _, w := range v.workers {
		if w.key() == key {
			return w
		}
	}
	return workerVersion{}
}

// parseClusterTopologyVersions parses the versions of the topology of the Cluster (VER-1, VER-4) and of the previous
// Cluster (VER-8), if any.
// Note: The versions of the Cluster are parsed strictly. A tolerantly parsed version like "v1.34" would be admitted
// here and then rejected by the MachineDeployment/MachinePool webhook once the topology controller propagates it,
// leaving the topology unreconcilable. The MachineDeployment/MachinePool versions of the old Cluster are parsed
// tolerantly; an invalid one is reported by the rule that needs it.
func parseClusterTopologyVersions(previous, newCluster *clusterv1.Cluster, fldPath *field.Path) (clusterTopologyVersions, field.ErrorList) {
	var versions clusterTopologyVersions
	var allErrs field.ErrorList

	var errs field.ErrorList
	versions.version, errs = parseVersion(newCluster.Spec.Topology.Version, fldPath.Child("version"))
	allErrs = append(allErrs, errs...)

	var oldWorkers []workerVersion
	if previous != nil {
		if parsed, err := semver.Parse(strings.TrimPrefix(previous.Spec.Topology.Version, "v")); err == nil {
			versions.oldVersion = &parsed
		} else {
			// NOTE: this should never happen. Nevertheless, handling this for extra caution.
			allErrs = append(allErrs, field.Invalid(fldPath.Child("version"), previous.Spec.Topology.Version, "old version must be a valid semantic version"))
		}
		oldWorkers = workerTopologies(previous.Spec.Topology)
	}

	for _, kind := range []string{machineDeploymentKind, machinePoolKind} {
		for _, w := range workerTopologies(newCluster.Spec.Topology) {
			if w.kind != kind {
				continue
			}
			if w.version != "" {
				w.parsedVersion, errs = parseVersion(w.version, w.versionPath(fldPath))
				allErrs = append(allErrs, errs...)
			}
			if i := slices.IndexFunc(oldWorkers, func(old workerVersion) bool { return old.key() == w.key() }); i >= 0 {
				w.oldVersion = oldWorkers[i].version
				w.parsedOldVersion = parseOldWorkerVersion(oldWorkers[i].version)
			}
			versions.workers = append(versions.workers, w)
		}
		for _, old := range oldWorkers {
			if old.kind != kind || slices.ContainsFunc(versions.workers, func(w workerVersion) bool { return w.key() == old.key() }) {
				continue
			}
			versions.workers = append(versions.workers, workerVersion{
				kind:             old.kind,
				name:             old.name,
				oldVersion:       old.version,
				parsedOldVersion: parseOldWorkerVersion(old.version),
				removed:          true,
			})
		}
	}
	return versions, allErrs
}

// parseVersion parses a version that must start with v and be a strict semantic version.
// Note: A version without the v prefix is reported, but still returned because it can be compared.
func parseVersion(v string, fldPath *field.Path) (*semver.Version, field.ErrorList) {
	var allErrs field.ErrorList
	if !strings.HasPrefix(v, "v") {
		allErrs = append(allErrs, field.Invalid(fldPath, v, "must start with v"))
	}
	parsed, err := semver.Parse(strings.TrimPrefix(v, "v"))
	if err != nil {
		return nil, append(allErrs, field.Invalid(fldPath, v, "version must be a valid semantic version"))
	}
	return &parsed, allErrs
}

// parseOldWorkerVersion parses a MachineDeployment/MachinePool version of the old Cluster, nil if not set or invalid.
func parseOldWorkerVersion(v string) *semver.Version {
	if v == "" {
		return nil
	}
	parsed, err := semver.ParseTolerant(v)
	if err != nil {
		return nil
	}
	return &parsed
}

// workerTopologies returns the MachineDeployment topologies, followed by the MachinePool topologies.
func workerTopologies(topology clusterv1.Topology) []workerVersion {
	workers := make([]workerVersion, 0, len(topology.Workers.MachineDeployments)+len(topology.Workers.MachinePools))
	for _, md := range topology.Workers.MachineDeployments {
		workers = append(workers, workerVersion{kind: machineDeploymentKind, name: md.Name, version: md.Version, annotations: md.Metadata.Annotations})
	}
	for _, mp := range topology.Workers.MachinePools {
		workers = append(workers, workerVersion{kind: machinePoolKind, name: mp.Name, version: mp.Version, annotations: mp.Metadata.Annotations})
	}
	return workers
}

// validateClusterTopologyVersion validates Cluster.spec.topology.version (VER-2 for the topology version, VER-10 to
// VER-14). The rules on version changes run only if there is a previous Cluster to compare with, and only the first
// one that fails is reported.
// Note: The version is parsed by parseClusterTopologyVersions (VER-1, VER-8); the rules on version changes are skipped
// if the version or the old version is invalid.
func validateClusterTopologyVersion(ctx context.Context, state *topologyState, previous, newCluster *clusterv1.Cluster, versions clusterTopologyVersions, clusterClass *clusterv1.ClusterClass, topologyPath *field.Path) *field.Error {
	fldPath := topologyPath.Child("version")
	fldValue := newCluster.Spec.Topology.Version

	// VER-2: the version must be one of the versions defined in the ClusterClass, if any.
	if clusterClass != nil && len(clusterClass.Spec.KubernetesVersions) > 0 && !slices.Contains(clusterClass.Spec.KubernetesVersions, fldValue) {
		return field.Invalid(fldPath, fldValue, "version must match one of the versions defined in the ClusterClass")
	}

	if previous == nil || versions.version == nil || versions.oldVersion == nil {
		return nil
	}
	inVersion, oldVersion := *versions.version, *versions.oldVersion

	// Nothing to do if the version doesn't change.
	if inVersion.String() == oldVersion.String() {
		return nil
	}

	// VER-10: the version can only be increased.
	// Note: pre-releases and build tags are compared too, like for MachineDeployment/MachinePool versions. Build tags
	// that can't be compared (e.g. commit hashes) are accepted.
	if version.Compare(inVersion, oldVersion, version.WithBuildTags()) < 0 {
		return field.Invalid(fldPath, fldValue, fmt.Sprintf("version cannot be decreased from %q to %q", oldVersion, inVersion))
	}

	// VER-11: the minor version cannot be increased by 2 or more.
	// NOTE: Validate the version ceiling only if:
	// * there are no Kubernetes versions defined in the ClusterClass and
	// * there is no generateUpgradePlan extension defined in the ClusterClass
	//
	// If there are Kubernetes versions defined, we will instead validate that the Cluster.spec.topology.version
	// is one of these versions and then we can use the chained upgrade feature to upgrade to that version.
	// Note: The ClusterClass webhook ensures the KubernetesVersions in the ClusterClass don't have any gaps.
	//
	// If a generateUpgradePlan extension is defined, we assume that additionally a Cluster validating webhook is implemented
	// that validates Cluster.spec.topology.version in a way that matches with GenerateUpgradePlan responses.
	// Note: The ClusterClass exists, because there is a previous Cluster.
	if len(clusterClass.Spec.KubernetesVersions) == 0 && clusterClass.Spec.Upgrade.External.GenerateUpgradePlanExtension == "" {
		ceilVersion := semver.Version{
			Major: oldVersion.Major,
			Minor: oldVersion.Minor + 2,
			Patch: 0,
		}
		if version.Compare(inVersion, ceilVersion, version.WithoutPreReleases()) >= 0 {
			return field.Invalid(fldPath, fldValue, fmt.Sprintf("version cannot be increased from %q to %q", oldVersion, inVersion))
		}
	}

	// VER-12: MachineDeployments/MachinePools with their own version are not upgraded together with the Cluster,
	// so the version cannot be increased beyond what the Kubernetes version skew policy allows for them.
	// Note: the versions of the old Cluster are used, because they are the versions the
	// MachineDeployments/MachinePools run while the control plane is upgraded.
	if workers := clusterTopologyWorkersOutsideVersionSkew(versions.workers, inVersion); len(workers) > 0 {
		return field.Invalid(fldPath, fldValue,
			fmt.Sprintf("version does not conform to the Kubernetes version skew policy: it cannot be more than %d minor versions newer than the version of %s", maxWorkerMinorVersionSkew, strings.Join(workers, ", ")))
	}

	// VER-13: the version cannot be changed while the lifecycle hooks of the previous upgrade are still being completed.
	if hooks.IsPending(runtimehooksv1.AfterClusterUpgrade, newCluster) {
		return field.Invalid(fldPath, fldValue,
			fmt.Sprintf("version cannot be changed when the %q hook is still blocking", runtimecatalog.HookName(runtimehooksv1.AfterClusterUpgrade)))
	}

	// VER-14: the version cannot be changed until the control plane and the MachineDeployments/MachinePools completed
	// the previous upgrade.
	allErrs := []error{}
	if err := validateControlPlaneUpgradeCompleted(ctx, state, oldVersion); err != nil {
		allErrs = append(allErrs, err)
	}
	allErrs = append(allErrs, validateWorkersUpgradeCompleted(ctx, state, oldVersion)...)
	if len(allErrs) > 0 {
		return field.Invalid(fldPath, fldValue, fmt.Sprintf("version cannot be changed: %v", kerrors.NewAggregate(allErrs)))
	}

	return nil
}

// validateControlPlaneUpgradeCompleted returns an error if the control plane doesn't run the given version
// of the Cluster topology yet, or if it is provisioning or upgrading.
func validateControlPlaneUpgradeCompleted(ctx context.Context, state *topologyState, oldVersion semver.Version) error {
	cpVersion, err := state.getControlPlaneVersion(ctx)
	if err != nil {
		return pkgerrors.Wrap(err, "failed to check if control plane is upgrading")
	}
	if cpVersion.String() != oldVersion.String() {
		return fmt.Errorf("Cluster.spec.topology.version %s was not propagated to control plane yet (control plane version %s)", oldVersion, cpVersion) //nolint:staticcheck // capitalization is intentional
	}

	// Note: The control plane was already read by getControlPlaneVersion.
	cp, err := state.getControlPlane(ctx)
	if err != nil {
		return pkgerrors.Wrap(err, "failed to check if control plane is upgrading: failed to get control plane object")
	}

	provisioning, err := contract.ControlPlane().IsProvisioning(cp)
	if err != nil {
		return pkgerrors.Wrap(err, "failed to check if control plane is provisioning")
	}
	if provisioning {
		return pkgerrors.New("control plane is currently provisioning")
	}

	upgrading, err := contract.ControlPlane().IsUpgrading(cp)
	if err != nil {
		return pkgerrors.Wrap(err, "failed to check if control plane is upgrading")
	}
	if upgrading {
		return pkgerrors.New("control plane is still completing a previous upgrade")
	}

	return nil
}

// validateWorkersUpgradeCompleted returns an error for the MachineDeployments and one for the MachinePools that don't
// run their version yet or are upgrading. Their version is the version set on their topology, or the given version
// of the Cluster topology.
func validateWorkersUpgradeCompleted(ctx context.Context, state *topologyState, topologyVersion semver.Version) []error {
	var allErrs []error

	machineDeployments, err := state.getMachineDeployments(ctx)
	if err != nil {
		allErrs = append(allErrs, pkgerrors.Wrap(err, "failed to check if MachineDeployments are upgrading"))
	} else if err := validateWorkersRunTheirVersion(ctx, machineDeploymentKind, machineDeployments, topologyVersion); err != nil {
		allErrs = append(allErrs, err)
	}

	machinePools, err := state.getMachinePools(ctx)
	if err == nil && len(machinePools) > 0 {
		// Note: The workload cluster must be reachable to check if the MachinePools are upgrading.
		_, err = state.getWorkloadClient(ctx)
	}
	if err != nil {
		allErrs = append(allErrs, pkgerrors.Wrap(err, "failed to check if MachinePools are upgrading"))
	} else if err := validateWorkersRunTheirVersion(ctx, machinePoolKind, machinePools, topologyVersion); err != nil {
		allErrs = append(allErrs, err)
	}

	return allErrs
}

// validateWorkersRunTheirVersion returns an error listing the MachineDeployments or the MachinePools that don't run their
// version yet or are upgrading.
func validateWorkersRunTheirVersion(ctx context.Context, kind string, workers []worker, topologyVersion semver.Version) error {
	upgradingNames := []string{}
	for _, w := range workers {
		// A MachineDeployment/MachinePool with its own version intentionally runs a different version than the
		// Cluster topology, so compare to its own version instead.
		desiredVersion := topologyVersion
		if w.topologyVersion != nil {
			desiredVersion = *w.topologyVersion
		}
		if w.parsedVersion.String() != desiredVersion.String() {
			upgradingNames = append(upgradingNames, w.name)
			continue
		}

		upgrading, err := w.isUpgrading(ctx)
		if err != nil {
			return err
		}
		if upgrading {
			upgradingNames = append(upgradingNames, w.name)
		}
	}

	if len(upgradingNames) > 0 {
		return fmt.Errorf("there are still %ss completing a previous upgrade: [%s]", kind, strings.Join(upgradingNames, ", "))
	}
	return nil
}

// workersVersionInputs are the inputs shared by the validation of each MachineDeployment/MachinePool version.
type workersVersionInputs struct {
	// topologyVersion is Cluster.spec.topology.version as written, parsedTopologyVersion is nil if it is invalid.
	topologyVersion       string
	parsedTopologyVersion *semver.Version
	// clusterClassVersions are the versions defined in the ClusterClass, nil if none or without ClusterClass.
	clusterClassVersions sets.Set[string]
	// validateChanges is true if the version changes are validated (VER-16).
	validateChanges bool
	// controlPlaneVersion is nil if no version is set or changed.
	controlPlaneVersion *semver.Version
	// currentStates are the MachineDeployments/MachinePools whose version changes and that exist.
	currentStates map[workerKey]workerState
}

// validateClusterTopologyWorkersVersion validates the versions of the MachineDeployment/MachinePool topologies
// (VER-2 for their versions, VER-3, VER-5 to VER-7, VER-15, VER-16). It validates the rules that apply to all of them
// once, and then each version with validateClusterTopologyWorkerVersion.
// Note: The versions are parsed by parseClusterTopologyVersions (VER-4).
func validateClusterTopologyWorkersVersion(ctx context.Context, state *topologyState, previous, newCluster *clusterv1.Cluster, versions clusterTopologyVersions, clusterClass *clusterv1.ClusterClass, topologyPath *field.Path) field.ErrorList {
	allErrs := validateClusterTopologyUpgradeConcurrencyAnnotation(newCluster)

	inputs := workersVersionInputs{
		topologyVersion:       newCluster.Spec.Topology.Version,
		parsedTopologyVersion: versions.version,
	}
	if clusterClass != nil && len(clusterClass.Spec.KubernetesVersions) > 0 {
		inputs.clusterClassVersions = sets.New(clusterClass.Spec.KubernetesVersions...)
	}

	// Note: If the feature gate is disabled every version is rejected (VER-3), so the only valid change is unsetting a
	// version. It is always allowed, otherwise a version behind Cluster.spec.topology.version could never be removed.
	changed := slices.ContainsFunc(versions.workers, func(w workerVersion) bool { return !w.removed && w.changed() })
	if previous != nil && features.Gates.Enabled(features.ClusterTopologyWorkerVersionPinning) && changed {
		errs, ok := resolveWorkersVersionChangeInputs(ctx, state, newCluster, versions, &inputs, topologyPath)
		allErrs = append(allErrs, errs...)
		inputs.validateChanges = ok
	}

	for _, w := range versions.workers {
		if w.removed {
			continue
		}
		allErrs = append(allErrs, validateClusterTopologyWorkerVersion(w, inputs, topologyPath)...)
	}
	return allErrs
}

// resolveWorkersVersionChangeInputs reads the control plane version and the MachineDeployments/MachinePools whose
// version changes (VER-15). It returns false if the version changes can't be validated.
func resolveWorkersVersionChangeInputs(ctx context.Context, state *topologyState, newCluster *clusterv1.Cluster, versions clusterTopologyVersions, inputs *workersVersionInputs, topologyPath *field.Path) (field.ErrorList, bool) {
	fldPath := topologyPath.Child("workers")

	// The version of the control plane is the ceiling for every version, in addition to
	// Cluster.spec.topology.version: a MachineDeployment/MachinePool with its own version is rolled
	// out as soon as the version changes, so it must never get ahead of the control plane.
	// Note: the control plane is read only if at least one version is set; unsetting a version never depends on it.
	// Note: if the control plane cannot be read the change is rejected, because it cannot be validated.
	if slices.ContainsFunc(versions.workers, func(w workerVersion) bool { return !w.removed && w.changed() && w.version != "" }) {
		// Note: An invalid old Cluster.spec.topology.version is already reported (VER-8).
		if versions.oldVersion == nil {
			return nil, false
		}

		// Like Cluster.spec.topology.version, a version can be set only while the Cluster is not
		// completing a previous upgrade. This also ensures that the version of the control plane is
		// the version it runs, not the target of an upgrade.
		// Note: The hook is checked on the new Cluster, like for a change of Cluster.spec.topology.version (VER-13).
		upgradeErrs := []error{}
		if err := validateControlPlaneUpgradeCompleted(ctx, state, *versions.oldVersion); err != nil {
			upgradeErrs = append(upgradeErrs, err)
		}
		if hooks.IsPending(runtimehooksv1.AfterClusterUpgrade, newCluster) {
			upgradeErrs = append(upgradeErrs, fmt.Errorf("the %q hook is still blocking", runtimecatalog.HookName(runtimehooksv1.AfterClusterUpgrade)))
		}
		upgradeErrs = append(upgradeErrs, validateWorkersUpgradeCompleted(ctx, state, *versions.oldVersion)...)
		if len(upgradeErrs) > 0 {
			return field.ErrorList{field.Forbidden(fldPath, fmt.Sprintf("MachineDeployment/MachinePool versions cannot be changed: %v", kerrors.NewAggregate(upgradeErrs)))}, false
		}

		cpVersion, err := state.getControlPlaneVersion(ctx)
		if err != nil {
			return field.ErrorList{field.InternalError(fldPath, pkgerrors.Wrap(err, "failed to validate MachineDeployment/MachinePool versions"))}, false
		}
		inputs.controlPlaneVersion = &cpVersion
	}

	// The MachineDeployments/MachinePools are read to ensure that a version is never unset while
	// they are upgrading, nor before they run it, and that setting a version for the first time never
	// downgrades them.
	// Note: same as above, if they cannot be read the change is rejected.
	currentStates, err := currentWorkerStates(ctx, state, versions.workers)
	if err != nil {
		return field.ErrorList{field.InternalError(fldPath, pkgerrors.Wrap(err, "failed to validate MachineDeployment/MachinePool versions"))}, false
	}
	inputs.currentStates = currentStates
	return nil, true
}

// validateClusterTopologyUpgradeConcurrencyAnnotation validates that the upgrade concurrency annotation is a positive
// number (VER-7).
func validateClusterTopologyUpgradeConcurrencyAnnotation(cluster *clusterv1.Cluster) field.ErrorList {
	concurrency, ok := cluster.Annotations[clusterv1.ClusterTopologyUpgradeConcurrencyAnnotation]
	if !ok {
		return nil
	}

	fldPath := field.NewPath("metadata", "annotations", clusterv1.ClusterTopologyUpgradeConcurrencyAnnotation)
	concurrencyInt, err := strconv.Atoi(concurrency)
	if err != nil {
		return field.ErrorList{field.Invalid(fldPath, concurrency, pkgerrors.Wrap(err, "could not parse the value of the annotation").Error())}
	}
	if concurrencyInt < 1 {
		return field.ErrorList{field.Invalid(fldPath, concurrency, "value cannot be less than 1")}
	}
	return nil
}

// currentWorkerStates returns the current state of the MachineDeployments/MachinePools whose version changes.
func currentWorkerStates(ctx context.Context, state *topologyState, workers []workerVersion) (map[workerKey]workerState, error) {
	changed := sets.Set[workerKey]{}
	for _, w := range workers {
		if !w.removed && w.changed() {
			changed.Insert(w.key())
		}
	}

	currentStates := map[workerKey]workerState{}
	for _, kind := range []string{machineDeploymentKind, machinePoolKind} {
		// Note: The MachineDeployments/MachinePools are read only if the version of one of them changes.
		if !slices.ContainsFunc(changed.UnsortedList(), func(key workerKey) bool { return key.kind == kind }) {
			continue
		}
		objects, err := state.getWorkers(ctx, kind)
		if err != nil {
			return nil, err
		}
		for _, w := range objects {
			key := workerKey{kind: w.kind, name: w.topologyName}
			if !changed.Has(key) {
				continue
			}
			upgrading, err := w.isUpgrading(ctx)
			if err != nil {
				return nil, err
			}
			currentStates[key] = workerState{name: w.name, version: w.version, parsedVersion: w.parsedVersion, upgrading: upgrading}
		}
	}
	return currentStates, nil
}

// workerState is the current state of a MachineDeployment/MachinePool.
type workerState struct {
	name          string
	version       string
	parsedVersion semver.Version
	upgrading     bool
}

// validateClusterTopologyWorkerVersion validates the version of a MachineDeployment/MachinePool topology: VER-2, VER-3,
// VER-5 and VER-6 for any Cluster, VER-16 if the version changes.
func validateClusterTopologyWorkerVersion(w workerVersion, inputs workersVersionInputs, topologyPath *field.Path) field.ErrorList {
	fldPath := w.versionPath(topologyPath)
	var allErrs field.ErrorList

	if w.version != "" {
		// VER-2: the version must be one of the versions defined in the ClusterClass, if any.
		if inputs.clusterClassVersions != nil && !inputs.clusterClassVersions.Has(w.version) {
			allErrs = append(allErrs, field.Invalid(fldPath, w.version, "version must match one of the versions defined in the ClusterClass"))
		}
		// VER-3: the version requires the ClusterTopologyWorkerVersionPinning feature gate.
		if !features.Gates.Enabled(features.ClusterTopologyWorkerVersionPinning) {
			allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf("can be set only if the %s feature flag is enabled", features.ClusterTopologyWorkerVersionPinning)))
		}
	}

	// Note: An invalid version is already reported (VER-4).
	if w.parsedVersion != nil {
		// VER-5: the version is bounded by the version the Cluster manages the control plane to, because a
		// MachineDeployment/MachinePool with its own version is not upgraded by the cluster-level rollout.
		// Note: pre-releases are compared too, so that a worker never runs a newer version than the
		// control plane, as required by the Kubernetes version skew policy.
		if inputs.parsedTopologyVersion != nil {
			switch {
			case version.Compare(*w.parsedVersion, *inputs.parsedTopologyVersion, version.WithBuildTags()) == 1:
				allErrs = append(allErrs, field.Invalid(fldPath, w.version,
					fmt.Sprintf("version cannot be greater than Cluster.spec.topology.version %q", inputs.topologyVersion)))
			case !workerVersionSkewSupported(*inputs.parsedTopologyVersion, *w.parsedVersion):
				allErrs = append(allErrs, field.Invalid(fldPath, w.version,
					fmt.Sprintf("version does not conform to the Kubernetes version skew policy: it cannot be more than %d minor versions older than Cluster.spec.topology.version %q", maxWorkerMinorVersionSkew, inputs.topologyVersion)))
			}
		}

		// VER-6: a MachineDeployment/MachinePool with its own version is excluded from the cluster-level upgrade
		// sequence, so the annotations controlling that sequence would have no effect and are likely a mistake.
		for _, annotation := range []string{clusterv1.ClusterTopologyDeferUpgradeAnnotation, clusterv1.ClusterTopologyHoldUpgradeSequenceAnnotation} {
			if _, ok := w.annotations[annotation]; ok {
				allErrs = append(allErrs, field.Invalid(fldPath, w.version, fmt.Sprintf("cannot be set together with the %s annotation", annotation)))
			}
		}
	}

	// VER-16: the version changes are validated against the old version, the version the MachineDeployment/MachinePool
	// runs and the version of the control plane.
	if !inputs.validateChanges || !w.changed() {
		return allErrs
	}

	// Note: currentState is nil if the MachineDeployment/MachinePool does not exist yet.
	var currentState *workerState
	if current, ok := inputs.currentStates[w.key()]; ok {
		currentState = &current
	}

	// Unpinning returns the MachineDeployment/MachinePool to cluster-managed versioning, which is
	// only safe once it is already at the version the Cluster manages it to.
	// Note: setting a version is already rejected while any MachineDeployment/MachinePool is upgrading (VER-15).
	if w.version == "" {
		if currentState != nil && currentState.upgrading {
			return append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version cannot be unset while %s %s is still completing a previous upgrade", w.kind, currentState.name)))
		}
		if w.oldVersion != inputs.topologyVersion {
			return append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version can be unset only if it is equal to Cluster.spec.topology.version %q, current version is %q", inputs.topologyVersion, w.oldVersion)))
		}
		// The version must also have reached the MachineDeployment/MachinePool, otherwise it would
		// return to cluster-managed versioning while still running an older version.
		if currentState != nil && (w.parsedOldVersion == nil || version.Compare(*w.parsedOldVersion, currentState.parsedVersion, version.WithBuildTags()) != 0) {
			return append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version can be unset only once %s %s runs version %q, current version is %q", w.kind, currentState.name, w.oldVersion, currentState.version)))
		}
		return allErrs
	}

	if w.parsedVersion == nil {
		return allErrs
	}
	newVersion := *w.parsedVersion

	if w.oldVersion != "" {
		if w.parsedOldVersion == nil {
			return append(allErrs, field.Invalid(fldPath, w.oldVersion, "old version must be a valid semantic version"))
		}
		if version.Compare(newVersion, *w.parsedOldVersion, version.WithBuildTags()) < 0 {
			allErrs = append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version cannot be decreased from %q to %q", w.oldVersion, w.version)))
		}
	} else if currentState != nil {
		// When a version is set for the first time there is no previous version to compare to, and
		// the MachineDeployment/MachinePool can run a version other than Cluster.spec.topology.version,
		// e.g. while its upgrade is deferred. Compare to the version it currently runs instead, so that
		// setting a version never downgrades it.
		if version.Compare(newVersion, currentState.parsedVersion, version.WithBuildTags()) < 0 {
			allErrs = append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version cannot be lower than the version currently running %q", currentState.version)))
		}
	}

	if cpVersion := inputs.controlPlaneVersion; cpVersion != nil {
		switch {
		case version.Compare(newVersion, *cpVersion, version.WithBuildTags()) == 1:
			allErrs = append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version cannot be greater than the control plane version %q", cpVersion)))
		case !workerVersionSkewSupported(*cpVersion, newVersion):
			allErrs = append(allErrs, field.Invalid(fldPath, w.version,
				fmt.Sprintf("version does not conform to the Kubernetes version skew policy: it cannot be more than %d minor versions older than the control plane version %q", maxWorkerMinorVersionSkew, cpVersion)))
		}
	}

	return allErrs
}

// maxWorkerMinorVersionSkew is the number of minor versions a worker (kubelet) is allowed to lag
// behind the control plane (kube-apiserver).
// See https://kubernetes.io/releases/version-skew-policy/#kubelet
const maxWorkerMinorVersionSkew = uint64(3)

// workerVersionSkewSupported returns true if worker conforms to the Kubernetes version skew policy
// relative to controlPlane: it must be of the same major version, must not be on a newer minor
// version than the control plane, and must not be more than maxWorkerMinorVersionSkew minor
// versions older.
func workerVersionSkewSupported(controlPlane, worker semver.Version) bool {
	if worker.Major != controlPlane.Major {
		return false
	}
	if worker.Minor > controlPlane.Minor {
		return false
	}
	// Note: the check above guarantees worker.Minor <= controlPlane.Minor, which is what keeps this
	// unsigned subtraction from underflowing when the control plane minor version is lower than the
	// tolerated skew. Do not reorder or drop it.
	return controlPlane.Minor-worker.Minor <= maxWorkerMinorVersionSkew
}

// clusterTopologyWorkersOutsideVersionSkew returns the MachineDeployments/MachinePools of the old Cluster whose version
// does not conform to the Kubernetes version skew policy with the given control plane version.
func clusterTopologyWorkersOutsideVersionSkew(workers []workerVersion, controlPlaneVersion semver.Version) []string {
	var outside []string
	for _, w := range workers {
		if w.parsedOldVersion != nil && !workerVersionSkewSupported(controlPlaneVersion, *w.parsedOldVersion) {
			outside = append(outside, fmt.Sprintf("%s %s (%s)", w.kind, w.name, w.oldVersion))
		}
	}
	return outside
}
