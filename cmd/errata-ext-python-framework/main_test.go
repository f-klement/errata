package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "python-framework", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: Django's split settings, a Flask config class
// and a pydantic settings class all turn debug off, as the deploy does;
// and the Celery config serializes tasks as the deploy names.
const config = `checks:
  - id: debug
    reason: no framework runs in debug in production
    scope: repo
    extract:
      django: {python-framework: {files: [proj/settings/production.py, proj/settings/base.py], context: [proj/settings/base.py], framework: django, path: DEBUG}}
      flask: {python-framework: {file: web/config.py, framework: flask, class: ProductionConfig, path: DEBUG}}
      api: {python-framework: {file: api/settings.py, framework: pydantic, class: Settings, path: debug}}
      deploy: {yaml: {file: deploy.yaml, path: debug}}
    normalize: [lower]
    skip_not_literal: [api]
    agree: [django, flask, api, deploy]
  - id: serializer
    reason: workers and producers agree on the task format
    scope: repo
    extract:
      celery: {python-framework: {file: celeryconfig.py, framework: celery, path: task_serializer}}
      deploy: {yaml: {file: deploy.yaml, path: serializer}}
    agree: [celery, deploy]
`

// project is a repository whose frameworks all agree with the deploy.
var project = map[string]string{
	"proj/settings/__init__.py":   "",
	"proj/settings/base.py":       "import os\n\nDEBUG = True\nALLOWED_HOSTS = []\n",
	"proj/settings/production.py": "from .base import *\n\nDEBUG = False\n",
	"web/config.py":               "class Config:\n    DEBUG = True\n\n\nclass ProductionConfig(Config):\n    DEBUG = False\n",
	"api/settings.py":             "from pydantic_settings import BaseSettings\n\n\nclass Settings(BaseSettings):\n    debug: bool = False\n",
	"celeryconfig.py":             "broker_url = 'redis://localhost'\ntask_serializer = 'json'\n",
	"deploy.yaml":                 "debug: false\nserializer: json\n",
}

// with is project with the files given replacing theirs.
func with(files map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range project {
		out[name] = text
	}
	for name, text := range files {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository, and
// the rules hold while every framework turns debug off and the Celery
// config names the deploy's serializer, and fail naming the file and line
// of the one that does not. Planted break: flask reading only the last
// class of the order, which gave DEBUG no value.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, with(nil))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for file, c := range map[string][3]string{
		"proj/settings/production.py": {"DEBUG = False", "DEBUG = True", "proj/settings/production.py:3"},
		"web/config.py":               {"DEBUG = False", "DEBUG = True", "web/config.py:6"},
		"celeryconfig.py":             {"'json'", "'pickle'", "celeryconfig.py:2"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: strings.Replace(project[file], c[0], c[1], 1)})))
		if code != cli.ExitErrata || !strings.Contains(out, c[2]) {
			t.Errorf("%s: exit %d, want 1 naming %s:\n%s", file, code, c[2], out)
		}
	}
}

// A setting the module computes is never compared as text: the rule is
// unknown, and a value read from the environment names its variable.
// Planted break: resolved replacing an environment read by its default
// alone, which passed the rule while the environment could turn debug on.
func TestAComputedSettingMakesTheRuleUnknown(t *testing.T) {
	for file, c := range map[string][2]string{
		"proj/settings/production.py": {"from .base import *\n\nDEBUG = os.environ.get('DEBUG', 'False') == 'True'\n", "unknown"},
		"web/config.py":               {"import os\n\n\nclass ProductionConfig:\n    DEBUG = os.getenv('FLASK_DEBUG', False)\n", "FLASK_DEBUG"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: c[0]})))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, c[1]) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming %q:\n%s", file, code, c[1], out)
		}
	}
}

// A star import of a module the entry does not send makes the rule
// unknown, naming the import's file and line, and a path outside the
// repository is refused. Planted break: findStars passing over a star
// import, which read production.py alone and passed the rule.
func TestAModuleTheEntryDoesNotSendMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"proj/settings/production.py": "from .local import *\n\nDEBUG = False\n"})))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "proj/settings/production.py:1") {
		t.Errorf("exit %d, want 1 with the rule unknown naming proj/settings/production.py:1:\n%s", code, out)
	}
	outside := strings.Replace(config, "{file: celeryconfig.py,", "{file: ../celeryconfig.py,", 1)
	code, out = plug.Check(t, plug.Repo(t, with(map[string]string{"errata.yaml": outside})))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Errorf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
}
