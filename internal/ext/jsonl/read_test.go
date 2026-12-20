package jsonl

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// events is a JSON Lines file of three events, two of them audits.
const events = `{"type": "audit", "level": "info", "n": 1}
{"type": "trace", "level": "debug", "n": 2}
{"type": "audit", "level": "warn", "n": 3, "tags": ["a", "b"]}
`

// The reader's table: what each line gives, and what errata refuses
// because readers of JSON Lines differ on it. Each row names the planted
// break it witnesses, where one is not the row's own guard removed:
//
//   - CRLF and a last line with no LF: document keeping the CR.
//   - a blank line, white space alone: lineEnds' first case removed.
//   - a lone CR: lineEnds' second case removed.
//   - a record separator: lineEnds' third case removed.
//   - NEL, LS, PS: the loop over them removed.
//   - a byte order mark, bytes not UTF-8: vouch's checks removed.
//   - surrogates: the json kind's parser passing a lone surrogate
//     (internal/extract/json, characters).
//   - a pretty-printed file: oneDocument returning false.
//   - where on a number, a bool or null: keeps comparing any scalar's
//     text, or passing over a member that is not a string.
//   - where on a mapping or a sequence: keeps without its Shape check.
//   - a U+FFFD written as UTF-8: invalidUTF8 refusing every U+FFFD.
//   - lines of errors and values: shift removed.
func TestReadTable(t *testing.T) {
	audits := `{"path": "level", "where": [{"key": "type", "value": "audit"}]}`
	for _, c := range []struct {
		name, spec, data string
		want             []string
	}{
		{"each line's scalar", `{"path": "level"}`, events, []string{"e.jsonl:1=info", "e.jsonl:2=debug", "e.jsonl:3=warn"}},
		{"where keeps documents", audits, events, []string{"e.jsonl:1=info {type=audit}", "e.jsonl:3=warn {type=audit}"}},
		{"a sequence's members", `{"path": "tags[*]"}`, events, []string{"e.jsonl:3=a", "e.jsonl:3=b"}},
		{"a filter", `{"path": "[?@.n == 2].level"}`, `[{"n": 2, "level": "x"}]` + "\n" + `{"n": 2, "level": "y"}` + "\n", []string{"e.jsonl:1=x"}},
		{"CRLF line ends", `{"path": "a"}`, "{\"a\": 1}\r\n{\"a\": 2}\r\n", []string{"e.jsonl:1=1", "e.jsonl:2=2"}},
		{"no LF after the last line", `{"path": "a"}`, "{\"a\": 1}\n{\"a\": 2}", []string{"e.jsonl:1=1", "e.jsonl:2=2"}},
		{"a CR as the file's last byte", `{"path": "a"}`, "{\"a\": 1}\r", []string{"e.jsonl:1=1"}},
		{"any JSON value a line", `{"path": "$"}`, "null\n\"s\"\n[1]\n1.50\n", []string{"error: e.jsonl: path \"$\" selects a sequence at line 3, not a scalar; add [*] to take its members"}},
		{"scalars as written", `{"path": "$"}`, "null\n\"s\\\"t\"\n1.50\n12345678901234567890\n-0\n1e400\n", []string{"e.jsonl:1=null", "e.jsonl:2=s\"t", "e.jsonl:3=1.50", "e.jsonl:4=12345678901234567890", "e.jsonl:5=-0", "e.jsonl:6=1e400"}},
		{"blanks around a document", `{"path": "a"}`, " \t{\"a\": 1} \t\n", []string{"e.jsonl:1=1"}},
		{"an empty file", `{"path": "a"}`, "", []string{}},
		{"a path that selects nothing", `{"path": "b"}`, events, []string{}},
		{"where matching no document", audits, `{"type": "x"}`, []string{"no value: no line of e.jsonl holds a document with type=audit"}},
		{"where matching, the path selecting nothing", `{"path": "b", "where": [{"key": "type", "value": "audit"}]}`, events, []string{}},
		{"where on a container", `{"path": "a", "where": [{"key": "k", "value": ""}]}`, "{\"k\": {}, \"a\": 1}\n{\"k\": [], \"a\": 2}\n", []string{"no value: no line of e.jsonl holds a document with k="}},
		{"a U+FFFD the file writes", `{"path": "a"}`, "{\"a\": \"x\ufffdy\"}\n", []string{"e.jsonl:1=x\ufffdy"}},
		{"where on a scalar document", `{"path": "$", "where": [{"key": "n", "value": "1"}]}`, "\"n\"\n", []string{"no value: no line of e.jsonl holds a document with n=1"}},
		{"a mapping a scalar path selects", `{"path": "a"}`, "{\"a\": 1}\n{\"a\": {\"b\": 2}}\n", []string{"error: e.jsonl: path \"a\" selects a mapping at line 2, not a scalar; add [*] to take its members"}},
		{"a pair of surrogates", `{"path": "a"}`, `{"a": "\ud83d\ude00"}`, []string{"e.jsonl:1=\U0001F600"}},
		{"an escaped backslash before u", `{"path": "a"}`, `{"a": "\\ud800"}`, []string{`e.jsonl:1=\ud800`}},
		{"an escaped line separator", `{"path": "a"}`, `{"a": "x\u2028y"}`, []string{"e.jsonl:1=x\u2028y"}},
		{"a one-line array", `{"path": "[*]"}`, `[1, 2]`, []string{"e.jsonl:1=1", "e.jsonl:1=2"}},

		{"a blank line", `{"path": "a"}`, "{\"a\": 1}\n\n{\"a\": 2}\n", []string{"error: e.jsonl:2: a blank line, which JSON Lines does not allow and an NDJSON reader may skip or refuse; remove it"}},
		{"a blank last line", `{"path": "a"}`, "{\"a\": 1}\n\n", []string{"error: e.jsonl:2: a blank line, which JSON Lines does not allow and an NDJSON reader may skip or refuse; remove it"}},
		{"white space alone", `{"path": "a"}`, "{\"a\": 1}\n \t\r\n", []string{"error: e.jsonl:2: a blank line, which JSON Lines does not allow and an NDJSON reader may skip or refuse; remove it"}},
		{"a lone CR", `{"path": "a"}`, "{\"a\": 1}\n{\"a\":\r2}\n", []string{"error: e.jsonl:2: a CR that no LF follows: errata ends a line there, and a reader that splits lines at LF does not"}},
		{"a lone CR between documents", `{"path": "a"}`, "{\"a\": 1}\r{\"a\": 2}\n", []string{"error: e.jsonl:1: a CR that no LF follows: errata ends a line there, and a reader that splits lines at LF does not"}},
		{"a record separator", `{"path": "a"}`, "\x1e{\"a\": 1}\n", []string{"error: e.jsonl:1: the line starts with a record separator, U+001E, so the file is a JSON text sequence (RFC 7464), not JSON Lines"}},
		{"a NEL", `{"path": "a"}`, "{\"a\": 1}\n{\"a\": \"x\u0085y\"}\n", []string{`error: e.jsonl:2: the line holds "\u0085", at which some readers end a line, such as Python's str.splitlines, and others do not; write it as a \u escape`}},
		{"a line separator", `{"path": "a"}`, "{\"a\": \"x\u2028y\"}\n", []string{`error: e.jsonl:1: the line holds "\u2028", at which some readers end a line, such as Node's readline, and others do not; write it as a \u escape`}},
		{"a paragraph separator", `{"path": "a"}`, "{\"a\": \"x\u2029y\"}\n", []string{`error: e.jsonl:1: the line holds "\u2029", at which some readers end a line, such as Node's readline, and others do not; write it as a \u escape`}},
		{"a byte order mark", `{"path": "a"}`, "\ufeff{\"a\": 1}\n", []string{"error: e.jsonl:1: the file starts with a byte order mark, which JSON Lines forbids and JSON readers either skip or refuse; save the file without it"}},
		{"bytes not UTF-8", `{"path": "a"}`, "{\"a\": 1}\n{\"a\": \"\xff\"}\n", []string{"error: e.jsonl:2: " + core.NotUTF8}},
		{"a lone high surrogate", `{"path": "a"}`, `{"a": "\ud83d"}`, []string{"error: e.jsonl:1: " + core.LoneHalf}},
		{"a high surrogate before a letter", `{"path": "a"}`, `{"a": "\ud83d\u0041"}`, []string{"error: e.jsonl:1: " + core.LoneHalf}},
		{"a lone low surrogate", `{"path": "a"}`, `{"a": "x\udc00"}`, []string{"error: e.jsonl:1: " + core.LoneHalf}},
		{"a surrogate in a key", `{"path": "a"}`, `{"\udfff": 1}`, []string{"error: e.jsonl:1: " + core.LoneHalf}},
		{"where on a number", `{"path": "level", "where": [{"key": "n", "value": "1"}]}`, events, []string{`error: e.jsonl:1: where names the member "n", which is the number 1 here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@.n == 1]`}},
		{"where on a number another member fails", `{"path": "level", "where": [{"key": "type", "value": "x"}, {"key": "n", "value": "2"}]}`, events, []string{`error: e.jsonl:1: where names the member "n", which is the number 1 here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@.n == 1]`}},
		{"where on a bool", `{"path": "a", "where": [{"key": "active", "value": "true"}]}`, "{\"active\": \"true\", \"a\": 1}\n{\"active\": true, \"a\": 2}\n", []string{`error: e.jsonl:2: where names the member "active", which is the bool true here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@.active == true]`}},
		{"where on null", `{"path": "a", "where": [{"key": "k", "value": "null"}]}`, "{\"k\": null, \"a\": 1}\n", []string{`error: e.jsonl:1: where names the member "k", which is null here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@.k == null]`}},
		{"where on a key to quote", `{"path": "a", "where": [{"key": "it's a\\b", "value": "1"}]}`, `{"it's a\\b": 1, "a": 1}`, []string{`error: e.jsonl:1: where names the member "it's a\\b", which is the number 1 here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@['it\'s a\\b'] == 1]`}},
		{"where on a key that starts with a digit", `{"path": "a", "where": [{"key": "2x-y", "value": "x"}]}`, `{"2x-y": false, "a": 1}`, []string{`error: e.jsonl:1: where names the member "2x-y", which is the bool false here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@['2x-y'] == false]`}},
		{"where on a key with a hyphen", `{"path": "a", "where": [{"key": "a-b1", "value": "x"}]}`, `{"a-b1": null, "a": 1}`, []string{`error: e.jsonl:1: where names the member "a-b1", which is null here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@.a-b1 == null]`}},
		{"where on a key past ASCII", `{"path": "a", "where": [{"key": "été", "value": "x"}]}`, `{"été": 1.50, "a": 1}`, []string{`error: e.jsonl:1: where names the member "été", which is the number 1.50 here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@.été == 1.50]`}},
		{"where on a key with a tab", `{"path": "a", "where": [{"key": "a\tb", "value": "x"}]}`, `{"a\tb": 1, "a": 1}`, []string{`error: e.jsonl:1: where names the member "a\tb", which is the number 1 here, not a string; where matches strings alone, so compare the member in a filter of the path, such as [?@['a\u0009b'] == 1]`}},
		{"the example of a key to quote reads", `{"path": "w[?@['it\\'s a\\\\b'] == 1].a"}`, `{"w": [{"it's a\\b": 1, "a": 7}, {"it's a\\b": 2, "a": 8}]}`, []string{"e.jsonl:1=7"}},
		{"the example of a key with a tab reads", `{"path": "w[?@['a\\u0009b'] == 1].a"}`, `{"w": [{"a\tb": 1, "a": 7}, {"a\tb": 2, "a": 8}]}`, []string{"e.jsonl:1=7"}},
		{"a repeated key", `{"path": "a"}`, "{\"a\": 1}\n{\"a\": 1, \"a\": 2}\n", []string{`error: e.jsonl:2: key "a" is repeated`}},
		{"a line that is not JSON", `{"path": "a"}`, "{\"a\": 1}\n{a: 1}\n", []string{"error: e.jsonl:2: invalid character 'a' looking for beginning of value"}},
		{"two documents on a line", `{"path": "a"}`, "{\"a\": 1} {\"a\": 2}\n", []string{"error: e.jsonl:1: data after the top-level value"}},
		{"a document across lines", `{"path": "a"}`, "{\"a\": 1}\n{\"a\":\n2}\n", []string{"error: e.jsonl:2: the file ends before the JSON value is complete"}},
		{"a pretty-printed array", `{"path": "[*].a"}`, "[\n  {\"a\": 1}\n]\n", []string{"error: e.jsonl:1: the first line opens a JSON document that a later line closes, so the file is one JSON document, not JSON Lines; read it with the json kind"}},
		{"a first line that is not JSON", `{"path": "a"}`, "{\n", []string{"error: e.jsonl:1: unexpected end of JSON input"}},
		{"a depth past the limit", `{"path": "a"}`, strings.Repeat("[", core.MaxDepth+2) + strings.Repeat("]", core.MaxDepth+2), []string{"error: e.jsonl:1: nested more than 1000 levels deep, the limit; a regex extractor can still read the file"}},
	} {
		got := shown(ext.Extract(t, c.spec, accepttest.File("e.jsonl", c.data)))
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s: got\n  %s\nwant\n  %s", c.name, strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
		}
	}
}

