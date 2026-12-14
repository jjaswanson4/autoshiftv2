# machine-config AutoShift Policy

## Overview

Delivers MachineConfigs and Node Tuning Operator `Tuned` profiles from values, for node settings that
no other policy owns. Typical uses:

- turning chronyd off on nodes where PTP's `phc2sys` disciplines the system clock
- kernel module options (`/etc/modprobe.d/...`), for example KVM tuning on real-time hosts
- sysctls or tuned plugins layered on top of a PerformanceProfile's tuned profile

Enable it with `machine-config: 'true'`. It installs no operator.

| Policy | What it does |
|---|---|
| `policy-machine-config-disruption` | `config.machine-config.nodeDisruptionPolicy` as `spec.nodeDisruptionPolicy` of `MachineConfiguration/cluster` |
| `policy-machine-config-disruption-test` | Inform: MCO lists that policy in `status.nodeDisruptionPolicyStatus` |
| `policy-machine-config` | One MachineConfig per `config.machine-config.machineConfigs` entry and one Tuned per `config.machine-config.tuned` entry. Waits on `policy-machine-config-disruption-test` |

## Configure

```yaml
config:
  machine-config:
    machineConfigs:
      99-master-chronyd-disable:        # MachineConfig name
        role: master                    # MachineConfigPool (machineconfiguration.openshift.io/role)
        spec:                           # MachineConfig spec, verbatim
          config:
            ignition:
              version: 3.2.0
            systemd:
              units:
                - name: chronyd.service
                  enabled: false
                  mask: true
    tuned:
      rt-host-extra:                    # Tuned name, in openshift-cluster-node-tuning-operator
        spec:                           # Tuned spec, verbatim (profile, recommend)
          profile:
            - name: rt-host-extra
              data: |
                [main]
                summary=Extra RT host sysctls
                include=openshift-node-performance-workload-partitioning
                [sysctl]
                kernel.timer_migration=0
          recommend:
            - machineConfigLabels:
                machineconfiguration.openshift.io/role: master
              priority: 19
              profile: rt-host-extra
```

- Both object kinds are `mustonlyhave`: each object matches its values exactly.
- **A MachineConfig change rolls the pool.** MCO drains and reboots its nodes one at a time. Name
  MachineConfigs with a `99-<pool>-` prefix so they sort after the generated ones.
- `pruneObjectBehavior` is `None`. Removing an entry, or disabling the policy, never deletes the
  object (that would also roll the pool). Delete it by hand when you mean to.
- An entry missing `role` or `spec` fails the policy with a message naming it. `default` and
  `rendered` are refused as Tuned names: the Node Tuning Operator owns them.
- To layer on a PerformanceProfile, `include=openshift-node-performance-<profile name>` and give
  the Tuned a `priority` below the profile's (lower number wins), as in the example.

## Node disruption policy

By default a MachineConfig change drains and reboots each node in the pool. A node disruption
policy (OpenShift 4.17 and later) tells the Machine Config Operator that a change to a given file,
systemd unit or the SSH key needs only a service restart, reload or `daemon-reload`. Use it when a
pool runs workloads that cannot move, such as virtual machines with `evictionStrategy: None`.

`config.machine-config.nodeDisruptionPolicy` is passed through verbatim as
`spec.nodeDisruptionPolicy` of `MachineConfiguration/cluster`:

```yaml
config:
  machine-config:
    nodeDisruptionPolicy:
      files:
        - path: /usr/local/bin/irqbalance-policy
          actions:
            - type: Restart
              restart:
                serviceName: irqbalance.service
      units:
        - name: irqbalance.service
          actions:
            - type: DaemonReload
            - type: Restart
              restart:
                serviceName: irqbalance.service
```

- It is `musthave`. `MachineConfiguration/cluster` belongs to the Machine Config Operator and holds
  other settings; the policy sets only `spec.nodeDisruptionPolicy`. Removing an entry from the
  values does not remove it from the cluster. Edit the object by hand to take one out.
- **Order matters.** The disruption policy must be in effect before a MachineConfig that relies on
  it lands, or the Machine Config Operator falls back to a drain and reboot. `policy-machine-config`
  depends on `policy-machine-config-disruption-test`, which is Compliant only once each configured
  entry appears in `status.nodeDisruptionPolicyStatus.clusterPolicies`. Values that add both at
  once are applied in that order.
- **File paths must match exactly.** The Machine Config Operator compares
  `nodeDisruptionPolicy.files[].path` with the MachineConfig's `storage.files[].path` as literal
  strings. On RHCOS `/usr/local/bin` and `/var/usrlocal/bin` are the same directory, but a policy
  for one does not match a file written to the other, and the change falls back to a drain and
  reboot. Copy the path from the MachineConfig. The policy passes both through unchanged.
- Without the key, the two disruption policies only check that `MachineConfiguration/cluster`
  exists, and change nothing.
- Check what the Machine Config Operator will do with a change before rolling it out:
  `oc get machineconfiguration cluster -o jsonpath='{.status.nodeDisruptionPolicyStatus}'`.

## Verify

```bash
oc get machineconfig | grep 99-
oc get mcp
oc get tuned -n openshift-cluster-node-tuning-operator
oc get profiles.tuned.openshift.io -n openshift-cluster-node-tuning-operator
```
