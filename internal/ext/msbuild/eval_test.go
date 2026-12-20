package msbuild

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// proj is a project file holding body inside <Project>, on its own lines
// from line 2.
func proj(attrs, body string) string {
	return "<Project" + attrs + ">\n" + body + "\n</Project>\n"
}

// empty is a file at path that holds an empty Project, such as an
// implicit import an entry lists so that errata can tell it imports
// nothing.
func empty(path string) wire.File { return accepttest.File(path, proj("", "")) }

// prop extracts the property name from files.
func prop(t tb, name string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return ext.Extract(t, `{"property": "`+name+`"}`, files...)
}

// A later definition of a property wins, and a $(Prop) reads the value set
// before it. Planted breaks: the first definition kept; $(V) read as the
// final value instead of the one set before it.
func TestALaterDefinitionWinsAndAReferenceReadsTheValueBefore(t *testing.T) {
	f := accepttest.File("a.csproj", proj("", `<PropertyGroup>
<V>1.0</V>
<W>$(V).5</W>
<V>2.0</V>
</PropertyGroup>`))
	same(t, prop(t, "V", f), "a.csproj:5=2.0 key V when project a.csproj")
	same(t, prop(t, "W", f), "a.csproj:4=1.0.5 key W when project a.csproj")
	same(t, prop(t, "w", f), "a.csproj:4=1.0.5 key W when project a.csproj")
}

// Directory.Build.props is read before the project and
// Directory.Build.targets after it, for a project naming an SDK; the
// nearest of each, at or above the project's directory, and no other.
// Planted breaks: targets read before the body; the search going on above
// the first file found.
func TestTheImplicitImportsAreReadAroundTheProject(t *testing.T) {
	files := []wire.File{
		accepttest.File("Directory.Build.props", proj("", "<PropertyGroup><V>top</V><T>top</T></PropertyGroup>")),
		accepttest.File("src/Directory.Build.props", proj("", "<PropertyGroup><V>props</V></PropertyGroup>")),
		accepttest.File("src/Directory.Build.targets", proj("", "<PropertyGroup><V>targets $(V)</V></PropertyGroup>")),
		accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><V>body $(V)</V></PropertyGroup>")),
		empty("Directory.Packages.props"),
	}
	same(t, prop(t, "V", files...), "src/Directory.Build.targets:2=targets body props key V when project src/a/a.csproj")
	failsWith(t, prop(t, "T", files...), `no file of the entry sets $(T), and the SDK "Microsoft.NET.Sdk", or the environment, may`)
}

// A Directory.Build.props that imports its parent's, through
// GetPathOfFileAbove, reads it in order. Planted break: the function's
// start directory taken as the importing file's own.
func TestAnImportOfTheParentsPropsReadsIt(t *testing.T) {
	files := []wire.File{
		accepttest.File("Directory.Build.props", proj("", "<PropertyGroup><V>top</V><T>top</T></PropertyGroup>")),
		accepttest.File("src/Directory.Build.props", proj("", `<Import Project="$([MSBuild]::GetPathOfFileAbove('Directory.Build.props', '$(MSBuildThisFileDirectory)../'))" />
<PropertyGroup><V>src $(T)</V></PropertyGroup>`)),
		accepttest.File("src/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")),
		empty("Directory.Packages.props"), empty("Directory.Build.targets"),
	}
	same(t, prop(t, "V", files...), "src/Directory.Build.props:3=src top key V when project src/a.csproj")
	same(t, prop(t, "T", files...), "Directory.Build.props:2=top key T when project src/a.csproj")
}

// A local Import reads its file in order, relative to the importing file,
// once; an import errata cannot read makes what came before, and what no
// file sets, not literal. Planted breaks: an import read twice; the
// opaque import leaving earlier values literal.
func TestALocalImportIsReadInOrderAndAnUnreadableOneTaints(t *testing.T) {
	files := []wire.File{
		accepttest.File("build/v.props", proj("", "<PropertyGroup><V>$(V)x</V></PropertyGroup>")),
		accepttest.File("a.csproj", proj("", `<PropertyGroup><V>a</V></PropertyGroup>
<Import Project="build/v.props" />
<Import Project="build\v.props" />`)),
	}
	same(t, prop(t, "V", files...), "build/v.props:2=ax key V when project a.csproj")
	files[0] = accepttest.File("build/v.props", proj("", "<PropertyGroup><V>v</V></PropertyGroup>"))
	files = append(files, accepttest.File("b.csproj", proj("", `<PropertyGroup><V>1</V></PropertyGroup>
<Import Project="missing.props" />`)))
	same(t, prop(t, "V", files...),
		"build/v.props:2=v key V when project a.csproj",
		"b.csproj:2=1 (not literal) key V when project b.csproj")
	failsWith(t, prop(t, "Other", files...), `b.csproj: the import "missing.props" at b.csproj:3, which errata cannot read: missing.props, which the entry does not send: errata sends the project, the files MSBuild imports implicitly, and the files the entry's imports name; add missing.props to imports, may set $(Other)`)
}

// An import outside the repository is not read, and makes what came
// before it not literal, though a file the path would name inside it
// exists; a path that starts with a drive is refused as absolute, and a
// path of one character is read as any other. Planted breaks: join
// letting .. climb above the top, as the top; join without its drive
// check; join reading the second character of a one character path.
func TestAnImportOutsideTheRepositoryIsNotRead(t *testing.T) {
	x := accepttest.File("x.props", proj("", "<PropertyGroup><V>2</V></PropertyGroup>"))
	for _, path := range []string{"../x.props", "/x.props", `C:\x.props`, "*.props"} {
		f := accepttest.File("a.csproj", proj("", `<PropertyGroup><V>1</V></PropertyGroup><Import Project="`+path+`" />`))
		same(t, prop(t, "V", f, x), "a.csproj:2=1 (not literal) key V when project a.csproj")
	}
	drive := accepttest.File("a.csproj", proj("", `<Import Project="C:\x.props" />`))
	failsWith(t, prop(t, "Other", drive, x), `the import "C:\\x.props" at a.csproj:2, which errata cannot read: an absolute path, outside the repository`)
	one := accepttest.File("a.csproj", proj("", `<PropertyGroup><V>1</V></PropertyGroup><Import Project="y" />`))
	y := accepttest.File("y", proj("", "<PropertyGroup><V>3</V></PropertyGroup>"))
	same(t, prop(t, "V", one, y), "y:2=3 key V when project a.csproj")
}

// A condition errata decides from literal values applies or drops its
// element; one it cannot decide leaves the value not literal. Planted
// breaks: an undecided condition read as true; ! binding looser than ==;
// a ) between quotes closing a property function.
func TestAConditionIsDecidedFromLiteralValuesAlone(t *testing.T) {
	cases := map[string]string{
		`'$(C)' == 'Release'`:                "2",
		`'$(C)' == 'release'`:                "2",
		`'$(C)' != 'Release'`:                "1",
		`'$(C)' == 'Release' and 'x' == 'X'`: "2",
		`'$(C)' == 'Debug' or true`:          "2",
		`!('$(C)' == 'Debug')`:               "2",
		`!false == false`:                    "2 (not literal)",
		`'$(C)' == 'Debug' and Exists('x')`:  "1",
		`'1.0' == '1.00'`:                    "2 (not literal)",
		`Exists('x')`:                        "2 (not literal)",
		`'$(E)' == ''`:                       "2 (not literal)",
		`'$(C)' &gt; 'A'`:                    "2 (not literal)",
		`'yes' == 'true'`:                    "2",
		`$(C.Length) == 7`:                   "2 (not literal)",
		`$(C.Trim(')')) == '' or true`:       "2",
		`'0x10' == '16'`:                     "2 (not literal)",
		`Exists('x') and 'a' == 'b'`:         "1",
	}
	for cond, want := range cases {
		f := accepttest.File("a.csproj", proj("", `<PropertyGroup><C>Release</C><V>1</V></PropertyGroup>
<PropertyGroup Condition="`+cond+`"><V>2</V></PropertyGroup>`))
		got := shown(prop(t, "V", f))
		line := "3"
		if want == "1" {
			line = "2"
		}
		if w := "a.csproj:" + line + "=" + want + " key V when project a.csproj"; len(got) != 1 || got[0] != w {
			t.Errorf("%s: got %q, want %q", cond, got, w)
		}
	}
}

