package rsyslog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Every file an omfile action writes to sits at the line its action is
// written on, whatever the comments, the empty lines, the white space
// before a line and inside a selector line, the line ends, LF or CRLF,
// and the lines a \ joins to the line before: a joined action sits at
// its first line. An action() whose parameters run over several lines
// gives its file at the line of the parameter. Planted break: preprocess
// numbering a joined line from its last line.
func TestPropertyRsyslogValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		end := "\n"
		w := extracttest.LineWriter{End: func() string { return end }}
		add := func(format string, args ...any) int {
			end = rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end")
			return w.Add(format, args...)
		}
		var want []string
		for i := range rapid.IntRange(1, 8).Draw(t, "lines") {
			f := fmt.Sprintf("/var/log/f%d", i)
			sp := rapid.SampledFrom([]string{" ", "\t", "  "}).Draw(t, "space")
			indent := rapid.SampledFrom([]string{"", " ", "\t"}).Draw(t, "indent")
			switch rapid.IntRange(0, 4).Draw(t, "kind") {
			case 0:
				add("%s", rapid.SampledFrom([]string{"# *.* /var/log/c", "", "   ", "/* c */"}).Draw(t, "skipped"))
			case 1:
				n := add("%sauth.*%s%s", indent, sp, f)
				want = append(want, fmt.Sprintf("etc/rsyslog.conf:%d %s [auth.*]", n, f))
			case 2:
				n := add("%smail.info;auth.none%s\\", indent, sp)
				add("%s-%s", indent, f)
				want = append(want, fmt.Sprintf("etc/rsyslog.conf:%d %s [mail.info;auth.none]", n, f))
			case 3:
				add("%saction(type=\"omfile\"", indent)
				n := add("%s  file=\"%s\")", indent, f)
				want = append(want, fmt.Sprintf("etc/rsyslog.conf:%d %s", n, f))
			default:
				n := add("%sif $programname == 'x' then%s%s", indent, sp, f)
				want = append(want, fmt.Sprintf("etc/rsyslog.conf:%d %s [if $programname == 'x']", n, f))
			}
		}
		add("*.* /var/log/last")
		want = append(want, fmt.Sprintf("etc/rsyslog.conf:%d /var/log/last [*.*]", w.Line))
		writeFile(t, filepath.Join(root, "etc/rsyslog.conf"), w.Text.String())
		got := extracttest.MustExtract(t, Build, Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Action: "omfile", Param: "file"}, root)
		if g, wt := shown(got), strings.Join(want, " | "); g != wt {
			t.Fatalf("got  %s\nwant %s\nfile %q", g, wt, w.Text.String())
		}
	})
}

// writeFile writes body to p, making its directory.
func writeFile(t *rapid.T, p, body string) {
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// shown is each value as file, line and text, with its condition.
func shown(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		s := fmt.Sprintf("%s:%d %s", v.At.File, v.At.Line, v.Text)
		if v.Condition != "" {
			s += " [" + v.Condition + "]"
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}
