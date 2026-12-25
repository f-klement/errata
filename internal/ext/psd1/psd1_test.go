package psd1

import (
	"os"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// describe says the kind's name, its version, that it reads the files an
// entry names, and its fields.
func TestDescribeNamesTheKindAndItsFields(t *testing.T) {
	d := ext.Describe(t)
	if d.Name != Name || d.Version != Version || d.Where != wire.WhereFiles || len(d.Fields) != 2 || d.Fields[0].Name != "path" || !d.Fields[0].Required || d.Fields[1].Name != "as" {
		t.Fatalf("describe = %+v", d)
	}
}

// build writes the path one way and as only when it is set, describes
// values that may be not literal, records of the module fields for as:
// module, and refuses a spec it cannot read, saying why.
func TestBuildWritesTheSpecAndRefusesWhatItCannotRead(t *testing.T) {
	b := ext.Build(t, `{"path": "PrivateData['PSData'].Tags[*]"}`)
	if b.Error != nil || string(b.Spec) != `{"path":"PrivateData.PSData.Tags[*]"}` || b.Description.Label != "psd1, path PrivateData.PSData.Tags[*]" || !b.Description.NotLiteral || b.Description.Shape != wire.ShapeFlat {
		t.Fatalf("build = %s", accepttest.JSON(b))
	}
	b = ext.Build(t, `{"path": "RequiredModules", "as": "module"}`)
	if b.Error != nil || string(b.Spec) != `{"path":"RequiredModules","as":"module"}` || b.Description.Shape != wire.ShapeRecord || strings.Join(b.Description.Fields, ",") != "MaximumVersion,ModuleName,ModuleVersion,RequiredVersion" {
		t.Fatalf("build = %s", accepttest.JSON(b))
	}
	for spec, want := range map[string]string{
		`{}`:                                 "path is required",
		`{"path": ""}`:                       `path is ""`,
		`{"path": "a..b"}`:                   "column 3",
		`{"path": "a", "as": "map"}`:         `as is "map"; write module`,
		`{"path": "a", "fields": {}}`:        "fields",
		`{"path": "a[01]"}`:                  "an index is 0",
		`{"path": "a\u0007"}`:                "control character",
		`{"path": "ModuleVersion", "as": 1}`: "as",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: refused with %q, want it to name %q", spec, got, want)
		}
	}
}

// manifest is a module manifest of the facts a rule reads, each at a line
// a reader can count.
const manifest = `@{
    ModuleVersion = '1.2.3'
    PowerShellVersion = "5.1"
    RequiredModules = @(
        'Alpha'
        @{ ModuleName = 'Beta'; ModuleVersion = '2.0' }
        @{
            ModuleName = 'Gamma'
            RequiredVersion = '3.1.4'
        }
    )
    PrivateData = @{ PSData = @{ Tags = 'one', 'two'; Prerelease = 'beta1' } }
}
`

