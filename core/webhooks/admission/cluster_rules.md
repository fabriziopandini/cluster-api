# Cluster validating webhook rules

This is the catalog of the rules enforced by the Cluster validating webhook (`ValidateCreate`, `ValidateUpdate`).
Each rule has an ID (e.g. VER-10); the code that enforces it is marked with a `// RULE <ID>:` comment, and the name of
each test case of the black-box tests (`TestClusterWebhook*`) starts with the ID of the rule it tests. When you add or
change a rule, update this catalog, the code and the tests together.

The defaulting webhook (`Default`, variables) is not covered here.

Legend:
- **When**: C = create, U = update.
- **Result**: the type of the field error and its field path, or a warning. All errors are returned together in one
  `Invalid` API error, so the order of the rules doesn't matter, except where a rule **stops** other rules.
- "ClusterClass available" means that the ClusterClass was found (CLASS-2); it doesn't need to be reconciled.

## SPEC: Cluster spec

The shape of `spec`: which of `controlPlaneRef`, `infrastructureRef` and `topology` are set, and how that changes.

| ID     | When | Rule                                                                   | Result                                                   |
|--------|------|------------------------------------------------------------------------|----------------------------------------------------------|
| SPEC-1 | C/U  | `metadata.name` must be a valid label value                            | Invalid `metadata.name`, one per violation               |
| SPEC-2 | C/U  | one of `spec.controlPlaneRef`, `spec.infrastructureRef`, `spec.topology` must be set | Forbidden `spec`                           |
| SPEC-3 | U    | `spec.infrastructureRef` cannot be removed                             | Forbidden `spec.infrastructureRef`                       |
| SPEC-4 | U    | `spec.controlPlaneRef` cannot be removed                               | Forbidden `spec.controlPlaneRef`                         |
| SPEC-5 | C/U  | `spec.clusterNetwork.{pods,services}.cidrBlocks` must be valid CIDRs   | Invalid `spec.clusterNetwork.<pods,services>.cidrBlocks[i]` |
| SPEC-6 | U    | `spec.topology` cannot be removed                                      | Forbidden `spec.topology`                                |

## TOPO: managed topology

The content of `spec.topology` once it is set, for the fields that don't belong to a more specific group below.

| ID     | When | Rule                                                        | Result                                                       |
|--------|------|-------------------------------------------------------------|--------------------------------------------------------------|
| TOPO-1 | C/U  | `spec.topology` requires the ClusterTopology feature gate   | Forbidden `spec.topology`; **stops** all topology rules      |
| TOPO-2 | C/U  | MachinePools require the MachinePool feature gate           | Forbidden `spec.topology.workers.machinePools`               |
| TOPO-3 | C/U  | control plane, MachineDeployment and MachinePool metadata must have valid labels and annotations | Invalid on `.metadata.labels` / `.metadata.annotations` |
| TOPO-4 | C/U  | MachineDeployment `rollout.strategy.rollingUpdate`: `maxUnavailable`/`maxSurge` int or percentage, not both 0 | Invalid on the field |
| TOPO-5 | C/U  | control plane and MachineDeployment taints must be valid; MachineDeployments cannot have the control plane taint (MachineTaintPropagation feature gate enabled) | Invalid/Forbidden on `.taints` |
| TOPO-6 | C/U  | MachinePool taints are not supported                        | Forbidden `spec.topology.workers.machinePools[name].taints`  |

## CLASS: ClusterClass reference

| ID      | When | Rule                                                                                       | Result                                                    |
|---------|------|--------------------------------------------------------------------------------------------|-----------------------------------------------------------|
| CLASS-1 | C/U  | `spec.topology.classRef.name` must be set                                                  | Required `spec.topology.classRef.name`; **stops** all other topology rules |
| CLASS-2 | C/U  | the ClusterClass is read, retrying for up to 2s until it is found and reconciled (`metadata.generation` == `status.observedGeneration` and `VariablesReady` true) | not found: warning, the rules that need the ClusterClass are skipped (on update see CLASS-5); not reconciled: warning, the ClusterClass is still used; read error: Internal error `spec.topology.classRef` (no warning), **stops** all following topology rules |
| CLASS-3 | C/U  | MachineDeployment topologies: name set and unique, class defined in the ClusterClass (ClusterClass available) | Required/Invalid `spec.topology.workers.machineDeployments[i].{name,class}` |
| CLASS-4 | C/U  | MachinePool topologies: name set and unique, class defined in the ClusterClass (ClusterClass available) | Required/Invalid `spec.topology.workers.machinePools[i].{name,class}` |
| CLASS-5 | U    | the ClusterClass must exist                                                                | Internal error `spec.topology.classRef`; **stops** CLASS-6, CLASS-7 and the VER update rules |
| CLASS-6 | U    | `classRef` cannot be set on an existing Cluster without one, unless the `ClusterTopologyUnsafeUpdateClassNameAnnotation` is set | Forbidden `spec.topology.classRef`; with or without the annotation it **stops** CLASS-7 and the VER update rules |
| CLASS-7 | U    | when `classRef` changes, the old ClusterClass must be readable and compatible with the new one (`check.ClusterClassesAreCompatible`) | Forbidden `spec.topology.classRef` if the old ClusterClass can't be read, otherwise the compatibility errors |