// A Choose applies its first true When, or its Otherwise; a When errata
// cannot decide leaves it and every later branch maybe. Planted break: an
// undecided When stopping the Choose.
func TestAChooseAppliesItsFirstTrueBranch(t *testing.T) {
	choose := func(first string) wire.File {
		return accepttest.File("a.csproj", proj("", `<Choose>
<When Condition="`+first+`"><PropertyGroup><V>a</V></PropertyGroup></When>
<When Condition="true"><PropertyGroup><V>b</V></PropertyGroup></When>
<Otherwise><PropertyGroup><V>c</V></PropertyGroup></Otherwise>
</Choose>`))
	}
	same(t, prop(t, "V", choose("true")), "a.csproj:3=a key V when project a.csproj")
	same(t, prop(t, "V", choose("false")), "a.csproj:4=b key V when project a.csproj")
	same(t, prop(t, "V", choose("Exists('x')")), "a.csproj:4=b (not literal) key V when project a.csproj")
}

// A property function, an item list, item metadata and an escape are not
// literal. Planted break: reference passing $( with a function through.
func TestAPropertyFunctionIsNotLiteral(t *testing.T) {
	for _, v := range []string{"$([System.IO.Path]::Combine('a', 'b'))", "$([MSBuild]::Add(1, 2))", "@(Compile)", "%(Identity)", "a%3Bb", "$(V"} {
		f := accepttest.File("a.csproj", proj("", "<PropertyGroup><V>"+v+"</V></PropertyGroup>"))
		same(t, prop(t, "V", f), "a.csproj:2="+v+" (not literal) key V when project a.csproj")
	}
}

// The reserved properties MSBuild sets from file names are literal; one it
// sets from a directory is not. Planted break: MSBuildThisFile read as the
// project's.
func TestTheNamesOfTheFilesAreLiteral(t *testing.T) {
	files := []wire.File{
		accepttest.File("b.props", proj("", "<PropertyGroup><V>$(MSBuildProjectName) $(MSBuildThisFile) $(MSBuildProjectExtension)</V></PropertyGroup>")),
		accepttest.File("src/App.fsproj", proj("", `<Import Project="../b.props" />`)),
	}
	same(t, prop(t, "V", files...), "b.props:2=App b.props .fsproj key V when project src/App.fsproj")
	f := accepttest.File("a.vbproj", proj("", "<PropertyGroup><V>$(MSBuildProjectDirectory)</V></PropertyGroup>"))
	same(t, prop(t, "V", f), "a.vbproj:2=$(MSBuildProjectDirectory) (not literal) key V when project a.vbproj")
}

// The switches that turn an implicit import off are read, and a property
// that moves one makes it unread. Planted break: ImportDirectoryBuildProps
// ignored.
func TestASwitchTurnsAnImplicitImportOff(t *testing.T) {
	files := []wire.File{
		accepttest.File("Directory.Build.props", proj("", "<PropertyGroup><V>props</V></PropertyGroup>")),
		accepttest.File("Directory.Build.targets", proj("", "<PropertyGroup><V>targets</V></PropertyGroup>")),
		accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><ImportDirectoryBuildTargets>false</ImportDirectoryBuildTargets><W>1</W></PropertyGroup>")),
		empty("Directory.Packages.props"),
	}
	same(t, prop(t, "V", files...), "Directory.Build.props:2=props key V when project a.csproj")
	files[2] = accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><DirectoryBuildTargetsPath>x.targets</DirectoryBuildTargetsPath><W>1</W></PropertyGroup>"))
	same(t, prop(t, "W", files...), "a.csproj:2=1 (not literal) key W when project a.csproj")
}

// An entry without a project is refused, and one whose project does not
// set the property and names no SDK has no value. Planted break: read
// returning no values for an entry without a project.
func TestAnEntryWithoutAProjectIsRefused(t *testing.T) {
	failsWith(t, prop(t, "V", accepttest.File("Directory.Build.props", proj("", ""))), "Directory.Build.props holds no project")
	same(t, prop(t, "V", accepttest.File("a.csproj", proj("", ""))), "no value: no project of a.csproj sets the property V")
}

// Each value names its project, in the files' order, so two projects
// sharing an import give a value each. Planted break: the condition
// naming the file that set the value.
func TestEachProjectGivesItsOwnValue(t *testing.T) {
	files := []wire.File{
		accepttest.File("Directory.Build.props", proj("", "<PropertyGroup><V>shared</V></PropertyGroup>")),
		accepttest.File("b/b.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")),
		accepttest.File("a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><V>own</V></PropertyGroup>")),
		empty("Directory.Packages.props"), empty("Directory.Build.targets"),
	}
	same(t, prop(t, "V", files...),
		"Directory.Build.props:2=shared key V when project b/b.csproj",
		"a/a.csproj:2=own key V when project a/a.csproj")
}

// The legacy imports of MSBuild's own files read the implicit ones where
// Microsoft.Common.props and Microsoft.CSharp.targets stand. Planted
// break: a toolset import of Microsoft.Common.props passing the implicit
// props over.
func TestALegacyProjectReadsTheImplicitImportsWhereTheToolsetDoes(t *testing.T) {
	files := []wire.File{
		accepttest.File("Directory.Build.props", proj("", "<PropertyGroup><V>props $(V)</V></PropertyGroup>")),
		accepttest.File("a.csproj", proj("", `<PropertyGroup><V>first</V></PropertyGroup>
<Import Project="$(MSBuildExtensionsPath)\$(MSBuildToolsVersion)\Microsoft.Common.props" />
<Import Project="$(MSBuildToolsPath)\Microsoft.CSharp.targets" />`)),
		empty("Directory.Packages.props"), empty("Directory.Build.targets"),
	}
	same(t, prop(t, "V", files...), "Directory.Build.props:2=props first key V when project a.csproj")
}

// A value that does not hold plain text is not literal: an element, a
// comment, a processing instruction, which MSBuild keeps in the value as
// a<?foo ?>b, or a tab. Planted break: xml.go marking two runs of text plain.
func TestAValueOfMoreThanTextIsNotLiteral(t *testing.T) {
	for _, v := range []string{"a<!-- c -->b", "a<![CDATA[b]]>", "<x/>", "a<?foo?>b"} {
		f := accepttest.File("a.csproj", proj("", "<PropertyGroup><V>"+v+"</V></PropertyGroup>"))
		if got := shown(prop(t, "V", f)); len(got) != 1 || !strings.Contains(got[0], "(not literal)") {
			t.Errorf("%s: got %q", v, got)
		}
	}
	same(t, prop(t, "V", accepttest.File("a.csproj", proj("", "<PropertyGroup><V><![CDATA[a<b]]></V></PropertyGroup>"))), "a.csproj:2=a<b key V when project a.csproj")
	same(t, prop(t, "V", accepttest.File("a.csproj", proj("", "<PropertyGroup><V>  </V></PropertyGroup>"))), "a.csproj:2= key V when project a.csproj")
}

