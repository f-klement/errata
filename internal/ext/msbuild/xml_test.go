package msbuild

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A file errata cannot read as an MSBuild project is an error naming it
// and the line: XML that does not parse, a DOCTYPE, another root, another
// namespace, another encoding, a second root. Planted breaks: the DOCTYPE
// let through; the root's name not checked; a second root let through.
func TestAFileErrataCannotReadIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"<Project>\n<PropertyGroup>\n</Project>":   "a.csproj:3: ",
		"<!DOCTYPE p [<!ENTITY e 'x'>]><Project/>": "a.csproj:1: a <!DOCTYPE",
		"<Root/>":                      "a.csproj:1: the root element is <Root>",
		`<Project xmlns="urn:other"/>`: "a.csproj:1: <Project> is in the namespace urn:other",
		`<?xml version="1.0" encoding="latin1"?><Project/>`: "declares the encoding latin1",
		"\xff\xfe<\x00P\x00/\x00>\x00":                      "a.csproj: the file is UTF-16",
		"":                                                  "a.csproj:",
		"<Project/><Project/>":                              "a.csproj:1: a second root element",
		"<Project><PropertyGroup><V>&undefined;</V></PropertyGroup>": "a.csproj:1: ",
	} {
		got := prop(t, "V", accepttest.File("a.csproj", data))
		if got.Error == nil || !strings.HasPrefix(*got.Error, "a.csproj") || !strings.Contains(*got.Error, want) {
			t.Errorf("%q: got %q, want an error with %q", data, shown(got), want)
		}
	}
}

// A project in MSBuild's namespace, with a UTF-8 byte order mark, which
// encoding/xml passes over, and a UTF-8 declaration, reads as one without.
// Planted break: MSBuild's namespace refused as another.
func TestAProjectInMSBuildsNamespaceReads(t *testing.T) {
	data := "\xef\xbb\xbf<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<Project ToolsVersion=\"15.0\" xmlns=\"http://schemas.microsoft.com/developer/msbuild/2003\">\n<PropertyGroup><V>1</V></PropertyGroup>\n</Project>"
	same(t, prop(t, "V", accepttest.File("a.csproj", data)), "a.csproj:3=1 key V when project a.csproj")
}

// An attribute's value is at the line it starts on, and one written across
// lines, or with a tab, is not literal. Planted break: attrsOf giving each
// attribute the element's line.
func TestAnAttributeIsAtTheLineItsValueStartsOn(t *testing.T) {
	f := accepttest.File("a.csproj", "<Project>\n<ItemGroup>\n<PackageReference\n  Include=\"A\"\n  Version=\"1\" />\n<PackageReference Include=\"B\" Version=\"1\n\" />\n</ItemGroup>\n</Project>")
	same(t, pkg(t, "A", f), "a.csproj:5=1 key A when project a.csproj")
	same(t, pkg(t, "B", f), "a.csproj:6=1\n (not literal) key B when project a.csproj")
}

// The nodes a file may hold, how deep they nest, the elements the
// evaluations visit and the bytes their values hold are bounded by
// max_bytes, each an error naming the file and how to raise it. Planted
// breaks: the node limit not checked; expandAt spending nothing.
func TestTheWorkIsBoundedByMaxBytes(t *testing.T) {
	wide := accepttest.File("a.csproj", "<Project><PropertyGroup>"+strings.Repeat("<V>1</V>", 100)+"</PropertyGroup></Project>")
	failsWith(t, ext.Within(300).Extract(t, `{"property": "V"}`, wide), "a.csproj:1: the file holds more than 100 elements and attributes")
	deep := accepttest.File("a.csproj", "<Project><ProjectExtensions>"+strings.Repeat("<a>", 1001)+strings.Repeat("</a>", 1001)+"</ProjectExtensions></Project>")
	failsWith(t, ext.Within(1<<30).Extract(t, `{"property": "V"}`, deep), "a.csproj:1: the elements nest more than 1000 deep")
	doubling := "<Project><PropertyGroup><V>xxxxxxxxxxxxxxxx</V>" + strings.Repeat("<V>$(V)$(V)</V>", 20) + "</PropertyGroup></Project>"
	failsWith(t, ext.Within(1<<16).Extract(t, `{"property": "V"}`, accepttest.File("a.csproj", doubling)), "a.csproj: the values the projects expand hold more than 65536 bytes")
	shared := []wire.File{accepttest.File("b.props", "<Project>"+strings.Repeat("<PropertyGroup/>", 50)+"</Project>")}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		shared = append(shared, accepttest.File(name+".csproj", `<Project><Import Project="b.props"/></Project>`))
	}
	failsWith(t, ext.Within(200).Extract(t, `{"property": "V"}`, shared...), "d.csproj: evaluating the projects visits more than 200 elements")
}

