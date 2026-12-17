package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// liveConfig is a config of two live rules, each with the witness drift:
// replicas reads a Deployment's replicas through kubernetes and holds
// them to want.yaml, and host reads a host's file through metal4, a host
// provider of protocol 4, as baremetal is, and holds its host key to
// want.yaml.
const liveConfig = `checks:
  - id: replicas
    reason: r
    scope: live
    provider: kubernetes
    extract:
      running: {live: {provider: kubernetes, object: {kind: Deployment, namespace: prod, name: api}, path: spec.replicas}}
      want: {yaml: {file: want.yaml, path: replicas}}
    agree: [running, want]
    witness: [drift]
  - id: host
    reason: r
    scope: live
    provider: metal4
    extract:
      running: {live: {provider: metal4, object: {host: nas1, file: /etc/x.conf}, read: {ini: {key: host}}}}
      want: {yaml: {file: want.yaml, path: host}}
    agree: [running, want]
    witness: [drift]
`

// api is the Deployment prod/api of apps/v1 with replicas, as JSON.
func api(replicas string) string {
	return `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "api", "namespace": "prod"}, "spec": {"replicas": ` + replicas + `}}`
}

// liveRepo is a git repository at a new root holding files, each added to
// git's index, with errata's cache moved to a directory of the test.
func liveRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	writeAll(t, root, files)
	gitAdd(t, root, "init", "-q")
	gitAdd(t, root, "add", "-A")
	return root
}

// writeAll writes files below root.
func writeAll(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// gitAdd runs git with args in dir, away from the machine's config.
func gitAdd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// errataIn runs errata with args, after --root root where the command
// takes it, and returns its exit code and what it printed.
func errataIn(t *testing.T, root string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := Execute(t.Context(), append(args, "--root", root), &out, &out)
	return code, out.String()
}

// The witnesses of a kubernetes rule and of a host's rule run and hold
// with neither plugin installed, as in a CI job with no kubeconfig and no
// ssh key: each rule is skipped, and each witness reads the reply its
// fixture records, below _live/<provider>/<entry>/, and finds its rule
// false. The planted breaks: witnesses planned only for a check that
// runs, as before ADR 0037; the live entry asking its provider on a
// witness, which skipped the rule there.
func TestTheWitnessesOfLiveRulesRunWithNoPlugin(t *testing.T) {
	root := liveRepo(t, map[string]string{
		"errata.yaml":                     liveConfig,
		"want.yaml":                       "replicas: 3\nhost: nas1\n",
		".errata/witness/drift/want.yaml": "replicas: 3\nhost: nas1\n",
		".errata/witness/drift/_live/kubernetes/running/apps/v1/Deployment/prod/api.json": api("2"),
		".errata/witness/drift/_live/metal4/running/etc/x.conf":                           "host = nas2\n",
	})
	code, got := errataIn(t, root, "check")
	for _, want := range []string{"Coverage: ran 0, skipped 2.", "2 witnesses held.", "skipped replicas (live)", "skipped host (live)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("exit %d, want %q:\n%s", code, want, got)
		}
	}
	if code != ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, got)
	}
}

// A live rule whose assert is true of any reply holds on its witness too,
// which is an erratum; a fixture that records the reply of one live entry
// and not the other's makes the witness unknown, naming the entry it
// lacks. The planted breaks: a witness with no recorded reply read as a
// reply of no file; the held witness counted as held.
func TestALiveWitnessCatchesARuleThatCannotFail(t *testing.T) {
	root := liveRepo(t, map[string]string{
		"errata.yaml": `checks:
  - id: anything
    reason: r
    scope: live
    provider: metal4
    extract:
      running: {live: {provider: metal4, object: {host: nas1, file: /etc/x.conf}, read: {ini: {key: host}}}}
    assert: size(running) >= 0
    witness: [drift]
  - id: two
    reason: r
    scope: live
    provider: metal4
    extract:
      running: {live: {provider: metal4, object: {host: nas1, file: /etc/x.conf}, read: {ini: {key: host}}}}
      other: {live: {provider: metal4, object: {host: nas2, file: /etc/x.conf}, read: {ini: {key: host}}}}
    agree: [running, other]
    witness: [drift]
`,
		".errata/witness/drift/_live/metal4/running/etc/x.conf": "host = nas2\n",
	})
	code, got := errataIn(t, root, "check")
	for _, want := range []string{
		"anything held on its witness drift, so it could not be shown to fail",
		"UNKNOWN two [witness drift] (live)",
		`the witness records no reply of entry "other": commit the files metal4 would reply with below _live/metal4/other/`,
		"0 witnesses held.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("exit %d, want %q:\n%s", code, want, got)
		}
	}
	if code != ExitErrata {
		t.Fatalf("exit %d, want 1:\n%s", code, got)
	}
}

