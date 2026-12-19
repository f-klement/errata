package makefile

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// bmakeDoc is a bmake corpus, which testdata/oracle/bmake.go writes from
// one release's own answers (run plainly, so it reads sys.mk first and the
// depend file last): testdata/bmake.json from Debian 13's 20200710,
// bmake-20260704.json and bmake-20261212.json from those releases built
// from upstream's sources. Each holds the same 1000 generated BSD
// Makefiles, with an inc.mk half the time, a .depend half the time and now
// and then another depend file, and the value of each variable and the
// sources and recipe of each target bmake holds once it has read them,
// with no environment and with env. The vars of an answer carry file for a variable bmake holds and
// undefined for one it does not.
type bmakeDoc struct {
	Make  string `json:"make"`
	Cases []struct {
		Files  map[string]string `json:"files"`
		Answer makeAnswer        `json:"answer"`
		Env    makeAnswer        `json:"env"`
	} `json:"cases"`
}

// bmakeCorpora are the corpora the tests hold the plugin to, one for each
// release of bmake the bsd dialect is checked against, each the same 1000
// cases (seed 59), with the tallies pinned: those of every case, then
// those of the cases sampled picks. ERRATA_BMAKE_ORACLE names another,
// whose tallies the tests log.
var bmakeCorpora = []bmakeCorpus{
	{"testdata/bmake.json", tally{literal: 144, notLiteral: 1639, noValue: 39, errs: 20834, excused: 5, built: 56}, tally{literal: 707, notLiteral: 1076, noValue: 2393, errs: 3376, excused: 22, built: 56, unseen: 24}, tally{literal: 15, notLiteral: 200, noValue: 4, errs: 2685, excused: 1, built: 4}, tally{literal: 72, notLiteral: 134, noValue: 287, errs: 475, excused: 3, built: 4}},
	{"testdata/bmake-20260704.json", tally{literal: 144, notLiteral: 1639, noValue: 39, errs: 20834, excused: 13, built: 56}, tally{literal: 707, notLiteral: 1076, noValue: 2393, errs: 3376, excused: 54, built: 56}, tally{literal: 15, notLiteral: 200, noValue: 4, errs: 2685, excused: 3, built: 4}, tally{literal: 72, notLiteral: 134, noValue: 287, errs: 475, excused: 3, built: 4}},
	{"testdata/bmake-20261212.json", tally{literal: 144, notLiteral: 1639, noValue: 39, errs: 20834, excused: 13, built: 56}, tally{literal: 707, notLiteral: 1076, noValue: 2393, errs: 3376, excused: 54, built: 56}, tally{literal: 15, notLiteral: 200, noValue: 4, errs: 2685, excused: 3, built: 4}, tally{literal: 72, notLiteral: 134, noValue: 287, errs: 475, excused: 3, built: 4}},
}

// bmakeCorpus is a corpus file and the tallies of its variables and
// targets, over every case and over the cases sampled picks.
type bmakeCorpus struct {
	file                        string
	vars, targets               tally
	varsSampled, targetsSampled tally
}

// eachBmake counts the cases pick takes of each corpus with count and
// holds the tally to the one want picks, or logs it for the corpus
// ERRATA_BMAKE_ORACLE names.
func eachBmake(t *testing.T, count func(*testing.T, bmakeDoc, func(int) bool) tally, pick func(int) bool, want func(bmakeCorpus) tally) {
	t.Helper()
	other := os.Getenv("ERRATA_BMAKE_ORACLE")
	corpora := bmakeCorpora
	if other != "" {
		corpora = []bmakeCorpus{{file: other}}
	}
	for _, c := range corpora {
		doc := readBmake(t, c.file)
		n := count(t, doc, pick)
		switch {
		case other != "":
			t.Logf("%s, %s: %+v", c.file, doc.Make, n)
		case n != want(c):
			t.Errorf("%s, %s: %+v, want %+v", c.file, doc.Make, n, want(c))
		}
	}
}

// caseText is a case's files, the Makefile first, for a failure.
func caseText(files map[string]string) string {
	var b strings.Builder
	b.WriteString(files["Makefile"])
	for _, n := range slices.Sorted(maps.Keys(files)) {
		if n != "Makefile" {
			b.WriteString("--- " + n + "\n" + files[n])
		}
	}
	return b.String()
}

