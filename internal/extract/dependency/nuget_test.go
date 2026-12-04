package dependency

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// A project, Directory.Packages.props and the Directory.Build files give
// each package item's Version and VersionOverride, as an attribute or an
// element, ids in any case, at the line the value starts on, as NuGet
// reads the range. Planted breaks: the element's Version passed over;
// attrLine giving the start tag's line; the id compared exactly.
func TestDependencyReadsMSBuild(t *testing.T) {
	run(t, []readCase{
		{"a csproj", "Serilog", "src/App.csproj", "<Project Sdk=\"Microsoft.NET.Sdk\">\n  <ItemGroup>\n    <PackageReference Include=\"serilog\" Version=\"3.1.1\" />\n    <PackageReference Include=\"Other\" Version=\"1.0\" />\n    <PackageReference\n      Include=\"Serilog\"\n      VersionOverride=\"[3.0,4.0)\" />\n  </ItemGroup>\n</Project>\n",
			">=3.1.1@src/App.csproj:3 [MSBuild PackageReference (range)]; >=3.0 <4.0@src/App.csproj:7 [MSBuild PackageReference (range)]"},
		{"an element", "A", "a.fsproj", "<Project>\n<ItemGroup>\n<PackageReference Include=\"A\">\n  <Version>[1.2.3]</Version>\n</PackageReference>\n</ItemGroup>\n</Project>",
			"==1.2.3@a.fsproj:4 [MSBuild PackageReference (range)]"},
		{"central versions", "A", "Directory.Packages.props", "<Project>\n<ItemGroup>\n<PackageVersion Include=\"A\" Version=\"(1.0,)\" />\n<GlobalPackageReference Include=\"A\" Version=\"(,2.0]\" />\n</ItemGroup>\n</Project>",
			">1.0@Directory.Packages.props:3 [MSBuild PackageVersion (range)]; <=2.0@Directory.Packages.props:4 [MSBuild GlobalPackageReference (range)]"},
		{"a name inside a value", "A", "Directory.Build.targets", "<Project>\n<ItemGroup>\n<PackageReference Include=\"A\" Label=\" Version='x'\n\" Version=\"1\" />\n</ItemGroup>\n</Project>",
			">=1@Directory.Build.targets:4 [MSBuild PackageReference (range)]"},
	})
}

