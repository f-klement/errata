package autotools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// unquote drops m4's quotes, which m4 takes out of a value written in
// pieces such as [1.]0.
var unquote = strings.NewReplacer("[", "", "]", "")

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, which holds the
// value's text, or for a value not literal the first line of its text,
// with m4's quotes taken out of both, and with its key and the request's
// path.
func FuzzAutotools(f *testing.F) {
	f.Add([]byte("AC_INIT([foo], [1.2.3])\nAC_OUTPUT\n"), "AC_INIT", "version", "")
	f.Add([]byte("AC_CONFIG_FILES([Makefile\n  src/Makefile])\nAS_IF([x], [AC_CONFIG_FILES([y])])\n"), "AC_CONFIG_FILES", "", "")
	f.Add([]byte("PKG_CHECK_MODULES([G], [glib-2.0 >= 2.56, gio-2.0])\n"), "PKG_CHECK_MODULES", "modules", "glib-2.0")
	f.Add([]byte("m4_define([x], [y])dnl\n# AC_INIT\nAC_INIT(x, [1], m4_esyscmd([v]))\n"), "AC_INIT", "package", "")
	f.Add([]byte("AM_INIT_AUTOMAKE([foreign]dnl\n, [])[[]]]\n"), "AM_INIT_AUTOMAKE", "", "")
	f.Fuzz(func(t *testing.T, data []byte, macro, argument, module string) {
		spec := map[string]any{"macro": macro}
		if argument != "" {
			spec["argument"] = argument
		}
		if module != "" {
			spec["module"] = module
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f", Data: data})
		starts := lineend.Starts(data)
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
			line := unquote.Replace(string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])]))
			first, _, _ := strings.Cut(unquote.Replace(*v.Text), "\n")
			if !strings.Contains(line, first) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text\n%q", accepttest.JSON(v), line, data)
			}
		}
	})
}
