package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mixedConfig is a live rule of two providers (ADR 0038): the host key of
// a host's file, read through metal4, agrees with the name of a
// Deployment, read through kubernetes, of the given kind, with the
// witnesses written after it, such as "witness: [drift]".
func mixedConfig(kind, witness string) string {
	return `checks:
  - id: mixed
    reason: r
    scope: live
    provider: [metal4, kubernetes]
    extract:
      host: {live: {provider: metal4, object: {host: nas1, file: /etc/x.conf}, read: {ini: {key: host}}}}
      cluster: {live: {provider: kubernetes, object: {kind: ` + kind + `, namespace: prod, name: nas1}, path: metadata.name}}
    agree: [host, cluster]
    ` + witness + `
`
}

// A live rule of a host provider and kubernetes loads, runs on both
// plugins and holds; with one plugin not installed it is skipped, and the
// line names that plugin and not the other; with the cluster unreached
// the line names the plugin whose read gave the gap, as the plugin host
// words every gap a plugin replies with. errata list shows both providers.
// Planted break: the engine reaching only the rule's first provider.
func TestALiveRuleOfTwoProvidersRunsOnBoth(t *testing.T) {
	kube, _ := fakePlugin(t, t.TempDir(), "kubernetes")
	metal, _ := fakePlugin(t, t.TempDir(), "metal4")
	root := liveRepo(t, map[string]string{"errata.yaml": mixedConfig("Deployment", "")})
	if code, got := errataIn(t, root, "plugin", "install", "--file", metal); code != ExitOK {
		t.Fatalf("install metal4: exit %d: %s", code, got)
	}
	code, got := errataIn(t, root, "check")
	const skipped = "  skipped mixed (live): no installed plugin provides read: errata-ext-kubernetes "
	if code != ExitOK || !strings.Contains(got, "Coverage: ran 0, skipped 1.") || !strings.Contains(got, skipped) || strings.Contains(got, "errata-ext-metal4") {
		t.Fatalf("with kubernetes not installed: exit %d, want the skip to name kubernetes alone:\n%s", code, got)
	}
	if code, got := errataIn(t, root, "plugin", "install", "--file", kube); code != ExitOK {
		t.Fatalf("install kubernetes: exit %d: %s", code, got)
	}
	if code, got := errataIn(t, root, "check"); code != ExitOK || !strings.Contains(got, "Coverage: ran 1, skipped 0.") {
		t.Fatalf("with both installed: exit %d, want the rule run and true:\n%s", code, got)
	}
	if code, got := errataIn(t, root, "list"); code != ExitOK || !strings.Contains(got, "provider: metal4, kubernetes") {
		t.Fatalf("list: exit %d, want both providers named:\n%s", code, got)
	}
	writeAll(t, root, map[string]string{"errata.yaml": mixedConfig("Gap", "")})
	code, got = errataIn(t, root, "check")
	if code != ExitOK || !strings.Contains(got, "  skipped mixed (live): plugin errata-ext-kubernetes 0.1.0 says \"no cluster here\"\n") {
		t.Fatalf("with the cluster unreached: exit %d, want the skip to name kubernetes:\n%s", code, got)
	}
}

// errata plugin record writes the reply of each entry of a rule of two
// providers below its own provider's directory, the rule holds on the
// unedited fixture, and a break planted in either reply makes the witness
// hold, with neither plugin consulted on the witness. Planted break: the
// replies of every entry written below the rule's first provider.
func TestALiveRuleOfTwoProvidersRecordsAReplyForEach(t *testing.T) {
	kube, _ := fakePlugin(t, t.TempDir(), "kubernetes")
	metal, _ := fakePlugin(t, t.TempDir(), "metal4")
	root := liveRepo(t, map[string]string{"errata.yaml": mixedConfig("Deployment", "witness: [drift]")})
	for _, p := range []string{kube, metal} {
		if code, got := errataIn(t, root, "plugin", "install", "--file", p); code != ExitOK {
			t.Fatalf("install %s: exit %d: %s", p, code, got)
		}
	}
	if code, got := errataIn(t, root, "plugin", "record", "mixed", "--witness", "drift"); code != ExitOK || !strings.Contains(got, "mixed is true on the live system") {
		t.Fatalf("record: exit %d:\n%s", code, got)
	}
	gitAdd(t, root, "add", "-A")
	if code, got := errataIn(t, root, "check"); code != ExitErrata || !strings.Contains(got, "mixed held on its witness drift") {
		t.Fatalf("exit %d, want the witness an erratum on the unedited fixture:\n%s", code, got)
	}
	recorded := filepath.Join(root, ".errata/witness/drift/_live")
	for _, f := range []struct{ path, from, to string }{
		{"metal4/host/etc/x.conf", "host = nas1", "host = nas2"},
		{"kubernetes/cluster/apps/v1/Deployment/prod/nas1.json", `"name": "nas1"`, `"name": "nas1"`},
	} {
		p := filepath.Join(recorded, filepath.FromSlash(f.path))
		data, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(data), f.from) {
			t.Fatalf("recorded %s: %q, %v; want it to hold %q", f.path, data, err, f.from)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(data), f.from, f.to, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitAdd(t, root, "add", "-A")
	if code, got := errataIn(t, root, "check"); code != ExitOK || !strings.Contains(got, "1 witness held.") {
		t.Fatalf("exit %d, want the witness held on the planted break:\n%s", code, got)
	}
}