// The kind reads a manifest's facts at their lines, a key in any case,
// each tag of the list and each required module as a record, a bare name
// with empty versions, each field at its own line or the record's.
func TestTheKindReadsAManifestsFacts(t *testing.T) {
	for _, tc := range []struct{ spec, want string }{
		{`{"path": "ModuleVersion"}`, "c.psd1:2=1.2.3 [ModuleVersion]"},
		{`{"path": "moduleversion"}`, "c.psd1:2=1.2.3 [ModuleVersion]"},
		{`{"path": "POWERSHELLVERSION"}`, "c.psd1:3=5.1 [PowerShellVersion]"},
		{`{"path": "PrivateData.PSData.Prerelease"}`, "c.psd1:12=beta1 [PrivateData.PSData.Prerelease]"},
		{`{"path": "PrivateData.PSData.Tags[*]"}`, "c.psd1:12=one [PrivateData.PSData.Tags[0]]|c.psd1:12=two [PrivateData.PSData.Tags[1]]"},
		{`{"path": "PrivateData.PSData.Tags[1]"}`, "c.psd1:12=two [PrivateData.PSData.Tags[1]]"},
		{`{"path": "RequiredModules", "as": "module"}`, "c.psd1:5={MaximumVersion=@5 ModuleName=Alpha@5 ModuleVersion=@5 RequiredVersion=@5} [RequiredModules[0]]|" +
			"c.psd1:6={MaximumVersion=@6 ModuleName=Beta@6 ModuleVersion=2.0@6 RequiredVersion=@6} [RequiredModules[1]]|" +
			"c.psd1:7={MaximumVersion=@7 ModuleName=Gamma@8 ModuleVersion=@7 RequiredVersion=3.1.4@9} [RequiredModules[2]]"},
		{`{"path": "RequiredModules[1]", "as": "module"}`, "c.psd1:6={MaximumVersion=@6 ModuleName=Beta@6 ModuleVersion=2.0@6 RequiredVersion=@6} [RequiredModules[1]]"},
		{`{"path": "Missing"}`, "no value: nothing in c.psd1 matches the path Missing"},
		{`{"path": "RequiredModules[7]"}`, "no value: nothing in c.psd1 matches the path RequiredModules[7]"},
		{`{"path": "RequiredModules"}`, "error: c.psd1: RequiredModules selects an array at line 4, not a single value; add [*] to take its items"},
		{`{"path": "PrivateData"}`, "error: c.psd1: PrivateData selects a hashtable at line 12, not a single value; add [*] to take its values"},
	} {
		if got := strings.Join(cellsOf(t, tc.spec, manifest), "|"); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.spec, got, tc.want)
		}
	}
}

// [*] takes a lone value itself, as a manifest reads one value where it
// takes a list, and every value of a hashtable, each under its key as the
// file writes it.
func TestAllTakesALoneValueAndEveryValueOfAHashtable(t *testing.T) {
	got := strings.Join(cellsOf(t, `{"path": "Tags[*]"}`, "@{ Tags = 'solo' }"), "|")
	if got != "c.psd1:1=solo [Tags]" {
		t.Fatalf("a lone tag: %s", got)
	}
	got = strings.Join(cellsOf(t, `{"path": "[*]"}`, "@{\n  Pester = '5.5.0'\n  'Org/Repo' = 'v1'\n}"), "|")
	if got != `c.psd1:2=5.5.0 [Pester]|c.psd1:3=v1 [["Org/Repo"]]` {
		t.Fatalf("every value of the hashtable: %s", got)
	}
}

// Each kind of string reads as PowerShell reads it, each number as
// PowerShell writes its value, and $true, $false and $null as PowerShell
// writes them, so a value equals the text of the same fact elsewhere.
func TestEachLiteralReadsAsPowerShellReadsIt(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{`'it''s'`, "it's"},
		{`'a"b'`, `a"b`},
		{"\u2018x\u2019", "x"},
		{`"say ""hi"""`, `say "hi"`},
		{"\"a`tb`n`u{263A}`$x``\"", "a\tb\n\u263a$x`"},
		{`"cost: 5$"`, "cost: 5$"},
		{"@'\nit''s\n  $x\n'@", "it''s\n  $x"},
		{"@\"\r\na`tb\r\n\"\"\r\n\"@", "a\tb\r\n\"\""},
		{"@\"\n\"@", ""},
		{"0x10", "16"},
		{"0xFFFFFFFF", "-1"},
		{"0xFFFFFFFFl", "4294967295"},
		{"0b101", "5"},
		{"1kb", "1024"},
		{"-2MB", "-2097152"},
		{"007", "7"},
		{"+12", "12"},
		{"1.50", "1.5"},
		{".5", "0.5"},
		{"1e3", "1000"},
		{"0.0001", "0.0001"},
		{"0.00001", "1E-05"},
		{"1e15", "1E+15"},
		{"123456789012345.0", "123456789012345"},
		{"-0.0", "-0"},
		{"5e-324", "4.94065645841247E-324"},
		{"1e-310", "9.99999999999997E-311"},
		{"1e-308", "1E-308"},
		{"$true", "True"},
		{"$FALSE", "False"},
		{"$null", ""},
	} {
		got := strings.Join(cellsOf(t, `{"path": "v"}`, "@{ v = "+tc.value+" }"), "|")
		if got != "c.psd1:1="+tc.want+" [v]" {
			t.Errorf("%s: got %q, want the text %q", tc.value, got, tc.want)
		}
	}
}

