package psd1

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what PowerShell
// made of it: testdata/oracle/oracle.ps1 asked PowerShell 7.6.11 and
// 7.4.6, each in a pod of an image pinned by digest (gen.go's header),
// under the image's culture, de-DE and tr-TR, and the case holds the
// answer they all give, or a refusal where any refuses. They differ only
// in the order of a hashtable's pairs, which errata does not read, in the
// wording of an error, and in the keys tr-TR compares equal. Seeds 8191 and 2357 were added after the
// reader agreed with the first four, and found one rule it lacked: a
// hexadecimal number is typed by its count of digits. The cases of
// probes.json, a review's and its fix's, found subnormal doubles, keys a
// culture compares equal to ASCII ones, a backtick after a number, $: in
// a string, a surrogate pair and module specifications Test-ModuleManifest
// refuses; its mix-mod cases are module lists where a literal record
// follows one that is not. Each case holds Import-PowerShellDataFile's
// value or its error, parse for a file its
// parser refuses and dynamic for one it will not evaluate as data, and for
// a manifest what Test-ModuleManifest read.
type oracleCase struct {
	Name     string    `json:"name"`
	Text     string    `json:"text"`
	Manifest bool      `json:"manifest"`
	Data     *psValue  `json:"data"`
	Error    string    `json:"error"`
	TMM      *tmmReply `json:"tmm"`
}

// psValue is a value as oracle.ps1 writes it: its type and its text as
// [string] writes it, or an array's items, or a hashtable's pairs.
type psValue struct {
	T string    `json:"t"`
	S string    `json:"s"`
	A []psValue `json:"a"`
	M []struct {
		K psValue `json:"k"`
		V psValue `json:"v"`
	} `json:"m"`
}

// tmmReply is what Test-ModuleManifest read of a manifest, or its error.
type tmmReply struct {
	Version   string `json:"version"`
	PSVersion string `json:"psversion"`
	Req       []struct{ N, V string }
	Tags      []string `json:"tags"`
	Pre       string   `json:"pre"`
	Err       string   `json:"err"`
}