## VER: topology version consistency

Rules for any Cluster:

| ID    | When | Rule                                                                                            | Result                                                         |
|-------|------|-------------------------------------------------------------------------------------------------|----------------------------------------------------------------|
| VER-1 | C/U  | `spec.topology.version` must start with `v` and be a strict semantic version                    | Invalid `spec.topology.version`, one per violation             |
| VER-2 | C/U  | if the ClusterClass defines `kubernetesVersions`, the topology version and the MachineDeployment/MachinePool versions must be one of them (ClusterClass available) | Invalid `spec.topology.version` / `spec.topology.workers.<machineDeployments,machinePools>[name].version` |
| VER-3 | C/U  | MachineDeployment/MachinePool versions require the ClusterTopologyWorkerVersionPinning feature gate | Forbidden `spec.topology.workers.<machineDeployments,machinePools>[name].version` |
| VER-4 | C/U  | a MachineDeployment/MachinePool version must start with `v` and be a strict semantic version    | Invalid `...[name].version`; an unparsable version skips VER-5  |
| VER-5 | C/U  | a MachineDeployment/MachinePool version is not greater than the topology version (pre-releases and build tags compared) and is at most 3 minor versions older, with the same major | Invalid `...[name].version` |
| VER-6 | C/U  | a MachineDeployment/MachinePool version cannot be set together with the `ClusterTopologyDeferUpgradeAnnotation` or `ClusterTopologyHoldUpgradeSequenceAnnotation` in its metadata | Invalid `...[name].version`, one per annotation |
| VER-7 | C/U  | the `ClusterTopologyUpgradeConcurrencyAnnotation` must be an integer >= 1                       | Invalid `metadata.annotations.topology.cluster.x-k8s.io/upgrade-concurrency` |