// A value PowerShell computes or looks up is returned as the file writes
// it, not literal: a variable, a double quoted string that expands one,
// a number PowerShell writes in a form errata does not vouch for, and an
// @( ) that unrolls a variable, which may hold any number of items.
func TestAValuePowerShellComputesIsNotLiteral(t *testing.T) {
	for _, tc := range []struct{ value, path, want string }{
		{"$PSScriptRoot", "v", "c.psd1:1=$PSScriptRoot [v] not literal"},
		{"$env:HOME", "v", "c.psd1:1=$env:HOME [v] not literal"},
		{`"v$Version"`, "v", `c.psd1:1="v$Version" [v] not literal`},
		{`"${a}"`, "v", `c.psd1:1="${a}" [v] not literal`},
		{"@\"\n$x\n\"@", "v", "c.psd1:1=@\"\n$x\n\"@ [v] not literal"},
		{"99999999999999999999", "v", "c.psd1:1=99999999999999999999 [v] not literal"},
		{"0.1234567890123456", "v", "c.psd1:1=0.1234567890123456 [v] not literal"},
		{"1e400", "v", "c.psd1:1=1e400 [v] not literal"},
		{"@($a)", "v[0]", "c.psd1:1=@($a) [v] not literal"},
		{"'a', $b", "v[*]", "c.psd1:1=a [v[0]]|c.psd1:1=$b [v[1]] not literal"},
		{"\"`u{D800}`u{DC00}\"", "v", "c.psd1:1=\"`u{D800}`u{DC00}\" [v] not literal"},
		{"\"a$:b\"", "v", "c.psd1:1=\"a$:b\" [v] not literal"},
	} {
		got := strings.Join(cellsOf(t, `{"path": "`+tc.path+`"}`, "@{ v = "+tc.value+" }"), "|")
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.value, got, tc.want)
		}
	}
}

// Arrays read as PowerShell builds them: @( ) takes each statement's
// items one level out, a comma before a value makes an array of it, and
// an empty @( ) adds nothing.
func TestArraysReadAsPowerShellBuildsThem(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"@(@('a', 'b'))", "a|b"},
		{"@('a', 'b'\n'c'; 'd')", "a|b|c|d"},
		{"@(@()\n'x')", "x"},
		{"@(;'x';;)", "x"},
		{"'a',\n  'b'", "a|b"},
	} {
		var got []string
		for _, c := range cellsOf(t, `{"path": "v[*]"}`, "@{ v = "+tc.value+" }") {
			_, text, _ := strings.Cut(c, "=")
			got = append(got, strings.Fields(text)[0])
		}
		if strings.Join(got, "|") != tc.want {
			t.Errorf("%q: got %q, want %q", tc.value, got, tc.want)
		}
	}
	got := strings.Join(cellsOf(t, `{"path": "v[0][1]"}`, "@{ v = @(,@('a', 'b')) }"), "|")
	if got != "c.psd1:1=b [v[0][1]]" {
		t.Fatalf("a unary comma keeps the array whole: %s", got)
	}
}

