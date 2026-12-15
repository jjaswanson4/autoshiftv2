# Test results: `clusterInstall.method: argocd` and two-node topologies

Live tests run on 2026-12-14/15 against the homelab hub, using branches
`feat/cluster-install-argocd-method` and `feat/two-node-topologies` (stacked).
Design and decisions: `docs/proposals/cluster-install-argocd-method.md` and
`docs/proposals/two-node-topologies.md`. Usage: `docs/cluster-install.md`.

## Summary

| # | Cluster | Topology | Method | Registration | Install | Policies | Result |
|---|---|---|---|---|---|---|---|
| 1 | acp0 | SNO | argocd | push | ~43 min (3 in parallel) | 25/25 Compliant | **Pass** |
| 2 | acp1 | SNO | argocd | pull | ~43 min | 24/24 Compliant | **Pass** |
| 3 | acp2 | SNO | argocd | pull | ~43 min | 26/26 Compliant | **Pass** |
| 4 | compact-acp | 3-node compact | argocd | pull + argocd-agent | Pass | 24/24 Compliant | **Pass** |
| 5 | tna-acp | Two-node arbiter (2 + 1) | argocd | pull + argocd-agent | 30 min | 24/24 Compliant | **Pass** |
| 6 | tnf-acp | Two-node fencing | argocd | pull + argocd-agent | 31 min to nodes Done, then CVO hang (see F1) | 24/24 Compliant | **Pass with caveats** (F1, F2) |
| 7 | tna-sc | Two-node arbiter (2 + 1) | siteconfig | — | Rendered and provisioned; hosts never booted the install disk | — | **Fail (hardware boot handling, not topology)** |
| 8 | tnf-sc | Two-node fencing | siteconfig | — | Not run live (same boot issue as #7); rendering covered offline | — | **Not tested live** |

Every argocd-method cluster was torn down by removing it from values (cascade delete). Each teardown took about
5–6 minutes and left nothing behind on the hub (BMHs, namespaces, ManagedClusters, agent Secrets).

## Environment

| Component | Version / detail |
|---|---|
| Hub | SNO `node0`, OpenShift 4.22.18 |
| RHACM / MCE | 2.17.5 / 2.17.5 |
| OpenShift GitOps | 1.21.10 (argocd-agent 0.9.1, principal on the hub) |
| cert-manager | 1.21.0 |
| Spoke release | OpenShift 4.22.25 (`openshift-image-set-4.22.25`), channel `stable` |
| Hosts | 3 × SNUC (`EE25E2C38`), 24 vCPU, OpenBMC Redfish (`redfish-virtualmedia+https`), BMCs 192.168.101.20–.22 |
| Host network | `bond0` 802.3ad (enp4s0 + enp5s0, `xmit_hash_policy: layer2+3`, MTU 1500), static IPs 192.168.107.3–.5 |
| VIPs | API 192.168.107.10, ingress 192.168.107.11 (multi-node clusters) |
| Install options | `cpuPartitioning: AllNodes`, `baselineCapabilitySet: None` plus baremetal, Console, Storage, Ingress, NodeTuning, OperatorLifecycleManager, marketplace, CSISnapshot |
| Hub labels | `cluster-install`, `gitops-agent-principal`, `acm-provisioning-tnf` (TNF runs) |
| Hub ArgoCD | infra controller raised to 6Gi (2Gi OOMKilled with ~66 apps plus install apps) |

Test overlays (not committed; they reference ESO/pre-created Secrets only) were layered on the
real `global.yaml`, `hub-homelab.yaml` and `non-ha-acps.yaml`.

## Policies applied to every spoke

All clusters joined the `non-ha-acps` clusterset, got ~123–130 `autoshift.io/*` labels, and the
standard addons (application-manager, cert-policy-controller, cluster-proxy,
config-policy-controller, governance-policy-framework, governance-standalone-hub-templating,
managed-serviceaccount, work-manager), all `Available=True`.

Policies on the multi-node clusters (compact-acp, tna-acp, tnf-acp), all **Compliant**:

| Area | Policies |
|---|---|
| ACS | acs-operator-install, acs-secured-cluster, acs-secured-cluster-test, acs-sync-bundle, acs-console-link |
| GitOps | gitops-operator-install, gitops-dev |
| LVM | lvm-operator-install, lvmcluster, lvmcluster-test |
| MetalLB | metallb-operator-install, deploy-metallb, metallb-ippool-config, metallb-l2-config, metallb-bgp-config, metallb-peer-config |
| NMState | nmstate-operator-install, nmstate, nmstate-nncp, nmstate-test |
| Virtualization | virt-operator-install, virtualization-hyperconverged |
| Other | opentelemetry-operator-install, dns-tolerations |

The SNO clusters received the same set plus `workload-partitioning` (acp0: 25; acp2: 26 with
per-cluster extras; acp1: 24).

Hub-side policies exercised: `cluster-install-prereqs`, `cluster-install-secrets`,
`cluster-install-siteconfig`, `gitops-agent-principal`, `gitops-agent-principal-pki`,
`acm-provisioning` (AgentServiceConfig with the TNF override), all Compliant.

## Per-test detail

### 1–3. Three SNOs in parallel (acp0 push; acp1, acp2 pull)

- Chart flow ran in wave order: ExternalSecrets / wait-for-secrets → preflight → reset-bmcs → BMHs
  (paused) → configure-bmcs (certs, unpause) → patch-bmh → configure-bmc-boot → auto-approve,
  update-agents, update-manifests.
- All three installed and imported in about 43 minutes.
- Re-sync guard: forcing a re-sync after install skipped reset-bmcs ("AgentClusterInstall …
  already exists"), so a running cluster is never power-cycled.
- Cascade teardown about 6 minutes, clean.

### 4. compact-acp (3 control-plane nodes, pull, argocd-agent)

- Topology `HighlyAvailable`, 3 masters schedulable.
- argocd-agent (managed mode) connected to the hub principal. A hub Application in namespace
  `compact-acp` (project `edge-agents`, destination `compact-acp`) synced on the spoke, and status
  flowed back to the hub.
- Observation: the `99-cluster-version-eus.yaml` manifest asked for `eus-4.22`, but the cluster
  reports `stable-4.22` (the installer/CVO set the channel; see O1).

### 5. tna-acp — two-node arbiter, argocd method

| Item | Result |
|---|---|
| AgentClusterInstall | `provisionRequirements: {controlPlaneAgents: 2, arbiterAgents: 1, workerAgents: 0}` |
| Agents | snuc0, snuc1 `master`; snuc2 `arbiter` (role from BMH annotation via update-agents) |
| Install | Validated → Completed in 30 min |
| Topology | `controlPlaneTopology: HighlyAvailableArbiter`, `infrastructureTopology: HighlyAvailable` |
| Nodes | snuc0/1 `control-plane,master,worker`; snuc2 `arbiter`, tainted `node-role.kubernetes.io/arbiter` (and master) |
| etcd | 3 members (snuc0, snuc1, snuc2) |
| Policies | 24/24 Compliant |
| argocd-agent | Agent Running; hub Application `guestbook-agent-test` reported Synced on the spoke |
| Teardown | 5.4 min; agent hub Secrets garbage-collected via the Certificate ownerRef |

### 6. tnf-acp — two-node fencing, argocd method

| Item | Result |
|---|---|
| Hub prerequisite | `acm-provisioning-tnf: 'true'` → ConfigMap `autoshift-assisted-service-overrides` (`TNF_CLUSTERS_SUPPORT=true`) referenced by the AgentServiceConfig; assisted-service restarted with it |
| AgentClusterInstall | `controlPlaneAgents: 2`, no arbiter, no workers |
| Fencing credentials | Job `tnf-acp-fencing-credentials` set `fencingCredentialsSecretRef` on both Agents (after fix B6) |
| Install | Validated → nodes Done in 30 min; then stuck in `finalizing` (F1) until CloudCredential was enabled; Completed |
| Topology | `controlPlaneTopology: DualReplica` |
| Pacemaker | `pcs status`: 2 nodes online, quorum; `kubelet-clone`, `etcd-clone` (podman-etcd) started on both; `fence_redfish` stonith for each node started (BMC 443, `systems_uri=/redfish/v1/Systems/system`, `ssl_insecure=1`) |
| CEO TNF jobs | tnf-setup, tnf-auth (×2), tnf-fencing, tnf-after-setup (×2), tnf-update-setup all Complete |
| Policies | 24/24 Compliant |
| Fencing test | `pcs stonith fence snuc1` from snuc0: Redfish reboot succeeded in ~16 s; API recovered on snuc0 in ~90 s; etcd kept running on snuc0 |
| Peer recovery | **Not verified**: snuc1 booted but had no network (F2, unrelated to fencing) |

### 7. tna-sc — two-node arbiter, SiteConfig method

| Item | Result |
|---|---|
| ClusterInstance | Accepted: `clusterType: HighlyAvailableArbiter`; nodes snuc0/snuc1 `master`, snuc2 `arbiter`; all conditions (Validated, RenderedTemplates, Applied) True |
| Provisioning | BMAC/Ironic booted the discovery ISO; Agents bound with the right roles; installation started |
| Failure | snuc0 and snuc2 wrote the disk, rebooted, and never came back from it: `installing-pending-user-action` — "Host timed out when pulling the configuration files. Verify … the host boots from the OpenShift installation disk" |
| Cause | Boot-device handling on these OpenBMC SNUCs after the first reboot. This is the known reason the chart exists: its `configure-bmc-boot` Job sets the boot override and virtual-media state that SiteConfig/Ironic leave wrong on this hardware |
| Conclusion | The SiteConfig method's TNA support works up to the hardware: the topology is rendered and accepted correctly. A full install needs hardware that SiteConfig handles |

Test overlay set `nmstate: 'false'` (F2).

Teardown: removing the cluster from values deleted nothing. The SiteConfig method is
policy-driven and does not prune, which is existing behaviour on main. It was removed by hand:
ClusterInstance (the SiteConfig operator deletes what it rendered), then ManagedCluster, then
namespace. The argocd method's cascade delete (`allowCascadeDelete: true`) needs none of these
steps.

### 8. tnf-sc — two-node fencing, SiteConfig method

Not run live: it would hit the same boot failure as #7 on this hardware. Offline, the SiteConfig
template renders `controlPlaneAgents: 2` and adds
`bmac.agent-install.openshift.io/create-fencing-credentials-secret` to each BareMetalHost. Under
SiteConfig the BMHs carry the `infraenvs.agent-install.openshift.io` label, so BMAC manages them and
builds the fencing Secrets itself (unlike the argocd method, B11). F1 (DevPreviewNoUpgrade on MCE
2.17) applies here too.

## Findings

### F1. MCE 2.17 forces `DevPreviewNoUpgrade` on TNF installs (external, blocking for production)

assisted-service on `release-ocm-2.17` sets `featureSet: DevPreviewNoUpgrade` unconditionally in
`handleFencing`. Upstream master has fixed this: TechPreviewNoUpgrade for 4.20–4.21, nothing from
4.22 (GA). Effects seen:

- The cluster is permanently non-upgradable (`Upgradeable=False`, `FeatureGates_RestrictedFeatureGates_DevPreviewNoUpgrade`).
- With `baselineCapabilitySet: None` and no `CloudCredential`, the DevPreview payload contains a CAPI
  `CredentialsRequest` whose CRD is absent, so the CVO fails with
  `UpdatePayloadResourceTypeMissing` and the install hangs in `finalizing`. Adding `CloudCredential`
  to `additionalEnabledCapabilities` unstuck it within minutes.

**Recommendation:** don't use TNF on MCE 2.17.x except for evaluation. Until a fixed MCE ships,
include `CloudCredential` in the capabilities of TNF clusters (or use the default capability set).
This affects both methods: it happens inside assisted-service.

### F2. Day-2 nmstate NNCPs conflict with the OVN `br-ex` uplink (pre-existing; fixed, not re-tested live)

`config.networking` is read by both the install (NMStateConfig / ClusterInstance) and the day-2
`nmstate` policy, which renders NNCPs (`nmstate-ethernet-*`, `nmstate-host-<host>`,
`nmstate-network-config`). When the configured bond becomes OVN's `br-ex` uplink (the normal case
for a single bond):

- `nmstate-host-*` (static IP on `bond0`) and `nmstate-network-config` (default route via `bond0`)
  fail or abort, because the IP and route live on `br-ex`, and nmstate rolls them back.
- After the fence-triggered reboot, snuc1 came up with `bond0` empty (no persistent bond-port
  profiles), enp5s0 grabbed by NetworkManager's default DHCP profile, and configure-ovs built
  `br-ex` on the empty bond. The node had its IP but no L2 path.

The production values (`non-ha-acps.yaml`) do not set `config.networking`, so existing clusters are
not affected. Anyone following the cluster-install docs, which put install networking under
`config.networking`, gets these NNCPs on every reboot-prone cluster. The SiteConfig test runs set
`nmstate: 'false'` on the cluster to avoid this.

**Fix (agreed, implemented):** the nncp policy now works out the uplink (the interface of the
default route) and skips it, its VLAN base and bond ports, routes through it, and DNS. Everything
else (storage bonds, VLANs, OVS bridges, OVN mappings) is still rendered, and `day2: true|false`
overrides per item. Covered by `TestNNCP_SkipsBrExUplink`, which fails on the old template. The
baremetal example gains a day-2 storage bond and VLAN, so e2e still covers bond, VLAN, options and
per-host NNCPs. Not yet re-tested on hardware. NNCPs already created for an uplink are not pruned:
delete them by hand. Documented in `policies/stable/nmstate/README.md`.

Also noticed: `clustersets/_example.yaml` defines an OVS bridge named `br-ex` with port `bond0`,
which re-declares OVN's own bridge. It is left unchanged here; it should probably use another
bridge name for localnet examples.

### F3. Install credentials left in hub ConfigMaps (security; fixed)

assisted-service only accepts extra install manifests from ConfigMaps (`manifestsConfigMapRefs`).
So the agent Job put the spoke's client certificate **and private key** in
`<cluster>-argocd-agent-manifests`, and pull mode put the klusterlet bootstrap credentials in the
import ConfigMap. Both stayed on the hub after install. On the spoke, the pull-mode `spoke-config`
ConfigMap and its cluster-admin ClusterRoleBinding were also left behind.

**Fix:** a wave-6 Job (`<cluster>-scrub-install-credentials`) waits for the AgentClusterInstall
to report `Completed`, then removes `argocd-agent-client-tls.yaml` and `import-configmap.yaml`
from every referenced manifests ConfigMap. If the agent Job is re-run after install, it removes
the key itself. The spoke import Job deletes its ConfigMap and ClusterRoleBinding once the
import manifests are applied. Live verification: see the TNF rerun below.

### Bugs found and fixed during testing

| # | Symptom | Fix (commit) |
|---|---|---|
| B1 | Hub ArgoCD controller OOMKilled at 2Gi | Raised to 6Gi in the hub overlay (needs to land in hub-homelab.yaml) |
| B2 | Principal could not list Applications cluster-wide | Principal namespace added to `ARGOCD_CLUSTER_CONFIG_NAMESPACES`; non-deprecated `mtls:subject:` auth (5176dfd4) |
| B3 | Pull mode released `holdInstallation` before the agent manifests were attached | update-manifests waits for the agent ConfigMap ref (0e81915d) |
| B4 | Agent client cert Job used openssl (absent from ose-cli) and leaked the CA key via `bash -x` | Client cert issued by a cert-manager Certificate; no xtrace (66eb9037). CA and principal TLS rotated on the hub |
| B5 | Spoke principal CA Secret collided with the operator-owned `<instance>-ca` | Renamed `argocd-agent-principal-ca` (f39041f2) |
| B6 | Duplicate GitOps operator on the spoke | `argocdAgent.installOperator: false`; AutoShift's gitops policy adds the agent namespace (445f12d5) |
| B7 | Agent "not mapped to any cluster" / "project default does not exist" / controller forbidden | argocd-agentctl-shaped cluster Secret, `edge-agents` AppProject, cluster-admin binding for the agent controller (737248f4) |
| B8 | Shared stackrox Role OutOfSync between install Applications | Per-cluster Role (7ef23979) |
| B9 | Immutable Job template on chart change | Applications ignore Job `/spec/template` and `/spec/selector` (870ae15c) |
| B10 | Agent hub Secrets left behind after teardown | ownerReferences to the Certificate (c2aa936c, cd56b76c); best-effort so it can never hold an install (132a0544) |
| B11 | TNF Agents never got fencing credentials: the argocd method bypasses BMAC, so the BMH annotation was inert | Chart Job `fencing-credentials` builds `<agent>-fencing-credentials` from the BMH BMC address and BMC Secret (24fddc82) |

## Observations

- **O1.** A `ClusterVersion` manifest setting `channel: eus-4.22` was overridden: the installed
  cluster reports `stable-4.22`. Set the channel after install (policy) instead.
- **O2.** The first TNA attempt waited ~30 s longer for snuc2 because Ironic powered hosts in
  sequence. No action needed.
- **O3.** snuc2's BMC returned one HTTP 401 during the TNA run (23:01 UTC) while Ironic was
  driving several hosts; the retry succeeded. Possibly flaky under concurrent Redfish sessions.
- **O4.** The principal CA key stays on the hub; spokes receive only the public CA certificate
  (Secret `argocd-agent-principal-ca`).
- **O5.** The guestbook sample used for the agent check doesn't start on OpenShift (needs anyuid);
  delivery and status reporting were what was tested.
- **O6.** Spoke API hostnames had no DNS from the test workstation; checks used the API VIP with
  `--tls-server-name`.