// oracleCases are the cases of testdata/oracle.json.
func oracleCases(t *testing.T) []oracleCase {
	t.Helper()
	data, err := os.ReadFile("testdata/oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// The reader agrees with Import-PowerShellDataFile on every case: a file
// PowerShell's parser refuses, the reader refuses; one PowerShell will not
// evaluate as data, the reader refuses or reads a value not literal in;
// and of one PowerShell reads, the reader reads the same value, where a
// value not literal stands for any, or declines it for a reason it names
// as its own (a refusal marked designed). Planted breaks: a doubled single
// quote kept doubled; a hexadecimal number typed by its value, not its
// count of digits; .NET's form of a double taken as scientific from 1E-06
// down, not 1E-05; a double's shortest digits written, not its 15; a key
// outside ASCII beside an ASCII key read; a backtick after a number read;
// $: before a quote read as a variable; a surrogate pair vouched for.
func TestTheReaderAgreesWithImportPowerShellDataFile(t *testing.T) {
	cases := oracleCases(t)
	var failed []string
	designed := map[string]int{}
	for _, c := range cases {
		root, err := parseFile([]byte(c.Text), 1<<30)
		if why := judge(c, root, err); why != "" {
			failed = append(failed, fmt.Sprintf("%s: %s\n  %q", c.Name, why, c.Text))
		}
		var r *refusal
		if errors.As(err, &r) && r.designed && c.Error == "" {
			designed[r.why]++
		}
	}
	if len(failed) > 0 {
		t.Fatalf("%d of %d cases disagree with PowerShell:\n%s", len(failed), len(cases), strings.Join(failed[:min(len(failed), 40)], "\n"))
	}
	t.Logf("%d cases; the reader declined these, which PowerShell reads: %v", len(cases), designed)
}

// judge is why the reader's root or err disagrees with what PowerShell
// made of c, or "".
func judge(c oracleCase, root *node, err error) string {
	var r *refusal
	refused := errors.As(err, &r)
	switch {
	case err != nil && !refused:
		return "the reader failed with no refusal: " + err.Error()
	case c.Error == "parse" && !refused:
		return "PowerShell's parser refuses the file, and the reader reads it"
	case c.Error == "parse":
		return ""
	case c.Error == "dynamic" && !refused && !root.hasNotLiteral():
		return "PowerShell will not evaluate the file as data, and the reader vouches for every value"
	case c.Error == "dynamic":
		return ""
	case c.Error != "":
		return "PowerShell failed with an error the test does not know: " + c.Error
	case refused && !r.designed:
		return "PowerShell reads the file, and the reader refuses it as PowerShell would not: " + r.why
	case refused:
		return ""
	}
	return root.differs(*c.Data, "$")
}

// hasNotLiteral reports whether n or a node below it is not literal.
func (n *node) hasNotLiteral() bool {
	if n.kind == scalar {
		return !n.literal
	}
	return slices.ContainsFunc(n.items, (*node).hasNotLiteral) || slices.ContainsFunc(n.pairs, func(p pair) bool { return p.value.hasNotLiteral() })
}

// differs is where n differs from v, PowerShell's value at path, or "". A
// node not literal stands for any value.
func (n *node) differs(v psValue, path string) string {
	switch {
	case n.kind == scalar && !n.literal:
		return ""
	case n.kind == scalar:
		return n.scalarDiffers(v, path)
	case n.kind == array && v.T != "array" || n.kind == table && v.T != "table":
		return fmt.Sprintf("%s: the reader reads a %s, PowerShell a %s", path, n.kindName(), v.T)
	case n.kind == array:
		return n.itemsDiffer(v, path)
	}
	return n.pairsDiffer(v, path)
}

// kindName is n's kind as a message names it.
func (n *node) kindName() string { return [...]string{"scalar", "array", "table"}[n.kind] }

// scalarDiffers compares a literal scalar with PowerShell's value: a
// string with a String of the same text, and anything else with a value of
// another type whose [string] is the reader's text, null's being "".
func (n *node) scalarDiffers(v psValue, path string) string {
	switch {
	case v.T == "array" || v.T == "table":
		return fmt.Sprintf("%s: the reader reads the scalar %q, PowerShell a %s", path, n.text, v.T)
	case n.quoted != (v.T == "String"):
		return fmt.Sprintf("%s: the reader reads %q (quoted %v), PowerShell the %s %q", path, n.text, n.quoted, v.T, v.S)
	case n.text != v.S:
		return fmt.Sprintf("%s: the reader reads %q, PowerShell the %s %q", path, n.text, v.T, v.S)
	}
	return ""
}

// itemsDiffer compares an array's items one by one.
func (n *node) itemsDiffer(v psValue, path string) string {
	if len(n.items) != len(v.A) {
		return fmt.Sprintf("%s: the reader reads %d items, PowerShell %d", path, len(n.items), len(v.A))
	}
	for i, it := range n.items {
		if why := it.differs(v.A[i], fmt.Sprintf("%s[%d]", path, i)); why != "" {
			return why
		}
	}
	return ""
}

// pairsDiffer compares a hashtable's pairs by key, PowerShell's being in
// no order.
func (n *node) pairsDiffer(v psValue, path string) string {
	if len(n.pairs) != len(v.M) {
		return fmt.Sprintf("%s: the reader reads %d keys, PowerShell %d", path, len(n.pairs), len(v.M))
	}
	for _, p := range n.pairs {
		i := slices.IndexFunc(v.M, func(m struct {
			K psValue `json:"k"`
			V psValue `json:"v"`
		}) bool {
			return m.K.T == "String" && m.K.S == p.key
		})
		if i < 0 {
			return fmt.Sprintf("%s: the reader reads the key %q, which PowerShell does not", path, p.key)
		}
		if why := p.value.differs(v.M[i].V, path+"."+p.key); why != "" {
			return why
		}
	}
	return ""
}

// Of every manifest Test-ModuleManifest loads, the kind reads the version,
// the PowerShell version, the required modules, the tags and the
// prerelease Test-ModuleManifest reads, where it vouches for them; of
// every manifest whose RequiredModules Test-ModuleManifest refuses as no
// module specification, the kind refuses them or reads a record it does
// not vouch for. Planted breaks:
// a module's RequiredVersion read as another key; RequiredVersion taken
// beside ModuleVersion; a version of one part taken; a version with
// blanks around it vouched for; a GUID of no form taken; an empty
// ModuleName taken; an empty MaximumVersion taken; $null read as a
// module; RequiredVersion = $null refused beside ModuleVersion; after a
// record not literal, a literal record's ModuleVersion, RequiredVersion
// or ModuleName read wrong; after a record whose name is a number, a
// literal record's ModuleVersion or ModuleName read wrong; the version of
// a literal record read wrong where a later record names its module too.
func TestTheKindAgreesWithTestModuleManifest(t *testing.T) {
	checked := 0
	for _, c := range oracleCases(t) {
		if !c.Manifest || c.TMM == nil {
			continue
		}
		if _, err := parseFile([]byte(c.Text), 1<<30); err != nil {
			var r *refusal
			if c.TMM.Err == "" && errors.As(err, &r) && !r.designed {
				t.Errorf("%s: Test-ModuleManifest loads the manifest, and the reader refuses it: %v", c.Name, err)
			}
			continue
		}
		checked++
		if why := manifestDiffers(t, c); why != "" {
			t.Errorf("%s: %s\n%s", c.Name, why, c.Text)
		}
	}
	t.Logf("%d manifests checked", checked)
}

// manifestDiffers is where the kind's reading of c differs from
// Test-ModuleManifest's, or "".
func manifestDiffers(t *testing.T, c oracleCase) string {
	t.Helper()
	file := wire.File{Path: "m.psd1", Data: []byte(c.Text)}
	mods, modErr := readSpec(t, `{"path": "RequiredModules", "as": "module"}`, file)
	if strings.Contains(c.TMM.Err, "'RequiredModules' member is not valid") {
		if modErr == nil && !slices.ContainsFunc(mods, func(v wire.Value) bool { return v.NotLiteral }) {
			return "Test-ModuleManifest refuses RequiredModules, and the kind vouches for every record"
		}
		return ""
	}
	if c.TMM.Err != "" {
		return ""
	}
	for _, f := range []struct{ path, want string }{{"ModuleVersion", c.TMM.Version}, {"PowerShellVersion", c.TMM.PSVersion}, {"PrivateData.PSData.Prerelease", c.TMM.Pre}} {
		if why := flatDiffers(t, f.path, file, []string{f.want}); why != "" {
			return why
		}
	}
	if why := flatDiffers(t, "PrivateData.PSData.Tags[*]", file, c.TMM.Tags); why != "" {
		return why
	}
	return modulesDiffer(c, mods, modErr)
}

// readSpec is the values the spec reads in f, or the read's error.
func readSpec(t *testing.T, raw string, f wire.File) ([]wire.Value, error) {
	t.Helper()
	s, err := parseSpec(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s.read(f, wire.MaxValues, 1<<30)
}

// flatDiffers compares the values path reads in f with want, a value not
// literal standing for any, and a value missing for "".
func flatDiffers(t *testing.T, path string, f wire.File, want []string) string {
	t.Helper()
	vs, err := readSpec(t, `{"path": "`+path+`"}`, f)
	if err != nil {
		return path + ": " + err.Error()
	}
	if len(vs) == 0 && slices.Equal(want, []string{""}) || len(vs) == 0 && len(want) == 0 {
		return ""
	}
	if len(vs) != len(want) {
		return fmt.Sprintf("%s: the kind reads %d values, Test-ModuleManifest %q", path, len(vs), want)
	}
	for i, v := range vs {
		if !v.NotLiteral && *v.Text != want[i] {
			return fmt.Sprintf("%s: the kind reads %q, Test-ModuleManifest %q", path, *v.Text, want[i])
		}
	}
	return ""
}

// modulesDiffer compares the kind's module records with the modules
// Test-ModuleManifest lists, each once: the names in the order they are
// first named, a record of an empty name naming none, and for each name,
// the version of the record that first names it, RequiredVersion's before
// ModuleVersion's, which is the one Test-ModuleManifest lists. A record not
// literal still places its name where the file writes the name as a
// literal string: its version alone is unknown, and the name is matched
// as any other. Where a record's name is unknown too, only the list's
// shape can place the records: a list as long as the records names each
// once, so the record at each place is the module there; and a shorter
// list fails the comparison, since a literal record could then be matched
// to the wrong module.
func modulesDiffer(c oracleCase, mods []wire.Value, err error) string {
	if err != nil {
		return "RequiredModules: Test-ModuleManifest loads them, and the kind refuses: " + err.Error()
	}
	recs, why := moduleRecords(c.Text, mods)
	switch {
	case why != "":
		return why
	case slices.ContainsFunc(recs, func(r moduleRecord) bool { return !r.named }):
		return modulesByPlace(c, recs)
	}
	return modulesByName(c, recs)
}

// moduleRecord is what the test knows of one module record: its name and
// whether the name is known, and its version and whether that is known.
type moduleRecord struct {
	name, version  string
	named, literal bool
}

// moduleRecords is what the test knows of each of mods, the records the
// kind read of text's RequiredModules, or why they cannot be lined up with
// the file. A literal record's name and version are the kind's; a record
// not literal is named where text writes its ModuleName as a literal
// string.
func moduleRecords(text string, mods []wire.Value) ([]moduleRecord, string) {
	items := requiredModules(text)
	if len(items) != len(mods) {
		return nil, fmt.Sprintf("RequiredModules: the kind reads %d records of %d specifications", len(mods), len(items))
	}
	recs := make([]moduleRecord, len(mods))
	for i, m := range mods {
		f := map[string]string{}
		for _, p := range m.Data.Map {
			f[p.Key] = *p.Value.Scalar
		}
		recs[i] = moduleRecord{name: f["ModuleName"], version: cmp.Or(f["RequiredVersion"], f["ModuleVersion"]), named: true, literal: !m.NotLiteral}
		if m.NotLiteral {
			recs[i].name, recs[i].named = literalName(items[i])
		}
	}
	return recs, ""
}

// requiredModules is the module specifications text's RequiredModules
// holds: an array's items, none for $null, or the value itself.
func requiredModules(text string) []*node {
	root, err := parseFile([]byte(text), 1<<30)
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(root.pairs, func(p pair) bool { return strings.EqualFold(p.key, "RequiredModules") })
	switch {
	case i < 0 || root.pairs[i].value.isNull():
		return nil
	case root.pairs[i].value.kind == array:
		return root.pairs[i].value.items
	}
	return []*node{root.pairs[i].value}
}

// literalName is the name a module specification writes as a literal
// string, and whether it writes one.
func literalName(n *node) (string, bool) {
	if n.kind == table {
		i := slices.IndexFunc(n.pairs, func(p pair) bool { return strings.EqualFold(p.key, "ModuleName") })
		if i < 0 {
			return "", false
		}
		n = n.pairs[i].value
	}
	return n.text, n.kind == scalar && n.literal && n.quoted
}

// modulesByName compares records whose names are all known with
// Test-ModuleManifest's list: the names, first named first, a record of an
// empty name naming none, and each literal record that first names its
// module at that module's version. A record that names a module named
// before it has no place of its own in the list, which holds nothing of
// it to compare.
func modulesByName(c oracleCase, recs []moduleRecord) string {
	var names []string
	first := map[string]moduleRecord{}
	for _, r := range recs {
		if _, ok := first[r.name]; ok || r.name == "" {
			continue
		}
		names = append(names, r.name)
		first[r.name] = r
	}
	if len(names) != len(c.TMM.Req) {
		return fmt.Sprintf("RequiredModules: the kind names %q, Test-ModuleManifest %+v", names, c.TMM.Req)
	}
	for i, n := range names {
		if r := first[n]; n != c.TMM.Req[i].N || r.literal && r.version != c.TMM.Req[i].V {
			return fmt.Sprintf("RequiredModules[%d]: the kind reads %s at %q, Test-ModuleManifest %+v", i, n, r.version, c.TMM.Req[i])
		}
	}
	return ""
}

// modulesByPlace compares records, one or more of them of a name not
// known, with Test-ModuleManifest's list by place. The place is certain
// only where the list holds a module for each record: no record then
// names a module another names, nor an empty name, so the record at each
// place is the module first named there. A shorter list fails, since
// which module a record names is then a guess. Each literal record is
// compared with the module at its place, name and version, and each other
// record known by name with its name.
func modulesByPlace(c oracleCase, recs []moduleRecord) string {
	if len(recs) != len(c.TMM.Req) {
		return fmt.Sprintf("RequiredModules: a record's name is not literal, and Test-ModuleManifest lists %d modules of %d records, so the records cannot be matched with them: %+v", len(c.TMM.Req), len(recs), c.TMM.Req)
	}
	for i, r := range recs {
		req := c.TMM.Req[i]
		if r.named && r.name != req.N || r.literal && r.version != req.V {
			return fmt.Sprintf("RequiredModules[%d]: the kind reads %s at %q, Test-ModuleManifest %+v", i, r.name, r.version, req)
		}
	}
	return ""
}

// The comparison of module records passes no wrong literal record, after
// a record not literal or beside one whose name is unknown, and fails
// where it cannot place the records. Planted breaks: a shorter list taken
// by place; records of an unknown name passed unread; a literal record's
// version not compared by name.
func TestTheModuleComparisonPassesNoWrongLiteral(t *testing.T) {
	type req = struct{ N, V string }
	for _, tc := range []struct {
		modules string
		req     []req
		differs bool
	}{
		{"@(@{ModuleName='Alpha';ModuleVersion='01.0'}, @{ModuleName='Beta';ModuleVersion='2.0'})", []req{{"Alpha", "1.0"}, {"Beta", "2.0"}}, false},
		{"@(@{ModuleName='Alpha';ModuleVersion='01.0'}, @{ModuleName='Beta';ModuleVersion='2.0'})", []req{{"Alpha", "1.0"}, {"Beta", "2.1"}}, true},
		{"@('', @{ModuleName='Beta';ModuleVersion='2.0'})", []req{{"Gamma", "2.0"}}, true},
		{"@(@{ModuleName=42;ModuleVersion='1.0'}, @{ModuleName='Beta';ModuleVersion='2.0'})", []req{{"42", "1.0"}, {"Beta", "2.0"}}, false},
		{"@(@{ModuleName=42;ModuleVersion='1.0'}, @{ModuleName='Beta';ModuleVersion='2.0'})", []req{{"42", "1.0"}, {"Beta", "2.1"}}, true},
		{"@(@{ModuleName=42;ModuleVersion='1.0'}, @{ModuleName='Beta';ModuleVersion='2.0'})", []req{{"42", "1.0"}, {"Delta", "2.0"}}, true},
		{"@('', @{ModuleName=42;ModuleVersion='1.0'}, 'Beta')", []req{{"42", "1.0"}, {"Beta", ""}}, true},
		{"@('Alpha', @{ModuleName=42;ModuleVersion='1.0'}, 'Alpha')", []req{{"Alpha", ""}, {"42", "1.0"}}, true},
		{"@(@{ModuleName='Gamma';ModuleVersion='3.0'}, 'Gamma')", []req{{"Gamma", ""}}, true},
	} {
		text := "@{\n  ModuleVersion = '1.0'\n  RequiredModules = " + tc.modules + "\n}\n"
		mods, err := readSpec(t, `{"path": "RequiredModules", "as": "module"}`, wire.File{Path: "m.psd1", Data: []byte(text)})
		why := modulesDiffer(oracleCase{Text: text, TMM: &tmmReply{Req: tc.req}}, mods, err)
		if (why != "") != tc.differs {
			t.Errorf("%s against %+v: differs %v, want %v: %s", tc.modules, tc.req, why != "", tc.differs, why)
		}
	}
}
