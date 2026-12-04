package autotools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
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
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "f", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		starts := lineend.Starts(data)
		for _, v := range reply.Values {
			if v.File != "f" || v.Line < 1 || v.Line > len(starts) || v.Text == nil || v.Key == nil {
				t.Fatalf("the value %s lies outside f of %d lines, or lacks its text or key\n%q", mustJSON(v), len(starts), data)
			}
			line := unquote.Replace(string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])]))
			first, _, _ := strings.Cut(unquote.Replace(*v.Text), "\n")
			if !strings.Contains(line, first) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text\n%q", mustJSON(v), line, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
