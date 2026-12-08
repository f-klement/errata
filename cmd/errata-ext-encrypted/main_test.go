package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags;
// syms the functions it calls and base the functions the baseline program
// in testdata/baseline calls, as go tool nm lists them in a build for
// linux/amd64 with inlining off in errata's packages.
var (
	bin  []byte
	syms []string
	base []string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-encrypted-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	err = build(dir)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// build builds the plugin into dir as the release does and reads it into
// bin, and lists into syms the functions the plugin calls and into base
// the ones the baseline program calls, both built alike.
func build(dir string) error {
	path := filepath.Join(dir, "errata-ext-encrypted")
	ldflags := "-X github.com/f-klement/errata/internal/ext/encrypted.Version=" + version
	if err := goBuild(path, ".", nil, "-ldflags", ldflags); err != nil {
		return err
	}
	var err error
	if syms, err = called(filepath.Join(dir, "encrypted-calls"), "."); err != nil {
		return err
	}
	if base, err = called(filepath.Join(dir, "baseline-calls"), "./testdata/baseline"); err != nil {
		return err
	}
	bin, err = os.ReadFile(path)
	return err
}

// goBuild builds the package pkg into path with the environment and build
// flags given, with cgo off, as the release builds a plugin.
func goBuild(path, pkg string, env []string, flags ...string) error {
	args := append(append([]string{"build"}, flags...), "-o", path, pkg)
	b := exec.CommandContext(context.Background(), "go", args...)
	b.Env = append(append(os.Environ(), "CGO_ENABLED=0"), env...)
	if out, err := b.CombinedOutput(); err != nil {
		return fmt.Errorf("building %s: %w\n%s", pkg, err, out)
	}
	return nil
}

// called builds the package pkg into path with inlining off in errata's
// packages and lists the functions the executable holds: each function of
// the standard library that errata's code calls is one of them, even one a
// release build inlines, as it inlines core's call of syscall.Openat into a
// call of syscall.openat, which the plugin links anyway to open nothing but
// its standard streams. The standard library is built as the release builds
// it, from the build cache. The build is for linux/amd64 on every machine,
// so the plugin and the baseline are compared on the same target wherever
// the test runs.
func called(path, pkg string) ([]string, error) {
	env := []string{"GOOS=linux", "GOARCH=amd64"}
	if err := goBuild(path, pkg, env, "-gcflags=github.com/f-klement/errata/...=-l"); err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(context.Background(), "go", "tool", "nm", path).Output()
	if err != nil {
		return nil, fmt.Errorf("go tool nm: %w", err)
	}
	var fns []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) >= 3 && (f[1] == "T" || f[1] == "t") {
			fns = append(fns, f[2])
		}
	}
	return fns, nil
}

// reachesOut matches the functions of the packages through which a
// program opens, creates, stats, lists or changes a path, starts a program
// or reaches the network: os and the packages below it, syscall,
// golang.org/x/sys and the runtime's own syscall and poll packages, io/fs,
// io/ioutil, path/filepath, net and crypto/tls. Every function of these is
// held to the baseline's, since a name list of the ones that reach out
// misses one it does not name, such as syscall.Openat.
var reachesOut = regexp.MustCompile(`^(os[./]|syscall\.|golang\.org/x/sys/|internal/(poll|syscall)[./]|io/(fs|ioutil)\.|path/filepath\.|net[./]|crypto/tls\.|vendor/golang\.org/x/net/)`)