func readBmake(t *testing.T, file string) bmakeDoc {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc bmakeDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// bmakeFiles are a case's files as errata sends them: the Makefile first,
// then each other file the case has, which the search for .depend or
// includes finds.
func bmakeFiles(files map[string]string) []wire.File {
	out := []wire.File{{Path: "Makefile", Data: []byte(files["Makefile"])}}
	for _, name := range []string{"inc.mk", dependFile, "deps.mk", "d2.mk", "nodeps.mk", "sub/deps.mk"} {
		if text, ok := files[name]; ok {
			out = append(out, wire.File{Path: name, Data: []byte(text)})
		}
	}
	return out
}

// cutShort reports whether bmake stopped on a case before its graph gave
// the target name: it says it stopped and the graph lacks the target, as
// 20200710's does where it stops making one target before it prints the
// others, or where a source refers to a variable that refers to itself.
func cutShort(a makeAnswer, name string) bool {
	return a.Targets[name] == nil && saysStopped(a)
}

// saysStopped reports whether bmake 20200710 says it stopped, which it
// does after it read the files to the end when a line was one it reports
// and reads past ("Need an operator"), with the variables of the files it
// read so far.
func saysStopped(a makeAnswer) bool {
	return slices.ContainsFunc(a.Errors, func(e string) bool { return strings.HasPrefix(e, "bmake: stopped in ") })
}

// bmakeHeld is the value bmake holds as its graph gives it: releases since
// 20200710 mark a value that ends in a blank with a comment after it.
func bmakeHeld(flavor, value string) string {
	return held(flavor, strings.TrimSuffix(value, "# (ends with space)"))
}

// bmakeSpec is a spec of the generated cases.
func bmakeSpec() spec {
	return spec{dialect: &bsd, includes: []string{"inc.mk", "missing.mk", "deps.mk", "d2.mk", "nodeps.mk", "sub/deps.mk"}}
}

// bmakeNames are the variables the tests ask the plugin for: those the
// cases set, and those bmake sets itself or takes from sys.mk.
var bmakeNames = []string{"V1", "V2", "V3", "V4", "VX", ".PARSEFILE", ".PARSEDIR", ".INCLUDEDFROMFILE", ".MAKE.MAKEFILES",
	".ALLTARGETS", ".TARGETS", ".PATH", ".MAKE.DEPENDFILE", ".INCLUDES", ".MAKE.EXPORTED", "CC", ".CURDIR", "MACHINE",
	".MAKE.OS", ".MAKE.VERSION", ".newline", ".SHELL", ".SUFFIXES", ".MAKE.LEVEL.ENV"}

// Every value the plugin gives as literal under dialect bsd is the one
// bmake holds once it has read the files, its depend file too, in both
// environments; every variable it says no file sets is one bmake does not
// hold; and a file bmake stops on in either gives no literal value,
// unless the kind's read ended before bmake stopped (readEnded) and bmake
// printed no value for the variable: 20200710 says it stopped once it
// has read the files to the end, and the value it printed is held (the
// #59 verify-7 review, G5, seed 6464 case 1144). A case
// whose depend or included file is in an obj directory is out of scope (builtObj).
// The tally is pinned. Planted breaks, each failing cases: read skipping
// readDepend; set passing over bsdSets; assigned keeping a BSD := value
// simple; bsdAssign passing over bsdReadOnly.
//
// make test checks every raceSample-th case, and
// TestVariablesReadAsBmakeSlow the rest.
func TestVariablesReadAsBmake(t *testing.T) {
	eachBmake(t, bmakeVariables, sampled, func(c bmakeCorpus) tally { return c.varsSampled })
}

// The cases of the corpora that TestVariablesReadAsBmake leaves to make
// slow: under make test's flags the three corpora took 25 s on builder.
func TestVariablesReadAsBmakeSlow(t *testing.T) {
	slowOnly(t)
	eachBmake(t, bmakeVariables, unsampled, func(c bmakeCorpus) tally { return c.vars.minus(c.varsSampled) })
}

// bmakeVariables holds each literal value of the variables of doc's cases
// that pick takes to bmake's answers, and counts them.
func bmakeVariables(t *testing.T, doc bmakeDoc, pick func(int) bool) tally {
	t.Helper()
	var n tally
	for i, c := range doc.Cases {
		if !pick(i) {
			continue
		}
		files := bmakeFiles(c.Files)
		ended := readEnded(bmakeSpec(), files)
		if builtObj(bmakeSpec(), files, c.Files) {
			n.built++
			continue
		}
		for _, name := range bmakeNames {
			s := bmakeSpec()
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
					if ended && (!a.Read || saysStopped(a) && want[0] != "file") {
						n.excused++
						continue
					}
					if !a.Read || want[0] != "file" || *v.Text != bmakeHeld(want[1], want[2]) {
						t.Errorf("%s case %d, %s: literal %q, bmake: %q, %q %q in\n%s", doc.Make, i, name, *v.Text, a.Errors, want[0], want[2], caseText(c.Files))
					}
				}
			}
			switch {
			case reply.NoValue != nil:
				n.noValue++
				for _, a := range both(c.Answer, c.Env) {
					if want := a.Vars[name]; a.Read && want[0] != "undefined" {
						t.Errorf("%s case %d, %s: no value (%s), bmake: %q %q in\n%s", doc.Make, i, name, *reply.NoValue, want[0], want[2], caseText(c.Files))
					}
				}
			case reply.Error != nil:
				n.errs++
			}
		}
	}
	return n
}

