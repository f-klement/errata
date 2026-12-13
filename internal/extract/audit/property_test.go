package audit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Every watch an audit extractor returns from a rules.d sits at the line
// of its file it was written on, in the order augenrules merges the
// files, and -e is the last value any file gives it, at its line,
// whatever the comments, the empty lines, the spaces before a rule and
// between its words, and the line ends between them: a LF, or a CRLF
// after a comment. A CRLF after any other line refuses the read at the
// first such line, since augenrules before 3.1.1 keeps the CR. Planted
// break: mergedEnd taking every CR.
func TestPropertyAuditValuesSitAtTheirLine(t *testing.T) {
	tempRoot := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		root := tempRoot
		if err := os.RemoveAll(filepath.Join(root, "etc")); err != nil {
			t.Fatal(err)
		}
		var watches []string
		enable, firstCR := "", ""
		for i := range 3 {
			name := fmt.Sprintf("%d0-f.rules", i+1)
			end := "\n"
			w := extracttest.LineWriter{End: func() string { return end }}
			add := func(comment bool, format string, args ...any) int {
				end = rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end")
				n := w.Add(format, args...)
				if end == "\r\n" && !comment && firstCR == "" {
					firstCR = fmt.Sprintf("etc/audit/rules.d/%s: line %d: the line ends in a CR", name, n)
				}
				return n
			}
			for range rapid.IntRange(0, 6).Draw(t, "lines") {
				switch rapid.IntRange(0, 3).Draw(t, "kind") {
				case 0:
					skipped := rapid.SampledFrom([]string{"# -w /c", "", "   "}).Draw(t, "skipped")
					add(skipped == "# -w /c", "%s", skipped)
				case 1:
					v := rapid.SampledFrom([]string{"0", "1", "2"}).Draw(t, "e")
					enable = fmt.Sprintf("%s:%d %s", name, add(false, "-e %s", v), v)
				default:
					sp := func() string { return rapid.SampledFrom([]string{" ", "  "}).Draw(t, "space") }
					p := fmt.Sprintf("/w/%d", len(watches))
					indent := rapid.SampledFrom([]string{"", " ", "  "}).Draw(t, "indent")
					n := add(false, "%s-w%s%s%s-p%swa%s-k%sk", indent, sp(), p, sp(), sp(), sp(), sp())
					watches = append(watches, fmt.Sprintf("etc/audit/rules.d/%s:%d %s", name, n, p))
				}
			}
			writeFile(t, filepath.Join(root, "etc/audit/rules.d", name), w.Text.String())
		}
		spec := func(s Spec) Spec {
			s.Files = []string{"etc/audit/rules.d/10-f.rules", "etc/audit/rules.d/20-f.rules", "etc/audit/rules.d/30-f.rules"}
			return s
		}
		if firstCR != "" {
			wantRefused(t, spec(Spec{Rules: "watch"}), root, firstCR)
			return
		}
		got := extracttest.MustExtract(t, Build, spec(Spec{Rules: "watch"}), root)
		if g, w := shown(got), strings.Join(watches, " | "); g != w {
			t.Fatalf("got  %s\nwant %s", g, w)
		}
		got = extracttest.MustExtract(t, Build, spec(Spec{Option: "e"}), root)
		if enable != "" {
			enable = "etc/audit/rules.d/" + enable
		}
		if g := shown(got); g != enable {
			t.Fatalf("-e is %s, want %s", g, enable)
		}
	})
}

// wantRefused fails unless the read of s from root is refused with want.
func wantRefused(t *rapid.T, s Spec, root, want string) {
	x, err := Build(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.Extract(context.Background(), root); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("the read gives the error %v, want %s", err, want)
	}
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

// shown is each value as file, line and text.
func shown(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		out = append(out, fmt.Sprintf("%s:%d %s", v.At.File, v.At.Line, v.Text))
	}
	return strings.Join(out, " | ")
}