// An attribute MSBuild knows, written in another case, is refused, as
// MSBuild refuses the project: on an item, a task and every other element
// it parses. An item's or an item definition's attribute of another name
// is metadata in any case, a task's is a parameter, and what
// ProjectExtensions holds is not checked. Planted breaks: misnamed finding
// none; an item checked against every known attribute; a task checked
// against every known attribute; ProjectExtensions checked.
func TestAKnownAttributeInAnotherCaseIsRefused(t *testing.T) {
	for body, want := range map[string]string{
		`<ItemGroup><PackageReference include="X" Version="1.0" /></ItemGroup>`:                                         "a.csproj:2: <PackageReference> writes the attribute include, which MSBuild knows only as Include",
		`<ItemGroup><PackageReference Include="X" update="X" /></ItemGroup>`:                                            "the attribute update, which MSBuild knows only as Update",
		`<PropertyGroup condition="false"><V>1</V></PropertyGroup>`:                                                     "<PropertyGroup> writes the attribute condition",
		`<Import project="x.props" />`:                                                                                  "<Import> writes the attribute project, which MSBuild knows only as Project",
		`<ItemGroup><PackageReference Include="X"><Version CONDITION="true">1</Version></PackageReference></ItemGroup>`: "<Version> writes the attribute CONDITION",
	} {
		failsWith(t, pkg(t, "X", accepttest.File("a.csproj", proj("", body))), want)
	}
	f := accepttest.File("a.csproj", proj("", `<ItemGroup><PackageReference Include="X" Version="1.0" project="p" sdk="s" name="n" /></ItemGroup>
<ItemDefinitionGroup><Compile project="p" version="v" /></ItemDefinitionGroup>
<Target Name="T"><Message include="x" /><ItemGroup><Compile Include="a" sdk="s" /></ItemGroup></Target>
<ProjectExtensions><VisualStudio Include="x"><Flavor project="y" /></VisualStudio></ProjectExtensions>`))
	same(t, pkg(t, "X", f), "a.csproj:2=1.0 key X when project a.csproj")
}