// A repo entry's glob on a live rule's witness reads the repository's
// files the fixture commits and none of the replies it records below
// _live/: the rule's live side cannot fail, so its witness holds, an
// erratum, though the recorded reply plants a break the glob would read.
// A repo check's glob on the same fixture reads _live/ as any directory,
// and its witness holds on the break there. The planted breaks: the
// engine not hiding _live/ on a live rule's witness, which read the reply
// as deploy's twin and held both witnesses; the engine hiding it on every
// witness.
func TestALiveWitnessGlobReadsNoRecordedReply(t *testing.T) {
	root := liveRepo(t, map[string]string{
		"errata.yaml": `checks:
  - id: masked
    reason: r
    scope: live
    provider: kubernetes
    extract:
      running: {live: {provider: kubernetes, object: {kind: Deployment, namespace: prod, name: api}, path: spec.replicas}}
      want: {json: {files: ['**/*.json'], path: spec.replicas}}
    assert: size(running) >= 0 && want.all(w, int(w) >= 2)
    witness: [drift]
  - id: listed
    reason: r
    scope: repo
    extract:
      want: {json: {files: ['**/*.json'], path: spec.replicas}}
    assert: want.all(w, int(w) >= 2)
    witness: [drift]
`,
		"deploy/api.json":                       api("3"),
		".errata/witness/drift/deploy/api.json": api("3"),
		".errata/witness/drift/_live/kubernetes/running/apps/v1/Deployment/prod/api.json": api("1"),
	})
	code, got := errataIn(t, root, "check")
	for _, want := range []string{"masked held on its witness drift, so it could not be shown to fail", "1 witness held."} {
		if code != ExitErrata || !strings.Contains(got, want) {
			t.Fatalf("exit %d, want 1 and %q:\n%s", code, want, got)
		}
	}
}

// errata plugin record writes the reply of an entry with hosts, here from
// a repository's list, below each host's own directory; unedited, the
// fixture makes the rule true, so its witness is an erratum, and a break
// planted in one host's reply makes it hold. Each host's reply holds its
// own name, so a witness that read one host's reply as another's would
// find the rule false on the unedited fixture. The planted breaks: the
// host level dropped from record, which wrote every host's reply over one
// directory; the witness reading the entry's directory for every host.
func TestPluginRecordWritesAFixturePerHost(t *testing.T) {
	metal, _ := fakePlugin(t, t.TempDir(), "metal4")
	root := liveRepo(t, map[string]string{
		"errata.yaml": `checks:
  - id: fleet
    reason: r
    scope: live
    provider: metal4
    extract:
      nodes: {yaml: {file: hosts.yaml, path: 'nodes[*]'}}
      running: {live: {provider: metal4, hosts: {from: nodes}, object: {file: /etc/x.conf}, read: {ini: {key: host}}}}
    assert: by_host(running).all(h, by_host(running)[h] == [h]) && size(by_host(running)) == 2
    witness: [drift]
`,
		"hosts.yaml":                       "nodes: [nas1, nas2]\n",
		".errata/witness/drift/hosts.yaml": "nodes: [nas1, nas2]\n",
	})
	if code, got := errataIn(t, root, "plugin", "install", "--file", metal); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, got)
	}
	code, got := errataIn(t, root, "plugin", "record", "fleet", "--witness", "drift")
	const entry = ".errata/witness/drift/_live/metal4/running/"
	if code != ExitOK || !strings.Contains(got, "wrote "+entry+"nas1/etc/x.conf\n") || !strings.Contains(got, "wrote "+entry+"nas2/etc/x.conf\n") {
		t.Fatalf("record: exit %d:\n%s", code, got)
	}
	gitAdd(t, root, "add", "-A")
	if code, got := errataIn(t, root, "check"); code != ExitErrata || !strings.Contains(got, "fleet held on its witness drift") {
		t.Fatalf("exit %d, want 1 and the witness an erratum on the unedited fixture:\n%s", code, got)
	}
	p := filepath.Join(root, filepath.FromSlash(entry+"nas2/etc/x.conf"))
	data, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(data), "host = nas2") {
		t.Fatalf("nas2's reply: %q, %v", data, err)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(data), "host = nas2", "host = nas1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	gitAdd(t, root, "add", "-A")
	if code, got := errataIn(t, root, "check"); code != ExitOK || !strings.Contains(got, "1 witness held.") {
		t.Fatalf("exit %d, want 0 with the witness held on the planted break:\n%s", code, got)
	}
}
