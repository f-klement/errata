package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "maven", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the Guava the service builds with, which its
// POM inherits from the parent's dependencyManagement through a property,
// is the one the lock file names.
const config = `checks:
  - id: guava
    reason: the build and the lock name one Guava
    scope: repo
    extract:
      built: {maven: {files: [pom.xml, service/pom.xml], context: [pom.xml], path: "dependencies.dependency[artifactId=guava].version"}}
      locked: {yaml: {file: lock.yaml, path: guava}}
    agree: [built, locked]
`

const parentPOM = `<project>
  <groupId>g</groupId><artifactId>root</artifactId><version>1.0</version><packaging>pom</packaging>
  <properties>
    <guava.version>33.0-jre</guava.version>
  </properties>
  <dependencyManagement><dependencies>
    <dependency><groupId>com.google.guava</groupId><artifactId>guava</artifactId><version>${guava.version}</version></dependency>
  </dependencies></dependencyManagement>
</project>
`

const servicePOM = `<project>
  <parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version></parent>
  <artifactId>service</artifactId>
  <dependencies>
    <dependency><groupId>com.google.guava</groupId><artifactId>guava</artifactId></dependency>
  </dependencies>
</project>
`

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the effective version: it holds
// when the lock names the version the parent's property sets, and fails
// naming the property's file and line when it does not. Planted break:
// Version left at its default, which the lock's 0.1.0 refused.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"pom.xml": parentPOM, "service/pom.xml": servicePOM, "lock.yaml": "guava: 33.0-jre\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["lock.yaml"] = "guava: 32.1.3-jre\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "pom.xml:4") || !strings.Contains(out, "33.0-jre") {
		t.Fatalf("exit %d, want 1 naming pom.xml:4 and 33.0-jre:\n%s", code, out)
	}
}

// A parent the entry does not list is one Maven would fetch from a
// repository, so the rule is unknown, with the plugin's message naming the
// parent's coordinates. Planted break: a missing parent read as none,
// which left the dependency with no version.
func TestAParentNotListedMakesTheRuleUnknown(t *testing.T) {
	text := strings.Replace(config, "files: [pom.xml, service/pom.xml], context: [pom.xml]", "file: service/pom.xml", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "pom.xml": parentPOM, "service/pom.xml": servicePOM, "lock.yaml": "guava: 33.0-jre\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "the parent g:root:1.0, at pom.xml, is not among the files errata was sent") {
		t.Fatalf("exit %d, want 1 with the rule unknown, naming g:root:1.0:\n%s", code, out)
	}
}
