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
	dir, err := os.MkdirTemp("", "errata-ext-msbuild-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-msbuild")
	ldflags := "-X github.com/f-klement/errata/internal/ext/msbuild.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-msbuild: %v\n%s", err, out)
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

// config holds one rule: the version of Serilog the application's project
// asks for, which Directory.Packages.props manages centrally, is the one
// the deploy manifest pins.
const config = `checks:
  - id: serilog
    reason: the project builds with the Serilog the manifest pins
    scope: repo
    extract:
      project: {msbuild: {file: src/App/App.csproj, package: Serilog}}
      manifest: {yaml: {file: manifest.yaml, path: serilog}}
    agree: [project, manifest]
`

// appProject names an SDK, so MSBuild imports Directory.Build.props,
// Directory.Packages.props and Directory.Build.targets, which the
// plugin's searches have errata send.
const appProject = `<Project Sdk="Microsoft.NET.Sdk">
  <ItemGroup>
    <PackageReference Include="Serilog" />
  </ItemGroup>
</Project>
`

const buildProps = `<Project>
  <PropertyGroup>
    <ManagePackageVersionsCentrally>true</ManagePackageVersionsCentrally>
    <SerilogVersion>3.1.1</SerilogVersion>
  </PropertyGroup>
</Project>
`

const packagesProps = `<Project>
  <ItemGroup>
    <PackageVersion Include="Serilog" Version="$(SerilogVersion)" />
  </ItemGroup>
</Project>
`

// tree is the repository's files with the manifest pinning serilog.
func tree(serilog string) map[string]string {
	return map[string]string{
		"src/App/App.csproj":       appProject,
		"Directory.Build.props":    buildProps,
		"Directory.Packages.props": packagesProps,
		"Directory.Build.targets":  "<Project />\n",
		"manifest.yaml":            "serilog: " + serilog + "\n",
	}
}

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "msbuild", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "msbuild "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
// its host, and the rule's verdict follows the version: it holds when the
// central version, set through a property of Directory.Build.props, is the
// manifest's, and fails naming the PackageVersion's file and line when it
// is not. Planted breaks: Version left at its default, which the lock's
// 0.1.0 refused; central reading no Directory.Packages.props, which made
// the version not literal.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, tree("3.1.1")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, tree("4.0.0")))
	if code != cli.ExitErrata || !strings.Contains(out, "Directory.Packages.props:3") || !strings.Contains(out, "3.1.1") {
		t.Fatalf("exit %d, want 1 naming Directory.Packages.props:3 and 3.1.1:\n%s", code, out)
	}
}

// errata sends what the plugin's searches find, so a file MSBuild reads
// beside the project without its naming it decides the verdict though the
// entry names the project alone: an extension file under obj/ that sets
// the version's property, the project's .user file in another case, a
// Directory.Build.rsp above it, and an MSBuild.rsp beside it. Planted
// breaks: the extension patterns dropped, which held the rule; fold
// dropped, which held it on the .user file; up dropped, which held it on
// the response file above.
func TestErrataSendsWhatThePluginsSearchesFind(t *testing.T) {
	for _, c := range []struct {
		path, text, want string
	}{
		{"src/App/obj/App.csproj.nuget.g.props", "<Project>\n  <PropertyGroup>\n    <SerilogVersion>4.0.0</SerilogVersion>\n  </PropertyGroup>\n</Project>\n", "4.0.0"},
		{"src/App/app.CSPROJ.user", "<Project />\n", "UNKNOWN serilog"},
		{"Directory.Build.rsp", "-p:SerilogVersion=4.0.0\n", "UNKNOWN serilog"},
		{"src/App/MSBuild.rsp", "-p:SerilogVersion=4.0.0\n", "UNKNOWN serilog"},
	} {
		files := tree("3.1.1")
		files[c.path] = c.text
		if code, out := check(t, repo(t, files)); code != cli.ExitErrata || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want 1 with %q:\n%s", c.path, code, c.want, out)
		}
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: importFile passing
// over a file whose parse fails, which held the rule.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := tree("3.1.1")
	files["Directory.Build.props"] = "<Project>\n  <PropertyGroup>\n</Project>\n"
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "Directory.Build.props:3: ") {
		t.Fatalf("exit %d, want 1 with the rule unknown at Directory.Build.props:3:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "App.csproj")
	write(t, outside, appProject, 0o644)
	files := tree("3.1.1")
	files["errata.yaml"] = strings.Replace(config, "src/App/App.csproj", "../App.csproj", 1)
	code, out := check(t, repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	files = tree("3.1.1")
	delete(files, "src/App/App.csproj")
	root := repo(t, files)
	if err := os.MkdirAll(filepath.Join(root, "src", "App"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "src", "App", "App.csproj")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// The entry's imports field has errata send a file the project imports by
// its own Import: with eng/Versions.props, where Directory.Build.props
// imports it and it sets the version's property, the rule holds on the
// manifest's version and fails on another. Without the field, or with a
// list that leaves the file out, the import is one the plugin cannot read
// and the rule is unknown; an entry that leaves the repository does not
// load.
// Planted breaks: built declaring no search for imports, which made the
// first row unknown; importPath passing .., which loaded the entry.
func TestTheImportsFieldSendsAProjectsOwnImport(t *testing.T) {
	entry := "{file: src/App/App.csproj, package: Serilog}"
	for _, c := range []struct {
		imports, serilog string
		code             int
		want             string
	}{
		{", imports: [eng/*.props]", "3.1.1", cli.ExitOK, "0 errata, 0 unknown"},
		{", imports: [eng/Versions.props]", "4.0.0", cli.ExitErrata, "1 erratum, 0 unknown"},
		{"", "3.1.1", cli.ExitErrata, "returned 1 not literal value"},
		{", imports: [eng/Other.props]", "3.1.1", cli.ExitErrata, "returned 1 not literal value"},
		{", imports: [../eng/Versions.props]", "3.1.1", cli.ExitUsage, "is not names joined by / inside the repository"},
	} {
		files := tree(c.serilog)
		files["Directory.Build.props"] = "<Project>\n  <Import Project=\"eng/Versions.props\" />\n</Project>\n"
		files["eng/Versions.props"] = buildProps
		files["errata.yaml"] = strings.Replace(config, entry, strings.TrimSuffix(entry, "}")+c.imports+"}", 1)
		if code, out := check(t, repo(t, files)); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("imports %q, manifest %s: exit %d, want %d with %q:\n%s", c.imports, c.serilog, code, c.code, c.want, out)
		}
	}
}