// An explicit SDK import of Sdk.props reads Directory.Build.props there,
// and its Sdk.targets reads Directory.Build.targets. Planted break:
// sdkImport reading the targets for Sdk.props.
func TestAnExplicitSDKImportReadsTheImplicitImports(t *testing.T) {
	files := []wire.File{
		accepttest.File("Directory.Build.props", proj("", "<PropertyGroup><V>props $(V)</V></PropertyGroup>")),
		accepttest.File("Directory.Build.targets", proj("", "<PropertyGroup><V>targets $(V)</V></PropertyGroup>")),
		accepttest.File("a.csproj", proj("", `<PropertyGroup><V>first</V></PropertyGroup>
<Import Project="Sdk.props" Sdk="Microsoft.NET.Sdk" />
<PropertyGroup><V>body $(V)</V></PropertyGroup>
<Import Project="Sdk.targets" Sdk="Microsoft.NET.Sdk" />`)),
		empty("Directory.Packages.props"),
	}
	same(t, prop(t, "V", files...), "Directory.Build.targets:2=targets body props first key V when project a.csproj")
}

// implicitFiles are a project a.csproj naming an SDK, with body, beside an
// empty Directory.Build.props and Directory.Packages.props and a
// Directory.Build.targets holding targets, so the entry lists every file
// MSBuild may import implicitly.
func implicitFiles(body, targets string) []wire.File {
	return []wire.File{
		accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, body)),
		empty("Directory.Build.props"), empty("Directory.Packages.props"),
		accepttest.File("Directory.Build.targets", proj("", targets)),
	}
}

// The plugin's searches have errata send every implicit import that is
// there, so one the request lacks is absent and leaves a project naming an
// SDK with literal values: no Directory.Build.props, Directory.Packages.props
// or Directory.Build.targets at or above it, no .user file and no extension
// file under obj/. A property no file sets is still unknown, naming the
// SDK. Planted break: implicit making a file the request lacks an import
// it cannot read, as protocol 1's interim did.
func TestAnImplicitImportTheRequestLacksIsAbsent(t *testing.T) {
	entry := accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, `<PropertyGroup><V>10</V></PropertyGroup>
<ItemGroup><PackageReference Include="X" Version="1.0" /></ItemGroup>`))
	same(t, prop(t, "V", entry), "src/a/a.csproj:2=10 key V when project src/a/a.csproj")
	same(t, pkg(t, "X", entry), "src/a/a.csproj:3=1.0 key X when project src/a/a.csproj")
	failsWith(t, prop(t, "Other", entry), `src/a/a.csproj: no file of the entry sets $(Other), and the SDK "Microsoft.NET.Sdk", or the environment, may`)
}

// GetPathOfFileAbove from a directory that is neither the project's nor
// one above it is an import errata cannot read: errata searches only the
// project's directory and those above, so a nearer file of the name may
// lie unsent in that directory. From the project's own chain it reads the
// file. Planted break: onChain taking every directory.
func TestGetPathOfFileAboveOffTheSearchedDirectoriesIsUnread(t *testing.T) {
	above := func(start string) []wire.File {
		return []wire.File{
			accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")),
			accepttest.File("src/a/Directory.Build.props", proj("", `<PropertyGroup><W>a</W></PropertyGroup>
<Import Project="$([MSBuild]::GetPathOfFileAbove('Directory.Build.props', '$(MSBuildThisFileDirectory)`+start+`'))" />`)),
			pg("Directory.Build.props", "<V>top</V>"),
		}
	}
	same(t, prop(t, "V", above("../")...), "Directory.Build.props:2=top key V when project src/a/a.csproj")
	same(t, prop(t, "W", above("../b/")...), "src/a/Directory.Build.props:2=a (not literal) key W when project src/a/a.csproj")
	failsWith(t, prop(t, "V", above("../b/")...), "GetPathOfFileAbove from src/b, which is neither the project's directory nor one above it, where errata searches")
}

