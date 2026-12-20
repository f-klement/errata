package msbuild

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// pkg extracts the versions of the package name from files.
func pkg(t tb, name string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return ext.Extract(t, `{"package": "`+name+`"}`, files...)
}

// A PackageReference's Version, as an attribute or an element, is the
// package's version, its id compared in any case, its value expanded.
// Planted breaks: named comparing ids exactly; the element's version
// passed over.
func TestAPackageReferenceGivesItsVersion(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<PropertyGroup><NJ>13.0.3</NJ></PropertyGroup>
<ItemGroup>
<PackageReference Include="Newtonsoft.Json" Version="$(NJ)" />
<PackageReference Include="Serilog">
  <Version>3.1.1</Version>
</PackageReference>
</ItemGroup>`))
	same(t, pkg(t, "newtonsoft.json", f), "a.csproj:4=13.0.3 key Newtonsoft.Json when project a.csproj")
	same(t, pkg(t, "Serilog", f), "a.csproj:6=3.1.1 key Serilog when project a.csproj")
	same(t, pkg(t, "Other", f), "no value: no project of a.csproj references the package Other")
}

// An Update changes the metadata of the items before it and a Remove drops
// them; a match in another case alone, or an Include errata cannot expand,
// is not literal. Planted breaks: an Update's metadata taken as maybe; a
// Remove leaving its item.
func TestAnUpdateAndARemoveApplyToTheItemsBefore(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<ItemGroup>
<PackageReference Update="A" Version="9" />
<PackageReference Include="A" Version="1" />
<PackageReference Update="A" Version="2" />
<PackageReference Include="B" Version="1" />
<PackageReference Remove="B" />
<PackageReference Include="C" Version="1" />
<PackageReference Update="c" Version="2" />
</ItemGroup>`))
	same(t, pkg(t, "A", f), "a.csproj:5=2 key A when project a.csproj")
	same(t, pkg(t, "B", f), "no value: no project of a.csproj references the package B")
	same(t, pkg(t, "C", f), "a.csproj:8=1 (not literal) key C when project a.csproj")
	wild := accepttest.File("a.csproj", proj("", `<ItemGroup>
<PackageReference Include="A" Version="1" />
<PackageReference Include="$(Extra)" Version="1" />
</ItemGroup>`))
	same(t, pkg(t, "A", wild), "a.csproj:3=1 (not literal) key A when project a.csproj")
	failsWith(t, pkg(t, "Z", wild), "may reference Z")
}

