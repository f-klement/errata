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
var plug = &plugintest.Plugin{Name: "msbuild", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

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

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the version: it holds when the
// central version, set through a property of Directory.Build.props, is the
// manifest's, and fails naming the PackageVersion's file and line when it
// is not. Planted breaks: Version left at its default, which the lock's
// 0.1.0 refused; central reading no Directory.Packages.props, which made
// the version not literal.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, tree("3.1.1")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, tree("4.0.0")))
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
		if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitErrata || !strings.Contains(out, c.want) {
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
	code, out := plug.Check(t, plug.Repo(t, files))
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
	plugintest.Write(t, outside, appProject, 0o644)
	files := tree("3.1.1")
	files["errata.yaml"] = strings.Replace(config, "src/App/App.csproj", "../App.csproj", 1)
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	files = tree("3.1.1")
	delete(files, "src/App/App.csproj")
	root := plug.Repo(t, files)
	if err := os.MkdirAll(filepath.Join(root, "src", "App"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "src", "App", "App.csproj")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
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
		if code, out := plug.Check(t, plug.Repo(t, files)); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("imports %q, manifest %s: exit %d, want %d with %q:\n%s", c.imports, c.serilog, code, c.code, c.want, out)
		}
	}
}