// A file errata sent that the kind neither read nor can place by its name
// leaves no value literal and no absence known: the searches fold case and
// normalisation as macOS's and Windows' file systems do, and the kind folds
// case alone, so MSBuild may read it there as the file it stands for. A
// project's .user file spelt in NFD, Directory.Build.props with a long s,
// and the .user file of Straße.csproj spelt STRASSE are such files; the
// same names in another ASCII case, a project's extension file, a file a
// project imports and a second project are placed, and so is any file of
// ASCII alone beside projects of ASCII alone, or of a shape no name made
// from {file} takes, as i.props beside Café.csproj. Only the names a fold
// may change count: a file of an ASCII name in src/Café that a project
// there imports is placed, and one in an obj spelt with a code point
// outside ASCII is not. Planted breaks: strays not run; strays passing over
// every file; placed taking no .user file, or no extension file; strays
// taking every file of ASCII alone; fileShaped taking every name, no .user
// file, or no file in obj; asciiWhereFolded reading the whole path, or the
// last name alone; wideAny reading the project's whole path.
func TestAFileTheKindCannotPlaceLeavesNoValueLiteral(t *testing.T) {
	entry := accepttest.File("src/Caf\u00e9.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, `<PropertyGroup><V>1</V></PropertyGroup>
<Import Project="i.props" />
<ItemGroup><PackageReference Include="X" Version="1.0" /></ItemGroup>`))
	placed := []wire.File{entry, empty("src/i.props"), empty("src/Caf\u00e9.csproj.user"), empty("src/Directory.Build.props"), empty("DIRECTORY.build.props"), empty("x/msbuild.RSP")}
	others := []wire.File{empty("src/b.csproj"), empty("src/b.csproj.USER"), empty("src/OBJ/b.csproj.x.targets")}
	same(t, prop(t, "V", append(slices.Clone(placed), others...)...), "src/Caf\u00e9.csproj:2=1 key V when project src/Caf\u00e9.csproj")
	for _, stray := range []string{"src/Cafe\u0301.csproj.user", "Directory.Build.prop\u017f", "src/obj/Cafe\u0301.csproj.x.props"} {
		files := append(slices.Clone(placed), empty(stray))
		same(t, prop(t, "V", files...), "src/Caf\u00e9.csproj:2=1 (not literal) key V when project src/Caf\u00e9.csproj")
		want := "errata sent " + stray + ", which the plugin's search matched as another spelling of a file MSBuild reads where the file system ignores case or normalisation, and the kind cannot tell which"
		failsWith(t, prop(t, "Other", files...), want+", and one may set $(Other)")
		failsWith(t, pkg(t, "Y", files...), want+", and one may make the project reference Y")
	}
	for _, stray := range []string{"src/STRASSE.csproj.user", "src/OBJ/STRASSE.csproj.x.props"} {
		strasse := []wire.File{accepttest.File("src/Stra\u00dfe.csproj", proj("", "<PropertyGroup><V>1</V></PropertyGroup>")), empty(stray)}
		same(t, prop(t, "V", strasse...), "src/Stra\u00dfe.csproj:2=1 (not literal) key V when project src/Stra\u00dfe.csproj")
	}
	same(t, prop(t, "V", accepttest.File("src/a.csproj", proj("", "<PropertyGroup><V>1</V></PropertyGroup>")), empty("src/x.props")), "src/a.csproj:2=1 key V when project src/a.csproj")
	same(t, prop(t, "V", accepttest.File("src/a.csproj", proj("", "<PropertyGroup><V>1</V></PropertyGroup>")), empty("src/ob\u200cj/a.csproj.x.props")), "src/a.csproj:2=1 (not literal) key V when project src/a.csproj")
	for _, c := range []struct{ project, imports, file string }{
		{"src/Caf\u00e9/Caf\u00e9.csproj", "i.props", "src/Caf\u00e9/i.props"},
		{"src/Caf\u00e9/sub/s.csproj", "../common.props", "src/Caf\u00e9/common.props"},
		{"src/Caf\u00e9/a.csproj", "x.user", "src/Caf\u00e9/x.user"},
	} {
		files := []wire.File{accepttest.File(c.project, proj("", `<Import Project="`+c.imports+`" />`)), pg(c.file, "<V>x</V>")}
		same(t, prop(t, "V", files...), c.file+":2=x key V when project "+c.project)
	}
}

// sdkFiles are implicitFiles with more files beside them.
func sdkFiles(body string, more ...wire.File) []wire.File {
	return append(implicitFiles(body, ""), more...)
}

// pg is a file at path holding a PropertyGroup of body.
func pg(path, body string) wire.File {
	return accepttest.File(path, proj("", "<PropertyGroup>"+body+"</PropertyGroup>"))
}

// A project's own implicit imports are read where MSBuild reads them:
// its extension props under obj/ after Directory.Build.props and before
// Directory.Packages.props; after the body, its .user file, then its
// extension targets, then Directory.Build.targets. Extension files are
// matched in any case and sorted as .NET's ordinal comparison ignoring
// case sorts them, which puts _ after the letters; a file in a directory
// below obj/, or with nothing between the project's name and the
// extension, is none of them. Each case is what MSBuild 18 (.NET SDK
// 10.0.404) gives. Planted breaks: each import dropped in turn; .user read
// after the extension targets; the extension props read after
// Directory.Packages.props; the sort by lower case; no sort.
func TestAProjectsOwnImportsAreReadInMSBuildsOrder(t *testing.T) {
	const body = "<PropertyGroup><V>body</V></PropertyGroup>"
	user := pg("a.csproj.user", "<V>user</V><U>user</U>")
	objt := pg("obj/a.csproj.x.targets", "<V>objt</V>")
	same(t, prop(t, "V", sdkFiles(body, user)...), "a.csproj.user:2=user key V when project a.csproj")
	same(t, prop(t, "V", sdkFiles(body, objt, user)...), "obj/a.csproj.x.targets:2=objt key V when project a.csproj")
	same(t, prop(t, "U", sdkFiles(body, objt, user)...), "a.csproj.user:2=user key U when project a.csproj")
	files := append(implicitFiles(body, "<PropertyGroup><V>dbt</V></PropertyGroup>"), objt, user)
	same(t, prop(t, "V", files...), "Directory.Build.targets:2=dbt key V when project a.csproj")

	props := []wire.File{
		accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")), empty("Directory.Build.targets"),
		pg("Directory.Build.props", "<V>dbp</V><W>dbp</W>"), pg("obj/a.csproj.x.props", "<V>objp</V><W>objp</W>"),
		pg("Directory.Packages.props", "<W>dpp</W>"),
	}
	same(t, prop(t, "V", props...), "obj/a.csproj.x.props:2=objp key V when project a.csproj")
	same(t, prop(t, "W", props...), "Directory.Packages.props:2=dpp key W when project a.csproj")

	sorted := sdkFiles("", pg("obj/a.csproj._.props", "<W>_</W>"), pg("obj/a.csproj.B.props", "<W>B</W>"), pg("obj/a.csproj.a.props", "<W>a</W>"))
	same(t, prop(t, "W", sorted...), "obj/a.csproj._.props:2=_ key W when project a.csproj")
	sorted = sdkFiles("", pg("obj/a.csproj.b.props", "<W>b</W>"), pg("obj/a.csproj.A.props", "<W>A</W>"))
	same(t, prop(t, "W", sorted...), "obj/a.csproj.b.props:2=b key W when project a.csproj")

	same(t, prop(t, "V", sdkFiles(body, pg("obj/A.CSPROJ.x.targets", "<V>case</V>"))...), "obj/A.CSPROJ.x.targets:2=case key V when project a.csproj")
	same(t, prop(t, "V", sdkFiles(body, pg("obj/a.csproj..targets", "<V>empty</V>"))...), "obj/a.csproj..targets:2=empty key V when project a.csproj")
	for _, f := range []string{"obj/sub/a.csproj.x.targets", "obj/a.csproj.targets", "obj/b.csproj.x.targets", "a.csproj.x.targets", "obj/a.csproj.x.props.bak"} {
		same(t, prop(t, "V", sdkFiles(body, pg(f, "<V>no</V>"))...), "a.csproj:2=body key V when project a.csproj")
	}
	nested := []wire.File{
		accepttest.File("src/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, body)), empty("Directory.Build.props"), empty("Directory.Packages.props"), empty("Directory.Build.targets"),
		pg("src/obj/a.csproj.x.targets", "<V>nested</V>"), pg("obj/a.csproj.y.targets", "<V>top</V>"),
	}
	same(t, prop(t, "V", nested...), "src/obj/a.csproj.x.targets:2=nested key V when project src/a.csproj")
}

// A project's own import that errata cannot place is one it cannot read:
// a .user file or an obj/ directory whose name differs in case alone,
// which MSBuild reads where the file system ignores case; two extension
// files whose names differ in case alone; a name outside ASCII; and a
// property that moves obj/. A switch set to false turns the import off,
// as in MSBuild. Planted breaks: user taking a name in another case;
// oddExtension passing each case; the tie check dropped; each of
// extensionPaths dropped; implicitOn not run for the extension imports.
func TestAProjectsOwnImportErrataCannotPlaceIsUnread(t *testing.T) {
	const body = "<PropertyGroup><V>body</V></PropertyGroup>"
	for _, c := range []struct {
		files []wire.File
		why   string
	}{
		{[]wire.File{empty("a.csproj.USER")}, "the import of a.csproj.user, since a.csproj.USER differs from that name in case alone"},
		{[]wire.File{empty("OBJ/a.csproj.x.targets")}, "the import of obj/a.csproj.*.targets, since OBJ/a.csproj.x.targets lies in a directory whose name differs from obj in case alone"},
		{[]wire.File{empty("obj/a.csproj.X.targets"), empty("obj/a.csproj.x.targets")}, "the import of obj/a.csproj.*.targets, since obj/a.csproj.X.targets and obj/a.csproj.x.targets differ in case alone"},
		{[]wire.File{empty("obj/a.csproj.é.targets")}, "the import of obj/a.csproj.*.targets, since obj/a.csproj.é.targets has a name outside ASCII"},
	} {
		files := sdkFiles(body, c.files...)
		same(t, prop(t, "V", files...), "a.csproj:2=body (not literal) key V when project a.csproj")
		failsWith(t, prop(t, "Other", files...), c.why)
	}
	for _, name := range []string{"BaseIntermediateOutputPath", "MSBuildProjectExtensionsPath", "UseArtifactsOutput", "ArtifactsPath", "ProjectToOverrideProjectExtensionsPath"} {
		files := []wire.File{
			accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")), empty("Directory.Build.targets"), empty("Directory.Packages.props"),
			pg("Directory.Build.props", "<"+name+">x</"+name+">"),
		}
		failsWith(t, prop(t, "Other", files...), "the import of obj/a.csproj.*.props, which "+name+" at Directory.Build.props:2 moves where errata does not follow")
	}
	off := []wire.File{
		accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><ImportProjectExtensionTargets>False</ImportProjectExtensionTargets>"+body[len("<PropertyGroup>"):])),
		empty("Directory.Build.targets"), empty("Directory.Packages.props"),
		pg("Directory.Build.props", "<ImportProjectExtensionProps>false</ImportProjectExtensionProps>"),
		pg("obj/a.csproj.x.props", "<W>objp</W>"), pg("obj/a.csproj.x.targets", "<V>objt</V>"),
	}
	same(t, prop(t, "V", off...), "a.csproj:2=body key V when project a.csproj")
	failsWith(t, prop(t, "W", off...), "no file of the entry sets $(W), and the SDK")
}

// An import errata cannot read, ahead of an implicit one, may have turned
// it off or moved it: what the implicit file sets, and what came between,
// is not literal. Planted breaks: implicitOn leaving the implicit import's
// values literal; implicitOn not tainting the values set between.
func TestAnUnreadImportLeavesTheImplicitOnesUnsure(t *testing.T) {
	files := implicitFiles(`<Import Project="$(SolutionDir)common.props" />
<PropertyGroup><LangVersion>10</LangVersion><W>1</W></PropertyGroup>`, "<PropertyGroup><LangVersion>12</LangVersion></PropertyGroup>")
	same(t, prop(t, "LangVersion", files...), "Directory.Build.targets:2=12 (not literal) key LangVersion when project a.csproj")
	same(t, prop(t, "W", files...), "a.csproj:3=1 (not literal) key W when project a.csproj")
}

// surveyed are the names of the survey's list in testdata/<list>, one a
// line, less the comments.
func surveyed(t *testing.T, list string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", list))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			names = append(names, l)
		}
	}
	return names
}

// Each property the SDK's props and targets may set over the files' value
// is not literal in a project the toolset's targets are imported into,
// whether the project or Directory.Build.targets sets it, and so is
// Directory.Build.targets' reference to it; another property stays
// literal, and so does the property in a project that imports no targets.
// The list is the survey's (package doc) on the .NET SDK 10.0.404, kept in
// testdata apart from the table, with a name of the toolset's own and a
// list of targets; the properties beside it are ones the SDK assigns only
// where they are empty. Planted breaks: each row of rewritten dropped;
// each rule of rewrittenName dropped; the rewrite before
// Directory.Build.targets dropped; the one after it dropped; rewrittenName
// comparing names in exact case.
func TestThePropertiesTheToolsetRewritesAreNotLiteral(t *testing.T) {
	names := append(surveyed(t, "rewritten-sdk-10.0.404.txt"), "_Mine", "MyDependsOn")
	if len(names) != 296 { // the survey's 295 on the .NET SDK 10.0.404 less the one implicitProps sets, and the two rules
		t.Fatalf("the survey lists %d names, want 294", len(names)-2)
	}
	for _, r := range names {
		t.Run(r, func(t *testing.T) {
			set := "<PropertyGroup><" + r + ">x</" + r + "><Nullable>y</Nullable></PropertyGroup>"
			files := implicitFiles(set, "<PropertyGroup><Read>$("+r+")</Read></PropertyGroup>")
			same(t, prop(t, r, files...), "a.csproj:2=x (not literal) key "+r+" when project a.csproj")
			if !slices.Contains(extensionPaths, r) && !slices.Contains(steering, r) { // which also move an import, so nothing is literal
				same(t, prop(t, "Nullable", files...), "a.csproj:2=y key Nullable when project a.csproj")
			}
			same(t, prop(t, "Read", files...), "Directory.Build.targets:2=$("+r+") (not literal) key Read when project a.csproj")
			files = implicitFiles("", set)
			same(t, prop(t, r, files...), "Directory.Build.targets:2=x (not literal) key "+r+" when project a.csproj")
			same(t, prop(t, r, accepttest.File("a.csproj", proj("", set))), "a.csproj:2=x key "+r+" when project a.csproj")
		})
	}
	for _, kept := range []string{"AssemblyName", "RootNamespace", "Version", "PackageId", "Nullable", "TreatWarningsAsErrors", "NoWarn", "ImplicitUsings", "Mine_", "DependsOnMe"} {
		set := "<PropertyGroup><" + kept + ">x</" + kept + "></PropertyGroup>"
		same(t, prop(t, kept, implicitFiles(set, "")...), "a.csproj:2=x key "+kept+" when project a.csproj")
	}
	// MSBuild compares the names of properties in any case.
	same(t, prop(t, "langversion", implicitFiles("<PropertyGroup><langversion>x</langversion></PropertyGroup>", "")...), "a.csproj:2=x (not literal) key langversion when project a.csproj")
}

// A property the SDK sets again only when another property, or the target
// framework, has some value is not literal wherever the files set it. Each
// row is a project MSBuild 18 (.NET SDK 10.0.404) evaluates to a value
// other than the file's, given beside it; the survey's single names at
// net10.0 never fire these. The rows from TargetsCurrent on are set by the
// workload manifests' targets, which every SDK project imports. Planted
// break: each row of rewritten dropped.
func TestARewriteThatHangsOnAnotherPropertyIsNotLiteral(t *testing.T) {
	for _, c := range []struct{ name, body, msbuild string }{
		{"LangVersion", "<EnablePreviewFeatures>true</EnablePreviewFeatures><LangVersion>10</LangVersion>", "Preview"},
		{"DocumentationFile", "<GenerateDocumentationFile>false</GenerateDocumentationFile><DocumentationFile>x.xml</DocumentationFile>", ""},
		{"OutputType", "<TargetType>Library</TargetType><OutputType>Exe</OutputType>", "Library"},
		{"RuntimeIdentifier", "<UseCurrentRuntimeIdentifier>true</UseCurrentRuntimeIdentifier><RuntimeIdentifier>linux-arm</RuntimeIdentifier>", "linux-x64"},
		{"RuntimeIdentifiers", "<PublishRuntimeIdentifier>linux-x64</PublishRuntimeIdentifier><RuntimeIdentifiers>linux-arm</RuntimeIdentifiers>", "linux-arm;linux-x64"},
		{"SuppressDependenciesWhenPacking", "<PackAsTool>true</PackAsTool><SuppressDependenciesWhenPacking>false</SuppressDependenciesWhenPacking>", "true"},
		{"AnalysisLevelSuffix", "<AnalysisLevel>8.0-recommended</AnalysisLevel><AnalysisLevelSuffix>minimum</AnalysisLevelSuffix>", "recommended"},
		{"AnalysisLevelPrefix", "<AnalysisLevel>8.0-recommended</AnalysisLevel><AnalysisLevelPrefix>7.0</AnalysisLevelPrefix>", "8.0"},
		{"TargetPlatformVersion", "<TargetFramework>net10.0-windows</TargetFramework><TargetPlatformVersion>10.0.19041.0</TargetPlatformVersion>", "7.0"},
		{"TargetsCurrent", "<TargetFramework>net10.0</TargetFramework><TargetsCurrent>x</TargetsCurrent>", "true"},
		{"TargetsNet9", "<TargetFramework>net9.0</TargetFramework><TargetsNet9>x</TargetsNet9>", "true"},
		{"WasmNativeWorkload", "<RuntimeIdentifier>browser-wasm</RuntimeIdentifier><WasmNativeWorkload>x</WasmNativeWorkload>", "false"},
		{"WasmNativeWorkloadAvailable", "<RuntimeIdentifier>browser-wasm</RuntimeIdentifier><WasmNativeWorkloadAvailable>x</WasmNativeWorkloadAvailable>", "false"},
		{"UsingBrowserRuntimeWorkload", "<RuntimeIdentifier>browser-wasm</RuntimeIdentifier><UsingBrowserRuntimeWorkload>x</UsingBrowserRuntimeWorkload>", "true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := prop(t, c.name, implicitFiles("<PropertyGroup>"+c.body+"</PropertyGroup>", "")...)
			if len(got.Values) != 1 || !got.Values[0].NotLiteral {
				t.Fatalf("got %s, want the file's value not literal, as MSBuild gives %q", shown(got), c.msbuild)
			}
		})
	}
}

// A request path that starts at / is refused at once, where the search
// upward for an implicit import never reached the top. Planted break:
// newFileSet taking the path, which ran until the deadline.
func TestAnAbsoluteRequestPathIsRefused(t *testing.T) {
	was := deadline
	deadline = 5 * time.Second
	t.Cleanup(func() { deadline = was })
	failsWith(t, prop(t, "V", accepttest.File("/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, ""))), "/a.csproj: an absolute path, and errata sends each file's path from the top of the repository")
}

// A property that selects the path of one of the toolset's imports, set by
// a file, makes MSBuild import the file it names, as MSBuild 18 (.NET SDK
// 10.0.404) does for CustomAfterMicrosoftCommonTargets and LanguageTargets
// set in the body, and for PublishProfile, which names a committed
// Properties/PublishProfiles/<name>.pubxml: every value, those of
// Directory.Build.targets too, is then not literal, naming the property.
// steering holds the survey's names, kept in testdata apart from the list.
// Planted breaks: a name dropped from steering; a name replaced by a
// duplicate; steered doing nothing; steered not run after
// Directory.Build.targets; steered not run at the props.
func TestAPropertyThatMovesAToolsetImportIsUnread(t *testing.T) {
	want := surveyed(t, "steering-sdk-10.0.404.txt")
	got := slices.Clone(steering)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("steering holds\n%s\nwant the survey's\n%s", strings.Join(got, " "), strings.Join(want, " "))
	}
	for _, name := range steering {
		files := implicitFiles("<PropertyGroup><V>1</V><"+name+">s.targets</"+name+"></PropertyGroup>", "<PropertyGroup><W>2</W></PropertyGroup>")
		same(t, prop(t, "V", files...), "a.csproj:2=1 (not literal) key V when project a.csproj")
		same(t, prop(t, "W", files...), "Directory.Build.targets:2=2 (not literal) key W when project a.csproj")
		failsWith(t, prop(t, "Other", files...), "the toolset's import of $("+name+"), which "+name+" at a.csproj:2 sets, and errata does not follow")
	}
	props := []wire.File{
		accepttest.File("a.csproj", proj("", `<Import Project="$(MSBuildToolsPath)\Microsoft.Common.props" /><PropertyGroup><V>1</V></PropertyGroup>`)),
		empty("Directory.Packages.props"), pg("Directory.Build.props", "<CustomBeforeMicrosoftCommonProps>s.props</CustomBeforeMicrosoftCommonProps>"),
	}
	failsWith(t, prop(t, "Other", props...), "the toolset's import of $(CustomBeforeMicrosoftCommonProps), which CustomBeforeMicrosoftCommonProps at Directory.Build.props:2 sets")
	same(t, prop(t, "V", props...), "a.csproj:2=1 key V when project a.csproj")
	// MSBuild gives V pub, from the profile, and LangVersion 12.
	profile := append(implicitFiles("<PropertyGroup><PublishProfile>P</PublishProfile><V>body</V><LangVersion>10</LangVersion></PropertyGroup>", ""),
		pg("Properties/PublishProfiles/P.pubxml", "<V>pub</V><LangVersion>12</LangVersion>"))
	same(t, prop(t, "V", profile...), "a.csproj:2=body (not literal) key V when project a.csproj")
	failsWith(t, prop(t, "Other", profile...), "the toolset's import of $(PublishProfile), which PublishProfile at a.csproj:2 sets")
}

// A property the SDK's props and targets fill where it is empty is not
// literal when a file sets it to the empty string, in a project that
// imports the toolset's targets, in any case of its name: MSBuild 18 (.NET
// SDK 10.0.404) gives AssemblyName a, the project's name, for
// <AssemblyName></AssemblyName> in the body. A value other than empty
// stays literal, and so does an empty one the toolset does not fill, and
// one in a project that imports no targets. filled holds the survey's
// names, kept in testdata apart from the list. Planted breaks: a name
// dropped from filled; rewrittenValue ignoring filled; rewrittenValue
// taking a value other than empty; filledNames keyed in exact case.
func TestAnEmptyPropertyTheToolsetFillsIsNotLiteral(t *testing.T) {
	byLower := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
	want, got := surveyed(t, "filled-sdk-10.0.404.txt"), slices.Clone(filled)
	slices.SortFunc(want, byLower)
	slices.SortFunc(got, byLower)
	if !slices.Equal(got, want) {
		t.Fatalf("filled holds\n%s\nwant the survey's\n%s", strings.Join(got, " "), strings.Join(want, " "))
	}
	for _, name := range filled {
		set := "<PropertyGroup><" + name + "></" + name + "></PropertyGroup>"
		if got := prop(t, name, implicitFiles(set, "")...); len(got.Values) != 1 || !got.Values[0].NotLiteral {
			t.Errorf("%s set empty: got %s, want the empty value not literal", name, shown(got))
		}
	}
	same(t, prop(t, "AssemblyName", accepttest.File("a.csproj", proj("", "<PropertyGroup><AssemblyName></AssemblyName></PropertyGroup>"))), "a.csproj:2= key AssemblyName when project a.csproj")
	same(t, prop(t, "AssemblyName", implicitFiles("<PropertyGroup><AssemblyName>x</AssemblyName></PropertyGroup>", "")...), "a.csproj:2=x key AssemblyName when project a.csproj")
	same(t, prop(t, "assemblyname", implicitFiles("<PropertyGroup><assemblyname></assemblyname></PropertyGroup>", "")...), "a.csproj:2= (not literal) key assemblyname when project a.csproj")
	same(t, prop(t, "Nullable", implicitFiles("<PropertyGroup><Nullable></Nullable></PropertyGroup>", "")...), "a.csproj:2= key Nullable when project a.csproj")
}

// A file that sets CustomAfterDirectoryBuildProps or
// CustomAfterDirectoryBuildTargets inside the implicit file it follows
// makes MSBuild import the file it names right after it: MSBuild 18 (.NET
// SDK 10.0.404) gives V cadbp, from the props one, and cadbt, from the
// targets one. errata does not follow it, so every value set before is not
// literal, naming the property. Planted breaks: followed doing nothing;
// followed not run; buildProps' after left empty; buildTargets' after left
// empty.
func TestAFileImportedAfterAnImplicitOneIsUnread(t *testing.T) {
	props := []wire.File{
		accepttest.File("a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")), empty("Directory.Packages.props"), empty("Directory.Build.targets"),
		pg("Directory.Build.props", "<V>dbp</V><CustomAfterDirectoryBuildProps>$(MSBuildThisFileDirectory)cadbp.props</CustomAfterDirectoryBuildProps>"),
		pg("cadbp.props", "<V>cadbp</V>"),
	}
	same(t, prop(t, "V", props...), "Directory.Build.props:2=dbp (not literal) key V when project a.csproj")
	failsWith(t, prop(t, "Other", props...), "the import after Directory.Build.props of $(CustomAfterDirectoryBuildProps), which CustomAfterDirectoryBuildProps at Directory.Build.props:2 sets, and errata does not follow")
	targets := append(implicitFiles("<PropertyGroup><V>body</V></PropertyGroup>",
		"<PropertyGroup><V>dbt</V><CustomAfterDirectoryBuildTargets>$(MSBuildThisFileDirectory)cadbt.targets</CustomAfterDirectoryBuildTargets></PropertyGroup>"),
		pg("cadbt.targets", "<V>cadbt</V>"))
	same(t, prop(t, "V", targets...), "Directory.Build.targets:2=dbt (not literal) key V when project a.csproj")
	failsWith(t, prop(t, "Other", targets...), "the import after Directory.Build.targets of $(CustomAfterDirectoryBuildTargets), which CustomAfterDirectoryBuildTargets at Directory.Build.targets:2 sets")
}

// A response file MSBuild reads before it evaluates a project,
// MSBuild.rsp beside it or Directory.Build.rsp there or above, may set
// any property as a global one, which no file's value overrides, so where
// the request holds one no value is literal, a package's version neither,
// in a project with an SDK or without, and a property no file sets is
// unknown, naming the file. Each row gives MSBuild 18's value (.NET SDK
// 10.0.404, on Linux) for <V>file</V> with -p:V=<the file's value>: both
// beside the project give MSBuild.rsp's. A name in another case counts
// too, as a file system that ignores case finds it; on Linux MSBuild gives
// file. MSBuild.rsp above the project is not read. Planted breaks:
// responses doing nothing; value ignoring global; propertyValue ignoring
// global; unset ignoring global; Directory.Build.rsp looked for beside the
// project alone; MSBuild.rsp looked for above it too; Directory.Build.rsp
// taking precedence; a name in another case passed over.
func TestAResponseFileLeavesNoValueLiteral(t *testing.T) {
	const v = "<PropertyGroup><V>file</V></PropertyGroup>\n<ItemGroup><PackageReference Include=\"X\" Version=\"1.0\" /></ItemGroup>"
	for _, c := range []struct {
		project string
		rsp     []string
		why     string
	}{
		{"a.proj", []string{"Directory.Build.rsp"}, "MSBuild reads the response file Directory.Build.rsp before it evaluates the project"},     // rsp
		{"sub/a.proj", []string{"Directory.Build.rsp"}, "MSBuild reads the response file Directory.Build.rsp before"},                          // rsp-above
		{"sub/a.proj", []string{"sub/Directory.Build.rsp", "Directory.Build.rsp"}, "the response file sub/Directory.Build.rsp before"},         // the nearest
		{"a.proj", []string{"MSBuild.rsp"}, "MSBuild reads the response file MSBuild.rsp before"},                                              // msbuildrsp
		{"a.proj", []string{"Directory.Build.rsp", "MSBuild.rsp"}, "MSBuild reads the response file MSBuild.rsp before"},                       // msbuildrsp
		{"a.proj", []string{"directory.build.rsp"}, "MSBuild reads directory.build.rsp as a response file where the file system ignores case"}, // file on Linux
		{"a.proj", []string{"msbuild.rsp"}, "MSBuild reads msbuild.rsp as a response file where the file system ignores case"},                 // file on Linux
	} {
		files := []wire.File{accepttest.File(c.project, proj("", v))}
		for _, r := range c.rsp {
			files = append(files, accepttest.File(r, "-p:V=rsp\n"))
		}
		same(t, prop(t, "V", files...), c.project+":2=file (not literal) key V when project "+c.project)
		same(t, pkg(t, "X", files...), c.project+":3=1.0 (not literal) key X when project "+c.project)
		failsWith(t, prop(t, "Other", files...), c.why)
		failsWith(t, prop(t, "Other", files...), "its -p: switches set global properties, which override every file's value, and one may set $(Other)")
	}
	above := []wire.File{accepttest.File("sub/a.proj", proj("", v)), accepttest.File("MSBuild.rsp", "-p:V=rsp\n")}
	same(t, prop(t, "V", above...), "sub/a.proj:2=file key V when project sub/a.proj")
	// MSBuild gives LangVersion 12 for -property:LangVersion=12.
	sdk := append(implicitFiles("<PropertyGroup><V>file</V></PropertyGroup>", ""), accepttest.File("Directory.Build.rsp", "-property:LangVersion=12\n"))
	same(t, prop(t, "V", sdk...), "a.csproj:2=file (not literal) key V when project a.csproj")
}

// Under a response file a package no reference names is unknown: the
// file's -p: switches may turn a condition, a Remove or central
// management. Each row gives MSBuild 18.9's references with the response
// file, and with -noautorsp none. Planted break: unreferenced passing
// over global.
func TestUnderAResponseFileAnAbsentPackageIsUnknown(t *testing.T) {
	const why = "its -p: switches set global properties, which override every file's value, and one may make the project reference X"
	useX := []wire.File{accepttest.File("a.proj", proj("", `<PropertyGroup><UseX>false</UseX></PropertyGroup>
<ItemGroup Condition="'$(UseX)'=='true'"><PackageReference Include="X" Version="1.0" /></ItemGroup>`)), accepttest.File("Directory.Build.rsp", "-p:UseX=true\n")}
	failsWith(t, pkg(t, "X", useX...), why) // X 1.0
	drop := []wire.File{accepttest.File("a.proj", proj("", `<PropertyGroup><Drop>true</Drop></PropertyGroup>
<ItemGroup><PackageReference Include="X" Version="1.0" /></ItemGroup>
<ItemGroup Condition="'$(Drop)'=='true'"><PackageReference Remove="X" /></ItemGroup>`)), accepttest.File("Directory.Build.rsp", "-p:Drop=false\n")}
	failsWith(t, pkg(t, "X", drop...), why) // X 1.0
	central := append(implicitFiles(`<PropertyGroup><TargetFramework>net10.0</TargetFramework></PropertyGroup>`, ""), accepttest.File("Directory.Build.rsp", "-p:ManagePackageVersionsCentrally=true\n"))
	central[2] = accepttest.File("Directory.Packages.props", proj("", `<ItemGroup><GlobalPackageReference Include="X" Version="1.0" /></ItemGroup>`))
	failsWith(t, pkg(t, "X", central...), why) // X, from NuGet.targets
	same(t, pkg(t, "X", useX[0]), "no value: no project of a.proj references the package X")
}

// importsFiles are an SDK project whose Directory.Build.props imports
// eng/Versions.props, which sets V, with the other implicit files, and
// more files beside them.
func importsFiles(more ...wire.File) []wire.File {
	return append([]wire.File{
		accepttest.File("src/App/App.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")),
		accepttest.File("Directory.Build.props", proj("", `<Import Project="eng/Versions.props" />`)),
		empty("Directory.Packages.props"), empty("Directory.Build.targets"),
	}, more...)
}

// A file the entry's imports name is one errata sends, so a project's own
// Import of it reads literal values; without the field errata does not
// send it, and with a list that leaves it out neither, so the import is
// one the kind cannot read and the value is not literal, the message
// naming the file to add. Planted breaks: built declaring no search for
// imports; the import message naming no imports.
func TestAnImportTheImportsFieldNamesIsRead(t *testing.T) {
	versions := pg("eng/Versions.props", "<V>1.0</V>")
	for _, imports := range []string{`["eng/Versions.props"]`, `["eng/*.props"]`, `["build/x.props", "eng/*.props"]`} {
		got := ext.Extract(t, `{"property": "V", "imports": `+imports+`}`, importsFiles(versions)...)
		same(t, got, "eng/Versions.props:2=1.0 key V when project src/App/App.csproj")
	}
	for _, spec := range []string{`{"property": "V"}`, `{"property": "V", "imports": ["eng/Other.props"]}`} {
		failsWith(t, ext.Extract(t, spec, importsFiles()...), `the import "eng/Versions.props" at Directory.Build.props:2, which errata cannot read: eng/Versions.props, which the entry does not send: errata sends the project, the files MSBuild imports implicitly, and the files the entry's imports name; add eng/Versions.props to imports`)
	}
}

