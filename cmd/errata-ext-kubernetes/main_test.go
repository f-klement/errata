package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags,
// and exe the path it was built at, which the tests remove at the end.
var (
	bin []byte
	exe string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-kubernetes-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	exe = filepath.Join(dir, "errata-ext-kubernetes")
	ldflags := "-X github.com/f-klement/errata/internal/ext/kubernetes.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", exe, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-kubernetes: %v\n%s", err, out)
		os.Exit(1)
	}
	if bin, err = os.ReadFile(exe); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// config holds two rules: the chart's rendered replicas are the ones
// production's values set, and the overlay's image is the release's.
const config = `checks:
  - id: replicas
    reason: the chart runs as many replicas as production sets
    scope: repo
    extract:
      rendered: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**", deploy/prod.yaml], settings: {release: api, values: deploy/prod.yaml}, object: {kind: Deployment, name: api}, path: spec.replicas}}
      want: {yaml: {file: want.yaml, path: replicas}}
    agree: [rendered, want]
  - id: image
    reason: the overlay runs the release's image
    scope: repo
    extract:
      rendered: {rendered: {provider: kubernetes, dir: overlay, files: ["base/**", "overlay/**"], object: {kind: Deployment, name: web}, container: web, path: image}}
      want: {yaml: {file: want.yaml, path: image}}
    agree: [rendered, want]
`

// files are a chart, a values file, a base and its overlay.
func files() map[string]string {
	return map[string]string{
		"deploy/web/Chart.yaml":            "apiVersion: v2\nname: web\nversion: 0.1.0\n",
		"deploy/web/values.yaml":           "replicas: 1\n",
		"deploy/web/templates/deploy.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: {{ .Release.Name }}}\nspec: {replicas: {{ .Values.replicas }}}\n",
		"deploy/prod.yaml":                 "replicas: 3\n",
		"base/kustomization.yaml":          "resources: [deploy.yaml]\n",
		"base/deploy.yaml":                 "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec:\n  template:\n    spec:\n      containers: [{name: web, image: web:1.0}]\n",
		"overlay/kustomization.yaml":       "resources: [../base]\nimages: [{name: web, newTag: \"2.0\"}]\n",
		"want.yaml":                        "replicas: 3\nimage: web:2.0\n",
		"errata.yaml":                      config,
	}
}

// repo is a git repository holding files, with the plugin vendored at its
// sum and pinned in errata.lock with the variables its read names, as
// errata plugin install --vendor leaves one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "kubernetes", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "kubernetes "+version+" "+plugin.Platform()+" sha256:"+sum+" env="+strings.Join(cluster.Env, ",")+"\n", 0o644)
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

// errata runs the built plugin from the lock's pin, and a rule over a
// rendered chart and a rendered overlay holds when their values are the
// ones production sets, and fails naming the template or the resource
// file when they are not. Planted breaks: Version left at its default,
// which the lock's 0.1.0 refused; describe choosing protocol 1.
func TestErrataRendersThroughThePlugin(t *testing.T) {
	code, out := check(t, repo(t, files()))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	f := files()
	f["deploy/prod.yaml"] = "replicas: 2\n"
	f["overlay/kustomization.yaml"] = "resources: [../base]\nimages: [{name: web, newTag: \"1.5\"}]\n"
	code, out = check(t, repo(t, f))
	for _, want := range []string{`"2" at deploy/web/templates/deploy.yaml (rendered)`, `"web:1.5" at base/deploy.yaml (rendered)`} {
		if code != cli.ExitErrata || !strings.Contains(out, want) {
			t.Errorf("exit %d, want 1 naming %s:\n%s", code, want, out)
		}
	}
}

// The built plugin provides render, read and predict, each its operation
// the command hands over. Planted break: main leaving Predict out of the
// Online.
func TestThePluginDescribesItsOperations(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), exe)
	cmd.Stdin = strings.NewReader(`{"op":"describe","protocols":[2]}`)
	out, err := cmd.Output()
	var d struct {
		Operations []string `json:"operations"`
	}
	if err != nil || json.Unmarshal(out, &d) != nil || strings.Join(d.Operations, " ") != "render read predict" {
		t.Errorf("describe = %s, %v", out, err)
	}
}

// A kustomization that names a remote base makes the rule unknown with the
// plugin's message, and errata fetches nothing. Planted break:
// checkKustomizations returning nil, which ran git.
func TestARemoteBaseMakesTheRuleUnknown(t *testing.T) {
	f := files()
	f["overlay/kustomization.yaml"] = "resources: [../base, \"https://github.com/kubernetes-sigs/kustomize//examples/helloWorld?ref=v5.0.0\"]\n"
	code, out := check(t, repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN image") || !strings.Contains(out, "a URL or a git address is not rendered") {
		t.Fatalf("exit %d, want 1 with image unknown naming the remote base:\n%s", code, out)
	}
}

// The plugin renders a chart and an overlay in a network namespace that
// has no network, so a render reaches none: run as an unprivileged user
// namespace by unshare, which the test runner's nodes allow. Planted
// break: Render fetching the base over HTTP, which failed here.
func TestTheRenderNeedsNoNetwork(t *testing.T) {
	if err := exec.CommandContext(t.Context(), "unshare", "-rn", "true").Run(); err != nil {
		t.Skipf("no network namespace here: %v", err)
	}
	var in []wire.File
	for p, d := range files() {
		in = append(in, wire.File{Path: p, Data: []byte(d)})
	}
	for _, dir := range []string{"deploy/web", "overlay"} {
		req, err := json.Marshal(wire.ProviderRequest{Protocol: 2, Op: "render", Spec: json.RawMessage(`{"dir":"` + dir + `"}`), Files: in, MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "unshare", "-rn", exe)
		cmd.Stdin = bytes.NewReader(req)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		var r wire.ProviderReply
		if err := wire.Decode(out, &r); err != nil || r.Error != nil || len(r.Files) == 0 {
			t.Errorf("%s: reply %s, %v", dir, out, err)
		}
	}
}
