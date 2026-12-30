package nix

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpora testdata/oracle.txtar, written by hand, and
// testdata/generated.txtar, which TestRegenerateOracle composes with a
// seeded generator (oraclegen_test.go), hold Nix files, each with a spec,
// what Nix 2.36.1 made of them and the values the kind reads. Nix is not
// in the CI image, so its answers are committed. They are written again
// in three steps, the middle one in a pod of Nix's official image, never
// on a workstation:
//
//	ERRATA_NIX_ORACLE_WRITE=<dir> go test ./internal/ext/nix -run TestRegenerateOracle
//	scripts/run-in-pod.sh --image <oracleImage> --copy <dir> -- bash /work/run.sh /work >answers.txtar
//	ERRATA_NIX_ORACLE_READ=answers.txtar go test ./internal/ext/nix -run TestRegenerateOracle
//
// run-in-pod.sh is the k3s repository's. The first step writes each case to a directory with
// the expressions to ask (testdata/oracle/run.sh); the last reads Nix's answers into the corpora
// and writes each case's want, the values the kind reads now, which TestOracle then holds the
// kind to.

// oracleImage is the image whose Nix answered the corpora.
const oracleImage = "nixos/nix:2.36.1@sha256:c6d705b3a31501522d4492c4c136d785618a593ea0f30a6be1cbf3e5d8e0fc90"

// corpora are the corpus files, hand written first.
var corpora = []string{"testdata/oracle.txtar", "testdata/generated.txtar"}

// oracleCase is one case of a corpus: its Nix file and that file's name,
// the file whose value is the let binding a let spec reads, the spec, and
// Nix's answers and the kind's cells, each a text of lines.
type oracleCase struct {
	name, file, src, q, spec, oracle, want string
}

// readCorpus reads the cases of the corpus at path, in order.
func readCorpus(t *testing.T, path string) []*oracleCase {
	t.Helper()
	a, err := txtar.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []*oracleCase
	byName := map[string]*oracleCase{}
	for _, f := range a.Files {
		name, part, ok := strings.Cut(f.Name, "/")
		if !ok {
			t.Fatalf("%s: the file %s is no case's", path, f.Name)
		}
		c := byName[name]
		if c == nil {
			c = &oracleCase{name: name}
			byName[name] = c
			out = append(out, c)
		}
		c.set(t, part, string(f.Data))
	}
	return out
}

// set sets the part of c a corpus file holds.
func (c *oracleCase) set(t *testing.T, part, data string) {
	t.Helper()
	switch {
	case part == "q.nix":
		c.q = data
	case strings.HasSuffix(part, ".nix"):
		c.file, c.src = part, data
	case part == "spec":
		c.spec = strings.TrimSpace(data)
	case part == "oracle":
		c.oracle = data
	case part == "want":
		c.want = data
	default:
		t.Fatalf("case %s: no part is named %s", c.name, part)
	}
}

// archive is the corpus of cases, as a txtar archive.
func archive(comment string, cases []*oracleCase) *txtar.Archive {
	a := &txtar.Archive{Comment: []byte(comment)}
	for _, c := range cases {
		a.Files = append(a.Files, txtar.File{Name: c.name + "/" + c.file, Data: []byte(c.src)})
		if c.q != "" {
			a.Files = append(a.Files, txtar.File{Name: c.name + "/q.nix", Data: []byte(c.q)})
		}
		a.Files = append(a.Files, txtar.File{Name: c.name + "/spec", Data: []byte(c.spec + "\n")},
			txtar.File{Name: c.name + "/oracle", Data: []byte(c.oracle)},
			txtar.File{Name: c.name + "/want", Data: []byte(c.want)})
	}
	return a
}

// cellsOfCase are the cells the kind reads in the case, one to a line.
func cellsOfCase(t *testing.T, c *oracleCase) string {
	t.Helper()
	got := cellsIn(t, c.spec, c.file, c.src)
	return strings.Join(got, "\n") + "\n"
}