// A file the entry's imports name is placed whether a project reads it or
// not, so one that no project imports leaves the values literal though
// its name is not ASCII alone; and a project the imports name, other than
// the entry's, is a file to import and gives no value of its own. Planted
// breaks: placed passing over listed; evaluate running every project.
func TestAFileTheImportsNameIsPlaced(t *testing.T) {
	more := []wire.File{pg("eng/Versions.props", "<V>1.0</V>"), empty("eng/Caf\u00e9.props"), accepttest.File("eng/b.csproj", proj("", "<PropertyGroup><V>b</V></PropertyGroup>"))}
	got := ext.Extract(t, `{"property": "V", "imports": ["eng/*"]}`, importsFiles(more...)...)
	same(t, got, "eng/Versions.props:2=1.0 key V when project src/App/App.csproj")
	got = ext.Extract(t, `{"property": "V", "imports": ["src/App/*"]}`, importsFiles(more[0])...)
	same(t, got, "eng/Versions.props:2=1.0 key V when project src/App/App.csproj")
}

// A file the entry's imports name where a folded search looks, in the
// project's directory, one above it or obj beside it in any spelling
// errata's fold matches, may be another spelling of a file MSBuild reads,
// so the stray rule decides there as it does without the field: on APFS
// MSBuild opens src/a/Directory.Build.prop\u017f as src/a/Directory.Build.props
// and reads near, and STRASSE.csproj.user as Stra\u00dfe.csproj's .user
// file. Elsewhere, as in src/a/sub, a listed file is placed. Planted
// breaks: placed counting every listed file; searched passing over the
// chain; searched passing over obj, or taking every directory beside the
// project.
func TestAListedFileWhereAFoldedSearchLooksMayBeAStray(t *testing.T) {
	near := []wire.File{
		accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "")),
		pg("Directory.Build.props", "<V>top</V>"),
	}
	const notLiteral = "Directory.Build.props:2=top (not literal) key V when project src/a/a.csproj"
	for _, c := range []struct{ stray, imports string }{
		{"src/a/Directory.Build.prop\u017f", `["src/a/*"]`},
		{"src/a/Directory.Build.prop\u017f", `["src/a/Directory.Build.prop\u017f"]`},
		{"Directory.Build.prop\u017f", `["*"]`},
		{"src/a/obj/a.csproj.x.prop\u017f", `["src/a/obj/*"]`},
		{"src/a/O\u200cBJ/a.csproj.x.prop\u017f", `["src/a/O\u200cBJ/*"]`},
	} {
		got := ext.Extract(t, `{"property": "V", "imports": `+c.imports+`}`, append(slices.Clone(near), pg(c.stray, "<V>near</V>"))...)
		same(t, got, notLiteral)
	}
	got := ext.Extract(t, `{"property": "V", "imports": ["src/a/sub/*"]}`, append(slices.Clone(near), pg("src/a/sub/Caf\u00e9.props", "<V>near</V>"))...)
	same(t, got, "Directory.Build.props:2=top key V when project src/a/a.csproj")
	strasse := []wire.File{accepttest.File("src/Stra\u00dfe/Stra\u00dfe.csproj", proj("", "<PropertyGroup><V>body</V></PropertyGroup>")), pg("src/Stra\u00dfe/STRASSE.csproj.user", "<V>user</V>")}
	got = ext.Extract(t, `{"property": "V", "imports": ["src/Stra\u00dfe/*"]}`, strasse...)
	same(t, got, "src/Stra\u00dfe/Stra\u00dfe.csproj:2=body (not literal) key V when project src/Stra\u00dfe/Stra\u00dfe.csproj")
}

