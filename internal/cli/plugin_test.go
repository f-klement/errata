package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/plugin"
)

// fakePlugin builds package plugin's fake plugin, named by its file, into
// dir as errata-ext-<name>, and returns its path and its sha256.
func fakePlugin(t *testing.T, dir, name string) (string, string) {
	t.Helper()
	path := filepath.Join(dir, plugin.Executable(name, strings.Split(plugin.Platform(), "/")[0]))
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", path, "../plugin/testdata/fake")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the fake plugin: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(data)
	return path, hex.EncodeToString(s[:])
}

// fakeKubernetes builds the fake plugin into dir as the provider
// kubernetes, whose objects a live entry selects, speaking protocol 2, or
// protocol 4 when protocol is "4", and returns its path. A live entry
// takes a selector and a path only for the provider named kubernetes.
func fakeKubernetes(t *testing.T, dir, protocol string) string {
	t.Helper()
	path := filepath.Join(dir, plugin.Executable("kubernetes", strings.Split(plugin.Platform(), "/")[0]))
	cmd := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-X main.fixedName=kubernetes -X main.fixedProtocol="+protocol, "-o", path, "../plugin/testdata/fake")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the fake plugin: %v\n%s", err, out)
	}
	return path
}

// errata plugin install --file installs into the user's cache and pins
// the build in the root's errata.lock; with no name, it reads the plugin
// source from ERRATA_PLUGIN_SOURCE, and a file URL there names a mirror
// with no network; a plugin it cannot install exits 2 and names it.
// A bad ERRATA_PLUGIN_SOURCE is named by the variable. Planted breaks: the
// install command reading no ERRATA_PLUGIN_SOURCE; --root ignored; the
// command not saying where the source came from.
func TestPluginInstallInstallsAndPins(t *testing.T) {
	// Built before XDG_CACHE_HOME moves, which would move go's build cache
	// with it.
	path, sum := fakePlugin(t, t.TempDir(), "nginx")
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", path}, &out, &errs); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	lock, _ := os.ReadFile(filepath.Join(root, plugin.LockFile))
	if want := "nginx 0.1.0 " + plugin.Platform() + " sha256:" + sum + " source=file\n"; string(lock) != want {
		t.Fatalf("errata.lock is %q, want %q", lock, want)
	}
	base, err := plugin.CacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plugin.BuildPath(base, "nginx", "0.1.0", plugin.Platform(), sum)); err != nil || !strings.HasPrefix(base, cache) {
		t.Fatalf("the build is not in the cache at %s: %v", base, err)
	}
	mirror := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, plugin.LockFile), []byte("csv 0.1.0 "+plugin.Platform()+" sha256:"+sum+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(SourceEnv, "file://"+filepath.ToSlash(mirror))
	errs.Reset()
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root}, &out, &errs); code != ExitUsage || !strings.Contains(errs.String(), filepath.Join(mirror, "errata-ext-csv", "v0.1.0", "errata-ext-csv_checksums.txt")) {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	t.Setenv(SourceEnv, "http://m.example")
	errs.Reset()
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root}, &out, &errs); code != ExitUsage || !strings.Contains(errs.String(), SourceEnv+` "http://m.example" is no https URL`) {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
}

