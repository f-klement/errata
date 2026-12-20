package makefile

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"

	sentfiles "github.com/f-klement/errata/internal/plugin/sent"
)

// oracleDoc is testdata/oracle.json, which testdata/oracle/gen.go writes
// from GNU make 4.4.1's own answers (make -p and $(info ...) in a pod of
// the CI image, Debian 13's make): 5000 generated Makefiles, half of every
// form and half of the plain forms most Makefiles hold, each with an
// inc.mk half the time, and the origin, flavor and value of each variable,
// and the deps and recipe of each target, make holds once it has read
// them. Each case ran twice: with no environment (answer) and with each
// variable its conditionals test set (env), so a value that depends on the
// environment differs between the two. gen.go says how to run it again.
type oracleDoc struct {
	Make  string `json:"make"`
	Cases []struct {
		Files  map[string]string `json:"files"`
		Answer makeAnswer        `json:"answer"`
		Env    makeAnswer        `json:"env"`
	} `json:"cases"`
}

// makeAnswer is what make held once it read a case in one environment.
type makeAnswer struct {
	Exit    int                  `json:"exit"`
	Read    bool                 `json:"read"`
	Errors  []string             `json:"errors"`
	Vars    map[string][3]string `json:"vars"`
	Targets map[string][]struct {
		Deps   string   `json:"deps"`
		Recipe []string `json:"recipe"`
	} `json:"targets"`
}

// both are a case's two answers.
func both(a, e makeAnswer) []makeAnswer { return []makeAnswer{a, e} }

// otherOracle is the corpus ERRATA_MAKE_ORACLE names in place of
// testdata/oracle.json, one gen.go wrote with a seed of its own; its tally
// is logged, not pinned.
var otherOracle = os.Getenv("ERRATA_MAKE_ORACLE")

// pinned checks n against want for oracle.json, and logs it for another
// corpus.
func pinned(t *testing.T, doc oracleDoc, n, want tally) {
	t.Helper()
	if otherOracle != "" {
		t.Logf("%s, %s: %+v", otherOracle, doc.Make, n)
		return
	}
	if n != want {
		t.Errorf("%s: %+v, want %+v", doc.Make, n, want)
	}
}