// Each element takes the attributes ProjectParser.cs gives it and refuses
// any other (MSB4066); an item, or an item definition, takes others as
// metadata unless the name has a prefix or starts with _, and takes an
// xmlns of MSBuild's namespace or the empty one as metadata; a task takes
// others as parameters; the Project, a When and an Sdk element take any.
// Each row is a project MSBuild 18 (.NET SDK 10.0.404) refuses, or loads,
// as written, except one: MSBuild loads an item whose xmlns is another
// namespace, such as urn:x, with xmlns as metadata, and the plugin refuses
// it, since the element is then in that namespace, which the extractor rule
// allows. Planted breaks: each shape's attribute list given an extra
// name; metadataName passing each case; metadataName refusing xmlns;
// refuses passing a shape that
// takes only its own; UsingTask's Task body taken as free.
func TestAnAttributeMSBuildDoesNotTakeIsRefused(t *testing.T) {
	refused := map[string]string{
		`<PropertyGroup Foo="x"/>`:                                                                                                              "<PropertyGroup> writes the attribute Foo, which MSBuild does not take on this element (MSB4066)",
		`<PropertyGroup><V Foo="x">1</V></PropertyGroup>`:                                                                                       "<V> writes the attribute Foo",
		`<PropertyGroup><V label="x">1</V></PropertyGroup>`:                                                                                     "<V> writes the attribute label, which MSBuild knows only as Label",
		`<ItemGroup><I Include="a" _x="1"/></ItemGroup>`:                                                                                        "<I> writes the attribute _x, which MSBuild refuses as metadata, since it reserves the names that start with _",
		`<ItemGroup><I Include="a"><M Foo="1">1</M></I></ItemGroup>`:                                                                            "<M> writes the attribute Foo",
		`<ItemDefinitionGroup><I Include="x"/></ItemDefinitionGroup>`:                                                                           "<I> writes the attribute Include, which MSBuild takes on an item and refuses on an item definition",
		`<ItemDefinitionGroup><I _x="1"/></ItemDefinitionGroup>`:                                                                                "<I> writes the attribute _x",
		`<Import Project="i.props" Foo="x"/>`:                                                                                                   "<Import> writes the attribute Foo",
		`<ImportGroup Foo="x"><Import Project="i.props"/></ImportGroup>`:                                                                        "<ImportGroup> writes the attribute Foo",
		`<Target Name="T" Foo="x"/>`:                                                                                                            "<Target> writes the attribute Foo",
		`<Target Name="T" beforetargets="x"/>`:                                                                                                  "<Target> writes the attribute beforetargets, which MSBuild knows only as BeforeTargets",
		`<Target Name="T"><Message Text="hi"><Output TaskParameter="Text" PropertyName="Q" Foo="x"/></Message></Target>`:                        "<Output> writes the attribute Foo",
		`<Target Name="T"><Message Text="hi"/><OnError ExecuteTargets="X" Foo="x"/></Target>`:                                                   "<OnError> writes the attribute Foo",
		`<Target Name="T"><Message Text="hi" condition="true"/></Target>`:                                                                       "<Message> writes the attribute condition, which MSBuild knows only as Condition",
		`<UsingTask TaskName="X" AssemblyFile="x.dll" Foo="x"/>`:                                                                                "<UsingTask> writes the attribute Foo",
		`<UsingTask taskname="X" AssemblyFile="x.dll"/>`:                                                                                        "<UsingTask> writes the attribute taskname, which MSBuild knows only as TaskName",
		`<UsingTask TaskName="X" AssemblyFile="x.dll" TaskFactory="F"><ParameterGroup Foo="x"/><Task/></UsingTask>`:                             "<ParameterGroup> writes the attribute Foo",
		`<UsingTask TaskName="X" AssemblyFile="x.dll" TaskFactory="F"><ParameterGroup><A required="true"/></ParameterGroup><Task/></UsingTask>`: "<A> writes the attribute required, which MSBuild knows only as Required",
		`<UsingTask TaskName="X" AssemblyFile="x.dll" TaskFactory="F"><Task Foo="x"/></UsingTask>`:                                              "<Task> writes the attribute Foo",
		`<Choose Label="l"><When Condition="true"/></Choose>`:                                                                                   "<Choose> writes the attribute Label",
		`<Choose><When Condition="false"/><Otherwise Label="l"/></Choose>`:                                                                      "<Otherwise> writes the attribute Label",
		`<Choose><When Condition="false"/><Otherwise Condition="true"/></Choose>`:                                                               "<Otherwise> writes the attribute Condition",
		`<ProjectExtensions Foo="x"><A b="c"/></ProjectExtensions>`:                                                                             "<ProjectExtensions> writes the attribute Foo",
		`<ProjectExtensions Label="x"/>`:                                                                                                        "<ProjectExtensions> writes the attribute Label",
		`<PropertyGroup xmlns:x="urn:x" x:foo="1"/>`:                                                                                            "<PropertyGroup> writes the attribute xmlns:x",
		`<PropertyGroup xmlns="http://schemas.microsoft.com/developer/msbuild/2003"/>`:                                                          "<PropertyGroup> writes the attribute xmlns,",
		`<ItemGroup><I Include="a" x:foo="1" xmlns:x="urn:x"/></ItemGroup>`:                                                                     "<I> writes the attribute urn:x:foo, which MSBuild refuses as metadata, since it is no element name",
		`<ItemGroup><I Include="a" xmlns:q="urn:q"/></ItemGroup>`:                                                                               "<I> writes the attribute xmlns:q, which MSBuild refuses as metadata",
		`<ItemGroup><I Include="a" xmlns="urn:x"/></ItemGroup>`:                                                                                 "<I> is in the namespace urn:x",
		`<PropertyGroup xml:space="preserve"/>`:                                                                                                 "<PropertyGroup> writes the attribute http://www.w3.org/XML/1998/namespace:space, which MSBuild does not take",
	}
	for body, want := range refused {
		failsWith(t, prop(t, "V", accepttest.File("a.csproj", proj("", body)), empty("i.props")), "a.csproj:2: "+want)
	}
	for _, body := range []string{
		`<PropertyGroup Condition="true" Label="l"><W Condition="true" Label="l">1</W></PropertyGroup>`,
		`<ItemGroup Condition="true" Label="l"><I Include="a" Condition="true" Label="l" Exclude="b" KeepDuplicates="true" Foo="m"><M Condition="true" Label="l">1</M></I><I Remove="a" MatchOnMetadata="Foo" MatchOnMetadataOptions="PathLike"/><I Update="a" KeepMetadata="Foo" /><I Include="c" RemoveMetadata="Foo"/></ItemGroup>`,
		`<ItemDefinitionGroup Condition="true" Label="l"><I Condition="true" Label="l" M="1"><N Condition="true" Label="l">1</N></I></ItemDefinitionGroup>`,
		`<Import Project="i.props" Condition="true" Label="l"/>`,
		`<ImportGroup Condition="true" Label="l"><Import Project="i.props"/></ImportGroup>`,
		`<Target Name="T" Condition="true" Label="l" Inputs="a" Outputs="b" KeepDuplicateOutputs="true" DependsOnTargets="X" BeforeTargets="Y" AfterTargets="Z" Returns="r"><PropertyGroup Condition="true" Label="l"><P Condition="true">1</P></PropertyGroup><ItemGroup Label="l"><I Include="a" M="1"/></ItemGroup><Message Text="hi" Condition="true" ContinueOnError="true" MSBuildRuntime="CurrentRuntime" MSBuildArchitecture="CurrentArchitecture" Foo="p" xmlns:x="urn:x" x:foo="1"><Output TaskParameter="Text" PropertyName="Q" Condition="true" Label="l"/></Message><OnError ExecuteTargets="X" Condition="true" Label="l"/></Target>`,
		`<UsingTask TaskName="X" AssemblyFile="x.dll" Condition="true" Label="l" TaskFactory="RoslynCodeTaskFactory" Architecture="x64" Runtime="NET" RequiredPlatform="x" RequiredRuntime="x" Override="true"><ParameterGroup><A ParameterType="System.String" Output="true" Required="false"/></ParameterGroup><Task Evaluate="false"><Code Type="Fragment" Language="cs" Foo="1">x</Code></Task></UsingTask>`,
		`<Choose><When Condition="true" Label="l" Foo="x"/></Choose>`,
		`<ItemGroup><I Include="a" xmlns="http://schemas.microsoft.com/developer/msbuild/2003"/></ItemGroup>`,
		`<ItemDefinitionGroup><I xmlns=""/></ItemDefinitionGroup>`,
	} {
		same(t, prop(t, "V", accepttest.File("a.csproj", proj(` Foo="1"`, body+"<PropertyGroup><V>1</V></PropertyGroup>")), empty("i.props")), "a.csproj:2=1 key V when project a.csproj")
	}
	sdk := accepttest.File("a.csproj", proj("", `<Sdk Name="Microsoft.NET.Sdk" Foo="x"/><PropertyGroup><V>1</V></PropertyGroup>`))
	same(t, prop(t, "V", sdk), "a.csproj:2=1 key V when project a.csproj")
	spaced := accepttest.File("a.csproj", proj(` xmlns="http://schemas.microsoft.com/developer/msbuild/2003"`, `<ItemGroup><I Include="a" xmlns=""/></ItemGroup><PropertyGroup><V>1</V></PropertyGroup>`))
	same(t, prop(t, "V", spaced), "a.csproj:2=1 key V when project a.csproj")
}

