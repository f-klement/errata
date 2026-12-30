package edn

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever path errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines. A file it reads
// is UTF-8 without a byte order mark. A value not literal names in its
// condition each tag it carries, each written in the file, and a literal
// one names none. Planted breaks: parse passing bytes that are not UTF-8;
// add setting no condition.
func FuzzEDN(f *testing.F) {
	f.Add([]byte("{:paths [\"src\"]\n :deps {org.clojure/clojure {:mvn/version \"1.12.0\"}}}"), ":deps[*].:mvn/version", false)
	f.Add([]byte("{:port #or [#env PORT 8080] #ig/ref :k 1}"), "[*]", false)
	f.Add([]byte("[1 1N 1.5M 1e3 -0.0 \\a \\newline \\u0041 \"\\u00e9\\t\" :a/b a/b nil true #inst \"2020\" #uuid \"f81d4fae-7dec-11d0-a765-00a0c91e6bf6\"]"), "[*]", false)
	f.Add([]byte("#{1 2} ; c\r\n#_ [x\r y]"), "$", true)
	f.Add([]byte("{[1 2] :a \"k\" {:x #e y}}"), "[*]", true)
	f.Add([]byte("#?(:clj 1) ##Inf #:a{:b 1} ^:m [1] 0x1F 1/2"), "$", false)
	f.Add([]byte("{\"a\" 1 a 2}"), "a", false)
	f.Add([]byte("\"a\xffb\""), "$", false)
	f.Fuzz(func(t *testing.T, data []byte, path string, whole bool) {
		spec := map[string]any{"path": path}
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
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f.edn", Data: data})
		if reply.Error != nil || reply.NoValue != nil {
			return
		}
		if !utf8.Valid(data) || bytes.HasPrefix(data, []byte(core.BOM)) {
			t.Fatalf("the file is not UTF-8 or starts with a byte order mark, and was read\n%q", data)
		}
		last := core.LastLine(data)
		for _, v := range reply.Values {
			if v.Line < 1 || v.Line > last {
				t.Fatalf("the value %s lies on line 0, or past the file's %d lines\n%q", accepttest.JSON(v), last, data)
			}
			checkCondition(t, v, data)
		}
	})
}

// checkCondition fails t when v's condition is not what v holds: the tags
// a value not literal carries, each written in data, and none for a
// literal value.
func checkCondition(t *testing.T, v wire.Value, data []byte) {
	t.Helper()
	if !v.NotLiteral {
		if v.Condition != nil {
			t.Fatalf("the literal value %s has a condition\n%q", accepttest.JSON(v), data)
		}
		return
	}
	if v.Condition == nil {
		t.Fatalf("the value %s is not literal, and names no tag\n%q", accepttest.JSON(v), data)
	}
	for _, tag := range strings.Split(*v.Condition, ", ") {
		if !strings.HasPrefix(tag, "#") || !bytes.Contains(data, []byte(tag)) {
			t.Fatalf("the value %s names the tag %q, which the file does not write\n%q", accepttest.JSON(v), tag, data)
		}
	}
}
