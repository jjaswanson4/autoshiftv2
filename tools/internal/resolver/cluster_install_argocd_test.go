//go:build integration

package resolver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAutoshiftChart_ClusterInstallArgocdRejects layers one invalid override at a
// time on top of _example-cluster-install-edge.yaml (clusterInstall.method: argocd)
// and asserts that autoshift/templates/_validate-cluster-install.tpl rejects it with
// the expected message. A null in an override deletes the key (Helm values merge).
func TestAutoshiftChart_ClusterInstallArgocdRejects(t *testing.T) {
	root := repoRoot(t)
	chartDir := filepath.Join(root, "autoshift")
	base := []string{
		filepath.Join(root, "autoshift", "values", "global.yaml"),
		filepath.Join(root, "autoshift", "values", "clustersets", "hub.yaml"),
		filepath.Join(root, "autoshift", "values", "clusters", "_example-cluster-install-edge.yaml"),
	}

	// Sanity: the example itself must render.
	if _, err := HelmTemplate(chartDir, base...); err != nil {
		t.Fatalf("edge example must render clean: %v", err)
	}

	const pre = "clusters:\n  my-edge-cluster:\n    config:\n"
	cases := []struct {
		name     string
		override string // YAML nested under clusters.my-edge-cluster.config
		want     string
	}{
		{"unknown method", "      clusterInstall:\n        method: gitops\n", "clusterInstall.method must be one of"},
		{"argocd block without method", "      clusterInstall:\n        method: siteconfig\n", "clusterInstall.argocd is only used with clusterInstall.method: argocd"},
		{"unknown argocd field", "      clusterInstall:\n        argocd:\n          resetBMC: true\n", "clusterInstall.argocd.resetBMC is not a recognized field"},
		{"missing baseDomain", "      clusterInstall:\n        baseDomain: null\n", "baseDomain is required with method: argocd"},
		{"missing inline ssh key", "      clusterInstall:\n        sshPublicKey: null\n", "sshPublicKey (inline) is required with method: argocd"},
		{"ssh key ref", "      clusterInstall:\n        sshPublicKeyRef: { name: ssh, key: id.pub }\n", "sshPublicKeyRef is not supported with method: argocd"},
		{"bad registrationMode", "      clusterInstall:\n        argocd:\n          registrationMode: hybrid\n", "registrationMode must be push or pull"},
		{"non-bool flag", "      clusterInstall:\n        argocd:\n          resetBMCs: 'yes'\n", "clusterInstall.argocd.resetBMCs must be true or false"},
		{"reboot without reset", "      clusterInstall:\n        argocd:\n          resetBMCs: false\n          rebootBMCs: true\n", "rebootBMCs and cleanIronicNodes need resetBMCs: true"},
		{"auto-approve without hints", "      hosts:\n        edge-0:\n          rootDeviceHints: null\n", "rootDeviceHints is required with clusterInstall.argocd.autoApproveHosts"},
		{"bad bootMode", "      hosts:\n        edge-0:\n          bootMode: BIOS\n", "bootMode must be UEFI, UEFISecureBoot or legacy"},
		{"bad secrets source", "      clusterInstall:\n        argocd:\n          secrets:\n            source: vault\n", "secrets.source must be policy or eso"},
		{"eso without store", "      clusterInstall:\n        argocd:\n          secrets:\n            source: eso\n            eso:\n              pullSecret: { key: ocp/pull }\n              bmc: { key: bmc/default }\n", "secrets.eso.secretStoreRef.name is required"},
		{"eso without pull key", "      clusterInstall:\n        argocd:\n          secrets:\n            source: eso\n            eso:\n              secretStoreRef: { name: vault }\n              bmc: { key: bmc/default }\n", "secrets.eso.pullSecret.key is required"},
	}

	// argocdAgent needs the gitops label (AutoShift's gitops policy installs the operator).
	cases = append(cases, struct {
		name     string
		override string
		want     string
	}{"agent without gitops label", "      clusterInstall:\n        argocd:\n          argocdAgent:\n            principalNamespace: argocd-agent-principal\n            principalServer: principal.example.com\n", "argocdAgent needs the gitops label"})

	dir := t.TempDir()
	for i, tc := range cases {
		tc := tc
		f := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".yaml")
		if err := os.WriteFile(f, []byte(pre+tc.override), 0o600); err != nil {
			t.Fatalf("case %d: write override: %v", i, err)
		}
		t.Run(tc.name, func(t *testing.T) {
			_, err := HelmTemplate(chartDir, append(append([]string{}, base...), f)...)
			if err == nil {
				t.Fatalf("expected render to fail with %q, but it rendered clean", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected error containing %q, got:\n%v", tc.want, err)
			}
		})
	}
}
