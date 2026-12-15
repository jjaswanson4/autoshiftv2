# Proposal: two-node topologies (TNA / TNF) in cluster-install

**Status: implemented** on `feat/two-node-topologies` (see `docs/cluster-install.md`, "Two-node topologies",
and `docs/test-results/cluster-install-argocd-method.md`). The research below is unchanged. Two
updates from testing: SiteConfig still has no native TNF fields, but AutoShift's ClusterInstance
template adds the BMAC fencing annotation to each BareMetalHost, which works because SiteConfig
BMHs are BMAC-managed (rendered, not installed live). And MCE 2.17.x forces
`DevPreviewNoUpgrade` on TNF installs. Findings are from upstream `main` as of 2026-12-14 (see
[Sources](#sources)). Not checked: which ACM/MCE release first shipped each piece.

## Summary

| Topology | Upstream ACM support | Usable from AutoShift today? |
|---|---|---|
| **TNA**: Two-Node Arbiter (2 control plane + 1 arbiter), OCP 4.19+ | Yes, in every layer: assisted-service, the AgentClusterInstall CRD, SiteConfig and the console | No. Needs small changes to the `cluster-install` policy ([below](#autoshift-changes-for-tna)) |
| **TNF**: Two-Node Fencing (2 control plane, no arbiter, BMC fencing), OCP 4.20+ | Only in assisted-service and its Kubernetes API, and **off by default**. Not in SiteConfig or the console | Not without unsupported config and extra work ([below](#autoshift-changes-for-tnf)) |
| **4 control plane + 1 arbiter** | Validation allows it, but it isn't supported or tested | Not recommended |

## Two-Node Arbiter (TNA)

| Layer | Status |
|---|---|
| **openshift/assisted-service** | Supported from OCP **4.19** on the `baremetal` platform. The `none` platform needs **4.22**. The feature flag `TNA_CLUSTERS_SUPPORT` defaults to `true`. |
| **AgentClusterInstall CRD** (shipped via `stolostron/backplane-operator`) | Has `spec.provisionRequirements.arbiterAgents` and a `spec.arbiter` machine pool. The Agent `role` field accepts `arbiter`. |
| **stolostron/siteconfig** (ClusterInstance) | Has `spec.clusterType: HighlyAvailableArbiter` and node `role: arbiter`. The default AI template sets `arbiterAgents` automatically. Sample: `config/samples/assisted-installer/example-2node-with-arbiter.yaml`. |
| **stolostron/console** | When control-plane count is 2, the cluster-creation templates add `arbiterAgents: 1` (`cim-template.hbs`, `ai-template.hbs` and the Nutanix variants). Host selection counts arbiter nodes. |
| **openshift/hive** | No topology-specific code. |

SiteConfig validation (`api/v1alpha1/clusterinstance_validation.go`):

- `HighlyAvailableArbiter` requires **at least 1 arbiter** and **at least 2 masters**.
- Any `role: arbiter` node is **rejected unless** `clusterType: HighlyAvailableArbiter` is set. An empty
  `clusterType` counts as "not arbiter".

## Two-Node Fencing (TNF)

| Layer | Status |
|---|---|
| **assisted-service** | Fully implemented on the `baremetal` and `none` platforms. **Tech Preview on 4.20–4.21**: assisted-service adds `featureSet: TechPreviewNoUpgrade` to the install config, so those clusters can't be upgraded. **GA from 4.22.** |
| **Feature flag** | `TNF_CLUSTERS_SUPPORT` **defaults to `false`** (`internal/bminventory/inventory.go`). Nothing in the infrastructure operator (`AgentServiceConfig` controller) sets it. The developer doc `docs/dev/fencing-credentials.md` says it must be set to `true` explicitly. |
| **Kubernetes API** | `Agent.spec.fencingCredentialsSecretRef` points at a Secret holding the BMC address, username and password, plus optional certificate verification. The BMH-to-Agent controller (BMAC) can create that Secret from the BareMetalHost's BMC credentials when the BMH has the annotation `bmac.agent-install.openshift.io/create-fencing-credentials-secret`. |
| **siteconfig** | No support: no TNF cluster type and no fencing fields. |
| **console and the Assisted Installer UI library (CIM)** | No support. With 2 control-plane nodes the console always produces TNA. |

assisted-service treats a cluster as TNF when **all** of these hold: `controlPlaneCount == 2`, there are no arbiter
hosts, there are exactly 2 masters, and both masters have fencing credentials. TNA and TNF can't be combined.

Possible way to turn the flag on (**untested**): the `AgentServiceConfig` annotation
`unsupported.agent-install.openshift.io/assisted-service-configmap` names a ConfigMap of environment-variable
overrides for assisted-service. The "unsupported" in the name is literal: Red Hat won't support this.

## 4 control plane + 1 arbiter

Validation in every layer except the console lets this through:

- **openshift/installer:** arbiter replicas must be at least 1, and control-plane replicas at least 2 "for arbiter
  deployments". There's no upper bound.
- **assisted-service:** control-plane count can be 2–5 (`MaxMasterHostsNeededForInstallationInHaModeOfOCP418OrNewer = 5`).
  Arbiters aren't included in that count.
- **siteconfig:** only lower bounds are checked.
- **console:** it can't produce this layout. It adds an arbiter only when control-plane count is 2.

The result would be a **5-member etcd** (the etcd operator counts control-plane and arbiter nodes together), which
tolerates 2 failures, the same as 5 full control-plane nodes. On its own, 4 control-plane nodes tolerate only 1
failure, the same as 3.

**Not supported.** The arbiter design proposal (`openshift/enhancements/enhancements/arbiter-clusters.md`) scopes the
feature as "installing OpenShift with 2 master nodes and 1 arbiter node on baremetal only". The OpenShift CI arbiter
test workflows use 2+1. Large control planes (4 or 5 nodes, 4.18+) and arbiters are separate features with no sign
of being tested together. Using this in production would need a Red Hat support exception or a request for
enhancement.

## AutoShift changes for TNA

Current behavior of `policies/stable/cluster-install/manifests/siteconfig.yaml`:

1. **No `clusterType` on the ClusterInstance.** Any host with `role: arbiter` would fail SiteConfig validation.
2. **The worker count is derived as `len(hosts) - controlPlaneAgents`.** An arbiter host would be counted as a worker.
3. **AutoShift uses its own `agent-cluster-install` template ConfigMap** instead of the SiteConfig default, so the
   default template's arbiter logic (`SpecialVars.ArbiterAgents`) doesn't apply. The `provisionRequirements` block
   only sets `controlPlaneAgents` and `workerAgents`.

Proposed changes:

- Count hosts with `role: arbiter` (`$arbiterCount`).
- If `$arbiterCount > 0`:
  - set `clusterType: HighlyAvailableArbiter` on the ClusterInstance;
  - add `arbiterAgents: {{ $arbiterCount }}` under the ACI template's `provisionRequirements`;
  - subtract arbiters when deriving `$workerCount`.
- Optionally validate `openshiftVersion >= 4.19` and `controlPlaneAgents == 2`. The second check keeps users on the
  supported 2+1 layout, even though the code would accept more control-plane nodes.
- Document `role: arbiter` in `docs/cluster-install.md` next to `master` and `worker`.

The per-host `role` value already passes through to `ClusterInstance.spec.nodes[].role`, so no change is needed there.

## AutoShift changes for TNF

Hold off until SiteConfig supports TNF or the flag is on by default. If it's needed sooner:

- Enable `TNF_CLUSTERS_SUPPORT=true` on the hub through the unsupported assisted-service ConfigMap override.
- Add `bmac.agent-install.openshift.io/create-fencing-credentials-secret` to AutoShift's own `BareMetalHost`
  template, gated on a per-cluster flag such as `fencing: true`. BMAC then reuses the existing
  `<host>-bmc-cred` Secret.
- Use `controlPlaneAgents: 2`, `workerAgents: 0` and no arbiter hosts.
- On 4.20–4.21 the cluster gets `TechPreviewNoUpgrade` and **can't be upgraded**. Target 4.22+ unless it's for a
  lab.

## Open questions

- Which ACM/MCE release (and so which AutoShift-supported version) first shipped TNA in SiteConfig and in the
  AgentClusterInstall CRD?
- Is there a timeline for TNF in SiteConfig and the console, or for `TNF_CLUSTERS_SUPPORT` defaulting to `true` for
  on-prem / MCE?

## Sources

Shallow clones of upstream `main` as of 2026-12-14:

| Repo | Commit | Notable paths |
|---|---|---|
| openshift/assisted-service | `805429d0` | `internal/common/common.go`, `internal/featuresupport/features_misc.go`, `internal/bminventory/inventory.go`, `internal/installcfg/builder/builder.go`, `internal/controller/controllers/{agent,bmh_agent}_controller.go`, `docs/dev/fencing-credentials.md` |
| stolostron/siteconfig | `2d57344` | `api/v1alpha1/clusterinstance_{types,validation}.go`, `internal/templates/assisted-installer/template.go` |
| stolostron/console | `58bc232` | `frontend/src/routes/Infrastructure/Clusters/ManagedClusters/CreateCluster/templates/assisted-installer/*.hbs` |
| stolostron/backplane-operator | `aa65e7b` | `pkg/templates/crds/assisted-service/*.yaml` |
| openshift-assisted/assisted-installer-ui | `652d1fb` | `libs/ui-lib/lib/cim/` |
| openshift/installer | `c1e5792` | `pkg/types/validation/installconfig.go` |
| openshift/hive | `899bedfc` | (no matches) |
| openshift/enhancements | `master` | `enhancements/arbiter-clusters.md`, `enhancements/two-node-fencing/tnf.md` |