func readOracle(t *testing.T) oracleDoc {
	t.Helper()
	name := "testdata/oracle.json"
	if otherOracle != "" {
		name = otherOracle
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var doc oracleDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// stopped reports whether make stopped while it read a case's files, so
// it never printed @@read, or once it had read them, as when no rule makes
// an include it lacks; then no value of the case is make's. An error of
// expanding a value query.mk prints, which make names at the variable's
// definition, leaves that value and those after it out of the case.
func stopped(read bool, errors []string) bool {
	for _, e := range errors {
		if strings.HasPrefix(e, "make: ") {
			return true
		}
	}
	return !read
}

// held is the value make holds as a literal value gives it: a recursive
// value's $$ is a $, and a recursive value with any other $ is never
// literal.
func held(flavor, value string) string {
	if flavor == "recursive" {
		return strings.ReplaceAll(value, "$$", "$")
	}
	return value
}

// oracleFiles are a case's files as errata sends them: the Makefile first.
func oracleFiles(files map[string]string) []wire.File {
	out := []wire.File{{Path: "Makefile", Data: []byte(files["Makefile"])}}
	if inc, ok := files["inc.mk"]; ok {
		out = append(out, wire.File{Path: "inc.mk", Data: []byte(inc)})
	}
	return out
}

// oracleSpec is a spec of the generated cases, whose includes list inc.mk,
// missing.mk and the pattern in*.mk, so a missing.mk the request lacks is
// not there, and the files in*.mk matches are all sent; mi*.mk it does
// not list.
func oracleSpec() spec {
	return spec{dialect: &gnu, includes: []string{"inc.mk", "missing.mk", "in*.mk"}}
}

// oracleNames are the variables the tests ask the plugin for: those the
// cases set, and those make sets itself or takes from the environment,
// which make's answer lacks for .VARIABLES, so no value of it is literal.
var oracleNames = []string{"V1", "V2", "V3", "V4", "VX", ".DEFAULT_GOAL", "MAKEFILE_LIST", ".VARIABLES", ".SHELLSTATUS",
	"GNUMAKEFLAGS", "MAKEFILES", "CURDIR", "MAKE_VERSION", "CC", "MAKELEVEL", ".FEATURES", "MAKEFLAGS"}

// tally counts the plugin's answers over the oracle's cases: excused
// counts the literal values of a case make stopped on, where the kind's
// read ended (readEnded), so make stopped at or after the end and the
// value stood before it.
//
// built counts the bmake cases out of the kind's scope (builtObj), and
// unseen the literal answers of a target a bmake graph cut short lacks
// (cutShort), which no answer checks.
type tally struct{ literal, notLiteral, noValue, errs, excused, built, unseen int }

// minus is a with each count of b taken from it: the tally of the cases a
// counts and b does not, where b's cases are among a's.
func (a tally) minus(b tally) tally {
	return tally{a.literal - b.literal, a.notLiteral - b.notLiteral, a.noValue - b.noValue, a.errs - b.errs,
		a.excused - b.excused, a.built - b.built, a.unseen - b.unseen}
}

// indexed is files as the kind looks them up (sentfiles.Index), which the
// oracle's cases never refuse.
func indexed(files []wire.File) *sentfiles.Files {
	x, err := sentfiles.Index(files)
	if err != nil {
		panic(err)
	}
	return x
}

// readEnded reports whether the kind's read of files for s ended before
// its last line: a stop make reaches at or after the end is no wrong
// reading of a value before it (the owner's rule of 2026-12-19), so the
// oracle tests do not hold such a value to an answer make stopped on.
func readEnded(s spec, files []wire.File) bool {
	return s.read(files[0], indexed(files), 1<<20).ended != ""
}

// builtObj reports whether bmake may read a file of the case's obj
// directory, which a build makes: with no depend file or included file
// beside the Makefile, bmake looks for it in its obj directory, where it
// runs (main.c). A fresh checkout has none, so the kind reads the file as
// absent (the owner's rule of 2026-12-19), and the case is out of its
// scope.
func builtObj(s spec, files []wire.File, caseFiles map[string]string) bool {
	r := s.read(files[0], indexed(files), 1<<20)
	missing := []string{r.noDepend}
	for _, a := range r.absent {
		missing = append(missing, a.path)
	}
	for _, p := range missing {
		if _, ok := caseFiles[path.Join("obj", p)]; ok && p != "" {
			return true
		}
	}
	return false
}

// Every value the plugin gives as literal is the one GNU make holds once
// it has read the files, in both environments, and every variable it says
// no file sets is undefined in make in both; a file make stops on in
// either gives no literal value, unless the kind's read ended before make
// stopped (readEnded), where the value is excused. The
// tally is pinned, so a change that gives fewer values as literal shows.
// Planted breaks, each failing cases: collapse keeping the blanks before
// a continuation; stop halving no backslash; appended adding a space to an
// empty value; set ignoring an override; lookup passing over an unknown
// recursive value, so an eval in it is missed; exported not defining an
// undefined variable.
//
// make test checks every raceSample-th case, and
// TestVariablesReadAsGNUMakeSlow the rest; each pins the tally of its own
// cases, and the two add up to gnuVariablesTally.
func TestVariablesReadAsGNUMake(t *testing.T) {
	doc := readOracle(t)
	pinned(t, doc, gnuVariables(t, doc, sampled), gnuVariablesSampled)
}

// The cases of oracle.json that TestVariablesReadAsGNUMake leaves to make
// slow: under make test's flags the whole corpus took 24 s on builder.
func TestVariablesReadAsGNUMakeSlow(t *testing.T) {
	slowOnly(t)
	doc := readOracle(t)
	pinned(t, doc, gnuVariables(t, doc, unsampled), gnuVariablesTally.minus(gnuVariablesSampled))
}

// gnuVariablesTally is the tally of every case of oracle.json's variables,
// and gnuVariablesSampled that of the cases sampled picks.
var (
	gnuVariablesTally   = tally{literal: 2485, notLiteral: 6561, noValue: 232, errs: 75837, excused: 46}
	gnuVariablesSampled = tally{literal: 286, notLiteral: 823, noValue: 37, errs: 9492, excused: 11}
)

// gnuVariables holds each literal value of the variables of doc's cases
// that pick takes to make's answers, and counts them.
func gnuVariables(t *testing.T, doc oracleDoc, pick func(int) bool) tally {
	t.Helper()
	var n tally
	for i, c := range doc.Cases {
		if !pick(i) {
			continue
		}
		files := oracleFiles(c.Files)
		ended := readEnded(oracleSpec(), files)
		for _, name := range oracleNames {
			s := oracleSpec()
			s.variable = name
			reply := s.resolve(files, 1<<20)
			for _, v := range reply.Values {
				if v.NotLiteral {
					n.notLiteral++
					continue
				}
				n.literal++
				for _, a := range both(c.Answer, c.Env) {
					want := a.Vars[name]
					if stopped(a.Read, a.Errors) && ended {
						n.excused++
						continue
					}
					if stopped(a.Read, a.Errors) || want[0] != "file" && want[0] != "override" || *v.Text != held(want[1], want[2]) {
						t.Errorf("case %d, %s: literal %q, make: %q, %q %q in\n%s\n--- inc.mk\n%s", i, name, *v.Text, a.Errors, want[0], want[2], c.Files["Makefile"], c.Files["inc.mk"])
					}
				}
			}
			switch {
			case reply.NoValue != nil:
				n.noValue++
				for _, a := range both(c.Answer, c.Env) {
					if want := a.Vars[name]; !stopped(a.Read, a.Errors) && want[0] != "undefined" {
						t.Errorf("case %d, %s: no value (%s), make: %q %q in\n%s", i, name, *reply.NoValue, want[0], want[2], c.Files["Makefile"])
					}
				}
			case reply.Error != nil:
				n.errs++
			}
		}
	}
	return n
}

// Every target whose prerequisites or recipe lines the plugin gives as
// literal has those in make's database, in order, the order-only ones
// after the others; a target it says no rule names has none there. Planted
// breaks, each failing cases: prereqValues appending a rule with a
// recipe; checkGrouped passing grouped targets with no recipe; tabLine
// reading a tab line after a rule in a branch as a recipe line whatever
// it says; prereqs passing a static pattern without a %.
//
// make test checks every raceSample-th case, and
// TestTargetsReadAsGNUMakeSlow the rest.
func TestTargetsReadAsGNUMake(t *testing.T) {
	doc := readOracle(t)
	pinned(t, doc, gnuTargets(t, doc, sampled), gnuTargetsSampled)
}

// The cases of oracle.json that TestTargetsReadAsGNUMake leaves to make
// slow: under make test's flags the whole corpus took 13 s on builder.
func TestTargetsReadAsGNUMakeSlow(t *testing.T) {
	slowOnly(t)
	doc := readOracle(t)
	pinned(t, doc, gnuTargets(t, doc, unsampled), gnuTargetsTally.minus(gnuTargetsSampled))
}

// gnuTargetsTally is the tally of every case of oracle.json's targets, and
// gnuTargetsSampled that of the cases sampled picks.
var (
	gnuTargetsTally   = tally{literal: 2547, notLiteral: 2815, noValue: 20063, errs: 14575, excused: 96}
	gnuTargetsSampled = tally{literal: 292, notLiteral: 350, noValue: 2402, errs: 1956, excused: 33}
)

// gnuTargets holds each literal prerequisite and recipe line of the
// targets of doc's cases that pick takes to make's database, and counts
// them.
func gnuTargets(t *testing.T, doc oracleDoc, pick func(int) bool) tally {
	t.Helper()
	var n tally
	for i, c := range doc.Cases {
		if !pick(i) {
			continue
		}
		files := oracleFiles(c.Files)
		ended := readEnded(oracleSpec(), files)
		for _, name := range []string{"t1", "t2", "t3", "t4"} {
			s := oracleSpec()
			s.target = name
			prereqs, okPrereqs := literalTexts(s.resolve(files, 1<<20), &n)
			s.recipe = anyLine
			recipe, okRecipe := literalTexts(s.resolve(files, 1<<20), &n)
			for _, a := range both(c.Answer, c.Env) {
				if stopped(a.Read, a.Errors) && ended {
					n.excused += excusedCells(okPrereqs, okRecipe)
					continue
				}
				normal, order, lines := entriesOf(a, name)
				if okPrereqs && (stopped(a.Read, a.Errors) || strings.Join(prereqs, " ") != strings.Join(append(normal, order...), " ")) {
					t.Errorf("case %d, %s: prerequisites %q, make: %q, %q | %q in\n%s\n--- inc.mk\n%s", i, name, prereqs, a.Errors, normal, order, c.Files["Makefile"], c.Files["inc.mk"])
				}
				if okRecipe && (stopped(a.Read, a.Errors) || strings.Join(recipe, "\x00") != strings.Join(unescape(lines), "\x00")) {
					t.Errorf("case %d, %s: recipe %q, make: %q, %q in\n%s\n--- inc.mk\n%s", i, name, recipe, a.Errors, lines, c.Files["Makefile"], c.Files["inc.mk"])
				}
			}
		}
	}
	return n
}

// excusedCells counts the answers of a target, its prerequisites and its
// recipe, that are literal, for a case make stopped on after the end.
func excusedCells(answers ...bool) int {
	n := 0
	for _, ok := range answers {
		if ok {
			n++
		}
	}
	return n
}

// entriesOf are the prerequisites, order-only prerequisites and recipe
// lines make's database holds for the target name in answer a.
func entriesOf(a makeAnswer, name string) (normal, order, recipe []string) {
	for _, e := range a.Targets[name] {
		x, y, _ := strings.Cut(e.Deps, "|")
		normal = append(normal, strings.Fields(x)...)
		order = append(order, strings.Fields(y)...)
		recipe = append(recipe, e.Recipe...)
	}
	return normal, order, recipe
}

// literalTexts are the texts of reply's values, and whether all of them
// are literal: a no value is an empty list.
func literalTexts(reply wire.ExtractReply, n *tally) ([]string, bool) {
	if reply.Error != nil {
		n.errs++
		return nil, false
	}
	if reply.NoValue != nil {
		n.noValue++
		return []string{}, true
	}
	var out []string
	for _, v := range reply.Values {
		if v.NotLiteral {
			n.notLiteral++
			return nil, false
		}
		out = append(out, *v.Text)
	}
	n.literal++
	return out, true
}

// unescape is make's recipe lines with each $$ the $ the shell gets.
func unescape(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.ReplaceAll(l, "$$", "$")
	}
	return out
}
