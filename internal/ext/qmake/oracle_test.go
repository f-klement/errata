package qmake

import (
	"bufio"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// TestQmakeOracle holds the walk to qmake's own reading over generated
// projects. qmake is not in the CI image, so it runs only where
// ERRATA_QMAKE_ORACLE names one or more qmake executables, separated by
// commas, as in a pod with Debian's qmake6 and qmake5:
//
//	ERRATA_QMAKE_ORACLE=/usr/lib/qt6/bin/qmake,/usr/lib/x86_64-linux-gnu/qt5/bin/qmake go test ./internal/ext/qmake -run TestQmakeOracle
//
// Each case is a .pro file and a .pri file it may include, over the
// variables V0 to V2, which no mkspec sets, and the real ones QT, CONFIG,
// DEFINES, TARGET and VERSION, which the mkspec sets before the project
// and qmake's features change after it. qmake -E prints every variable
// once it has read the project and run its features, each element as
// qmake's formatValue writes it (unformat). For each variable the
// plugin's literal values must be in qmake's list; for V0 to V2, when the
// walk holds the list closed and every element literal, the lists must be
// the same.
func TestQmakeOracle(t *testing.T) {
	tools := os.Getenv("ERRATA_QMAKE_ORACLE")
	if tools == "" {
		t.Skip("ERRATA_QMAKE_ORACLE names no qmake")
	}
	n, _ := strconv.Atoi(os.Getenv("ERRATA_QMAKE_CASES"))
	if n == 0 {
		n = 300
	}
	r := rand.New(rand.NewPCG(1, 83))
	compared, exact := 0, 0
	for i := range n {
		pro, pri := genProject(r, true), genProject(r, false)
		x, err := sent.Index([]wire.File{{Path: "a.pro", Data: []byte(pro)}, {Path: "b.pri", Data: []byte(pri)}})
		if err != nil {
			t.Fatal(err)
		}
		e := newEvaluator(x)
		walkErr := e.evalFile(wire.File{Path: "a.pro", Data: []byte(pro)}, false)
		for _, tool := range strings.Split(tools, ",") {
			got, err := runQmake(t, tool, pro, pri)
			if err != nil {
				if walkErr == nil {
					t.Logf("case %d: %s refuses what errata reads: %v\n%s\n--- b.pri\n%s", i, tool, err, pro, pri)
				}
				continue
			}
			if walkErr != nil {
				t.Logf("case %d: errata refuses what %s reads: %v", i, tool, walkErr)
				continue
			}
			for _, name := range realVariables {
				compared++
				if lits := literals(t, name, pro, pri); !within(lits, got[name]) {
					t.Errorf("case %d, %s, %s: errata's literal values %q, qmake %q\n%s\n--- b.pri\n%s", i, tool, name, lits, got[name], pro, pri)
				}
			}
			for _, name := range []string{"V0", "V1", "V2"} {
				compared++
				if ok, closed := agrees(e.vars[name], got[name]); !ok {
					t.Errorf("case %d, %s, %s: errata %s, qmake %q\n%s\n--- b.pri\n%s", i, tool, name, show(e.vars[name]), got[name], pro, pri)
				} else if closed {
					exact++
				}
			}
		}
	}
	t.Logf("compared %d lists, %d of them literal and closed", compared, exact)
}

// agrees reports whether v, the walk's list, agrees with qmake's: each
// literal element is in qmake's list, and a closed list of literal
// elements is qmake's list itself. closed says the second held.
func agrees(v *variable, qmake []string) (ok, closed bool) {
	if v == nil {
		return true, false
	}
	var lits []string
	all := true
	for _, e := range v.elems {
		if e.lit {
			lits = append(lits, e.text)
		} else {
			all = false
		}
	}
	if all && !v.open {
		return slices.Equal(lits, qmake) || len(lits) == 0 && len(qmake) == 0, true
	}
	left := slices.Clone(qmake)
	for _, l := range lits {
		i := slices.Index(left, l)
		if i < 0 {
			return false, false
		}
		left = slices.Delete(left, i, i+1)
	}
	return true, false
}

// show writes v's elements, a ! after each that is not literal, and
// "open" when the list is.
func show(v *variable) string {
	if v == nil {
		return "unset"
	}
	var parts []string
	for _, e := range v.elems {
		p := e.text
		if !e.lit {
			p += "!"
		}
		parts = append(parts, p)
	}
	s := "[" + strings.Join(parts, " ") + "]"
	if v.open {
		s += " open"
	}
	return s
}

// runQmake is each variable qmake -E prints once it has read pro beside
// pri, as its list.
func runQmake(t *testing.T, tool, pro, pri string) (map[string][]string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.pro"), []byte(pro), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.pri"), []byte(pri), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), tool, "-E", "a.pro")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, &exec.ExitError{ProcessState: cmd.ProcessState, Stderr: out}
	}
	got := map[string][]string{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		name, value, ok := strings.Cut(sc.Text(), " = ")
		if ok {
			got[name] = unformat(value)
		}
	}
	return got, sc.Err()
}

