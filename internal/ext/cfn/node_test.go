package cfn

import (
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
