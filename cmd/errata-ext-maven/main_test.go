package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags.
var bin []byte

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-maven-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-maven")
	ldflags := "-X github.com/f-klement/errata/internal/ext/maven.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-maven: %v\n%s", err, out)
		os.Exit(1)
	}
	bin, err = os.ReadFile(path)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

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

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "maven", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "maven "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	if _, ok := files["errata.yaml"]; !ok {
		write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	}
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

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the effective version: it holds
// when the lock names the version the parent's property sets, and fails
// naming the property's file and line when it does not. Planted break:
// Version left at its default, which the lock's 0.1.0 refused.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"pom.xml": parentPOM, "service/pom.xml": servicePOM, "lock.yaml": "guava: 33.0-jre\n"}
	code, out := check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["lock.yaml"] = "guava: 32.1.3-jre\n"
	code, out = check(t, repo(t, files))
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
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "pom.xml": parentPOM, "service/pom.xml": servicePOM, "lock.yaml": "guava: 33.0-jre\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "the parent g:root:1.0, at pom.xml, is not among the files errata was sent") {
		t.Fatalf("exit %d, want 1 with the rule unknown, naming g:root:1.0:\n%s", code, out)
	}
}