// realVariables are the variables of a real project the oracle compares,
// which the mkspec and qmake's features set too.
var realVariables = []string{"QT", "CONFIG", "DEFINES", "TARGET", "VERSION"}

// unformat is the list a line of qmake -E prints, read back as qmake's
// formatValue (qmakeevaluator.cpp) writes each element: a blank between
// elements, an element that holds a blank or is empty in double quotes,
// and a \ before each \, ", ', $ and #, and \t, \r, \n and \xHHHH for the
// control characters. errata's own splitter is not the judge of qmake's
// output, so the oracle does not use it.
func unformat(line string) []string {
	var out []string
	var b strings.Builder
	in, quoted := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && i+1 < len(line):
			i++
			b.WriteString(unescape(line, &i))
			in = true
		case c == '"':
			quoted, in = !quoted, true
		case c == ' ' && !quoted:
			if in {
				out = append(out, b.String())
			}
			b.Reset()
			in = false
		default:
			b.WriteByte(c)
			in = true
		}
	}
	if in {
		out = append(out, b.String())
	}
	return out
}

// unescape is the text the escape whose letter is at *i of line stands
// for, *i moved to its last byte.
func unescape(line string, i *int) string {
	switch line[*i] {
	case 't':
		return "\t"
	case 'r':
		return "\r"
	case 'n':
		return "\n"
	case 'x':
		if *i+4 < len(line) {
			n, err := strconv.ParseUint(line[*i+1:*i+5], 16, 16)
			if err == nil {
				*i += 4
				return string(rune(n))
			}
		}
	}
	return line[*i : *i+1]
}

// literals are the texts of the literal values the plugin gives for the
// variable name of pro beside pri, none when it refuses the project.
func literals(t *testing.T, name, pro, pri string) []string {
	t.Helper()
	r := ext.Extract(t, `{"variable": "`+name+`"}`, wire.File{Path: "a.pro", Data: []byte(pro)}, wire.File{Path: "b.pri", Data: []byte(pri)})
	var out []string
	for _, v := range r.Values {
		if !v.NotLiteral {
			out = append(out, *v.Text)
		}
	}
	return out
}

// within reports whether every one of lits is in qmake's list, each
// element of qmake's taken once.
func within(lits, qmake []string) bool {
	left := slices.Clone(qmake)
	for _, l := range lits {
		i := slices.Index(left, l)
		if i < 0 {
			return false
		}
		left = slices.Delete(left, i, i+1)
	}
	return true
}

// genProject is a project file of statements over V0 to V2: each
// operator, scopes of each form, references, quotes, comments, continued
// lines, message() and, when includes is set, include(b.pri).
func genProject(r *rand.Rand, includes bool) string {
	var b strings.Builder
	for range r.IntN(8) {
		if includes && r.IntN(6) == 0 {
			b.WriteString("include(b.pri)\n")
			continue
		}
		b.WriteString(genStatement(r, true) + "\n")
	}
	return b.String()
}

// genWords are the words an assignment to a variable draws from: V for V0
// to V2, and for a real variable words a project writes in it, so qmake
// reads the project rather than refuse an unknown module. Quotes of each
// kind and in the middle of a word are among them.
var genWords = map[string][]string{
	"V":       {"a", "b", "c", `"q r"`, `'s t'`, `u"v w"x`, "$$V0", "$${V1}", "x$$V2", "1.2.3", "a=1", "-O2", "$$_LINE_"},
	"QT":      {"core", "gui", "network", "widgets", "$$V0"},
	"CONFIG":  {"debug", "release", "c++17", "warn_on", "console", "debug_and_release", "$$V1"},
	"DEFINES": {"A", "B=1", `"C=q r"`, "QT_NO_DEBUG", "$$V2"},
	"TARGET":  {"t", "app", `"q r"`, "$$V0"},
	"VERSION": {"1.2.3", "2.0", "$$V1"},
}

// genStatement is one statement; top says it may include b.pri or open a
// scope.
func genStatement(r *rand.Rand, top bool) string {
	vars := []string{"V0", "V1", "V2", "V0", "V1", "V2", "QT", "CONFIG", "DEFINES", "TARGET", "VERSION"}
	ops := []string{"=", "+=", "-=", "*="}
	v := vars[r.IntN(len(vars))]
	words := genWords[v]
	if words == nil {
		words = genWords["V"]
	}
	var b strings.Builder
	b.WriteString(v + " " + ops[r.IntN(len(ops))])
	for range 1 + r.IntN(3) {
		sep := " "
		if r.IntN(6) == 0 {
			sep = " \\\n  "
		}
		b.WriteString(sep + words[r.IntN(len(words))])
	}
	if r.IntN(5) == 0 {
		b.WriteString(" # c")
	}
	assign := b.String()
	switch k := r.IntN(10); {
	case k < 5 || !top:
		return assign
	case k == 5:
		return "unix: " + assign
	case k == 6:
		return "win32 {\n    " + genStatement(r, false) + "\n} else {\n    " + genStatement(r, false) + "\n}"
	case k == 7:
		return "isEmpty(V0): " + assign
	case k == 8:
		return "message(" + v + ")"
	}
	return "# a comment"
}