// The refusal of a where on a member that is not a string offers a filter
// that compares the member, and core reads that filter as a path; for a
// key or a number longer than core reads in a filter it offers none.
// Planted breaks: example offering a filter whatever the lengths, and
// comparing either length with >=.
func TestTheWhereExampleParses(t *testing.T) {
	key := strings.Repeat("k", core.MaxLiteral)
	number := "1" + strings.Repeat("0", core.MaxLiteral-1)
	for _, c := range []struct {
		name, key, number string
		offered           bool
	}{
		{"a short key and number", "n", "1", true},
		{"a key and a number at the limit", key, number, true},
		{"a key past the limit", key + "k", "1", false},
		{"a number past the limit", "n", number + "0", false},
	} {
		spec := `{"path": "a", "where": [{"key": "` + c.key + `", "value": "x"}]}`
		got := strings.Join(shown(ext.Extract(t, spec, accepttest.File("e.jsonl", `{"`+c.key+`": `+c.number+`, "a": 1}`))), "\n")
		if !strings.Contains(got, "where matches strings alone") {
			t.Errorf("%s: got %.200s, want where's refusal", c.name, got)
			continue
		}
		_, filter, offered := strings.Cut(got, ", such as ")
		if offered != c.offered {
			t.Errorf("%s: an example offered: %t, want %t", c.name, offered, c.offered)
		}
		if _, err := core.CheckPath("jsonl", filter); offered && err != nil {
			t.Errorf("%s: the example does not parse: %v", c.name, err)
		}
	}
}