// An element MSBuild does not take inside its parent makes it refuse the
// project (MSB4067), so it has no value; where MSBuild takes any child, or
// does not parse its children, an unknown one is taken. Each row is a
// project MSBuild 18 (.NET SDK 10.0.404) refuses, or loads, as written.
// A Target takes any other child as a task, the names of MSBuild's
// elements too, except an ItemDefinitionGroup (MSB4163), and only
// OnErrors after an OnError (MSB4038). A Project takes one
// ProjectExtensions (MSB4079); a Target takes any number, as tasks.
// Text other than white space, a CDATA section, even of white space, and a
// processing instruction go only where MSBuild reads a value or parses
// nothing (MSB4067). The second Target of the last loaded row reads its
// own children, not the first's OnError, which only the pop of seen in
// end keeps apart. Planted breaks: admit taking a nil shape as free; each
// shape here that takes only its own children given a free one; a
// Target's refused list emptied; code naming MSB4067 for every child;
// order passing over last, or over once; child recording no sibling; end
// leaving seen unpopped; chars taking text everywhere, or refusing white
// space, or a CDATA section of white space passed over; instruction taking
// one everywhere, or refusing one in a property's value.
func TestAnElementMSBuildDoesNotTakeIsRefused(t *testing.T) {
	refused := map[string]string{
		`<Foo/>`:                              "<Foo> is no element MSBuild takes inside <Project> (MSB4067)",
		`<propertygroup/>`:                    "<propertygroup> is no element MSBuild takes inside <Project>",
		`<Choose><Foo/><Otherwise/></Choose>`: "<Foo> is no element MSBuild takes inside <Choose>",
		`<Choose><When Condition="true"><Foo/></When></Choose>`:                                           "<Foo> is no element MSBuild takes inside <When>",
		`<Choose><When Condition="false"/><Otherwise><Foo/></Otherwise></Choose>`:                         "<Foo> is no element MSBuild takes inside <Otherwise>",
		`<ImportGroup><Foo/></ImportGroup>`:                                                               "<Foo> is no element MSBuild takes inside <ImportGroup>",
		`<Import Project="i.props" Condition="false"><Foo/></Import>`:                                     "<Foo> is no element MSBuild takes inside <Import>",
		`<UsingTask TaskName="T" AssemblyFile="a.dll"><Foo/></UsingTask>`:                                 "<Foo> is no element MSBuild takes inside <UsingTask>",
		`<Target Name="X"><Foo><Bar/></Foo></Target>`:                                                     "<Bar> is no element MSBuild takes inside <Foo>",
		`<Target Name="X"><Foo><Output TaskParameter="a" PropertyName="b"><Bar/></Output></Foo></Target>`: "<Bar> is no element MSBuild takes inside <Output>",
		`<Target Name="X"><OnError ExecuteTargets="Y"><Bar/></OnError></Target>`:                          "<Bar> is no element MSBuild takes inside <OnError>",
		`<Target Name="X"><ItemDefinitionGroup/></Target>`:                                                "<ItemDefinitionGroup> is no element MSBuild takes inside <Target> (MSB4163)",
		`<Target Name="X"><OnError ExecuteTargets="Y"/><Message Text="m"/></Target>`:                      "<Message> inside <Target> follows <OnError>, which MSBuild takes only after every other child (MSB4038)",
		`<Target Name="X"><OnError ExecuteTargets="Y"/><PropertyGroup><W>1</W></PropertyGroup></Target>`:  "<PropertyGroup> inside <Target> follows <OnError>",
		`<Target Name="X"><OnError ExecuteTargets="Y"/><onerror/></Target>`:                               "<onerror> inside <Target> follows <OnError>",
		`<ProjectExtensions/><ProjectExtensions/>`:                                                        "<ProjectExtensions> inside <Project> is a second <ProjectExtensions>, and MSBuild takes one (MSB4079)",
		`<ProjectExtensions/><ItemGroup/><ProjectExtensions><A/></ProjectExtensions>`:                     "<ProjectExtensions> inside <Project> is a second <ProjectExtensions>",
		`x`:                                                                  `<Project> holds the text "x", and MSBuild takes only elements there (MSB4067)`,
		`<?foo bar?>`:                                                        "<Project> holds a processing instruction <?foo?>, and MSBuild takes only elements there (MSB4067)",
		`<PropertyGroup>x</PropertyGroup>`:                                   `<PropertyGroup> holds the text "x"`,
		`<PropertyGroup><?foo?></PropertyGroup>`:                             "<PropertyGroup> holds a processing instruction <?foo?>",
		`<ItemGroup> x </ItemGroup>`:                                         `<ItemGroup> holds the text "x"`,
		`<ItemGroup><![CDATA[ ]]></ItemGroup>`:                               "<ItemGroup> holds a CDATA section",
		`<ItemGroup><?foo?></ItemGroup>`:                                     "<ItemGroup> holds a processing instruction <?foo?>",
		`<ItemGroup><I Include="a">x</I></ItemGroup>`:                        `<I> holds the text "x"`,
		`<ItemGroup><I Include="a"><M>1</M>x</I></ItemGroup>`:                `<I> holds the text "x"`,
		`<ItemDefinitionGroup>x</ItemDefinitionGroup>`:                       `<ItemDefinitionGroup> holds the text "x"`,
		`<ItemDefinitionGroup><I>x</I></ItemDefinitionGroup>`:                `<I> holds the text "x"`,
		`<Choose><?foo?><When Condition="true"/></Choose>`:                   "<Choose> holds a processing instruction <?foo?>",
		`<Choose><When Condition="true">x</When></Choose>`:                   `<When> holds the text "x"`,
		`<Choose><When Condition="true"><?foo?></When></Choose>`:             "<When> holds a processing instruction <?foo?>",
		`<Choose><When Condition="false"/><Otherwise>x</Otherwise></Choose>`: `<Otherwise> holds the text "x"`,
		`<ImportGroup>x</ImportGroup>`:                                       `<ImportGroup> holds the text "x"`,
		`<Import Project="i.props">x</Import>`:                               `<Import> holds the text "x"`,
		`<UsingTask TaskName="T" AssemblyFile="a.dll">x</UsingTask>`:         `<UsingTask> holds the text "x"`,
		`<UsingTask TaskName="T" AssemblyFile="a.dll" TaskFactory="F"><ParameterGroup>x</ParameterGroup><Task/></UsingTask>`: `<ParameterGroup> holds the text "x"`,
		`<Target Name="X">x</Target>`:                                                                                    `<Target> holds the text "x"`,
		`<Target Name="X"><OnError ExecuteTargets="Y"/><![CDATA[c]]></Target>`:                                           "<Target> holds a CDATA section",
		`<Target Name="X"><OnError ExecuteTargets="Y"/><?foo?></Target>`:                                                 "<Target> holds a processing instruction <?foo?>",
		`<Target Name="X"><OnError ExecuteTargets="Y">x</OnError></Target>`:                                              `<OnError> holds the text "x"`,
		`<Target Name="X"><Message Text="m">x</Message></Target>`:                                                        `<Message> holds the text "x"`,
		`<Target Name="X"><Message Text="m"><Output TaskParameter="Text" PropertyName="Q">x</Output></Message></Target>`: `<Output> holds the text "x"`,
	}
	for body, want := range refused {
		failsWith(t, prop(t, "V", accepttest.File("a.csproj", proj("", "<PropertyGroup><V>1</V></PropertyGroup>"+body)), empty("i.props")), "a.csproj:2: "+want)
	}
	for _, body := range []string{
		`<Sdk Name="Microsoft.NET.Sdk"><Foo/></Sdk>`,
		`<Choose><When Condition="true"><Choose><When Condition="true"/></Choose></When></Choose>`,
		`<UsingTask TaskName="T" AssemblyFile="a.dll" TaskFactory="F"><ParameterGroup><Foo><Bar/></Foo></ParameterGroup><Task><Foo condition="a"/></Task></UsingTask>`,
		`<Target Name="X"><Foo/></Target>`,
		`<Target Name="X"><Choose/><Import/><ImportGroup/><UsingTask/><Target/><ProjectExtensions/><Sdk/><When/></Target>`,
		`<PropertyGroup><W><Foo condition="a"/></W></PropertyGroup>`,
		`<ItemGroup><I Include="a"><M><N/></M></I></ItemGroup>`,
		`<ItemDefinitionGroup><I><M>1</M></I></ItemDefinitionGroup>`,
		`<ProjectExtensions><Foo><Bar condition="a"/></Foo></ProjectExtensions>`,
		`<Target Name="X"><OnError ExecuteTargets="Y"/><OnError ExecuteTargets="Z"/></Target>`,
		`<Target Name="X"><Message Text="m"/><OnError ExecuteTargets="Y"/><!-- c --></Target>`,
		`<Target Name="X"><ProjectExtensions/><ProjectExtensions/></Target><ProjectExtensions/>`,
		"<PropertyGroup>&#32;&#10;\u00a0\t</PropertyGroup><ItemGroup>\n</ItemGroup><!-- c -->",
		`<Target Name="X">   </Target><ProjectExtensions><?foo?>x<![CDATA[y]]></ProjectExtensions>`,
		`<PropertyGroup><W>a<?foo?>b</W></PropertyGroup><ItemGroup><I Include="a"><M>t</M></I></ItemGroup>`,
		`<UsingTask TaskName="T" AssemblyFile="a.dll" TaskFactory="F"><ParameterGroup><P>x</P></ParameterGroup><Task>code</Task></UsingTask>`,
		`<Target Name="X"><OnError ExecuteTargets="Y"/></Target><Target Name="Z"><Message Text="m"/></Target>`,
	} {
		same(t, prop(t, "V", accepttest.File("a.csproj", proj("", "<PropertyGroup><V>1</V></PropertyGroup>"+body)), empty("i.props")), "a.csproj:2=1 key V when project a.csproj")
	}
}

// A Target records an OnError once however many it holds, so order reads
// a Target of n OnErrors in linear time, not quadratic. Planted break:
// child recording every OnError.
func TestATargetRecordsItsOnErrorsOnce(t *testing.T) {
	p := &parser{open: []*node{{name: "Target"}}, shapes: []*shape{projectShape.kid("Target")}, seen: [][]string{nil}}
	for range 3 {
		if _, err := p.child("OnError", 1); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.seen[0]) != 1 {
		t.Fatalf("seen %q, want one OnError", p.seen[0])
	}
}
