package jsonl

import (
	"bytes"
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with the
// request's path. A file it reads is one every reader reads alike: it is
// UTF-8, and each line, without a CR before its LF, is JSON that
// encoding/json accepts and not blank. With the path $, each value is the
// scalar encoding/json decodes from its line, written as the file wrote
// it. Planted break: vouch passing bytes that are not UTF-8.
func FuzzJSONL(f *testing.F) {
	f.Add([]byte(events), "level", "type", "audit", false)
	f.Add([]byte("{\"a\": 1}\r\n{\"a\": \"\\ud83d\\ude00\"}"), "$", "", "", false)
	f.Add([]byte("1\n\"x\"\nnull\ntrue\n-1.5e3\n"), "$", "", "", false)
	f.Add([]byte("{\"a\":\r1}\n"), "a", "", "", false)
	f.Add([]byte("[\n1\n]\n"), "[*]", "", "", false)
	f.Add([]byte("{\"a\": \"\\\\ud800\"}\n{\"a\": \"\\ud800\"}\n"), "a", "", "", true)
	f.Add([]byte("\xef\xbb\xbf{}\n\n\x1e{}\n"), "$", "", "", true)
	f.Add([]byte("\"a\xffb\"\n"), "$", "", "", false)
	f.Fuzz(func(t *testing.T, data []byte, path, key, value string, whole bool) {
		spec := map[string]any{"path": path}
		if key != "" {
			spec["where"] = []wire.KeyValue{{Key: key, Value: value}}
		}
		if whole {
			spec["as"] = "map"
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f.jsonl", Data: data})
		if reply.Error != nil {
			return
		}
		if !utf8.Valid(data) {
			t.Fatalf("the file is not UTF-8, and was read\n%q", data)
		}
		lines := linesOf(data)
		for i, l := range lines {
			if !json.Valid(l) || len(bytes.Trim(l, " \t")) == 0 {
				t.Fatalf("line %d, %q, is no JSON document encoding/json reads, and the file was read\n%q", i+1, l, data)
			}
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Line > len(lines) {
				t.Fatalf("the value %s lies on line 0, or past the %d lines the oracle reads\n%q", accepttest.JSON(v), len(lines), data)
			}
			if path == "$" && !whole {
				if want := decoded(t, lines[v.Line-1]); v.Text == nil || *v.Text != want {
					t.Fatalf("line %d gives %s, and encoding/json reads %q from it\n%q", v.Line, accepttest.JSON(v), want, data)
				}
			}
		}
	})
}

// linesOf are the lines of data split at LF, each without the CR before
// its LF, and no line after a last LF.
func linesOf(data []byte) [][]byte {
	if len(data) == 0 {
		return nil
	}
	lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	for i, l := range lines {
		lines[i] = bytes.TrimSuffix(l, []byte("\r"))
	}
	return lines
}

// decoded is the scalar encoding/json reads from line, as text: a string's
// content, a number as written, true, false or null.
func decoded(t *testing.T, line []byte) string {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(line))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("encoding/json refuses %q: %v", line, err)
	}
	switch v := v.(type) {
	case string:
		return v
	case json.Number:
		return string(v)
	case bool:
		if v {
			return "true"
		}
		return "false"
	case nil:
		return "null"
	}
	return "a container"
}
