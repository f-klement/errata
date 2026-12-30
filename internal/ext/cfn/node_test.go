package cfn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A file CloudFormation would not read as errata reads it is refused,
// naming the file and the line, so the rule is unknown rather than given a
// value: a YAML alias or merge key, which CloudFormation does not read; a
// key written twice, which it leaves undefined; a key that is no plain
// string; more than one document; a top that is no mapping; a file that is
// not UTF-8, or holds a line break errata does not count; one nested past
// the limit; and one that does not parse. Planted breaks, each its row's:
// convert passing an alias; checkKey passing <<, a repeated key, a tagged
// key; parseYAML reading only the first document; parseDocument taking a
// list; yamlBreaks missing LS; object passing a repeated key; the depth
// checked against twice the limit.
func TestAFileErrataCannotReadAsCloudFormationIsRefused(t *testing.T) {
	deep := "a: " + strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1) + "\n"
	deepJSON := `{"a": ` + strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1) + "}"
	for _, c := range []struct{ name, data, want string }{
		{"t.yaml", "a: &x 1\nb: *x\n", "t.yaml:2: alias *x: CloudFormation reads no YAML alias"},
		{"t.yaml", "a: {x: 1}\nb:\n  <<: {x: 2}\n", "t.yaml:3: a merge key (<<)"},
		{"t.yaml", "a: 1\na: 2\n", `t.yaml:2: the key "a" is repeated in one mapping`},
		{"t.yaml", "? [a]\n: 1\n", "t.yaml:1: a key is a mapping, a list or an alias"},
		{"t.yaml", "!!str a: 1\n", `t.yaml:1: the key "a" carries the tag !!str`},
		{"t.yaml", "a: 1\n---\nb: 2\n", "t.yaml: holds more than one YAML document"},
		{"t.yaml", "- a\n", "t.yaml:1: the file is no mapping of sections"},
		{"t.yaml", "!Foo {a: 1}\n", "t.yaml:1: the file is no mapping of sections"},
		{"t.yaml", "", "t.yaml: is empty"},
		{"t.yaml", "# only\n", "t.yaml: is empty, or holds only comments"},
		{"t.yaml", "a: \xff\n", "t.yaml: is not UTF-8"},
		{"t.yaml", "a: 1\nb: x\u2028y\n", `t.yaml:2: holds "\u2028"`},
		{"t.yaml", "a: x\u0085y\n", `t.yaml:1: holds "\u0085"`},
		{"t.yaml", "a: [1\n", "t.yaml: "},
		{"t.yaml", deep, "t.yaml:1: nested more than 1000 levels deep"},
		{"t.json", `{"a": 1, "a": 2}`, `t.json:1: the key "a" is repeated in one object`},
		{"t.json", "[1]", "t.json:1: the file is no mapping of sections"},
		{"t.json", deepJSON, "t.json:1: nested more than 1000 levels deep"},
	} {
		failsWith(t, ext.Extract(t, `{"key": "a"}`, accepttest.File(c.name, c.data)), c.want)
	}
}

// A plain key YAML 1.1 types is refused, naming the line: CloudFormation's
// loaders keep the typed value as the key, so cfn-lint and PyYAML read
// True: as the bool True, 010: as the int 8, and refuse ~: as a null key,
// where errata names each by its text. The rows are the 116 texts of the
// YAML reader's key corpus and what PyYAML, ruamel.yaml (safe and round
// trip), SnakeYAML and cfn-lint each made of a plain key of the text in a
// pod: every text one of them types, or names by another text, is refused,
// and of the texts all five read as written only those numberish refuses
// on the safe side, such as .5a and 1.2.3, are; y, Y, n, N and =, which
// all five read as written, are read. A quoted key of any text is read.
// Planted breaks: typedKey refusing no key; typedKey without yaml11Words,
// which passed yes and ~; checkKey refusing a quoted key too; numberChars
// without the tab; an empty stringKeys; keyLiteral as scalarLiteral,
// which named no plain y.
func TestAPlainKeyYAML11TypesIsRefused(t *testing.T) {
	loaders := map[string]map[string][]string{}
	for _, name := range []string{"pyyaml", "snakeyaml", "cfn-lint"} {
		loaders[name] = keyRows(t, name+".jsonl")
	}
	safeSide := ".5a 0B101 0O17 0X10 0b 0o 0x 1.0.0 1.2.3 1:60 1e 2001-1-1"
	var over []string
	for text, py := range loaders["pyyaml"] {
		named := [][2]string{{py[1], py[2]}, {py[3], py[4]}, {py[5], py[6]}}
		for _, name := range []string{"snakeyaml", "cfn-lint"} {
			r := loaders[name][text]
			named = append(named, [2]string{r[1], r[2]})
		}
		typed := slices.ContainsFunc(named, func(n [2]string) bool {
			return !slices.Contains([]string{"str", "String", "str_node"}, n[0]) || n[1] != text
		})
		got := ext.Extract(t, `{"key": "a"}`, accepttest.File("t.yaml", text+": 1\na: 2\n"))
		refused := got.Error != nil && strings.Contains(*got.Error, "t.yaml:1: the key "+strconv.Quote(text)+", not quoted, may be a boolean")
		switch {
		case typed && !refused:
			t.Errorf("the key %q, which a loader types (%q), is not refused: %q", text, named, shown(got))
		case !typed && refused:
			over = append(over, text)
		case !typed && got.Error != nil:
			t.Errorf("the key %q, which every loader reads as written: %q", text, shown(got))
		}
		if quoted := shown(ext.Extract(t, `{"key": "a"}`, accepttest.File("t.yaml", "'"+text+"': 1\na: 2\n"))); len(quoted) != 1 || quoted[0] != "t.yaml:2=2 key a" {
			t.Errorf("the key %q quoted: %q", text, quoted)
		}
	}
	slices.Sort(over)
	if strings.Join(over, " ") != safeSide {
		t.Errorf("refused on the safe side %q, want %q", strings.Join(over, " "), safeSide)
	}
	// A timestamp may part its date and time with a tab: cfn-lint 1.64.0
	// read this key as a datetime in a pod.
	tab := "2001-12-14\t21:59:43"
	if got := ext.Extract(t, `{"key": "a"}`, accepttest.File("t.yaml", tab+": 1\na: 2\n")); got.Error == nil || !strings.Contains(*got.Error, "t.yaml:1: the key "+strconv.Quote(tab)+", not quoted") {
		t.Errorf("the key %q, which cfn-lint reads as a datetime: %q", tab, shown(got))
	}
	// YAML 1.1 lists y and n as booleans and = as its value key, but no
	// loader measured types any of them as a key: each names its key by
	// the text, by name, under [*] and as a parameter's name.
	for _, text := range []string{"y", "Y", "n", "N", "="} {
		f := accepttest.File("t.yaml", "a: 1\n"+text+": x\n")
		for _, spec := range []string{`{"key": "[\"` + text + `\"]"}`, `{"key": "[*]"}`} {
			got := shown(ext.Extract(t, spec, f))
			if want := "t.yaml:2=x key " + text; !strings.HasPrefix(got[len(got)-1]+" ", want+" ") {
				t.Errorf("%s: the key %q, which every loader reads as written: got %q, want %q", spec, text, got, want)
			}
		}
		param := accepttest.File("t.yaml", "Parameters:\n  "+text+":\n    Type: String\n")
		if got := shown(ext.Extract(t, `{"names": "targets"}`, param)); got[0] != "t.yaml:2="+text+" key Parameters" {
			t.Errorf("the parameter %q: got %q", text, got)
		}
	}
}