// Every target whose sources or recipe lines the plugin gives as literal
// under dialect bsd has those in bmake's graph, in order, the cohorts of a
// :: target in the order of the file. Planted breaks: bsdSources keeping
// attribute sources; recipe keeping the last script under bsd.
//
// make test checks every raceSample-th case, and
// TestTargetsReadAsBmakeSlow the rest.
func TestTargetsReadAsBmake(t *testing.T) {
	eachBmake(t, bmakeTargets, sampled, func(c bmakeCorpus) tally { return c.targetsSampled })
}

// The cases of the corpora that TestTargetsReadAsBmake leaves to make
// slow: under make test's flags the three corpora took 11 s on builder.
func TestTargetsReadAsBmakeSlow(t *testing.T) {
	slowOnly(t)
	eachBmake(t, bmakeTargets, unsampled, func(c bmakeCorpus) tally { return c.targets.minus(c.targetsSampled) })
}

// bmakeTargets holds each literal source and recipe line of the targets of
// doc's cases that pick takes to bmake's answers, and counts them.
func bmakeTargets(t *testing.T, doc bmakeDoc, pick func(int) bool) tally {
	t.Helper()
	var n tally
	for i, c := range doc.Cases {
		if !pick(i) {
			continue
		}
		files := bmakeFiles(c.Files)
		ended := readEnded(bmakeSpec(), files)
		if builtObj(bmakeSpec(), files, c.Files) {
			n.built++
			continue
		}
		for _, name := range []string{"t1", "t2", "t3", "t4"} {
			s := bmakeSpec()
			s.target = name
			prereqs, okPrereqs := literalTexts(s.resolve(files, 1<<20), &n)
			s.recipe = anyLine
			recipe, okRecipe := literalTexts(s.resolve(files, 1<<20), &n)
			for _, a := range both(c.Answer, c.Env) {
				switch {
				case (!a.Read || cutShort(a, name)) && ended:
					n.excused += excusedCells(okPrereqs, okRecipe)
					continue
				case a.Read && cutShort(a, name):
					n.unseen += excusedCells(okPrereqs, okRecipe)
					continue
				}
				normal, _, lines := entriesOf(a, name)
				if okPrereqs && (!a.Read || strings.Join(prereqs, " ") != strings.Join(normal, " ")) {
					t.Errorf("%s case %d, %s: sources %q, bmake: %q, %q in\n%s", doc.Make, i, name, prereqs, a.Errors, normal, caseText(c.Files))
				}
				if okRecipe && (!a.Read || strings.Join(recipe, "\x00") != strings.Join(unescape(lines), "\x00")) {
					t.Errorf("%s case %d, %s: recipe %q, bmake: %q, %q in\n%s", doc.Make, i, name, recipe, a.Errors, lines, caseText(c.Files))
				}
			}
		}
	}
	return n
}