// The plugin links errata's yaml and json readers, core and core/workload,
// and core also holds the built in kinds' reads of files, which import os,
// syscall and path/filepath; the linker leaves out every function the
// plugin cannot call. So the plugin is held to the functions of reachesOut
// that the baseline program links: the ones Go's runtime and os link into
// every program, the reads and writes of the standard streams, os.Exit, and
// path/filepath.init. A function of those packages that the baseline does
// not link fails, so a call through core that reaches out fails here. So
// does one the baseline links and the plugin does not, which keeps the
// baseline as small as what the plugin does. The same toolchain builds
// both, so a Go release moves them together and the test needs no edit on a
// bump; the baseline sits beside the test, so no other plugin's change can
// widen it. The symbols cannot show a raw system call: syscall.Syscall and
// syscall.Syscall6, and their Raw forms, are linked by both, since writing
// the reply goes through them, and a call of them in core opens a socket as
// well as a file. forbidigo's pattern for them in .golangci.yml refuses
// that call in every package, under any import name, and its pattern
// ^time\.LoadLocation$ a read of the machine's zone files. depguard's
// encrypted-is-offline holds the plugin's own package to its imports. The
// test finds main.main and encrypted.Main among the plugin's functions, and
// main.main and encoding/json.Unmarshal among the baseline's, first, so a
// list that read nothing passes no executable. Planted breaks: main reading
// a file with os.Open, and dialing with net.Dial, before it answers;
// core.CheckPath calling syscall.Openat; the baseline reading a file with
// os.ReadFile; the baseline without path/filepath.
func TestTheExecutableLinksNothingThatReachesOut(t *testing.T) {
	holds(t, "the plugin", syms, "main.main", "github.com/f-klement/errata/internal/ext/encrypted.Main")
	holds(t, "the baseline", base, "main.main", "encoding/json.Unmarshal")
	plugin, baseline := outward(syms), outward(base)
	for _, s := range slices.Sorted(maps.Keys(plugin)) {
		if !baseline[s] {
			t.Errorf("the plugin links %s, which the baseline program does not: a function of a package that can reach out of the request", s)
		}
	}
	for _, s := range slices.Sorted(maps.Keys(baseline)) {
		if !plugin[s] {
			t.Errorf("the baseline program links %s, which the plugin does not; keep testdata/baseline to what the plugin does", s)
		}
	}
}

// reachesOut matches a function of each package through which a program
// reaches out, and none of a package that cannot. Planted break:
// golang.org/x/sys left out of it, whose calls the plugin would then link
// unchecked but for the syscall functions they happen to jump to.
func TestReachesOutNamesEachWayOut(t *testing.T) {
	for _, s := range []string{
		"os.Open", "os/exec.Command", "syscall.Openat", "golang.org/x/sys/unix.Openat",
		"internal/poll.(*FD).Read", "internal/syscall/unix.Fcntl", "io/fs.ReadFile",
		"io/ioutil.ReadFile", "path/filepath.Walk", "net.Dial", "net/http.Get", "crypto/tls.Dial",
		"vendor/golang.org/x/net/dns/dnsmessage.(*Parser).Start",
	} {
		if !reachesOut.MatchString(s) {
			t.Errorf("reachesOut does not match %s", s)
		}
	}
	for _, s := range []string{"encoding/json.Unmarshal", "strings.Cut", "github.com/f-klement/errata/internal/extract/core.CheckPath"} {
		if reachesOut.MatchString(s) {
			t.Errorf("reachesOut matches %s, which reaches nothing", s)
		}
	}
}

// outward is the set of fns that reachesOut matches.
func outward(fns []string) map[string]bool {
	set := map[string]bool{}
	for _, s := range fns {
		if reachesOut.MatchString(s) {
			set[s] = true
		}
	}
	return set
}

// holds fails the test unless fns, the functions of the executable what
// names, holds each of names.
func holds(t *testing.T, what string, fns []string, names ...string) {
	t.Helper()
	for _, name := range names {
		if !slices.Contains(fns, name) {
			t.Fatalf("go tool nm lists no %s among the %d functions of %s", name, len(fns), what)
		}
	}
}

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
		if code, out := check(t, repo(t, files)); code != cli.ExitOK {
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
		code, out := check(t, repo(t, files))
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
		code, out := check(t, repo(t, files))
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
		code, out := check(t, repo(t, files))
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
	write(t, outside, sopsSecret, 0o644)
	one := strings.Replace(ready, `files: ["deploy/**/*.yaml"], read: secret_keys`, "file: ../db.yaml, read: secret_keys", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": one, "deploy/api.yaml": deployment}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"errata.yaml": strings.Replace(one, "../db.yaml", "db.yaml", 1), "deploy/api.yaml": deployment})
	if err := os.Symlink(outside, filepath.Join(root, "db.yaml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// repo is a git repository holding files, errata.yaml among them, with the
// plugin vendored at its sum and pinned in errata.lock, as errata plugin
// install --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "encrypted", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "encrypted "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Dir = root
		git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote.
func check(t *testing.T, root string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
	return code, out.String()
}