// A file PowerShell refuses, or that holds what errata does not read,
// makes the rule unknown, naming the file and the line: a key written
// twice in any case, a command, a sub-expression, an unclosed string, and
// a file that is not UTF-8.
func TestAFilePowerShellRefusesMakesTheRuleUnknown(t *testing.T) {
	for _, tc := range []struct{ data, want string }{
		{"@{\n  Name = 'a'\n  NAME = 'b'\n}", `c.psd1:3: the key "NAME" is written twice in the hashtable; PowerShell compares keys without regard to case`},
		{"@{\n  v = Get-Date\n}", "c.psd1:2: a word that is not in quotes is a command to PowerShell; errata reads no command, so quote a string"},
		{"@{ v = \"$(Get-Date)\" }", "c.psd1:1: a double quoted string holds a sub-expression $( ), which runs a command; errata reads no command"},
		{"@{ v = 'open\n}", "c.psd1:1: the string is not closed by a single quote"},
		{"@{ v = 1 w = 2 }", "c.psd1:1: the pairs of a hashtable are separated by a line end or ;"},
		{"@{ v = 300y }", `c.psd1:1: errata reads a number with the type suffix l alone; "y" makes another type`},
		{"@{ v = 0x1FFFFFFFFFFFFFFFF }", "c.psd1:1: the number is past 64 bits"},
		{"@{ a-b = 1 }", `c.psd1:1: a key is followed by "-"; quote a key that holds it`},
		{"# nothing", "c.psd1:1: the file holds no hashtable, @{ }"},
		{"@{ v = 1 }\nGet-Date", "c.psd1:2: the hashtable is followed by more than space and comments"},
		{"@{ v = '\xff' }", "c.psd1: the file is not UTF-8, which errata reads a data file in"},
		{"@{\n  ff = 1\n  'ﬀ' = 2\n}", "c.psd1:3: the hashtable holds a key outside printable ASCII beside another key, which PowerShell may compare equal to it by the culture's rules"},
		{"@{\n  'é' = 1\n  b = 2\n}", "c.psd1:3: the hashtable holds a key outside printable ASCII beside another key, which PowerShell may compare equal to it by the culture's rules"},
		{"@{\n  ModuleVersion = 1\n  MODULEVERSION = 2\n}", `c.psd1:3: the key "MODULEVERSION" is written twice in the hashtable; PowerShell compares keys without regard to case`},
		{"@{\n  v = 1`\n}", "c.psd1:2: a backtick right after a number makes one word of them, which PowerShell does not read as data; put a blank before it"},
		{"@{\n  v = 0x10`\n}", "c.psd1:2: a backtick right after a number makes one word of them, which PowerShell does not read as data; put a blank before it"},
		{"@{ v = \"$:\" }", "c.psd1:1: $: in a double quoted string names no variable unless a name follows it"},
	} {
		got := strings.Join(cellsOf(t, `{"path": "v"}`, tc.data), "|")
		if got != "error: "+tc.want {
			t.Errorf("%q:\n got %s\nwant error: %s", tc.data, got, tc.want)
		}
	}
}