// keyRows is the rows of the oracle file name of the YAML reader's key
// corpus, each a JSON array of strings, by the text it starts with,
// without the row that names the loader's release.
func keyRows(t *testing.T, name string) map[string][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "extract", "yaml", "testdata", "keys", name))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string][]string{}
	for line := range strings.Lines(string(data)) {
		var row []string
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("%s: %q: %v", name, line, err)
		}
		if !strings.HasPrefix(row[0], "#") {
			rows[row[0]] = row
		}
	}
	if len(rows) != 116 {
		t.Fatalf("%s holds %d rows, want 116", name, len(rows))
	}
	return rows
}

// The line of a value is the line it starts on as errata counts lines, in
// YAML and in JSON, with LF and CRLF line ends; a JSON value's line is
// that of its first byte past the colon. Planted break: next counting the
// line from the offset before the colon.
func TestAValueIsAtTheLineItStartsOn(t *testing.T) {
	for name, data := range map[string]string{
		"t.yaml": "a: 1\r\nb:\r\n  c: x\r\n",
		"t.json": "{\"a\": 1,\r\n \"b\":\r\n {\"c\":\n\n \"x\"}}",
	} {
		want := map[string]string{"t.yaml": "t.yaml:3=x key c", "t.json": "t.json:5=x key c"}[name]
		same(t, ext.Extract(t, `{"key": "b.c"}`, accepttest.File(name, data)), want)
	}
}

// The nodes a file may hold are bounded by max_bytes before it is parsed,
// one for every 7 bytes of YAML, 8 of JSON and 3 of TOML, as errata's own
// readers bound theirs. Planted breaks: yamlNodes counting no ":"; check
// comparing against max_bytes itself.
func TestTheNodesAFileMayHoldAreBounded(t *testing.T) {
	data := "a: [" + strings.Repeat("1,", 100) + "1]\n"
	n := yamlNodes.count([]byte(data))
	if r := ext.Within(n*7).Extract(t, `{"key": "a[0]"}`, accepttest.File("t.yaml", data)); r.Error != nil {
		t.Errorf("at the limit: %s", *r.Error)
	}
	failsWith(t, ext.Within(n*7-1).Extract(t, `{"key": "a[0]"}`, accepttest.File("t.yaml", data)), "t.yaml: may hold 210 nodes, past the limit of 209, one for every 7 bytes of max_bytes")
	failsWith(t, ext.Within(16).Extract(t, `{"key": "a"}`, accepttest.File("t.json", `{"a": [1, 2, 3]}`)), "t.json: may hold 14 nodes, past the limit of 2, one for every 8 bytes")
	toml := accepttest.File("samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"A=b\"\n")
	failsWith(t, ext.Within(30).Extract(t, `{"key": "a", "parameters": ["samconfig.toml"]}`, accepttest.File("t.yaml", "a: 1\n"), toml), "samconfig.toml: may hold")
	if got := yamlNodes.count([]byte("- a\n? b\n-x")); got != 12 {
		t.Errorf("a - or ? before a space starts a node, and one before another byte does not: counted %d", got)
	}
}
