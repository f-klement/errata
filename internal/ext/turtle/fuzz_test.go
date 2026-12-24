package turtle

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads (accepttest holds each value to its file and
// its lines), and every value lies inside its file: on a line from 1 to the
// file's last as errata counts lines, with the request's path, marked not
// literal exactly when it is a blank node, which is neither a literal with
// its condition nor an IRI with its scheme, and keyed by the predicate
// exactly when the values are objects. With byPrefix the spec is prefix
// alone, subject its text, and the values are namespaces.
func FuzzTurtle(f *testing.F) {
	f.Add([]byte(ontology), "ex:Core", "owl:versionInfo", "", false)
	f.Add([]byte("@prefix : <http://e/> .\n:s :p ( 1 [ :q '''a\rb''' ] ) , _:x ; a :C .\r\n"), ":s", ":p", "", false)
	f.Add([]byte("BASE <http://e/d/>\nPREFIX e: <../x#>\n<> e:p \"\\u00E9\"@en-GB , 1.e3 , -.5 , true .\n"), "<http://e/d/>", "e:p", "", false)
	f.Add([]byte("<s> <p> <o> .\n[ <p> \"x\"^^<t> ] .\n"), "", "<http://e/p>", "", false)
	f.Add([]byte("\xef\xbb\xbf# c\n<http://e/s> <http://e/p> \"\"\"a\n\"b\"\"\"\" ."), "", "", "", false)
	f.Add([]byte("@prefix owl: <http://www.w3.org/2002/07/owl#> .\ne:C a owl:Class ; e:p [] .\n"), "", "a", "owl:Class", false)
	f.Add([]byte("@base <http://e/> .\n@prefix e: <x#> .\nPREFIX e: <http://f/>\n"), "e", "", "", true)
	f.Fuzz(func(t *testing.T, data []byte, subject, predicate, object string, byPrefix bool) {
		spec := map[string]any{"prefixes": []wire.KeyValue{{Key: "e", Value: "http://e/"}}}
		for key, name := range map[string]string{"subject": subject, "predicate": predicate, "object": object} {
			if name != "" {
				spec[key] = name
			}
		}
		if byPrefix {
			spec = map[string]any{"prefix": subject}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f.ttl", Data: data})
		last := lineend.Count(data, 0, len(data)) + 1
		objects := !byPrefix && predicate != "" && object == ""
		for _, v := range reply.Values {
			blank := v.Condition == nil && !hasScheme(*v.Text) // a literal has a condition, an IRI its scheme
			if v.Line < 1 || v.Line > last || v.File != "f.ttl" || v.NotLiteral != blank || (v.Key != nil) != objects {
				t.Fatalf("the value %s lies outside its file of %d lines, or is marked wrong\n%q", accepttest.JSON(v), last, data)
			}
		}
	})
}
