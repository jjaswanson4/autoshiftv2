# Proposal: `cluster-install` ArgoCD method (edge clusters)

**Status: decided 2026-12-14, implementation in progress on `feat/cluster-install-argocd-method`.**

Brings the Assisted Installer Helm chart from
`acm-aap-cluster-builds/provisioning/charts/cluster-install` (last change `8877184`, "add
createSecrets") into AutoShift as a second baremetal install method. The chart keeps its ArgoCD
sync-wave flow. AutoShift generates its values from the simplified `config.*` schema.

## What each side does today

| | AutoShift `policies/stable/cluster-install` | Chart `provisioning/charts/cluster-install` |
|---|---|---|
| Engine | ACM hub-template policies reading `*.rendered-config` ConfigMaps, then a SiteConfig ClusterInstance | One ArgoCD Application, sync waves −5 to 5 plus a PreSync hook |
| Values | Simplified schema: `config.networking` / `hosts` / `disconnected` / `clusterInstall`, merged as cluster > clusterset > defaults. `nmstate` and `disconnected-mirror` reuse the same blocks after install | Flat chart values: `nodes[]`, `agentClusterInstall`, `infraEnv`, raw NMState passthrough |
| Only in the chart | none | BMC reset, BMC TLS cert injection, BMH unpause, ISO patch, auto-approve with root-disk enforcement, boot-order and media eject, **pull-mode registration** (holdInstallation, import ConfigMap, agent patching), **argocd-agent enrollment**, ClusterCurator/AAP |
| Only in AutoShift | `disconnected` single source of truth, workload partitioning, FIPS, the NMState topology model, Helm-side validation (`_validate-cluster-install.tpl`), the hubofhubs `owning-namespace` filter, AWS and vSphere | none |

The edge-critical parts (pull mode, BMC lifecycle, ordered jobs, argocd-agent) can't be expressed
cleanly as policies. ACM policy dependencies only gate on compliance, so they can't sequence the
waves or patch and then ignore drift on specific fields. **So the chart stays an ArgoCD
Application. AutoShift generates it from the simplified schema.**

### Chart sync waves (unchanged by this proposal)

| Wave | Resources |
|---|---|
| PreSync | reset-bmcs ConfigMap, SA and RBAC, then the reset-bmcs Job (`resetBMCs`) |
| −5 | Namespace |
| −4 / −3 | Pull secret / BMC secrets (`createSecrets: true` only) |
| −2 | Cluster manifests ConfigMap |
| −1 | ClusterCurator, node-configs ConfigMap |
| 0 | BMH, ClusterDeployment, AgentClusterInstall, InfraEnv, NMStateConfig, ManagedCluster, addons |
| 1 | configure-bmcs (cert injection, BMH unpause) |
| 2 | patch-bmh-image (discovery ISO URL on the BMHs) |
| 3 | auto-approve-hosts, update-agents (pull mode) |
| 4 | configure-bmc-boot (eject media, boot from disk with UEFI) |
| 5 | update-manifests (pull mode: release holdInstallation), argocd-agent-register |

## Proposed design

```
values/clusters/edge-01.yaml          (AutoShift schema; adds clusterInstall.method: argocd)
        │  autoshift chart (Helm): merge clusterset→cluster config, validate, render one Application per cluster
        ▼
Application  <release>-install-edge-01   (openshift-gitops, prune:false, selfHeal, RespectIgnoreDifferences)
        │  source: components/cluster-install  (vendored chart)  valuesObject: { autoshift: <merged config> }
        ▼
chart's _autoshift-adapter.tpl  →  the chart's existing internal model  →  the same waves and jobs as today
```

- A new field, `clusterInstall.method: siteconfig | argocd`, picks the path. The default is
  `siteconfig`, so existing clusters don't change. `policy-cluster-install-siteconfig` skips
  clusters set to `argocd`.
- The adapter lives **in the chart**, not in the autoshift chart. That keeps one translation point
  you can test with `helm template` against a single values file.
- AutoShift keeps the cross-cutting pieces: ManagedClusterSet (the adapter forces
  `createClusterSet: false`), ManagedCluster labels (from `cluster-labels`, already covered by the
  chart's ignore-differences annotation), the `owning-namespace` label, and secrets.

### Draft values shape

```yaml
clusters:
  edge-01:
    config:
      clusterSet: edge
      networking: { ... }          # unchanged AutoShift schema
      hosts: { ... }               # unchanged; rootDeviceHints required when autoApproveHosts
      disconnected: { ... }        # unchanged
      clusterInstall:
        createCluster: 'true'
        method: argocd             # NEW. default: siteconfig
        platform: baremetal
        baseDomain: example.com
        openshiftVersion: '4.22.3'
        controlPlaneAgents: 1
        pullSecretRef: default-pull-secret
        bmcCredentialRef: default-bmc-cred
        secretSourceNamespace: cluster-install-secrets
        argocd:                    # NEW. Only read when method: argocd. Clustersets can set defaults.
          registrationMode: pull   # push | pull
          resetBMCs: true
          rebootBMCs: false
          cleanIronicNodes: true
          deployCertsToBMCs: true
          autoApproveHosts: true
          bootMode: UEFI
          inspection: false
          automatedCleaningMode: disabled
          kernelArguments: []
          clusterManifests: {}
          allowCascadeDelete: false
          # clusterCurator: { towerAuthSecret: ..., prehook: [...] }
          # argocdAgent: { principalNamespace: ..., principalServer: ..., agentMode: managed }
```

### Field mapping (AutoShift → chart)

| AutoShift | Chart |
|---|---|
| map key under `clusters` | `clusterName`, `namespace` |
| `clusterSet` (+ `${CLUSTER_SET_SUFFIX}`) | `clusterSet`, `createClusterSet: "false"` |
| `hosts.<n>` | `nodes[]`, with `hostname = {n}.{cluster}.{baseDomain}` (same as siteconfig) |
| `hosts.<n>.bmcPrefix` + `bmcIP` + `bmcEndpoint` (falls back to `clusterInstall.bmcEndpoint`) | `nodes[].bmcAddress` |
| `hosts.<n>.role` / `bootMACAddress` / `rootDeviceHints` | `nodes[].role` / `bootMACAddress` / `rootDeviceHints` |
| `networking.interfaces/routes/dns` + `hosts.<n>.interfaces/networking` | `nodes[].network.config` + `interfaces` (NMState rendered by a Helm port of the siteconfig logic) |
| `networking.clusterNetwork/serviceNetwork/machineNetwork` | `agentClusterInstall.networking` |
| `apiVip` / `ingressVip` | `agentClusterInstall.apiVIP` / `ingressVIP` |
| `controlPlaneAgents` / `workerAgents` | `agentClusterInstall.provisionRequirements` |
| `clusterImageSet` or `openshift-image-set-<openshiftVersion>` | `agentClusterInstall.imageSetRef` |
| `cpuPartitioning` | `installConfigOverrides.cpuPartitioningMode` |
| `fips` | `installConfigOverrides.fips` (new in the chart) |
| `ntpSources` | `infraEnv.additionalNTPSources` |
| `sshPublicKey` | `sshPublicKey`. `sshPublicKeyRef` can't be resolved at Argo render time; see decision D7 |
| `disconnected.mirrorRegistry` / `mirrors` / `ca` | mirror ConfigMap, `installConfigOverrides.imageDigestSources` + `additionalTrustBundle`, InfraEnv `mirrorRegistryRef` |
| `pullSecretRef` / `bmcCredentialRef` (staged by the secrets policy) | `createSecrets: "false"` + configurable secret names (new in the chart) |
| `clusterInstall.argocd.*` | the chart knobs of the same names |
| cluster labels | `managedClusterLabels` (so policies bind at import) |

### Object ownership

| Object | Owner | Notes |
|---|---|---|
| Namespace | Prereqs policy and chart | Policy `musthave` plus Argo adoption both work |
| ClusterImageSet | Prereqs policy | Shared across clusters |
| KlusterletAddonConfig vs chart `addons.yaml` | **D5** | They overlap; pick one |
| ManagedClusterSet | AutoShift | Chart gets `createClusterSet: "false"` |
| ManagedCluster | Chart in pull mode, Hive in push mode | Labels from `cluster-labels`; chart ignores label drift |
| Pull and BMC secrets | **D3** | Secrets policy or ESO |
| BMH, ACI, CD, InfraEnv, NMStateConfig, Jobs | Chart | |

## Phases

### Phase 0: decisions (this doc)

### Phase 1: vendor the chart
- Copy it to `components/cluster-install/` with a provenance note (source repo and commit). Keep
  `examples/` as render fixtures.
- Add it to the OCI release packaging so `autoshiftOciRegistry` mode can source it.

### Phase 2: adapter in the chart
- `templates/_autoshift-adapter.tpl`: if `.Values.autoshift` is set, build the internal model from
  it; otherwise use the flat values (subject to D4).
- Port the NMState topology rendering from `policies/stable/cluster-install/manifests/siteconfig.yaml`
  to Helm. Add a golden test that renders one fixture through both paths and diffs the
  NMStateConfig, so the two copies can't drift silently.
- Configurable secret names; adapter points at the AutoShift names with `createSecrets: "false"`.
- New chart fields where the mapping needs them (`fips`, mirror ConfigMap).

### Phase 3: Application generation in the autoshift chart
- `autoshift/templates/cluster-install-apps.yaml`: one plain Application per cluster with
  `createCluster: 'true'` and `method: argocd`.
- Helm-side config merge helper (same sprig `merge`, cluster > clusterset `config` > defaults) that
  matches `policy-rendered-config-maps.yaml`. Use it for validation too.
- Application: `CreateNamespace=true`, `RespectIgnoreDifferences=true`, `prune: false`,
  `selfHeal: true`, retry with backoff, destination namespace = cluster name. **No
  `resources-finalizer` unless `allowCascadeDelete: true`**, so removing a values file or a parent
  prune can't delete BMHs and ClusterDeployments.
- Extend `_validate-cluster-install.tpl`: `method`, the `argocd` sub-block's allowed keys, disk
  hints required on every host when `autoApproveHosts`, valid `registrationMode`, `principalServer`
  required when `argocdAgent` is set.

### Phase 4: policy-side changes
- `siteconfig.yaml`: skip clusters with `method: argocd`.
- `prereqs.yaml` and `secrets.yaml`: run for both methods.
- Ordering between the secrets policy and the Application: see D6.
- Confirm the hub ArgoCD instance AutoShift configures can create BMH, ACI, InfraEnv,
  ClusterRoles and Jobs in arbitrary namespaces.

### Phase 5: edge features
- ArgoCD agent principal as an AutoShift policy (hub label, e.g. `gitops-agent-principal: 'true'`):
  principal instance, `argocd-agent-ca` PKI, gRPC route. Today the chart assumes it exists.
- `managedClusterLabels` from the cluster's AutoShift labels, so day-2 policies bind at import.
- Optional: `clusterCurator.towerAuthSecret` wired to the `ansible-automation-platform` policy.

### Phase 6: tests
- Port `sno0`, `sno1`, `sno2`, `compact-acp`, `compact-acp-lacp` and `xr4510c` to AutoShift cluster
  values under `tools/testdata`. Assert adapter output matches current chart output except for
  intended differences (secret names, clusterset).
- NMState golden diff, negative validation cases.
- End to end on hardware (see D8): 3 × SNO, then 1 × compact. Cover push mode, pull mode and
  argocd-agent. Record the wave timeline like the chart's `STATUS-2026-08-19.md`.

### Phase 7: docs and migration
- "Method: argocd (edge)" section in `docs/cluster-install.md`: when to use it, wave table,
  teardown order (ManagedCluster, then namespace, then leftover ClusterRoles), assisted-service DB
  cleanup when reusing hardware.
- `_example-cluster-install-edge.yaml` and an `edge` clusterset example.
- Converter script from old chart values to an AutoShift cluster file.

## Risks

- **Two NMState renderers.** Mitigated by the golden test; long term, consider one renderer.
- **Two install paths to maintain.** SiteConfig fixes won't automatically land in the chart.
- **Imperative jobs under selfHeal.** Relies on the chart's ignore-differences annotations; any new
  patched field needs a new annotation.
- **`sshPublicKeyRef` / `caRef`.** Argo renders without cluster access, so hub ConfigMap refs
  can't be resolved the way the policies do.
- **Destructive delete.** Guarded by no finalizer by default and `Prune=false` on BMHs and the namespace.

---

## Decisions (answered 2026-12-14)

| # | Decision | Answer |
|---|---|---|
| D1 | Where the chart lives | **This repo** (`components/cluster-install`) is the source of truth; acm-aap-cluster-builds consumes it or drops its copy |
| D2 | SiteConfig long term | **Keep both.** `siteconfig` stays the default method |
| D3 | Secret staging | **Both, chosen per clusterset**: the secrets policy copy, or ExternalSecrets rendered by the chart |
| D4 | Flat chart values | **Deprecated** once the adapter lands, removed in a later release |
| D5 | ACM addons | **Prereqs policy KlusterletAddonConfig**; chart `addons.yaml` disabled under AutoShift |
| D6 | Secrets-before-sync ordering | **PreSync wait-for-secrets Job** in the chart |
| D7 | `sshPublicKeyRef` / `caRef` | **Inline only** for `method: argocd`; validation rejects refs |
| D8 | Test hardware | Homelab hub (node0, kubeconfig `~/Code/home-setup/homelab/playbooks/kubeconfig`, power via iDRAC). The three snuc nodes (BMCs `192.168.101.20`–`.22`) may be wiped and reinstalled unattended as 3 × SNO (`acp0`–`acp2`) and 1 × compact. Reference builds in `acm-aap-cluster-builds/tmp`. Hub can be pointed at the feature branch during testing. Secret and argocd-agent principal state to be checked on the hub |
| D9 | Delivery | Branch `feat/cluster-install-argocd-method`, one PR later, kept in the fork until tested and reviewed |
| D10 | Other | None |
