package qmake

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a project and a file it includes hold and whatever variable
// errata asks for, the plugin replies with a reply errata reads, and every
// value lies inside the file it names, on a line from 1 to its last, keyed
// by the variable. A literal value's line holds its text, once the quotes
// qmake drops are taken out of the line.
func FuzzQmake(f *testing.F) {
	f.Add([]byte(project), []byte("X += pri\n"), "X")
	f.Add([]byte("A = 1 \\\n 2 # c\ninclude(b.pri)\nunix {\n A += 3\n} else: A -= 1\n"), []byte("A *= 4\nB = $$A\n"), "B")
	f.Add([]byte("A = a\"b c\"d 'e f' \"g \\\n h\"\n"), []byte(""), "A")
	f.Add([]byte("A = \"x y\" $$replace(A, a, b) $$[QT_VERSION]\n!exists(x): error(no)\nA ~= s/x/y/\n"), []byte(""), "A")
	f.Fuzz(func(t *testing.T, pro, pri []byte, variable string) {
		raw, err := json.Marshal(map[string]string{"variable": variable})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		files := map[string][]byte{"a.pro": pro, "b.pri": pri}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "a.pro", Data: pro}, wire.File{Path: "b.pri", Data: pri})
		for _, v := range reply.Values {
			data, ok := files[v.File]
			starts := lineend.Starts(data)
			if !ok || v.Line < 1 || v.Line > len(starts) || v.Key == nil || *v.Key != variable {
				t.Fatalf("the value %s lies outside its file, or lacks its key\n%q\n%q", accepttest.JSON(v), pro, pri)
			}
			line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
			if !v.NotLiteral && !strings.Contains(strings.NewReplacer(`"`, "", "'", "").Replace(line), *v.Text) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text\n%q\n%q", accepttest.JSON(v), line, pro, pri)
			}
		}
	})
}
