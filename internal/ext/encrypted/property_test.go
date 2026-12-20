package encrypted

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// envMeta and iniMeta are the least metadata sops loads a dotenv and an
// INI file with.
const (
	envMeta = "sops_age__list_0__map_recipient=age1x\nsops_lastmodified=2026-11-01T10:00:00Z\n"
	iniMeta = "[sops]\nage__list_0__map_recipient = age1x\nlastmodified = 2026-11-01T10:00:00Z\n"
)

// Every value lies inside its file, on the line the generator wrote it on,
// whatever the file holds around it: comments, blank lines, LF or CRLF line
// ends in an INI file, and a last line with or without one. The oracle
// counts the line of the offset each entry was written at with lineend, as
// every built in reader counts lines, and the key of each value is the key
// written there. Planted break: lines handing each line on without its
// first byte, which dropped the first byte of every key.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ini := rapid.Bool().Draw(t, "ini")
		end := "\n"
		if ini && rapid.Bool().Draw(t, "crlf") {
			end = "\r\n"
		}
		var b strings.Builder
		if ini {
			b.WriteString("[s]" + end)
		}
		var want []string
		seen := map[string]bool{}
		for range rapid.IntRange(0, 8).Draw(t, "lines") {
			switch rapid.IntRange(0, 2).Draw(t, "kind") {
			case 0:
				b.WriteString("#" + rapid.StringMatching(`[a-z =#]{0,6}`).Draw(t, "comment") + end)
			case 1:
				if ini {
					b.WriteString(end)
				}
			default:
				key := rapid.StringMatching(`[A-Za-z][A-Za-z0-9_.]{0,5}`).Draw(t, "key") + "_unencrypted"
				if seen[key] {
					continue
				}
				seen[key] = true
				value := rapid.StringMatching(`[a-z0-9 /]{0,6}`).Draw(t, "value")
				line := lineend.Line([]byte(b.String()), b.Len())
				sep := "="
				if ini {
					value = strings.TrimSpace(value)
					sep = rapid.SampledFrom([]string{" = ", "=", ": "}).Draw(t, "sep")
				}
				b.WriteString(key + sep + value + end)
				want = append(want, strconv.Itoa(line)+":"+key+"="+value)
			}
		}
		name, meta := "f.env", envMeta
		if ini {
			name, meta = "f.ini", iniMeta
		}
		data := b.String() + meta
		if rapid.Bool().Draw(t, "no last end") {
			data = strings.TrimSuffix(data, "\n")
		}
		reply := ext.Extract(t, `{"read": "values", "path": "`+map[bool]string{false: "[*]", true: "s[*]"}[ini]+`"}`, accepttest.File(name, data))
		if reply.Error != nil {
			t.Fatalf("refused: %s\n%q", *reply.Error, data)
		}
		keys := ext.Extract(t, `{"read": "keys"}`, accepttest.File(name, data))
		var got []string
		for i, v := range reply.Values {
			if v.Line < 1 {
				t.Fatalf("the value %q is at line %d, the file as a whole\n%q", *v.Text, v.Line, data)
			}
			got = append(got, strconv.Itoa(v.Line)+":"+*keys.Values[i].Key+"="+*v.Text)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, data)
		}
	})
}

// The path keys gives each value reads that value back with read: values,
// whatever its keys hold: a dot, a quote, a backslash, a bracket, a space,
// a digit first or a character past ASCII. Planted breaks: bare passing a
// key that starts with a digit; quoted leaving a quote unescaped.
func TestPropertyAKeyPathReadsItsValue(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		doc := map[string]any{}
		for range rapid.IntRange(1, 4).Draw(t, "keys") {
			k := rapid.StringMatching(`[a-z.'"\\ \[\]é0-9_-]{0,5}`).Draw(t, "key") + "_unencrypted"
			if rapid.Bool().Draw(t, "nested") {
				doc[k] = map[string]any{rapid.StringMatching(`[a-z.'\- 9]{0,4}`).Draw(t, "inner"): "v" + k}
			} else {
				doc[k] = []any{"v" + k}
			}
		}
		doc["sops"] = map[string]any{"age": []any{map[string]any{"recipient": "age1x"}}, "lastmodified": "2026-11-01T10:00:00Z"}
		data, err := json.MarshalIndent(doc, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		keys := ext.Extract(t, `{"read": "keys"}`, accepttest.File("f.json", string(data)))
		if keys.Error != nil {
			t.Fatalf("refused: %s\n%s", *keys.Error, data)
		}
		for _, k := range keys.Values {
			path, err := json.Marshal(map[string]string{"read": "values", "path": *k.Text})
			if err != nil {
				t.Fatal(err)
			}
			b := ext.Build(t, string(path))
			if b.Error != nil {
				t.Fatalf("the path %q does not load: %s", *k.Text, *b.Error)
			}
			got := ext.Extract(t, string(path), accepttest.File("f.json", string(data)))
			if len(got.Values) != 1 || got.Values[0].Line != k.Line || !strings.HasPrefix(*got.Values[0].Text, "v") {
				t.Fatalf("the path %q, at line %d, reads %q\n%s", *k.Text, k.Line, shown(got), data)
			}
		}
	})
}