// A live and an applied check run when the plugin they name is installed
// and provides read and predict, and a live check whose plugin provides
// render alone is skipped with a gap naming what it provides; the run
// sees the installed plugins through errata.lock. Planted break: check
// building the engine with no providers, as before #138, which skipped
// all three.
func TestAnInstalledProviderMakesItsScopeReachable(t *testing.T) {
	bin := t.TempDir()
	kube, _ := fakePlugin(t, bin, "kube")
	renderer, _ := fakePlugin(t, bin, "renderer")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	var out, errs bytes.Buffer
	for _, path := range []string{kube, renderer} {
		if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", path}, &out, &errs); code != ExitOK {
			t.Fatalf("install %s: exit %d: %s", path, code, errs.String())
		}
	}
	for _, want := range []string{
		"errata-ext-kube 0.1.0 provides render, read, predict; its read and predict get FAKE_KUBE, FAKE_ABSENT from errata's environment, as errata.lock now records\n",
		"errata-ext-renderer 0.1.0 provides render\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the install does not say %q:\n%s", want, out.String())
		}
	}
	if lock, err := os.ReadFile(filepath.Join(root, "errata.lock")); err != nil || !strings.Contains(string(lock), " source=file env=FAKE_KUBE,FAKE_ABSENT\n") {
		t.Errorf("the lock does not record kube's env: %s, %v", lock, err)
	}
	config := filepath.Join(root, "errata.yaml")
	if err := os.WriteFile(config, []byte(`checks:
  - {id: live, reason: r, scope: live, provider: kube, run: ['true']}
  - {id: applied, reason: r, scope: applied, provider: kube, run: ['true']}
  - {id: rendered, reason: r, scope: live, provider: renderer, run: ['true']}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := Execute(t.Context(), []string{"check", "--root", root, "--config", config}, &out, &errs); code != ExitOK {
		t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
	}
	for _, want := range []string{
		"Coverage: ran 2, skipped 1.",
		"skipped rendered (live): no installed plugin provides read: errata-ext-renderer 0.1.0 provides render\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the run does not say %q:\n%s", want, out.String())
		}
	}
}

// An install that pins a provider again says which variables its read and
// predict get that its last pin did not record. Planted break: newNames
// comparing with the new pin, which named none.
func TestAnUpgradeNamesTheVariablesItAdds(t *testing.T) {
	kube, _ := fakePlugin(t, t.TempDir(), "kube")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	old := "kube 0.0.1 " + plugin.Platform() + " sha256:" + strings.Repeat("a", 64) + " source=file env=FAKE_KUBE\n"
	if err := os.WriteFile(filepath.Join(root, "errata.lock"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", kube}, &out, &errs); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if want := "as errata.lock now records; new since its last pin: FAKE_ABSENT\n"; !strings.Contains(out.String(), want) {
		t.Errorf("the install does not say %q:\n%s", want, out.String())
	}
}

// A rendered entry hands its files to the provider plugin it names, and
// reads a path in the objects that come back, each at its source file: the
// rule holds when the rendered replicas agree with want.yaml and fails
// naming the template when they do not. One whose plugin is not installed
// makes its rule unknown, saying how to install it. Planted breaks: config
// leaving the rendered key to the check's decode, which refused it as an
// unknown kind; the provider looked up by the check's provider: key.
func TestARenderedEntryRendersThroughItsPlugin(t *testing.T) {
	bin := t.TempDir()
	renderer, _ := fakePlugin(t, bin, "renderer")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", renderer}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	files := map[string]string{
		"c/api.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec: {replicas: 3}\n",
		"want.yaml":  "replicas: 3\n",
		"errata.yaml": `checks:
  - id: replicas
    reason: r
    scope: repo
    extract:
      rendered: {rendered: {provider: renderer, dir: c, files: ["c/**"], settings: {release: api}, object: {kind: Deployment}, path: spec.replicas}}
      want: {yaml: {file: want.yaml, path: replicas}}
    agree: [rendered, want]
  - id: missing
    reason: r
    scope: repo
    extract:
      rendered: {rendered: {provider: nope, dir: c, files: ["c/**"], object: {kind: Deployment}, path: spec.replicas}}
      want: {yaml: {file: want.yaml, path: replicas}}
    agree: [rendered, want]
`,
	}
	run := func() (int, string) {
		for name, text := range files {
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
			git := exec.CommandContext(t.Context(), "git", args...)
			git.Dir = root
			git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
			if b, err := git.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, b)
			}
		}
		var out bytes.Buffer
		code := Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
		return code, out.String()
	}
	code, got := run()
	if code != ExitErrata || !strings.Contains(got, "said: extractor \"rendered\": rendered: errata-ext-nope is not installed; install it with errata plugin install nope") || !strings.Contains(got, "0 errata, 1 unknown. Coverage: ran 2, skipped 0.") {
		t.Fatalf("exit %d, want 1 with missing unknown and replicas holding:\n%s", code, got)
	}
	files["want.yaml"] = "replicas: 4\n"
	code, got = run()
	if code != ExitErrata || !strings.Contains(got, `"3" at c/api.yaml (rendered)`) {
		t.Fatalf("exit %d, want 1 naming the 3 at c/api.yaml:\n%s", code, got)
	}
}

// A live entry reads its objects through the provider plugin it names, a
// gap in the read skips its rule, and a live entry in a repo rule does not
// load. Planted breaks: config leaving the live key to the check's decode,
// which refused it as an unknown kind; scopeErrors not called.
func TestALiveEntryReadsThroughItsPlugin(t *testing.T) {
	kube, _ := fakePlugin(t, t.TempDir(), "kubernetes")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", kube}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	rule := func(id, scope, kind string) string {
		return "  - id: " + id + "\n    reason: r\n    scope: " + scope + "\n    provider: kubernetes\n    extract:\n" +
			"      running: {live: {provider: kubernetes, object: {kind: " + kind + ", namespace: prod, name: api}, path: spec.replicas}}\n" +
			"      want: {yaml: {file: want.yaml, path: replicas}}\n    agree: [running, want]\n"
	}
	run := func(config string) (int, string) {
		for name, text := range map[string]string{"want.yaml": "replicas: 3\n", "errata.yaml": "checks:\n" + config} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var out bytes.Buffer
		code := Execute(t.Context(), []string{"check", "--root", root, "--config", filepath.Join(root, "errata.yaml")}, &out, &out)
		return code, out.String()
	}
	code, got := run(rule("running", "live", "Deployment") + rule("unreached", "live", "Gap"))
	if code != ExitOK || !strings.Contains(got, "Coverage: ran 1, skipped 1.") || !strings.Contains(got, "skipped unreached (live): plugin errata-ext-kubernetes 0.1.0 says \"no cluster here\"") {
		t.Fatalf("exit %d, want 0 with running holding and unreached skipped:\n%s", code, got)
	}
	code, got = run(strings.Replace(rule("repo", "repo", "Deployment"), "    provider: kubernetes\n", "", 1))
	if code != ExitUsage || !strings.Contains(got, `extractor "running" reads a live system, so the rule's scope is live, not repo`) {
		t.Fatalf("exit %d, want a refusal of the live entry in a repo rule:\n%s", code, got)
	}
}