// as: map hands each document over whole at its line, and as: record a
// record of its fields, whose key is the line; the files are read in
// order. Planted breaks: add leaving the record's key out; toNode writing
// a mapping's items as a list; shift removed, which puts every node on
// line 1.
func TestMapsAndRecords(t *testing.T) {
	two := accepttest.File("b.jsonl", `{"type": "audit", "level": "error", "tags": ["x"]}`+"\n")
	got := shown(ext.Extract(t, `{"path": "$", "as": "map", "where": [{"key": "type", "value": "audit"}]}`, accepttest.File("a.jsonl", events), two))
	want := []string{
		`a.jsonl:1={"line":1,"map":[{"key":"type","value":{"line":1,"scalar":"audit"}},{"key":"level","value":{"line":1,"scalar":"info"}},{"key":"n","value":{"line":1,"scalar":"1"}}]} {type=audit}`,
		`a.jsonl:3={"line":3,"map":[{"key":"type","value":{"line":3,"scalar":"audit"}},{"key":"level","value":{"line":3,"scalar":"warn"}},{"key":"n","value":{"line":3,"scalar":"3"}},{"key":"tags","value":{"line":3,"list":[{"line":3,"scalar":"a"},{"line":3,"scalar":"b"}]}}]} {type=audit}`,
		`b.jsonl:1={"line":1,"map":[{"key":"type","value":{"line":1,"scalar":"audit"}},{"key":"level","value":{"line":1,"scalar":"error"}},{"key":"tags","value":{"line":1,"list":[{"line":1,"scalar":"x"}]}}]} {type=audit}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("as: map: got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	got = shown(ext.Extract(t, `{"path": "$", "as": "record", "fields": [{"key": "level", "value": "level"}]}`, accepttest.File("a.jsonl", events)))
	want = []string{
		`a.jsonl:1={"line":1,"map":[{"key":"level","value":{"line":1,"scalar":"info"}}]} [1]`,
		`a.jsonl:2={"line":2,"map":[{"key":"level","value":{"line":2,"scalar":"debug"}}]} [2]`,
		`a.jsonl:3={"line":3,"map":[{"key":"level","value":{"line":3,"scalar":"warn"}}]} [3]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("as: record: got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// The plugin bounds its work by max_bytes: a file denser than the json
// kind's nodes for its max_bytes is refused before a line is parsed, and
// values past max_bytes in all, their keys and conditions counted, are
// refused, across lines and files. Planted breaks: file skipping
// CheckNodes; add not counting the condition; add comparing with >=.
func TestTheWorkIsBoundByMaxBytes(t *testing.T) {
	got := shown(ext.Within(64).Extract(t, `{"path": "a"}`, accepttest.File("e.jsonl", strings.Repeat("[", 20)+"\n")))
	if len(got) != 1 || !strings.Contains(got[0], "error: e.jsonl: the file can hold up to") {
		t.Errorf("a dense file: got %q", got)
	}
	x := strings.Repeat("x", 100)
	data := `{"a": "` + x + `"}` + "\n"
	where := `{"path": "a", "where": [{"key": "a", "value": "` + x + `"}]}`
	for _, c := range []struct {
		spec  string
		max   int64
		files []wire.File
		want  string
	}{
		{`{"path": "a"}`, 200, []wire.File{accepttest.File("e.jsonl", data+data)}, "e.jsonl:1=" + x + "|e.jsonl:2=" + x},
		{`{"path": "a"}`, 199, []wire.File{accepttest.File("e.jsonl", data+data)}, "error: e.jsonl:2: the values hold more than 199 bytes in all, the entry's max_bytes; narrow the path or where, or set max_bytes: higher"},
		{`{"path": "a"}`, 200, []wire.File{accepttest.File("e.jsonl", data), accepttest.File("f.jsonl", data)}, "e.jsonl:1=" + x + "|f.jsonl:1=" + x},
		{`{"path": "a"}`, 199, []wire.File{accepttest.File("e.jsonl", data), accepttest.File("f.jsonl", data)}, "error: f.jsonl:1: the values hold more than 199 bytes in all, the entry's max_bytes; narrow the path or where, or set max_bytes: higher"},
		{where, 404, []wire.File{accepttest.File("e.jsonl", data+data)}, "e.jsonl:1=" + x + " {a=" + x + "}|e.jsonl:2=" + x + " {a=" + x + "}"},
		{where, 403, []wire.File{accepttest.File("e.jsonl", data+data)}, "error: e.jsonl:2: the values hold more than 403 bytes in all, the entry's max_bytes; narrow the path or where, or set max_bytes: higher"},
	} {
		if got := strings.Join(shown(ext.Within(c.max).Extract(t, c.spec, c.files...)), "|"); got != c.want {
			t.Errorf("%s at %d: got %q, want %q", c.spec, c.max, got, c.want)
		}
	}
}

// The values of one request are held to wire.MaxValues together, a
// mapping's every node counted. Planted break: add counting each value as
// one node.
func TestTheValuesAreHeldToMaxValues(t *testing.T) {
	r := newReading(spec{}, 1<<20)
	r.values = wire.MaxValues - 2
	d := &check.Data{Kind: check.DataMap, Keys: []string{"k"}, Items: []*check.Data{{Kind: check.DataScalar, Text: "v"}}}
	if err := r.add(check.Value{At: check.Location{File: "e.jsonl", Line: 1}, Data: d}, 1); err != nil {
		t.Fatalf("a mapping of 2 nodes at 2 below the limit: %v", err)
	}
	err := r.add(check.Value{Text: "x", At: check.Location{File: "e.jsonl", Line: 4}}, 4)
	if err == nil || err.Error() != "e.jsonl:4: the files hold more than 100000 values, the limit; narrow the path or where" {
		t.Fatalf("the value past the limit: %v", err)
	}
}