Rules for an update (they run only if CLASS-5 and CLASS-6 don't stop them):

| ID     | When | Rule                                                                                           | Result                                                            |
|--------|------|------------------------------------------------------------------------------------------------|-------------------------------------------------------------------|
| VER-8  | U    | the new and old `spec.topology.version` must be strict semantic versions                       | Invalid `spec.topology.version` (the new version error is the same as VER-1, so it is reported twice); an invalid version is compared as `0.0.0` by VER-10 to VER-14 |
| VER-9  | U    | with the `ClusterTopologyUnsafeUpdateVersionAnnotation` the version change rules are skipped  | warning; **stops** VER-10 to VER-16                               |
| VER-10 | U    | a topology version change cannot decrease the version (pre-releases and build tags ignored)    | Invalid `spec.topology.version`                                   |
| VER-11 | U    | a topology version change cannot increase the minor version by 2 or more, unless the ClusterClass defines `kubernetesVersions` or a `generateUpgradePlan` extension | Invalid `spec.topology.version` |
| VER-12 | U    | a topology version change cannot exceed the version skew policy (3 minors) for the MachineDeployment/MachinePool versions of the old Cluster | Invalid `spec.topology.version` |
| VER-13 | U    | a topology version change is rejected while the `AfterClusterUpgrade` hook is pending          | Invalid `spec.topology.version`                                   |
| VER-14 | U    | a topology version change is rejected until the previous upgrade completed: the control plane runs the old version and is neither provisioning nor upgrading; every MachineDeployment/MachinePool runs its version (own or topology) and is not upgrading; read errors also reject | one Invalid `spec.topology.version` that aggregates all reasons |
| VER-15 | U    | (feature gate enabled) setting or changing a MachineDeployment/MachinePool version requires the previous upgrade to be completed, like VER-13 (but on the old Cluster) and VER-14; then the control plane version is read | Forbidden `spec.topology.workers` with all reasons; Internal error `spec.topology.workers` if the control plane version can't be read |
| VER-16 | U    | (feature gate enabled) per changed MachineDeployment/MachinePool version: set/changed: not lower than the old version, the first version not lower than the running version, not greater than the control plane version and within its skew; unset: not while upgrading, only if equal to the topology version and only once it is running it | Invalid `...[name].version`; Internal error `spec.topology.workers` if the MachineDeployments/MachinePools can't be read |

Only VER-10 to VER-14 are checked in order: the first one that fails is the only error for the topology version.
VER-15 and VER-16 are skipped if the feature gate is disabled: then unsetting a version is the only change that VER-3
doesn't reject.

## MHC: topology health checks

| ID    | When | Rule                                                                                           | Result                                                                  |
|-------|------|------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------|
| MHC-1 | C/U  | a control plane health check requires `spec.controlPlane.machineInfrastructure` in the ClusterClass (ClusterClass available) | Forbidden `spec.topology.controlPlane.healthCheck` |
| MHC-2 | C/U  | control plane health check values: `nodeStartupTimeoutSeconds` >= 30 or 0, `unhealthyExpressions` valid CEL, `unhealthyLessThanOrEqualTo` int or percentage | Invalid on the field |
| MHC-3 | C/U  | `enabled: true` requires a control plane health check in the topology or in the ClusterClass (ClusterClass available) | Forbidden `spec.topology.controlPlane.healthCheck.enabled` |
| MHC-4 | C/U  | MachineDeployment health check values: as MHC-2, plus `remediation.maxInFlight` int or percentage | Invalid on the field |
| MHC-5 | C/U  | `enabled: true` requires a MachineDeployment health check in the topology or in its MachineDeploymentClass (ClusterClass available, class found) | Forbidden `spec.topology.workers.machineDeployments[name].healthCheck.enabled` |
| MHC-6 | C/U  | a health check (control plane or MachineDeployment) with `enabled: false` and other values set | warning |

## AUTOSCALER: replicas and autoscaler annotations

| ID           | When | Rule                                                                                            | Result                                                          |
|--------------|------|-------------------------------------------------------------------------------------------------|-----------------------------------------------------------------|
| AUTOSCALER-1 | C/U  | MachineDeployment `replicas` cannot be set together with autoscaler min/max size annotations in its metadata | Invalid `spec.topology.workers.machineDeployments[name].replicas` |
| AUTOSCALER-2 | C/U  | MachineDeployment `replicas` cannot be set if its MachineDeploymentClass has autoscaler min/max size annotations (ClusterClass available) | Invalid `spec.topology.workers.machineDeployments[name].replicas` |

## Not covered by the black-box tests

These branches can't be reached through `ValidateCreate`/`ValidateUpdate` with valid objects in the management
cluster, or only through a race between two reads:

- parse errors of versions that were already validated (old topology version, MachineDeployment/MachinePool versions of
  the old Cluster, MachineDeployment/MachinePool spec versions, control plane version) and errors of the control plane
  contract (version or status fields with a wrong type);
- the control plane version read for VER-15 failing after the same read succeeded for the "previous upgrade completed"
  check;
- guards for a nil Cluster or ClusterClass, and for a Cluster without topology in the AUTOSCALER rules.

## Coverage of the old code: old tests vs. black-box tests

Note: This section is temporary; it is removed together with the old tests.

Statement coverage of the validation functions of `cluster.go` (the defaulting webhook is excluded), measured
separately for the old tests and for the black-box tests. `Test_workerVersionSkewSupported` is counted in both, because
it is kept. The only block covered by the old tests and not by the black-box tests is the guard for a Cluster without
topology in `validateAutoscalerAnnotationsForCluster`: the webhook never calls it without topology, the old white-box
test `TestValidateAutoscalerAnnotationsForCluster` calls it directly.

| Function | Statements | Old tests | New tests |
|---|---:|---:|---:|
| `ValidateCreate` | 1 | 100.0% | 100.0% |
| `ValidateUpdate` | 1 | 100.0% | 100.0% |
| `validate` | 25 | 100.0% | 100.0% |
| `validateTopology` | 49 | 95.9% | 100.0% |
| `validateTopologyVersion` | 7 | 100.0% | 100.0% |
| `validateTopologyVersionUpdate` | 19 | 94.7% | 100.0% |
| `validateClusterVersionUpdate` | 23 | 100.0% | 100.0% |
| `validateTopologyControlPlaneVersion` | 22 | 77.3% | 81.8% |
| `validateTopologyMachineDeploymentVersions` | 28 | 85.7% | 92.9% |
| `validateTopologyMachinePoolVersions` | 31 | 87.1% | 93.5% |
| `validateTopologyRollout` | 5 | 100.0% | 100.0% |
| `validateTopologyTaints` | 10 | 100.0% | 100.0% |
| `validateTopologyWorkerVersions` | 8 | 100.0% | 100.0% |
| `validateTopologyWorkerVersionsFeatureGate` | 11 | 100.0% | 100.0% |
| `validateWorkerVersion` | 16 | 100.0% | 100.0% |
| `validateTopologyWorkerVersionsUpdate` | 27 | 92.6% | 96.3% |
| `validateClusterUpgradeCompleted` | 13 | 92.3% | 92.3% |
| `currentWorkerStates` | 42 | 85.7% | 100.0% |
| `workerVersionChanges` | 16 | 100.0% | 100.0% |
| `validateWorkerVersionUpdate` | 35 | 91.4% | 94.3% |
| `workerVersionSkewSupported` | 5 | 100.0% | 100.0% |
| `workersOutsideVersionSkew` | 8 | 87.5% | 100.0% |
| `machineDeploymentTopologyVersion` | 4 | 75.0% | 100.0% |
| `machinePoolTopologyVersion` | 4 | 100.0% | 100.0% |
| `getControlPlaneVersion` | 10 | 70.0% | 70.0% |
| `validateMachineHealthChecks` | 31 | 100.0% | 100.0% |
| `machineDeploymentClassOfName` | 4 | 75.0% | 100.0% |
| `validateCIDRBlocks` | 5 | 100.0% | 100.0% |
| `ValidateClusterForClusterClass` | 18 | 66.7% | 88.9% |
| `validateClusterClassExistsAndIsReconciled` | 7 | 100.0% | 100.0% |
| `pollClusterClassForCluster` | 18 | 100.0% | 100.0% |
| `clusterClassIsReconciled` | 5 | 100.0% | 100.0% |
| `validateTopologyMetadata` | 7 | 100.0% | 100.0% |
| `validateAutoscalerAnnotationsForCluster` | 21 | 100.0% | 95.2% |
| **Total** | **536** | **92.5%** | **96.6%** |

To measure it (from the root of the repository):

```bash
OLD_TESTS='^(TestClusterValidation|TestClusterTopologyValidation|TestClusterTopologyValidationWithClient|TestClusterTopologyValidationForTopologyClassChange|TestMovingBetweenManagedAndUnmanaged|TestClusterClassPollingErrors|Test_validateTopologyVersionUpdate|Test_validateTopologyControlPlaneVersion|Test_validateTopologyWorkerVersions|Test_validateTopologyWorkerVersionsFeatureGate|Test_validateTopologyWorkerVersionsUpdate|Test_validateTopologyMachineDeploymentVersions|Test_validateTopologyMachinePoolVersions|TestValidateAutoscalerAnnotationsForCluster|Test_validateMachineHealthChecks|Test_workerVersionSkewSupported)$'
NEW_TESTS='^(TestClusterWebhook.*|Test_workerVersionSkewSupported)$'

CAPI_DISABLE_TEST_ENV=1 go test ./core/webhooks/admission/ -run "$OLD_TESTS" -count=1 -coverprofile=/tmp/cover_old_tests.out
CAPI_DISABLE_TEST_ENV=1 go test ./core/webhooks/admission/ -run "$NEW_TESTS" -count=1 -coverprofile=/tmp/cover_new_tests.out

# Per function, only cluster.go
go tool cover -func=/tmp/cover_old_tests.out | grep 'admission/cluster.go'
go tool cover -func=/tmp/cover_new_tests.out | grep 'admission/cluster.go'

# Line by line in the browser (red = not executed)
go tool cover -html=/tmp/cover_old_tests.out
go tool cover -html=/tmp/cover_new_tests.out

# Blocks of cluster.go executed by the old tests and not by the black-box tests (file:startLine.col,endLine.col)
join <(awk '/admission\/cluster.go/ && $3>0 {print $1}' /tmp/cover_old_tests.out | sort -u) \
     <(awk '/admission\/cluster.go/ && $3==0 {print $1}' /tmp/cover_new_tests.out | sort -u)
```