// A live entry of a provider other than kubernetes sends the plugin its
// own object and reads the reply's file with the reader read names, the
// value at the reply's path; a kubernetes selector under it does not
// load, and names the form to write, and neither does an entry whose
// provider speaks protocol 2, which no spec request can ask. Planted
// breaks: config converting the entry against live.Spec as declared, so
// read's ini key written 5 reached its decode as a number; Build sending
// every provider's entry to the kubernetes form; a protocol 2 provider's
// entry taken unasked.
func TestALiveEntryOfAHostReadsTheReplyWithItsReader(t *testing.T) {
	metal, _ := fakePlugin(t, t.TempDir(), "metal4")
	old, _ := fakePlugin(t, t.TempDir(), "baremetal")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	for _, path := range []string{metal, old} {
		var out, errs bytes.Buffer
		if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", path}, &out, &errs); code != ExitOK {
			t.Fatalf("install %s: exit %d: %s", path, code, errs.String())
		}
	}
	run := func(provider, entry, want string) (int, string) {
		config := "checks:\n  - id: host\n    reason: r\n    scope: live\n    provider: " + provider + "\n    extract:\n" +
			"      running: {live: {provider: " + provider + ", " + entry + "}}\n" +
			"      want: {yaml: {file: want.yaml, path: host}}\n    agree: [running, want]\n"
		for name, text := range map[string]string{"want.yaml": "host: " + want + "\n", "errata.yaml": config} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var out bytes.Buffer
		code := Execute(t.Context(), []string{"check", "--root", root, "--config", filepath.Join(root, "errata.yaml")}, &out, &out)
		return code, out.String()
	}
	const entry = "object: {host: nas1, file: /etc/modprobe.d/x.conf}, read: {ini: {key: host}}"
	if code, got := run("metal4", entry, "nas1"); code != ExitOK || !strings.Contains(got, "Coverage: ran 1, skipped 0.") {
		t.Fatalf("exit %d, want 0 with host holding:\n%s", code, got)
	}
	if code, got := run("metal4", entry, "nas2"); code != ExitErrata || !strings.Contains(got, `"nas1" at etc/modprobe.d/x.conf:2`) {
		t.Fatalf("exit %d, want 1 naming nas1 at the reply's file:\n%s", code, got)
	}
	if code, got := run("metal4", "object: {host: nas1, file: x.conf}, read: {ini: {key: 5}}", "nas1"); code != ExitErrata || !strings.Contains(got, `said: extractor "running" found no value`) {
		t.Fatalf("exit %d, want read's key 5 loaded as the string 5, which the reply's file does not hold:\n%s", code, got)
	}
	if code, got := run("metal4", "object: {kind: Pod}, path: spec.replicas", "nas1"); code != ExitUsage || !strings.Contains(got, "live: only a kubernetes object takes path; for provider metal4 write object") {
		t.Fatalf("exit %d, want the kubernetes selector refused:\n%s", code, got)
	}
	if code, got := run("baremetal", entry, "nas1"); code != ExitUsage || !strings.Contains(got, "plugin errata-ext-baremetal 0.1.0 speaks protocol 2, and a live entry reads a provider's own object only through protocol 4") {
		t.Fatalf("exit %d, want the protocol 2 provider refused at load:\n%s", code, got)
	}
}