// A fold spelling of an implicit file that a project imports by its own
// Import is a stray all the same, since MSBuild on a file system that
// ignores case or normalisation reads it a second time as the implicit
// file, or instead of a farther one: a long s, an NFD .user file, and
// STRASSE.csproj.user beside Straße.csproj. Planted break: strays passing
// over a file a project read.
func TestAFoldSpellingAProjectImportsIsAStray(t *testing.T) {
	for _, imports := range []string{"", `, "imports": ["src/a/*"]`} {
		files := []wire.File{
			accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<Import Project=\"Directory.Build.prop\u017f\" />")),
			pg("Directory.Build.props", "<V>top</V>"),
			pg("src/a/Directory.Build.prop\u017f", `<V Condition="'$(V)' == ''">near</V>`),
		}
		same(t, ext.Extract(t, `{"property": "V"`+imports+`}`, files...), "Directory.Build.props:2=top (not literal) key V when project src/a/a.csproj")
	}
	files := []wire.File{
		accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, `<Import Project="../../eng/x.props" />`)),
		pg("Directory.Build.props", "<V>top</V>"),
		accepttest.File("eng/x.props", proj("", "<Import Project=\"$(MSBuildProjectDirectory)/Directory.Build.prop\u017f\" />")),
		pg("src/a/Directory.Build.prop\u017f", `<V Condition="'$(V)' == ''">near</V>`),
	}
	same(t, ext.Extract(t, `{"property": "V", "imports": ["eng/*", "src/a/*"]}`, files...), "Directory.Build.props:2=top (not literal) key V when project src/a/a.csproj")
	cafe := []wire.File{
		accepttest.File("src/Caf\u00e9/Caf\u00e9.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><V>body</V></PropertyGroup><Import Project=\"Cafe\u0301.csproj.user\" />")),
		pg("src/Caf\u00e9/Cafe\u0301.csproj.user", "<V>$(V)x</V>"),
	}
	same(t, ext.Extract(t, `{"property": "V", "imports": ["src/Caf\u00e9/*"]}`, cafe...), "src/Caf\u00e9/Cafe\u0301.csproj.user:2=bodyx (not literal) key V when project src/Caf\u00e9/Caf\u00e9.csproj")
	strasse := []wire.File{
		accepttest.File("src/Stra\u00dfe/Stra\u00dfe.csproj", proj("", "<PropertyGroup><V>body</V></PropertyGroup><Import Project=\"STRASSE.csproj.user\" />")),
		pg("src/Stra\u00dfe/STRASSE.csproj.user", "<V>$(V)x</V>"),
	}
	same(t, ext.Extract(t, `{"property": "V", "imports": ["src/Stra\u00dfe/*"]}`, strasse...), "src/Stra\u00dfe/STRASSE.csproj.user:2=bodyx (not literal) key V when project src/Stra\u00dfe/Stra\u00dfe.csproj")
}

