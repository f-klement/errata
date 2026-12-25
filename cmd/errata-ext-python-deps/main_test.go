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
var plug = &plugintest.Plugin{Name: "python-deps", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: every manifest and lock of the repository, the
// ones python-deps reads and the requirements file dependency reads, takes
// the numpy the locks resolved.
const config = `checks:
  - id: numpy
    reason: every manifest takes the numpy the locks resolved
    scope: repo
    extract:
      pinned: {python-deps: {name: NumPy, files: [environment.yml, Pipfile, Pipfile.lock, pixi.toml, pixi.lock, pdm.lock, setup.cfg]}}
      required: {dependency: {name: numpy, files: [requirements.txt]}}
    agree: [pinned, required]
    compare: semver
    syntax: pep440
`

// manifests are the files of the rule, each taking numpy 1.26.4.
var manifests = map[string]string{
	"environment.yml":  "name: app\nchannels: [conda-forge]\ndependencies:\n  - python=3.12\n  - conda-forge::numpy=1.26\n  - pip:\n      - numpy>=1.26\n",
	"Pipfile":          "[packages]\nnumpy = \"~=1.26\"\n",
	"Pipfile.lock":     "{\n  \"_meta\": {\"pipfile-spec\": 6},\n  \"default\": {\n    \"numpy\": {\n      \"version\": \"==1.26.4\"\n    }\n  },\n  \"develop\": {}\n}\n",
	"pixi.toml":        "[workspace]\nname = \"app\"\n\n[dependencies]\nnumpy = \">=1.26,<2\"\n",
	"pixi.lock":        "version: 6\npackages:\n- conda: https://conda.anaconda.org/conda-forge/linux-64/numpy-1.26.4-py312h8753938_0.conda\n  sha256: 00\n",
	"pdm.lock":         "[metadata]\nlock_version = \"4.5.0\"\n\n[[package]]\nname = \"numpy\"\nversion = \"1.26.4\"\n",
	"setup.cfg":        "[options]\ninstall_requires =\n    requests\n    numpy>=1.26\n",
	"requirements.txt": "numpy==1.26.4\n",
}

// with is manifests with the files given replacing theirs.
func with(files map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range manifests {
		out[name] = text
	}
	for name, text := range files {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository, and
// the rule holds while every file takes numpy 1.26.4, and fails naming the
// file and line of a lock that resolved another. Planted break: read
// dropping the values it found.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, with(nil))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for file, line := range map[string]string{"pdm.lock": "pdm.lock:6", "pixi.lock": "pixi.lock:3", "Pipfile.lock": "Pipfile.lock:5"} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: strings.Replace(manifests[file], "1.26.4", "1.25.2", 1)})))
		if code != cli.ExitErrata || !strings.Contains(out, line) || !strings.Contains(out, "1.25.2") {
			t.Errorf("%s: exit %d, want 1 naming %s and 1.25.2:\n%s", file, code, line, out)
		}
	}
}

// A file the kind does not read, a lock of a layout it does not know and
// a value it cannot vouch for each make the rule unknown, naming the file.
// Planted break: readPipfileLock passing over pipfile-spec, which read the
// lock and held the rule.
func TestWhatTheKindCannotReadMakesTheRuleUnknown(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"another file":   {map[string]string{"errata.yaml": strings.Replace(config, "setup.cfg]", "setup.cfg, poetry.lock]", 1), "poetry.lock": "[[package]]\n"}, "poetry.lock: python-deps reads"},
		"a lock layout":  {map[string]string{"Pipfile.lock": strings.Replace(manifests["Pipfile.lock"], "6}", "7}", 1)}, "Pipfile.lock: line 2: _meta.pipfile-spec is \\\"7\\\""},
		"a build string": {map[string]string{"environment.yml": strings.Replace(manifests["environment.yml"], "numpy=1.26\n", "numpy=1.26=py312_0\n", 1)}, "not literal"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(c.files)))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming %q:\n%s", name, code, c.want, out)
		}
	}
}

// A path outside the repository is refused: a files entry with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing a
// path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := strings.Replace(config, "files: [environment.yml,", "files: [../environment.yml,", 1)
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"errata.yaml": outside})))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	away := filepath.Join(t.TempDir(), "pdm.lock")
	plugintest.Write(t, away, manifests["pdm.lock"], 0o644)
	files := with(nil)
	delete(files, "pdm.lock")
	root := plug.Repo(t, files)
	if err := os.Symlink(away, filepath.Join(root, "pdm.lock")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