// A run reads what a protocol 3 plugin's search matches by names made from
// the entry's file: errata check with the fake installed sends the
// project's .user file in another case and the .props in its OBJ
// directory, and the rule reports the values the plugin found in them.
// Planted break: the extractor's walks taking no patterns, which sent the
// project alone.
func TestARunSendsWhatAPatternMadeFromTheFileMatches(t *testing.T) {
	path, _ := fakePlugin(t, t.TempDir(), "searcher")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", path}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	for name, text := range map[string]string{
		"src/App/App.csproj":                   "p\n",
		"src/App/app.CSPROJ.user":              "u\n",
		"src/App/OBJ/App.csproj.nuget.g.props": "n\n",
		"src/App/Other.csproj.user":            "o\n",
		"pin.yaml":                             "v: x\n",
		"errata.yaml": `checks:
  - id: imports
    reason: r
    scope: repo
    extract:
      found: {searcher: {file: src/App/App.csproj, word: w, mode: search, tags: {patterns: "{file}.user,obj/{file}.*.props", fold: "1"}}}
      pin: {yaml: {file: pin.yaml, path: v}}
    agree: [found, pin]
`,
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	if code := Execute(t.Context(), []string{"check", "--root", root, "--config", filepath.Join(root, "errata.yaml")}, &out, &errs); code != ExitErrata {
		t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
	}
	want := `"src/App/App.csproj=p\n" at src/App/App.csproj (found)
          "src/App/app.CSPROJ.user=u\n" at src/App/App.csproj (found)
          "src/App/OBJ/App.csproj.nuget.g.props=n\n" at src/App/App.csproj (found)
          "x" at pin.yaml:1 (pin)
`
	if !strings.Contains(out.String(), want) {
		t.Errorf("the run does not report the matched files' values:\n%s", out.String())
	}
}