// cpm is a repository that manages its versions centrally.
func cpm(project string) []wire.File {
	return []wire.File{
		accepttest.File("Directory.Packages.props", proj("", `<PropertyGroup><ManagePackageVersionsCentrally>true</ManagePackageVersionsCentrally></PropertyGroup>
<ItemGroup>
<PackageVersion Include="A" Version="1.0" />
<PackageVersion Include="B" Version="2.0" />
<GlobalPackageReference Include="G" Version="3.0" />
</ItemGroup>`)),
		accepttest.File("src/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, project)),
		empty("Directory.Build.props"), empty("Directory.Build.targets"),
	}
}

// Where versions are managed centrally, a reference takes its
// PackageVersion's, a VersionOverride wins, and a GlobalPackageReference
// gives its own; a Version on the reference, or no PackageVersion, is not
// literal. Planted breaks: central ignoring Directory.Packages.props;
// VersionOverride passed over; NU1010 read as no value.
func TestCentralVersionsAreReadAsNuGetReadsThem(t *testing.T) {
	refs := `<ItemGroup>
<PackageReference Include="A" />
<PackageReference Include="B" VersionOverride="2.5" />
<PackageReference Include="C" />
<PackageReference Include="D" Version="4.0" />
</ItemGroup>`
	same(t, pkg(t, "A", cpm(refs)...), "Directory.Packages.props:4=1.0 key A when project src/a.csproj")
	same(t, pkg(t, "B", cpm(refs)...), "src/a.csproj:4=2.5 key B when project src/a.csproj")
	same(t, pkg(t, "G", cpm(refs)...), "Directory.Packages.props:6=3.0 key G when project src/a.csproj")
	same(t, pkg(t, "C", cpm(refs)...), "src/a.csproj:5= (not literal) key C when project src/a.csproj")
	same(t, pkg(t, "D", cpm(refs)...), "src/a.csproj:6=4.0 (not literal) key D when project src/a.csproj")
	off := "<PropertyGroup><CentralPackageVersionOverrideEnabled>false</CentralPackageVersionOverrideEnabled></PropertyGroup>" + refs
	same(t, pkg(t, "B", cpm(off)...), "src/a.csproj:4=2.5 (not literal) key B when project src/a.csproj")
}

// Without central management, a GlobalPackageReference is no reference
// and a PackageVersion gives no version. Planted break: GlobalPackageReference
// read whatever central is.
func TestWithoutCentralManagementAPackageVersionIsNoReference(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<ItemGroup>
<GlobalPackageReference Include="G" Version="3.0" />
<PackageVersion Include="A" Version="1.0" />
<PackageReference Include="A" />
</ItemGroup>`))
	same(t, pkg(t, "G", f), "no value: no project of a.csproj references the package G")
	same(t, pkg(t, "A", f), "a.csproj:5= (not literal) key A when project a.csproj")
}

// Two PackageVersions of one package that disagree, an item under a
// condition errata cannot decide, and an ItemDefinitionGroup for the item
// leave a version not literal. Planted break: disagree passing over the
// versions after the first.
func TestAVersionErrataCannotVouchForIsNotLiteral(t *testing.T) {
	two := cpm(`<ItemGroup><PackageReference Include="A" /></ItemGroup>`)
	two[0] = accepttest.File("Directory.Packages.props", proj("", `<PropertyGroup><ManagePackageVersionsCentrally>true</ManagePackageVersionsCentrally></PropertyGroup>
<ItemGroup>
<PackageVersion Include="A" Version="1.0" />
<PackageVersion Include="A" Version="1.1" />
</ItemGroup>`))
	same(t, pkg(t, "A", two...), "Directory.Packages.props:4=1.0 (not literal) key A when project src/a.csproj")
	cond := accepttest.File("a.csproj", proj("", `<ItemGroup Condition="Exists('x')"><PackageReference Include="A" Version="1" /></ItemGroup>`))
	same(t, pkg(t, "A", cond), "a.csproj:2=1 (not literal) key A when project a.csproj")
	def := accepttest.File("a.csproj", proj("", `<ItemDefinitionGroup><PackageReference><Version>2</Version></PackageReference></ItemDefinitionGroup>
<ItemGroup><PackageReference Include="A" Version="1" /></ItemGroup>`))
	same(t, pkg(t, "A", def), "a.csproj:3=1 (not literal) key A when project a.csproj")
}

// Where errata cannot tell whether versions are managed centrally, a
// version is not literal: ManagePackageVersionsCentrally not literal, left
// unset after an import errata cannot read, or set where
// Directory.Packages.props is imported under a switch errata cannot
// decide. Planted breaks: central passing over the opaque import; the
// switch's doubt dropped.
func TestAVersionWhoseManagementErrataCannotTellIsNotLiteral(t *testing.T) {
	refs := `<ItemGroup><PackageReference Include="A" Version="1.0" /></ItemGroup>`
	unset := cpm(refs)
	unset[0] = accepttest.File("Directory.Packages.props", proj("", `<PropertyGroup><ManagePackageVersionsCentrally>$(Cpm)</ManagePackageVersionsCentrally></PropertyGroup>`))
	same(t, pkg(t, "A", unset...), "src/a.csproj:2=1.0 (not literal) key A when project src/a.csproj")
	global := `<ItemGroup><GlobalPackageReference Include="G" Version="3.0" /></ItemGroup>`
	opaque := accepttest.File("a.csproj", proj("", `<Import Project="missing.props" />
`+global))
	same(t, pkg(t, "G", opaque), "a.csproj:3=3.0 (not literal) key G when project a.csproj")
	maybe := []wire.File{
		accepttest.File("Directory.Build.props", proj("", `<PropertyGroup><ImportDirectoryPackagesProps>true$(Cpm)</ImportDirectoryPackagesProps></PropertyGroup>`)),
		accepttest.File("Directory.Packages.props", proj("", "")),
		accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, `<PropertyGroup><ManagePackageVersionsCentrally>true</ManagePackageVersionsCentrally></PropertyGroup>
`+global)),
		empty("Directory.Build.targets"),
	}
	same(t, pkg(t, "G", maybe...), "a.csproj:3=3.0 (not literal) key G when project a.csproj")
	maybe[0] = accepttest.File("Directory.Build.props", proj("", ""))
	same(t, pkg(t, "G", maybe...), "a.csproj:3=3.0 key G when project a.csproj")
}

// A package item's type is matched in any case, as MSBuild keys item
// types, in an ItemGroup, an ItemDefinitionGroup and a Target. Planted
// break: packageItem comparing the type exactly.
func TestAPackageItemTypeIsMatchedInAnyCase(t *testing.T) {
	files := implicitFiles(`<ItemGroup><PackageReference Include="X" Version="1.0" /></ItemGroup>`,
		`<ItemGroup><packagereference Update="X" Version="2.0" /></ItemGroup>`)
	same(t, pkg(t, "X", files...), "Directory.Build.targets:2=2.0 key X when project a.csproj")
	def := accepttest.File("a.csproj", proj("", `<ItemDefinitionGroup><packageReference><Version>2</Version></packageReference></ItemDefinitionGroup>
<ItemGroup><PACKAGEREFERENCE Include="A" Version="1" /></ItemGroup>`))
	same(t, pkg(t, "A", def), "a.csproj:3=1 (not literal) key A when project a.csproj")
}

// A Remove under a condition errata cannot decide leaves its item, not
// literal. Planted break: the Remove dropping the item whatever its
// condition.
func TestARemoveErrataCannotDecideLeavesTheItem(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<ItemGroup>
<PackageReference Include="X" Version="1.0" />
<PackageReference Remove="X" Condition="Exists('x')" />
</ItemGroup>`))
	same(t, pkg(t, "X", f), "a.csproj:3=1.0 (not literal) key X when project a.csproj")
}

