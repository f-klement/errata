package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "gradle", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the Guava an app's Kotlin build script declares,
// through the root's version catalog, is the version the documentation
// names.
const config = `checks:
  - id: guava
    reason: the app builds against the Guava the docs name
    scope: repo
    extract:
      build:
        gradle:
          file: app/build.gradle.kts
          path: dependencies.implementation
          where: {group: com.google.guava}
      doc: {yaml: {file: versions.yaml, path: guava}}
    agree: [build, doc]
`

// errata runs the built plugin from the lock's pin in a repository, and
// the search sends the root's settings script and catalog, so the version
// the catalog holds reaches the check at the catalog's line. The rule
// holds when the docs agree, and fails naming that line when they do not.
// Planted breaks: Version left at its default, which the lock's 0.1.0
// refuses; describe declaring no searches, which leaves the catalog
// unsent and the value not literal, so the rule is unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{
		"settings.gradle.kts":       "include(\"app\")\n",
		"app/build.gradle.kts":      "dependencies {\n    implementation(libs.guava)\n}\n",
		"gradle/libs.versions.toml": "[versions]\nguava = \"33.0.0-jre\"\n\n[libraries]\nguava = { module = \"com.google.guava:guava\", version.ref = \"guava\" }\n",
		"versions.yaml":             "guava: 33.0.0-jre\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["versions.yaml"] = "guava: 32.1.0-jre\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "gradle/libs.versions.toml:2") {
		t.Fatalf("exit %d, want 1 naming gradle/libs.versions.toml:2:\n%s", code, out)
	}
}

// A version Gradle computes reaches the report as not literal, so the
// rule is unknown and names where the expression stands. Planted break:
// out.add dropping NotLiteral.
func TestAComputedVersionReachesTheReportAsNotLiteral(t *testing.T) {
	files := map[string]string{
		"settings.gradle.kts":  "include(\"app\")\n",
		"app/build.gradle.kts": "dependencies {\n    implementation(\"com.google.guava:guava:\" + guava())\n}\n",
		"versions.yaml":        "guava: 33.0.0-jre\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN guava") || !strings.Contains(out, "app/build.gradle.kts:2") {
		t.Fatalf("exit %d, want 1 with guava unknown at app/build.gradle.kts:2:\n%s", code, out)
	}
}