// A range the file alone does not fix is not literal and kept as written:
// one under a Condition or a Choose, one an Update sets, a property, a
// floating version, and a range NuGet does not read. Planted breaks: the
// condition of the ItemGroup not passed down; an Update read as literal.
func TestDependencyMSBuildRangesTheFileDoesNotFix(t *testing.T) {
	body := `<Project>
<ItemGroup Condition="'$(TF)' == 'net8.0'"><PackageReference Include="A" Version="1.0" /></ItemGroup>
<Choose><When Condition="true"><ItemGroup><PackageReference Include="A" Version="1.1" /></ItemGroup></When></Choose>
<ItemGroup>
<PackageReference Update="A" Version="1.2" />
<PackageReference Include="A" Version="$(AVersion)" />
<PackageReference Include="A" Version="1.*" />
<PackageReference Include="A" Version="[1.0" />
<PackageReference Include="A" Version="(1.0)" />
<PackageReference Include="A"><Version>1<!-- c -->.3</Version></PackageReference>
</ItemGroup>
<Target Name="T"><ItemGroup><PackageReference Include="A" Version="1.4" /></ItemGroup></Target>
</Project>`
	want := "1.0!@a.csproj:2 [MSBuild PackageReference (range)]; 1.1!@a.csproj:3 [MSBuild PackageReference (range)]; " +
		"1.2!@a.csproj:5 [MSBuild PackageReference (range)]; $(AVersion)!@a.csproj:6 [MSBuild PackageReference (range)]; " +
		"1.*!@a.csproj:7 [MSBuild PackageReference (range)]; [1.0!@a.csproj:8 [MSBuild PackageReference (range)]; " +
		"(1.0)!@a.csproj:9 [MSBuild PackageReference (range)]; 1!@a.csproj:10 [MSBuild PackageReference (range)]; " +
		"1.4!@a.csproj:12 [MSBuild PackageReference (range)]"
	if got := values(t, map[string]string{"a.csproj": body}, of("A", "a.csproj")); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// nugetRange rewrites each form of NuGet's ranges. Planted breaks: an
// exclusive lower bound written >=; an interval of two empty bounds read
// as any version.
func TestNuGetRanges(t *testing.T) {
	for in, want := range map[string]string{
		"1.2.3": ">=1.2.3", " 1.2.3.4-beta.1+b ": ">=1.2.3.4-beta.1+b", "[1.2.3]": "==1.2.3",
		"[1.0, 2.0)": ">=1.0 <2.0", "(1.0,2.0]": ">1.0 <=2.0", "[1.0,)": ">=1.0", "(,2.0)": "<2.0",
		"(,)": "(,)!", "[]": "[]!", "(1.0)": "(1.0)!", "1.*": "1.*!", "v1": "v1!", "[a,b]": "[a,b]!", "[1.0": "[1.0!",
	} {
		got, not := nugetRange(in)
		if not {
			got = in + "!"
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// packages.config gives each package's installed version, of a <package>
// directly under <packages> alone, and packages.lock.json the version
// resolved for each target framework, the framework as its condition.
// Planted breaks: lockFramework dropping the condition; packages.config's
// version marked not literal; a <package> nested in another read.
func TestDependencyReadsNuGetLocks(t *testing.T) {
	run(t, []readCase{
		{"packages.config", "Newtonsoft.Json", "packages.config", "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<packages>\n  <package id=\"newtonsoft.json\" version=\"13.0.3\" targetFramework=\"net48\" />\n  <package id=\"Other\" version=\"1.0\"><package id=\"Newtonsoft.Json\" version=\"9.9\" /></package>\n</packages>\n",
			"13.0.3@packages.config:3 [packages.config (resolved)]"},
	})
	lock := "{\n  \"version\": 1,\n  \"dependencies\": {\n    \"net8.0\": {\n      \"Serilog\": {\"type\": \"Direct\", \"requested\": \"[3.1.1, )\",\n        \"resolved\": \"3.1.1\"}\n    },\n    \"net48\": {\"serilog\": {\"resolved\": \"2.12.0\"}, \"Other\": {\"resolved\": \"1.0\"}}\n  }\n}\n"
	got := extracttest.MustRun(t, build, of("Serilog", "packages.lock.json"), extracttest.Tracked(t, map[string]string{"packages.lock.json": lock}))
	var shown []string
	for _, v := range got {
		shown = append(shown, marked(got[len(shown):len(shown)+1])+" when "+v.Condition)
	}
	want := "3.1.1@packages.lock.json:6 [packages.lock.json (resolved)] when net8.0\n2.12.0@packages.lock.json:8 [packages.lock.json (resolved)] when net48"
	if strings.Join(shown, "\n") != want {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(shown, "\n"), want)
	}
}

// A file that does not parse, and one with a DOCTYPE or another encoding,
// is refused naming the line. Planted break: the Directive let through.
func TestDependencyRefusesMSBuildFiles(t *testing.T) {
	for body, want := range map[string]string{
		"<Project>\n<ItemGroup>\n</Project>":                "a.csproj: line 3: ",
		"<!DOCTYPE p [<!ENTITY e 'x'>]>\n<Project/>":        "a.csproj: line 1: a <!DOCTYPE",
		`<?xml version="1.0" encoding="latin1"?><Project/>`: "declares the encoding latin1",
		"": "a.csproj: line 1: the file holds no root element",
	} {
		if got := refusal(t, map[string]string{"a.csproj": body}, of("A", "a.csproj")); !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

// A project MSBuild refuses for an attribute in another case has no range:
// Include, Update, Remove or Exclude on an item, and Condition on any
// element, each as MSBuild 18 (.NET SDK 10.0.404) refuses it, with MSB4232
// or MSB4066; the item's metadata, such as version, is matched in any case.
// Planted breaks: miscased finding nothing; miscased checking Condition
// alone on an item.
func TestDependencyRefusesAMiscasedMSBuildAttribute(t *testing.T) {
	for attr, line := range map[string]string{
		`<PackageReference include="A" Version="1.0" />`:                  "a.csproj: line 2: <PackageReference> writes the attribute include, which MSBuild knows only as Include",
		`<PackageReference update="A" Version="1.0" />`:                   "line 2: <PackageReference> writes the attribute update",
		`<PackageReference Include="A" Version="1.0" EXCLUDE="b" />`:      "the attribute EXCLUDE, which MSBuild knows only as Exclude",
		`<PackageReference remove="A" />`:                                 "the attribute remove",
		`<PackageReference Include="A" Version="1.0" condition="true" />`: "the attribute condition, which MSBuild knows only as Condition",
	} {
		body := "<Project>\n<ItemGroup>" + attr + "</ItemGroup>\n</Project>"
		if got := refusal(t, map[string]string{"a.csproj": body}, of("A", "a.csproj")); !strings.Contains(got, line) {
			t.Errorf("%s: got %q, want %q", attr, got, line)
		}
	}
	group := "<Project>\n<ItemGroup\n condition=\"true\"><PackageReference Include=\"A\" Version=\"1.0\" /></ItemGroup>\n</Project>"
	if got := refusal(t, map[string]string{"a.csproj": group}, of("A", "a.csproj")); !strings.Contains(got, "line 3: <ItemGroup> writes the attribute condition") {
		t.Errorf("got %q", got)
	}
	meta := "<Project>\n<ItemGroup><PackageReference Include=\"A\" version=\"1.0\" /></ItemGroup>\n</Project>"
	if got := values(t, map[string]string{"a.csproj": meta}, of("A", "a.csproj")); got != ">=1.0@a.csproj:2 [MSBuild PackageReference (range)]" {
		t.Errorf("got %s", got)
	}
}

// What MSBuild does not parse, the XML under ProjectExtensions in any case
// and a UsingTask's Task body, is neither checked nor read: a miscased
// condition there leaves the project's range, which MSBuild 18 (.NET SDK
// 10.0.404) loads, and a package item there gives none. MSBuild reads a
// property's XML and a metadata's as their text, so a package item there
// gives none either: MSBuild gives only A 1.0, with the metadata M as the
// text "<ItemGroup><PackageReference Include="B" Version="9.0" /></ItemGroup>".
// For <projectextensions> MSBuild refuses the project (MSB4067), so the
// reader may give the range or none, never 9.0. Planted breaks: free never
// set; free not inherited; the Task body not free; the free elements
// read; ProjectExtensions matched in exact case; a property's XML not
// free; a metadata's XML not free; meta not set from the parent's item.
func TestDependencyPassesOverWhatMSBuildDoesNotParse(t *testing.T) {
	body := "<Project>\n<ItemGroup><PackageReference Include=\"A\" Version=\"1.0\" /></ItemGroup>\n" +
		"<ProjectExtensions><VisualStudio><X condition=\"a\"><ItemGroup><PackageReference Include=\"A\" Version=\"9.0\" /></ItemGroup></X></VisualStudio></ProjectExtensions>\n" +
		"<UsingTask TaskName=\"T\" AssemblyFile=\"a.dll\" TaskFactory=\"F\"><Task><Code condition=\"a\" /></Task></UsingTask>\n</Project>"
	if got := values(t, map[string]string{"a.csproj": body}, of("A", "a.csproj")); got != ">=1.0@a.csproj:2 [MSBuild PackageReference (range)]" {
		t.Errorf("got %s", got)
	}
	const inner = "<ItemGroup><PackageReference Include=\"A\" Version=\"9.0\" /></ItemGroup>"
	for name, xml := range map[string]string{
		"lower case": "<projectextensions>" + inner + "</projectextensions>",
		"property":   "<PropertyGroup><P>" + inner + "</P></PropertyGroup>",
		"metadata":   "<ItemGroup><PackageReference Include=\"B\" Version=\"2.0\"><M>" + inner + "</M></PackageReference></ItemGroup>",
		"definition": "<ItemDefinitionGroup><PackageReference><M>" + inner + "</M></PackageReference></ItemDefinitionGroup>",
	} {
		body := "<Project>\n<ItemGroup><PackageReference Include=\"A\" Version=\"1.0\" /></ItemGroup>\n" + xml + "\n</Project>"
		if got := values(t, map[string]string{"a.csproj": body}, of("A", "a.csproj")); got != ">=1.0@a.csproj:2 [MSBuild PackageReference (range)]" {
			t.Errorf("%s: got %s", name, got)
		}
	}
}
