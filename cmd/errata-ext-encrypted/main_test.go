package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "encrypted"}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// ready is the ready-made rule docs/reference.md gives: every key a
// workload reads from a Secret exists in its sealed or SOPS source, in the
// workload's namespace when both write one.
const ready = `checks:
  - id: secret-keys-exist
    reason: every key a workload reads from a Secret exists in its sealed or SOPS source
    scope: repo
    extract:
      refs: {encrypted: {files: ["deploy/**/*.yaml"], read: secret_refs}}
      keys: {encrypted: {files: ["deploy/**/*.yaml"], read: secret_keys}}
    allow_empty: [refs]
    assert: |
      cel.bind(tails, keys.map(k, k.substring(k.indexOf('/') + 1)),
        refs.all(r, r in keys || r in tails || r.substring(r.indexOf('/') + 1) in keys))
`

// enc is a value as sops writes an encrypted one.
const enc = "ENC[AES256_GCM,data:3q2+7w==,iv:AAAAAAAAAAAAAAAAAAAAAA==,tag:BBBBBBBBBBBBBBBBBBBBBB==,type:str]"

// sopsSecret is a Secret sops encrypted as Flux's docs have it, and
// sealedSecret a SealedSecret as kubeseal writes one.
var (
	sopsSecret = `apiVersion: v1
kind: Secret
metadata:
    name: db
stringData:
    password: ` + enc + `
sops:
    age:
        - recipient: age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p
    lastmodified: "2026-11-01T10:00:05Z"
    encrypted_regex: ^(data|stringData)$
`
	sealedSecret = `apiVersion: bitnami.com/v1alpha1
kind: SealedSecret
metadata:
  name: tls
spec:
  encryptedData:
    tls.crt: AgBy3i4OJSWK+PiTySYZZA==
`
	deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
spec:
  template:
    spec:
      containers:
        - name: web
          env:
            - name: DB_PASSWORD
              valueFrom:
                secretKeyRef: {name: db, key: password}
      volumes:
        - name: certs
          secret:
            secretName: tls
            items:
              - key: tls.crt
                path: cert.pem
`
)

// errata runs the built plugin from the lock's pin, and the ready-made rule
// follows the manifests: it holds while every key the Deployment reads is
// in the SOPS Secret or the SealedSecret, in the Deployment's namespace
// when both write one, and fails naming the reference's file and line when
// one is not. Planted breaks: Version left at its default, which the
// lock's 0.1.0 refused; secretKeys leaving out stringData, which failed
// the rule on a key the SOPS Secret holds; volumeRefs reading no secret
// volume, which passed the misspelt key; secretName leaving the namespace
// out, which passed the SealedSecret of another namespace.
func TestTheReadyMadeRuleHolds(t *testing.T) {
	in := func(data, ns string) string {
		return strings.Replace(data, "metadata:\n", "metadata:\n  namespace: "+ns+"\n", 1)
	}
	for what, f := range map[string][2]string{
		"no namespace":                  {deployment, sealedSecret},
		"one namespace":                 {in(deployment, "prod"), in(sealedSecret, "prod")},
		"the workload's namespace only": {in(deployment, "prod"), sealedSecret},
		"the Secret's namespace only":   {deployment, in(sealedSecret, "prod")},
	} {
		files := map[string]string{"errata.yaml": ready, "deploy/db.yaml": sopsSecret, "deploy/tls.yaml": f[1], "deploy/api.yaml": f[0]}
		if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
			t.Errorf("%s: exit %d, want 0:\n%s", what, code, out)
		}
	}
	files := map[string]string{"errata.yaml": ready, "deploy/db.yaml": sopsSecret, "deploy/tls.yaml": in(sealedSecret, "prod"), "deploy/api.yaml": deployment}
	for broken, line := range map[string]string{
		strings.Replace(deployment, "key: password", "key: passwd", 1): "deploy/api.yaml:13",
		strings.Replace(deployment, "key: tls.crt", "key: tls.key", 1): "deploy/api.yaml:19",
		in(deployment, "staging"):                                      "deploy/api.yaml:20",
	} {
		files["deploy/api.yaml"] = broken
		code, out := plug.Check(t, plug.Repo(t, files))
		if code != cli.ExitErrata || !strings.Contains(out, "the expression is false") || !strings.Contains(out, line) {
			t.Errorf("exit %d, want the rule to fail naming %s:\n%s", code, line, out)
		}
	}
}

// A node the file only computes where a reference may stand makes the
// ready-made rule unknown through the built plugin, a scalar and a
// mapping alike: reading no reference would pass the rule's allow_empty.
// Every position and shape is the package's test
// (TestATaggedNodeWhereAReferenceMayBeIsRefused in internal/ext/encrypted).
// Planted break: opaque passing a tagged mapping, which passed valueFrom:
// !Ref {}.
func TestATaggedNodeWhereAReferenceMayBeMakesTheRuleUnknown(t *testing.T) {
	from := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  template:\n    spec:\n" +
		"      containers:\n        - name: web\n          env:\n            - name: A\n              valueFrom: "
	for _, tagged := range []string{"!Ref x", "!Ref {}"} {
		files := map[string]string{"errata.yaml": ready, "deploy/db.yaml": sopsSecret, "deploy/tls.yaml": sealedSecret, "deploy/api.yaml": from + tagged + "\n"}
		code, out := plug.Check(t, plug.Repo(t, files))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "only computes") {
			t.Errorf("valueFrom: %s: exit %d, want 1 with the rule unknown:\n%s", tagged, code, out)
		}
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line, and so does a SOPS file sops would
// not decrypt. Planted break: mark passing a plain value under the rule.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	plain := strings.Replace(sopsSecret, "password: "+enc, "password: hunter2", 1)
	for data, want := range map[string]string{
		"apiVersion: v1\nkind: [Secret\n": "deploy/db.yaml",
		plain:                             `deploy/db.yaml:6: sops cannot decrypt the file`,
	} {
		files := map[string]string{"errata.yaml": ready, "deploy/db.yaml": data, "deploy/api.yaml": deployment}
		code, out := plug.Check(t, plug.Repo(t, files))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, want) {
			t.Errorf("exit %d, want 1 with the rule unknown naming %s:\n%s", code, want, out)
		}
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "db.yaml")
	plugintest.Write(t, outside, sopsSecret, 0o644)
	one := strings.Replace(ready, `files: ["deploy/**/*.yaml"], read: secret_keys`, "file: ../db.yaml, read: secret_keys", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": one, "deploy/api.yaml": deployment}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"errata.yaml": strings.Replace(one, "../db.yaml", "db.yaml", 1), "deploy/api.yaml": deployment})
	if err := os.Symlink(outside, filepath.Join(root, "db.yaml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