// TestOracle holds the kind to Nix's answers in every case of the corpora:
// where Nix's parser refuses the file, the kind refuses it too; where Nix
// takes it, the kind never claims Nix refuses it, and every value it reads
// as literal is the value Nix evaluates the path to; where nix flake
// refuses a flake as written, the kind reads none of its values as
// literal. It holds the kind's cells to each case's want, so a change in
// what it reads shows. Planted breaks: plainString taking a concatenation
// as a plain string; trivialString taking a string with an interpolation;
// inputWhy passing every typed input; urlWhy passing every url of a
// scheme it checks; lookup not recording __currentSystem; followsWhy
// taking a follows of no input.
func TestOracle(t *testing.T) {
	literal, read := 0, 0
	for _, path := range corpora {
		for _, c := range readCorpus(t, path) {
			got := cellsOfCase(t, c)
			if got != c.want {
				t.Errorf("%s %s: the kind reads\n%s\nwhere the case wants\n%s", path, c.name, got, c.want)
			}
			reply := ext.Extract(t, c.spec, accepttest.File(c.file, c.src))
			l, r := checkOracle(t, path, c, reply)
			literal, read = literal+l, read+r
		}
	}
	t.Logf("Nix gave %d values the kind could read as literal; it read %d of them so", literal, read)
}

// answers are Nix's answers to one case, by subject: "." for the path's
// value, ".e<i>" for its list's elements, n<i> for the value of the i-th
// name a * matched and n<i>e<j> for its elements.
type answers struct {
	parsed bool
	parse  string
	// flake is nix flake metadata's answer for a flake.nix: "" when it
	// was not asked, "0" when it took the flake, else "1" and its error.
	flake string
	names []string
	lines map[string]map[string]string // subject, then type, value, length or error
}

// readAnswers reads Nix's answers from the text of a case's oracle part.
func readAnswers(t *testing.T, c *oracleCase) answers {
	t.Helper()
	a := answers{lines: map[string]map[string]string{}}
	for line := range strings.Lines(c.oracle) {
		line = strings.TrimSuffix(line, "\n")
		subject, rest, _ := strings.Cut(line, " ")
		switch subject {
		case "parse":
			a.parsed, a.parse = strings.HasPrefix(rest, "0"), rest
			continue
		case "flake":
			a.flake = rest
			continue
		case "names":
			// Nix failing to list the names leaves none, so no value
			// the kind reads under the * has an answer.
			if strings.HasPrefix(rest, "error") {
				continue
			}
			if err := json.Unmarshal([]byte(rest), &a.names); err != nil {
				t.Fatalf("%s: names %q: %v", c.name, rest, err)
			}
			continue
		}
		key, value, _ := strings.Cut(rest, " ")
		if a.lines[subject] == nil {
			a.lines[subject] = map[string]string{}
		}
		a.lines[subject][key] = value
	}
	return a
}

// checkOracle holds the reply the kind gave case c to Nix's answers, and
// counts the values Nix gave that the kind could read as literal, and
// those it read so.
func checkOracle(t *testing.T, path string, c *oracleCase, reply wire.ExtractReply) (literal, read int) {
	t.Helper()
	a := readAnswers(t, c)
	switch {
	case !a.parsed && reply.Error == nil:
		t.Errorf("%s %s: Nix refuses the file (%s), and the kind reads it", path, c.name, a.parse)
		return 0, 0
	case !a.parsed:
		return 0, 0
	case reply.Error != nil && claimsNixRefuses(*reply.Error):
		t.Errorf("%s %s: Nix takes the file, and the kind says %s", path, c.name, *reply.Error)
		return 0, 0
	}
	refused := refusedAsWritten(a.flake)
	subjects := subjectsOf(t, c, a, reply)
	for i, v := range reply.Values {
		if refused && !v.NotLiteral {
			t.Errorf("%s %s: nix flake refuses the flake as written (%.300s), and the kind reads %q as literal at line %d", path, c.name, a.flake, *v.Text, v.Line)
		}
		want, ok := a.value(subjects[i])
		if ok {
			literal++
		}
		if v.NotLiteral {
			continue
		}
		read++
		if !ok || want != *v.Text {
			t.Errorf("%s %s: the kind reads %q as literal at line %d, and Nix gives %s", path, c.name, *v.Text, v.Line, a.show(subjects[i]))
		}
	}
	return literal, read
}

// refusedAsWritten reports whether nix flake metadata's answer flake says
// Nix refuses the flake as written, while it reads flake.nix or locks its
// inputs, rather than that it could not get an input: run.sh cuts the
// network, so every input Nix fetches fails "while fetching the input",
// every indirect input fails to resolve "in the flake registries", and a
// path input fails when the case lacks the directory it names, "does not
// exist", none of which a flake.nix holds.
func refusedAsWritten(flake string) bool {
	msg, failed := strings.CutPrefix(flake, "1 ")
	switch {
	case !failed:
		return false
	case strings.Contains(msg, "while fetching the input"), strings.Contains(msg, "in the flake registries"):
		return false
	case strings.Contains(msg, "while updating the flake input") && strings.Contains(msg, "' does not exist"):
		return false
	}
	return true
}

