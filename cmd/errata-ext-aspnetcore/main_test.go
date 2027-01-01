package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "aspnetcore", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the log level the application runs with in
// Staging is the one the deploy manifest pins, and the database host the
// https profile starts it with is the manifest's too.
const config = `checks:
  - id: staging-log-level
    reason: Staging logs at the level the manifest pins
    scope: repo
    extract:
      app:
        aspnetcore: {file: src/App/appsettings.json, environment: Staging, key: "logging:loglevel:default"}
      manifest: {yaml: {file: manifest.yaml, path: level}}
    agree: [app, manifest]
  - id: dev-database
    reason: the https profile reaches the database the manifest names
    scope: repo
    extract:
      app:
        aspnetcore: {file: src/App/appsettings.json, profile: https, connection_string: Default, part: host}
      manifest: {yaml: {file: manifest.yaml, path: db}}
    agree: [app, manifest]
`

const appsettings = `{
  // the defaults
  "Logging": {"LogLevel": {"Default": "Information"}},
  "ConnectionStrings": {"Default": "Host=prod-db;Port=5432;Database=app"},
}
`

const launchSettings = `{
  "profiles": {
    "https": {
      "commandName": "Project",
      "applicationUrl": "https://localhost:7001",
      "environmentVariables": {
        "ASPNETCORE_ENVIRONMENT": "Development",
        "ConnectionStrings__Default": "Host=dev-db;Port=5432"
      }
    }
  }
}
`

// tree is the repository's files with the manifest pinning level and db.
func tree(level, db string) map[string]string {
	return map[string]string{
		"src/App/appsettings.json":               appsettings,
		"src/App/appsettings.Staging.json":       `{"Logging": {"LogLevel": {"Default": "Warning"}}}`,
		"src/App/appsettings.Development.json":   `{"Logging": {"LogLevel": {"Default": "Debug"}}}`,
		"src/App/Properties/launchSettings.json": launchSettings,
		"manifest.yaml":                          "level: " + level + "\ndb: " + db + "\n",
	}
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and its searches send the files beside the entry's
// appsettings.json: the Staging file, whose level holds over the
// defaults, and launchSettings.json, whose profile sets the connection
// string over appsettings.json. Both rules hold on the manifest's values
// and fail naming the file and line that set the value they read.
// Planted breaks: Version a constant, which -X cannot set, so the lock's
// 0.1.0 refused it; describe naming no search for the environment's file, which read
// Information; the profile's variables laid below appsettings.json, which
// read prod-db.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, tree("Warning", "dev-db")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, tree("Information", "prod-db")))
	if code != cli.ExitErrata || !strings.Contains(out, `"Warning" at src/App/appsettings.Staging.json:1`) ||
		!strings.Contains(out, `"dev-db" at src/App/Properties/launchSettings.json:8`) {
		t.Fatalf("exit %d, want 1 naming the Staging file's line 1 and the profile's line 8:\n%s", code, out)
	}
}

// A file ASP.NET Core refuses makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: readSettings passing
// over a file whose parse fails, which held the rule.
func TestAFileASPNETCoreRefusesMakesTheRuleUnknown(t *testing.T) {
	files := tree("Warning", "dev-db")
	files["src/App/appsettings.Staging.json"] = "{\n  \"Logging\": {\"LogLevel\": {\"Default\": \"Warning\",,}}\n}\n"
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "src/App/appsettings.Staging.json:2: ") {
		t.Fatalf("exit %d, want 1 with the rule unknown at appsettings.Staging.json:2:\n%s", code, out)
	}
}