// An Import whose path ends in a separator names a directory, and MSBuild
// does not load the project (MSB4019), so the kind reads no value through
// it rather than the file the path names without the separator. Planted
// break: resolve passing a trailing separator.
func TestAnImportOfAPathEndingInASeparatorIsUnread(t *testing.T) {
	for _, imp := range []string{"eng/v.props/", `eng\v.props\`, "$(MSBuildThisFileDirectory)"} {
		files := []wire.File{
			accepttest.File("a.proj", proj("", `<PropertyGroup><V>0</V></PropertyGroup><Import Project="`+imp+`" />`)),
			pg("eng/v.props", "<V>1</V><W>1</W>"),
		}
		same(t, ext.Extract(t, `{"property": "V", "imports": ["eng/*"]}`, files...), "a.proj:2=0 (not literal) key V when project a.proj")
		failsWith(t, ext.Extract(t, `{"property": "W", "imports": ["eng/*"]}`, files...), "a path that ends in a separator, which names a directory, and MSBuild does not load the project (MSB4019)")
	}
}

// The message for an Import of a file errata does not send says to add it
// to imports, unless the field would refuse that entry: then it says why
// imports cannot list it. Planted break: addTo always advising the add.
func TestAnImportImportsCannotListSaysSo(t *testing.T) {
	for _, name := range []string{"a,b.props", "a{b}.props", "a[b].props"} {
		files := []wire.File{accepttest.File("a.proj", proj("", `<Import Project="eng/`+name+`" />`))}
		failsWith(t, prop(t, "V", files...), "eng/"+name+", which the entry does not send: errata sends the project, the files MSBuild imports implicitly, and the files the entry's imports name; imports cannot list it, since eng/"+name+" holds ")
	}
}

// GetPathOfFileAbove of a name other than the implicit ones is an import
// errata cannot read, though imports sent a file of that name above: a
// nearer one may lie unsent between. Planted break: fileAbove taking every
// name.
func TestGetPathOfFileAboveOfANameErrataDoesNotSearchUpIsUnread(t *testing.T) {
	files := []wire.File{
		accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, `<Import Project="$([MSBuild]::GetPathOfFileAbove('common.props'))" />`)),
		pg("common.props", "<V>top</V>"),
		empty("Directory.Packages.props"), empty("Directory.Build.targets"), empty("Directory.Build.props"),
	}
	failsWith(t, ext.Extract(t, `{"property": "V", "imports": ["common.props"]}`, files...), "GetPathOfFileAbove of common.props, which errata does not search for in each directory above the project, so it cannot tell which is the nearest; it searches there for Directory.Build.props, Directory.Packages.props, Directory.Build.targets, Directory.Build.rsp alone")
	files[0] = accepttest.File("src/a/a.csproj", proj(` Sdk="Microsoft.NET.Sdk"`, `<Import Project="$([MSBuild]::GetPathOfFileAbove('Directory.Build.rsp'))" />`))
	failsWith(t, prop(t, "V", files...), "GetPathOfFileAbove finds no Directory.Build.rsp at or above src/a, where errata searched for it")
}