// claimsNixRefuses reports whether the kind's error says Nix refuses the
// file, rather than that the kind does not read it.
func claimsNixRefuses(msg string) bool {
	return strings.Contains(msg, "Nix refuses") || strings.Contains(msg, "Nix's grammar")
}

// subjectsOf names the subject of Nix's answers each value of the reply
// stands for: the path's value, or each element of its list, or under a *
// the value of the name its condition names.
func subjectsOf(t *testing.T, c *oracleCase, a answers, reply wire.ExtractReply) []string {
	t.Helper()
	s, err := parseSpec(json.RawMessage(c.spec))
	if err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	star := slices.IndexFunc(s.steps, func(st step) bool { return st.all })
	out := make([]string, len(reply.Values))
	elems := map[string]int{}
	for i, v := range reply.Values {
		subject := "."
		if star >= 0 {
			subject = "n?"
			if v.Condition != nil {
				subject = "n" + strconv.Itoa(slices.Index(a.names, starName(*v.Condition, star)))
			}
		}
		if a.lines[subject]["type"] == "list" {
			out[i] = subject + "e" + strconv.Itoa(elems[subject])
			elems[subject]++
			continue
		}
		out[i] = subject
	}
	return out
}

// starName is the name a * at step star matched, as the condition, the
// path it matched and maybe a reason after a semicolon, names it.
func starName(condition string, star int) string {
	path, _, _ := strings.Cut(condition, "; ")
	steps, err := parsePath(path)
	if err != nil || star >= len(steps) {
		return ""
	}
	return steps[star].name
}

// value is the text Nix gives subject as a literal would read it: a
// string's text, a number or a boolean as JSON writes it, and null; and
// false when Nix gave no such value.
func (a answers) value(subject string) (string, bool) {
	l := a.lines[subject]
	switch l["type"] {
	case "string":
		var s string
		if err := json.Unmarshal([]byte(l["value"]), &s); err != nil {
			return "", false
		}
		return s, true
	case "int", "bool", "null":
		v, ok := l["value"]
		return v, ok
	}
	return "", false
}

// show is what Nix answered of subject, for a message.
func (a answers) show(subject string) string {
	l := a.lines[subject]
	if l == nil {
		return "no such value"
	}
	if e, ok := l["error"]; ok {
		return "an error: " + e
	}
	return l["type"] + " " + l["value"]
}

// nixName is name as Nix writes an attribute name in a select.
func nixName(name string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)
	return `"` + r.Replace(name) + `"`
}

// selection is the steps as a Nix select writes them after an expression.
func selection(steps []step) string {
	var b strings.Builder
	for _, st := range steps {
		b.WriteString("." + nixName(st.name))
	}
	return b.String()
}

// applied is the expression of the value of the file at name, with every
// function it gives applied to an argument whose attributes all fail, as
// the kind reads the body of a file's function. A flake is never applied.
func applied(name string, flake bool) string {
	if flake {
		return "(import ./" + name + ")"
	}
	return `(let app = v: if builtins.isFunction v then app (v (builtins.mapAttrs (n: d: throw "errata: the argument ${n}") (builtins.functionArgs v))) else v; in app (import ./` + name + "))"
}

// questions are the files case c's directory holds for run.sh: its Nix
// file, q.nix, case, and expr, or base and rest for a spec with a *.
func questions(t *testing.T, c *oracleCase) map[string]string {
	t.Helper()
	s, err := parseSpec(json.RawMessage(c.spec))
	if err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	files := map[string]string{c.file: c.src, "case": "file " + c.file + "\n"}
	value, steps := applied(c.file, c.file == "flake.nix"), s.steps
	if s.let {
		if c.q == "" {
			t.Fatalf("%s: a let spec needs q.nix, whose value is the binding", c.name)
		}
		files["q.nix"] = c.q
		value, steps = applied("q.nix", false), steps[1:]
	}
	star := slices.IndexFunc(steps, func(st step) bool { return st.all })
	if star < 0 {
		files["expr"] = value + selection(steps)
		return files
	}
	if slices.ContainsFunc(steps[star+1:], func(st step) bool { return st.all }) {
		t.Fatalf("%s: the oracle asks of one * in a path at most", c.name)
	}
	files["base"] = value + selection(steps[:star])
	files["rest"] = selection(steps[star+1:])
	return files
}