// A module specification the kind cannot read as PowerShell's
// ModuleSpecification would makes the rule unknown, and a field that is
// not a string makes its record not literal.
func TestAModuleSpecificationPowerShellRefusesMakesTheRuleUnknown(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"@{ ModuleName = 'A' }", "error: c.psd1:1: m names none of ModuleVersion, RequiredVersion and MaximumVersion, one of which a module specification needs"},
		{"@{ ModuleVersion = '1.0' }", "error: c.psd1:1: m names no ModuleName, which a module specification needs"},
		{"@{ ModuleName = 'A'; ModuleVersion = '1.0'; RequiredVersion = '1.0' }", "error: c.psd1:1: m names RequiredVersion beside ModuleVersion or MaximumVersion, which a module specification refuses"},
		{"@{ ModuleName = 'A'; Version = '1.0' }", `error: c.psd1:1: m holds the key "Version", which no module specification takes; it takes ModuleName, GUID, ModuleVersion, RequiredVersion and MaximumVersion`},
		{"@{ ModuleName = 'A'; ModuleVersion = @('1') }", "error: c.psd1:1: m: its ModuleVersion is no single value"},
		{"42", "error: c.psd1:1: m is no module specification: a module's name in quotes, or a hashtable of ModuleName and its version"},
		{"@{ ModuleName = 'A'; ModuleVersion = 1.0 }", "c.psd1:1={MaximumVersion=@1 ModuleName=A@1 ModuleVersion=1@1 RequiredVersion=@1} [m] not literal"},
		{"$name", "c.psd1:1={MaximumVersion=@1 ModuleName=$name@1 ModuleVersion=@1 RequiredVersion=@1} [m] not literal"},
		{"@{ ModuleName = 'A'; ModuleVersion = '1' }", `error: c.psd1:1: m: its ModuleVersion "1" is no version of two to four numbers, such as 1.0 or 1.2.3, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; ModuleVersion = '1.0-beta' }", `error: c.psd1:1: m: its ModuleVersion "1.0-beta" is no version of two to four numbers, such as 1.0 or 1.2.3, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; ModuleVersion = '1.2147483648' }", `error: c.psd1:1: m: its ModuleVersion "1.2147483648" is no version of two to four numbers, such as 1.0 or 1.2.3, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; RequiredVersion = '-1.0' }", `error: c.psd1:1: m: its RequiredVersion "-1.0" is no version of two to four numbers, such as 1.0 or 1.2.3, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; MaximumVersion = '1.*.*' }", `error: c.psd1:1: m: its MaximumVersion "1.*.*" is no version of two to four numbers, such as 1.0, nor one whose last part is *, such as 1.*, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; MaximumVersion = '' }", `error: c.psd1:1: m: its MaximumVersion "" is no version of two to four numbers, such as 1.0, nor one whose last part is *, such as 1.*, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = ''; ModuleVersion = '1.0' }", `error: c.psd1:1: m: its ModuleName "" is empty, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; GUID = 'nope'; ModuleVersion = '1.0' }", `error: c.psd1:1: m: its GUID "nope" is no GUID, which Test-ModuleManifest refuses`},
		{"@{ ModuleName = 'A'; MaximumVersion = '1.2.*' }", "c.psd1:1={MaximumVersion=1.2.*@1 ModuleName=A@1 ModuleVersion=@1 RequiredVersion=@1} [m]"},
		{"@{ ModuleName = 'A'; MaximumVersion = '*'; GUID = '{11111111-1111-1111-1111-111111111111}' }", "c.psd1:1={MaximumVersion=*@1 ModuleName=A@1 ModuleVersion=@1 RequiredVersion=@1} [m]"},
		{"@{ ModuleName = 'A'; ModuleVersion = ' 1.0 ' }", "c.psd1:1={MaximumVersion=@1 ModuleName=A@1 ModuleVersion= 1.0 @1 RequiredVersion=@1} [m] not literal"},
		{"@{ ModuleName = 'A'; ModuleVersion = '01.00' }", "c.psd1:1={MaximumVersion=@1 ModuleName=A@1 ModuleVersion=01.00@1 RequiredVersion=@1} [m] not literal"},
		{"@{ ModuleName = 'A'; MaximumVersion = '1*' }", "c.psd1:1={MaximumVersion=1*@1 ModuleName=A@1 ModuleVersion=@1 RequiredVersion=@1} [m] not literal"},
		{"@{ ModuleName = 'A'; ModuleVersion = '1.0'; GUID = ' 11111111111111111111111111111111' }", "c.psd1:1={MaximumVersion=@1 ModuleName=A@1 ModuleVersion=1.0@1 RequiredVersion=@1} [m] not literal"},
		{"@{ ModuleName = 'A'; ModuleVersion = '1.0'; RequiredVersion = $null }", "c.psd1:1={MaximumVersion=@1 ModuleName=A@1 ModuleVersion=1.0@1 RequiredVersion=@1} [m] not literal"},
		{"''", "c.psd1:1={MaximumVersion=@1 ModuleName=@1 ModuleVersion=@1 RequiredVersion=@1} [m] not literal"},
		{"$null", "no value: nothing in c.psd1 matches the path m"},
	} {
		got := strings.Join(cellsOf(t, `{"path": "m", "as": "module"}`, "@{ m = "+tc.value+" }"), "|")
		if got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.value, got, tc.want)
		}
	}
}

// The kind reads the three files the reference names: a module manifest,
// PSScriptAnalyzer settings and PSDepend requirements, each also asked of
// PowerShell in testdata/oracle.json.
func TestTheKindReadsTheThreeSampleFiles(t *testing.T) {
	for _, tc := range []struct{ file, spec, want string }{
		{"Tools.psd1", `{"path": "ModuleVersion"}`, "Tools.psd1:10=2.4.1 [ModuleVersion]"},
		{"Tools.psd1", `{"path": "PrivateData.PSData.Prerelease"}`, "Tools.psd1:49=beta2 [PrivateData.PSData.Prerelease]"},
		{"Tools.psd1", `{"path": "PrivateData.PSData.Tags[*]"}`, "Tools.psd1:45=build [PrivateData.PSData.Tags[0]]|Tools.psd1:45=release [PrivateData.PSData.Tags[1]]|Tools.psd1:45=ci\tcd [PrivateData.PSData.Tags[2]]"},
		{"Tools.psd1", `{"path": "RequiredModules[*]", "as": "module"}`, "Tools.psd1:32={MaximumVersion=@32 ModuleName=PSReadLine@32 ModuleVersion=@32 RequiredVersion=@32} [RequiredModules[0]]|" +
			"Tools.psd1:33={MaximumVersion=@33 ModuleName=Pester@33 ModuleVersion=5.5.0@33 RequiredVersion=@33} [RequiredModules[1]]|" +
			"Tools.psd1:34={MaximumVersion=@34 ModuleName=PSScriptAnalyzer@34 ModuleVersion=@34 RequiredVersion=1.22.0@34} [RequiredModules[2]]|" +
			"Tools.psd1:35={MaximumVersion=0.14.99@35 ModuleName=platyPS@35 ModuleVersion=0.14.0@35 RequiredVersion=@35} [RequiredModules[3]]"},
		{"PSScriptAnalyzerSettings.psd1", `{"path": "Rules.PSAvoidLongLines.MaximumLineLength"}`, "PSScriptAnalyzerSettings.psd1:23=120 [Rules.PSAvoidLongLines.MaximumLineLength]"},
		{"PSScriptAnalyzerSettings.psd1", `{"path": "Rules.PSUseCompatibleSyntax.TargetVersions[*]"}`, "PSScriptAnalyzerSettings.psd1:27=5.1 [Rules.PSUseCompatibleSyntax.TargetVersions[0]]|PSScriptAnalyzerSettings.psd1:27=7.4 [Rules.PSUseCompatibleSyntax.TargetVersions[1]]"},
		{"PSScriptAnalyzerSettings.psd1", `{"path": "IncludeDefaultRules"}`, "PSScriptAnalyzerSettings.psd1:4=True [IncludeDefaultRules]"},
		{"requirements.psd1", `{"path": "Pester"}`, "requirements.psd1:7=5.5.0 [Pester]"},
		{"requirements.psd1", `{"path": "PSScriptAnalyzer.Version"}`, "requirements.psd1:8=1.22.0 [PSScriptAnalyzer.Version]"},
		{"requirements.psd1", `{"path": "['Example/tools'].Version"}`, `requirements.psd1:12=v2.4.1 [["Example/tools"].Version]`},
	} {
		data, err := os.ReadFile("testdata/samples/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(cells(ext.Extract(t, tc.spec, wire.File{Path: tc.file, Data: data})), "|")
		if got != tc.want {
			t.Errorf("%s %s:\n got %s\nwant %s", tc.file, tc.spec, got, tc.want)
		}
	}
}

// Every file of a request is read, in order, and a file the path selects
// nothing in adds nothing.
func TestEveryFileIsReadInOrder(t *testing.T) {
	got := strings.Join(cells(ext.Extract(t, `{"path": "v"}`, accepttest.File("a.psd1", "@{ v = 'a' }"), accepttest.File("b.psd1", "@{ w = 1 }"), accepttest.File("c.psd1", "@{ V = 'c' }"))), "|")
	if got != "a.psd1:1=a [v]|c.psd1:1=c [V]" {
		t.Fatalf("got %s", got)
	}
	got = strings.Join(cells(ext.Extract(t, `{"path": "v"}`, accepttest.File("a.psd1", "@{}"), accepttest.File("b.psd1", "@{}"))), "|")
	if got != "no value: nothing in the 2 files matches the path v" {
		t.Fatalf("got %s", got)
	}
}