// A run reads what a protocol 8 plugin's search finds below a directory
// and which of its dir names are directories: errata check with the fake
// installed sends each file below group_vars, at any depth and sorted by
// its path, and names m/cue.mod, a directory with no module.cue, in the
// request's dirs, and the rule reports what the plugin found. Planted
// breaks: the extractor's walks taking no dir names, which reported no
// directory; compile never making a pattern deep, which refused the
// directory group_vars/web.
func TestARunSendsWhatAProtocol8SearchFinds(t *testing.T) {
	path, _ := fakePlugin(t, t.TempDir(), "delver")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", path}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	for name, text := range map[string]string{
		"m/x.cue":                  "x\n",
		"m/cue.mod/gen/lib.cue":    "g\n",
		"group_vars/all.yml":       "a\n",
		"group_vars/web/sub/b.yml": "b\n",
		"group_vars/web/a.yml":     "w\n",
		"pin.yaml":                 "v: x\n",
		"errata.yaml": `checks:
  - id: layout
    reason: r
    scope: repo
    extract:
      found: {delver: {file: m/x.cue, word: w, mode: search, tags: {up: "1", dirs: cue.mod, patterns: "group_vars/**"}}}
      pin: {yaml: {file: pin.yaml, path: v}}
    agree: [found, pin]
`,
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	if code := Execute(t.Context(), []string{"check", "--root", root, "--config", filepath.Join(root, "errata.yaml")}, &out, &errs); code != ExitErrata {
		t.Fatalf("exit %d: %s%s", code, out.String(), errs.String())
	}
	want := `"m/x.cue=x\n" at m/x.cue (found)
          "group_vars/all.yml=a\n" at m/x.cue (found)
          "group_vars/web/a.yml=w\n" at m/x.cue (found)
          "group_vars/web/sub/b.yml=b\n" at m/x.cue (found)
          "a dir: m/cue.mod" at m/x.cue (found)
          "x" at pin.yaml:1 (pin)
`
	if !strings.Contains(out.String(), want) {
		t.Errorf("the run does not report what the search found:\n%s", out.String())
	}
}