// TestRegenerateOracle writes the cases of the corpora for run.sh, with
// ERRATA_NIX_ORACLE_WRITE set to a directory, or reads run.sh's answers
// into them, with ERRATA_NIX_ORACLE_READ set to its output; the hand
// written cases are kept, and the generated ones made again.
func TestRegenerateOracle(t *testing.T) {
	dir, answers := os.Getenv("ERRATA_NIX_ORACLE_WRITE"), os.Getenv("ERRATA_NIX_ORACLE_READ")
	if dir == "" && answers == "" {
		t.Skip("set ERRATA_NIX_ORACLE_WRITE or ERRATA_NIX_ORACLE_READ to write the corpora again")
	}
	hand, generated := readCorpus(t, corpora[0]), generate(t)
	if dir != "" {
		writeQuestions(t, dir, append(hand, generated...))
		return
	}
	a, err := txtar.ParseFile(answers)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]string{}
	for _, f := range a.Files {
		byName[f.Name] = string(f.Data)
	}
	if tag, _, _ := strings.Cut(strings.TrimPrefix(oracleImage, "nixos/nix:"), "@"); byName["nix.version"] != "nix (Nix) "+tag+"\n" {
		t.Fatalf("the answers are Nix %q's, and oracleImage is %s's", byName["nix.version"], tag)
	}
	for i, cases := range [][]*oracleCase{hand, generated} {
		for _, c := range cases {
			o, ok := byName[c.name+"/oracle"]
			if !ok {
				t.Fatalf("the answers hold none for %s", c.name)
			}
			c.oracle = o
			c.want = cellsOfCase(t, c)
		}
		comment := readComment(corpora[i])
		if err := os.WriteFile(corpora[i], txtar.Format(archive(comment, cases)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// readComment is the comment at the top of the corpus at path, kept as
// written, or the generated corpus's own.
func readComment(path string) string {
	a, err := txtar.ParseFile(path)
	if err != nil {
		return "Written by TestRegenerateOracle from the generator in oraclegen_test.go: do not edit.\n"
	}
	return string(a.Comment)
}

// writeQuestions writes each case's directory for run.sh under dir, and
// run.sh beside them.
func writeQuestions(t *testing.T, dir string, cases []*oracleCase) {
	t.Helper()
	for _, c := range cases {
		for name, data := range questions(t, c) {
			p := filepath.Join(dir, c.name, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	script, err := os.ReadFile("testdata/oracle/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "wrote %d cases to %s\n", len(cases), dir)
}

// refusedAsWritten tells Nix's refusals of a flake as written, at read and
// at lock, from failed fetches, on errors nix flake metadata gave in a run
// of run.sh. Planted breaks: refusedAsWritten taking every failure as a
// refusal; taking a missing path as a failed fetch outside an input.
func TestRefusedAsWritten(t *testing.T) {
	for flake, want := range map[string]bool{
		"":  false,
		"0": false,
		"1 error: … while evaluating flake input at /nix/store/x-source/flake.nix:1:22: error: input attribute 'repo' is missing":                                          true,
		"1 error: flake 'self' attribute 'foo' is not supported":                                                                                                           true,
		"1 error: … while updating the lock file of flake 'path:.' error: input 'b' follows a non-existent input 'a'":                                                      true,
		"1 error: … while updating the lock file of flake 'path:.' … while updating the flake input 'a' error: cannot show unsupported input '{\"type\":\"nosuch\"}'":      true,
		"1 error: … while updating the lock file of flake 'path:.' … while updating the flake input 'a' … while fetching the input 'github:o/r' error: unable to download": false,
		"1 error: … while updating the lock file of flake 'path:.' … while updating the flake input 'a' error: cannot find flake 'flake:a' in the flake registries":        false,
		"1 error: … while updating the lock file of flake 'path:.' … while updating the flake input 'a' error: path '/nix/store/x-source/sub/flake.nix' does not exist":    false,
		"1 error: path '/nix/store/x-source/flake.nix' does not exist":                                                                                                     true,
	} {
		if got := refusedAsWritten(flake); got != want {
			t.Errorf("refusedAsWritten(%q) = %v, want %v", flake, got, want)
		}
	}
}
