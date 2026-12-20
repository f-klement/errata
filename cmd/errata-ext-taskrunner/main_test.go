package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "taskrunner"}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the version the justfile, the Taskfile's build
// task and build.ninja set is the one the lock file names.
const config = `checks:
  - id: version
    reason: every task runner builds the version the lock names
    scope: repo
    extract:
      just: {taskrunner: {file: justfile, format: just, var: version}}
      task: {taskrunner: {files: [Taskfile.yml, tasks/build.yml], context: [tasks/build.yml], format: task, var: VERSION, in: "build:image"}}
      ninja: {taskrunner: {files: [build.ninja, rules.ninja], context: [rules.ninja], format: ninja, var: version, in: out/app}}
      locked: {yaml: {file: lock.yaml, path: version}}
    agree: [just, task, ninja, locked]
`

// tasks are the files each task runner reads, setting version 1.2.3.
var tasks = map[string]string{
	"justfile":        "set dotenv-load\n\nversion := '1.2.3'\n\nbuild target='app':\n  echo {{version}}\n",
	"Taskfile.yml":    "version: '3'\nincludes:\n  build: ./tasks/build.yml\n",
	"tasks/build.yml": "version: '3'\ntasks:\n  image:\n    vars:\n      VERSION: 1.2.3\n    cmds:\n      - echo {{.VERSION}}\n",
	"build.ninja":     "version = 0.0.0\ninclude rules.ninja\nbuild out/app: cc main.c\n  version = 1.2.3\n",
	"rules.ninja":     "rule cc\n  command = cc -DVERSION=$version $in -o $out\n",
	"lock.yaml":       "version: 1.2.3\n",
}

// with is tasks with the files given replacing theirs.
func with(files map[string]string) map[string]string {
	out := map[string]string{"errata.yaml": config}
	for name, text := range tasks {
		out[name] = text
	}
	for name, text := range files {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository, and
// the rule holds while each task runner sets the version the lock names,
// and fails naming the file and line of the one that does not. Planted
// break: Version left at its default, which the lock's 0.1.0 refused.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, with(nil))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for file, line := range map[string]string{
		"justfile":        "justfile:3",
		"tasks/build.yml": "tasks/build.yml:5",
		"build.ninja":     "build.ninja:4",
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: strings.Replace(tasks[file], "1.2.3", "1.2.4", 1)})))
		if code != cli.ExitErrata || !strings.Contains(out, line) || !strings.Contains(out, "1.2.4") {
			t.Errorf("%s: exit %d, want 1 naming %s and 1.2.4:\n%s", file, code, line, out)
		}
	}
}

// A file the tool would not read makes the rule unknown, with the
// plugin's message naming the file and line, and so does an include the
// entry does not send and a value the tool computes. Planted break: a
// Taskfile with no version read as one, which passed the rule.
func TestAFileTheToolRefusesMakesTheRuleUnknown(t *testing.T) {
	for file, c := range map[string][2]string{
		"justfile":        {"version := '1.2.3\n", "justfile:1: just refuses the file"},
		"tasks/build.yml": {strings.Replace(tasks["tasks/build.yml"], "version: '3'\n", "", 1), "tasks/build.yml: the Taskfile has no version"},
		"build.ninja":     {strings.Replace(tasks["build.ninja"], "include rules.ninja", "include more.ninja", 1), "build.ninja:2: it reads more.ninja, which the entry does not send"},
		"Taskfile.yml":    {"version: '3'\nincludes:\n  build: ./{{.DIR}}/build.yml\n", "is a template or a URL"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: c[0]})))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, c[1]) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming %q:\n%s", file, code, c[1], out)
		}
	}
	computed := strings.Replace(tasks["justfile"], "'1.2.3'", "env('VERSION', '1.2.3')", 1)
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"justfile": computed})))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") {
		t.Errorf("a computed version: exit %d, want 1 with the rule unknown:\n%s", code, out)
	}
}

// An import outside the repository is refused, and the plugin is never
// sent a file outside it: a file named with .. does not load, and an
// import with .. makes the rule unknown. Planted break: inside passing a
// path that climbs above the root.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := strings.Replace(config, "{file: justfile,", "{file: ../justfile,", 1)
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"errata.yaml": outside})))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, with(map[string]string{"justfile": "import '../../etc/x.just'\n" + tasks["justfile"]})))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("an import with ..: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