// A Target that changes package items when it runs, as one before NuGet's
// CollectPackageReferences may, leaves every version not literal; a Target
// that changes other items does not. Planted break: element passing every
// Target over.
func TestATargetThatChangesPackageItemsLeavesVersionsNotLiteral(t *testing.T) {
	refs := `<ItemGroup><PackageReference Include="X" Version="1.0" /></ItemGroup>
<Target Name="T" BeforeTargets="CollectPackageReferences"><Message Text="m" /><ItemGroup>`
	same(t, pkg(t, "X", accepttest.File("a.csproj", proj("", refs+`<PackageReference Remove="X" /><PackageReference Include="X" Version="2.0" /></ItemGroup></Target>`))),
		"a.csproj:2=1.0 (not literal) key X when project a.csproj")
	same(t, pkg(t, "X", accepttest.File("a.csproj", proj("", refs+`<Compile Include="a.cs" /></ItemGroup></Target>`))),
		"a.csproj:2=1.0 key X when project a.csproj")
}

// A floating version is not literal, as the dependency kind reads it; a
// range is returned as written. Planted break: floating finding no float.
func TestAFloatingVersionIsNotLiteral(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<ItemGroup>
<PackageReference Include="A" Version="1.*" />
<PackageReference Include="B" Version="1.0.0-*" />
<PackageReference Include="C" Version="[1.0,2.0)" />
</ItemGroup>`))
	same(t, pkg(t, "A", f), "a.csproj:3=1.* (not literal) key A when project a.csproj")
	same(t, pkg(t, "B", f), "a.csproj:4=1.0.0-* (not literal) key B when project a.csproj")
	same(t, pkg(t, "C", f), "a.csproj:5=[1.0,2.0) key C when project a.csproj")
}

// RestoreEnableGlobalPackageReference set to false drops every
// GlobalPackageReference, as NuGet.targets:136 does, and set to what
// errata cannot read leaves them not literal. Planted breaks: the switch
// ignored when false; its doubt dropped.
func TestGlobalPackageReferencesFollowTheirSwitch(t *testing.T) {
	sw := func(v string) []wire.File {
		return cpm("<PropertyGroup><RestoreEnableGlobalPackageReference>" + v + "</RestoreEnableGlobalPackageReference></PropertyGroup>")
	}
	same(t, pkg(t, "G", sw("false")...), "no value: no project of the 4 files references the package G")
	same(t, pkg(t, "G", sw("$(Global)")...), "Directory.Packages.props:6=3.0 (not literal) key G when project src/a.csproj")
	same(t, pkg(t, "G", sw("true")...), "Directory.Packages.props:6=3.0 key G when project src/a.csproj")
}

// Central management is on where ManagePackageVersionsCentrally and
// CentralPackageVersionsFileImported are both true, as NuGet.targets:65
// decides: the files may set the second themselves, and NuGet.props sets
// it where it imports Directory.Packages.props, which a later file may
// undo; that value of NuGet.props' is in no file, so it is refused.
// Planted breaks: central asking whether a Directory.Packages.props was
// imported; the property of NuGet.props' returned as a value.
func TestCentralManagementFollowsCentralPackageVersionsFileImported(t *testing.T) {
	refs := `<ItemGroup><PackageVersion Include="X" Version="3.0" /><PackageReference Include="X" Version="1.0" /></ItemGroup>`
	files := implicitFiles(refs, "")
	files[1] = accepttest.File("Directory.Build.props", proj("", `<PropertyGroup><ImportDirectoryPackagesProps>false</ImportDirectoryPackagesProps>
<ManagePackageVersionsCentrally>true</ManagePackageVersionsCentrally><CentralPackageVersionsFileImported>true</CentralPackageVersionsFileImported></PropertyGroup>`))
	same(t, pkg(t, "X", files...), "a.csproj:2=1.0 (not literal) key X when project a.csproj")
	undo := cpm(`<PropertyGroup><CentralPackageVersionsFileImported>false</CentralPackageVersionsFileImported></PropertyGroup>
<ItemGroup><PackageReference Include="A" Version="1.5" /></ItemGroup>`)
	same(t, pkg(t, "A", undo...), "src/a.csproj:3=1.5 key A when project src/a.csproj")
	failsWith(t, prop(t, "CentralPackageVersionsFileImported", cpm("")...), "src/a.csproj: NuGet.props sets $(CentralPackageVersionsFileImported) where it imports Directory.Packages.props, in no file of the entry")
}

// A Remove whose item type is written in another case drops the item, as
// MSBuild keys item types in any case: MSBuild 18 (.NET SDK 10.0.404)
// gives no version. Planted break: remove keyed by the element's name.
func TestARemoveInAnotherCaseDropsTheItem(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<ItemGroup>
<PackageReference Include="X" Version="1.0" />
<packagereference Remove="X" />
</ItemGroup>`))
	same(t, pkg(t, "X", f), "no value: no project of a.csproj references the package X")
}

// A VersionOverride is not literal where errata cannot decide whether
// CentralPackageVersionOverrideEnabled is false, since NuGet then refuses
// it (NU1013); where nothing sets the switch, it is literal. Planted
// break: override's undecided arm returning the override as it stands.
func TestAnOverrideErrataCannotDecideIsNotLiteral(t *testing.T) {
	const ref = `<ItemGroup><PackageReference Include="A" VersionOverride="2.0" /></ItemGroup>`
	same(t, pkg(t, "A", cpm("<PropertyGroup><CentralPackageVersionOverrideEnabled Condition=\"Exists('x')\">false</CentralPackageVersionOverrideEnabled></PropertyGroup>\n"+ref)...),
		"src/a.csproj:3=2.0 (not literal) key A when project src/a.csproj")
	same(t, pkg(t, "A", cpm(ref)...), "src/a.csproj:2=2.0 key A when project src/a.csproj")
}