// A provider of protocol 4 is asked at load whether it reads each live
// entry's own object: its refusal is a config error, exit 2, naming the
// plugin, the object and the reader; a reply that breaks the protocol
// leaves the rule unknown, never run as if the plugin had taken it; and
// an object it takes reads as before. Planted breaks: readPlugins not
// sending the spec requests, so every entry ran unchecked; a failed
// request read as the entry taken.
func TestAProviderOfProtocol4RefusesAnObjectAtLoad(t *testing.T) {
	bare, _ := fakePlugin(t, t.TempDir(), "metal4")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", bare}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	run := func(object string) (int, string) {
		config := "checks:\n  - id: host\n    reason: r\n    scope: live\n    provider: metal4\n    extract:\n" +
			"      running: {live: {provider: metal4, object: " + object + ", read: {ini: {key: host}}}}\n" +
			"    assert: running == ['nas1']\n"
		if err := os.WriteFile(filepath.Join(root, "errata.yaml"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		code := Execute(t.Context(), []string{"check", "--root", root, "--config", filepath.Join(root, "errata.yaml")}, &out, &out)
		return code, out.String()
	}
	if code, got := run("{host: nas1, file: /etc/x}"); code != ExitOK || !strings.Contains(got, "Coverage: ran 1, skipped 0.") {
		t.Fatalf("an object the plugin takes: exit %d:\n%s", code, got)
	}
	if code, got := run("{host: nas1, file: /etc/x, refuse: no such key}"); code != ExitUsage || !strings.Contains(got, `plugin errata-ext-metal4 0.1.0 refuses the object {"host":"nas1","file":"/etc/x","refuse":"no such key"} under read: ini: "no such key under ini"`) {
		t.Fatalf("an object the plugin refuses: exit %d, want 2:\n%s", code, got)
	}
	if code, got := run(`{host: nas1, file: /etc/x, spec: '{"specs":[{}]}'}`); code == ExitOK || code == ExitUsage || !strings.Contains(got, "plugin errata-ext-metal4 0.1.0 replied to spec with a reply errata refuses: a spec result holds exactly one of root and error") {
		t.Fatalf("a reply that breaks the protocol: exit %d, want the rule unknown:\n%s", code, got)
	}
}

// errata plugin sudo records in errata.lock the paths the config at
// <root>/errata.yaml reads as root, says each, and once the lock records
// them says it agrees and writes nothing; --check then passes, and over
// another config, given with --config, fails naming each difference in
// either direction and writes nothing. A config errata cannot load, here
// one whose plugin the lock does not pin, exits 2 naming the plugin and
// leaves the lock as it was. Planted breaks: recordSudo going on
// past an error of rootReads, ReadLock or RecordSudo, or saying nothing
// when WriteLock wrote the lock; the record taken as agreeing when it
// changed the lock; checkSudo going on past an error of CheckSudo, taking
// a difference as agreement, or exiting 0 after naming one; rootReads
// reading no default config when none is named, or going on past
// config.RootReads' error.
func TestPluginSudoRecordsAndChecksTheConfigsRootReads(t *testing.T) {
	metal, _ := fakePlugin(t, t.TempDir(), "metal4")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	sudo := func(args ...string) (int, string) {
		var out bytes.Buffer
		code := Execute(t.Context(), append([]string{"plugin", "sudo", "--root", root}, args...), &out, &out)
		return code, out.String()
	}
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", metal}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	rule := func(path string) string {
		return "checks:\n  - id: host\n    reason: r\n    scope: live\n    provider: metal4\n    extract:\n" +
			"      a: {live: {provider: metal4, object: {host: a, file: /etc/x, root: [" + path + "]}, read: {ini: {key: k}}}}\n" +
			"      b: {live: {provider: metal4, object: {host: b, file: /etc/y}, read: {ini: {key: k}}}}\n    agree: [a, b]\n"
	}
	other, ghost := filepath.Join(root, "other.yaml"), filepath.Join(root, "ghost.yaml")
	for name, text := range map[string]string{config.DefaultFile: rule("/etc/shadow"), "other.yaml": rule("/etc/gshadow"), "ghost.yaml": strings.ReplaceAll(rule("/etc/shadow"), "metal4", "ghost")} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lockPath := filepath.Join(root, plugin.LockFile)
	lock := func() string {
		data, err := os.ReadFile(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	pin := lock()
	const agrees = "errata.lock records every path the configs read as root, and no other\n"
	if code, got := sudo(); code != ExitOK || got != "errata-ext-metal4 reads /etc/shadow as root: recorded\n" || lock() != pin+"metal4 sudo /etc/shadow\n" {
		t.Fatalf("errata plugin sudo: exit %d:\n%s\nthe lock:\n%s", code, got, lock())
	}
	recorded := lock()
	for _, args := range [][]string{nil, {"--check"}} {
		if code, got := sudo(args...); code != ExitOK || got != agrees || lock() != recorded {
			t.Errorf("errata plugin sudo %q over a lock that records the config: exit %d:\n%s", args, code, got)
		}
	}
	const drift = "errata-ext-metal4 reads /etc/gshadow as root, and errata.lock does not record it\n" +
		"errata.lock records /etc/shadow for errata-ext-metal4, and no entry reads it as root\n" +
		"errata plugin sudo records the configs' paths; commit the lock it writes\n"
	if code, got := sudo("--check", "--config", other); code != ExitErrata || got != drift || lock() != recorded {
		t.Errorf("--check over another config: exit %d, want 1:\n%s", code, got)
	}
	for _, args := range [][]string{{"--config", ghost}, {"--check", "--config", ghost}} {
		if code, got := sudo(args...); code != ExitUsage || !strings.HasPrefix(got, "errata: ") || !strings.Contains(got, "plugin errata-ext-ghost cannot say which paths its reads read as root") || lock() != recorded {
			t.Errorf("errata plugin sudo %q over a config that does not load: exit %d, want 2:\n%s", args, code, got)
		}
	}
}
