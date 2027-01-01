package xcconfig

import (
	"encoding/json"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus testdata/oracle/cases.txtar holds xcconfig files, and
// testdata/oracle/answers.json what Swift Build, the build system Xcode
// runs, made of each: the diagnostics of loading the case's root file, and
// the value it evaluates the setting to under the case's parameters, with
// the file and line of the assignment that applies. Swift Build is not in
// the CI image, so the answers are committed; oracle.sh writes them again
// in a pod.
//
// TestOracle holds the kind to the rule it keeps: where Swift Build
// reports an error the kind refuses the file, and where it reads the file
// the kind reads the same value at the same line, or says the value is
// not literal, or refuses on purpose, as refusedOnPurpose lists.

// dotdot is why the kind refuses an include through a name before a ..
// that the request does not show is a directory: it cannot tell one
// that is not there from one with no file sent below it.
const dotdot = "the name before the .. is no directory the request shows; Swift Build finds nothing there, and errata cannot tell that from a directory with no file sent below it"

// refusedOnPurpose are the cases Swift Build reads that the kind refuses,
// with the reason.
var refusedOnPurpose = map[string]string{
	"include-cycle":     "Xcode skips an include that would form a cycle, with a warning; errata reads no file whose includes form one",
	"v-inc-nope-dotdot": dotdot,
	"v-inc-file-dotdot": dotdot,
	"v-inc-case-dotdot": dotdot + "; Sub is there in another case, which macOS matches and Linux, where the oracle runs, does not",
}

// oracleAnswer is what Swift Build made of one case.
type oracleAnswer struct {
	Diagnostics []string `json:"diagnostics"`
	Assigned    bool     `json:"assigned"`
	Value       string   `json:"value"`
	File        string   `json:"file"`
	Line        int      `json:"line"`
}

// oracleCase is one case of the corpus: its query and files, the root
// first.
type oracleCase struct {
	query map[string]string
	files []wire.File
}

// oracleCorpora are the corpora oracle.sh asks Swift Build about: the
// hand written cases, and the seeded ones testdata/oracle/gen.go writes,
// trees of includes (files, the directory Shared, names not there),
// conditions, $(inherited), references and quoting.
var oracleCorpora = []string{"testdata/oracle/cases.txtar", "testdata/oracle/generated.txtar"}

// oracleCorpus is every case of the corpus file by name.
func oracleCorpus(t *testing.T, file string) map[string]*oracleCase {
	t.Helper()
	ar, err := txtar.ParseFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*oracleCase{}
	for _, f := range ar.Files {
		name, rel, _ := strings.Cut(f.Name, "/")
		c := out[name]
		if c == nil {
			c = &oracleCase{query: map[string]string{}}
			out[name] = c
		}
		if rel == "@query" {
			for line := range strings.Lines(string(f.Data)) {
				k, v, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
				c.query[k] = v
			}
			continue
		}
		c.files = append(c.files, wire.File{Path: rel, Data: []byte(strings.ReplaceAll(string(f.Data), "<CR>", "\r"))})
	}
	for _, c := range out {
		slices.SortStableFunc(c.files, func(a, b wire.File) int {
			return boolInt(b.Path == c.query["root"]) - boolInt(a.Path == c.query["root"])
		})
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// oracleSpec is the spec that reads the case's setting under its
// parameters, with an include pattern for each directory a file of the
// case is in or an include of it may name, so a file the case lacks is
// one the kind knows is not there, and the root's directory as the source
// root: the oracle gives Swift Build none, and a second look in the root's
// directory finds what the first found.
func oracleSpec(c *oracleCase) map[string]any {
	spec := map[string]any{"setting": c.query["setting"], "srcroot": path.Dir(c.query["root"])}
	for _, k := range []string{"sdk", "config", "arch"} {
		if v, ok := c.query[k]; ok {
			spec[k] = v
		}
	}
	spec["includes"] = oracleIncludes(c)
	return spec
}

// oracleInclude matches an include line of a case, its name the first
// group.
var oracleInclude = regexp.MustCompile(`(?m)^[ \t]*#include\??[ \t]*"([^"]*)"`)

// oracleIncludes are the patterns dir/* for each directory a file of c is
// in, and each one an include written in c's files names from one of
// those, inside the repository.
func oracleIncludes(c *oracleCase) []string {
	dirs := []string{}
	for _, f := range c.files {
		if d := path.Dir(f.Path); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	var includes []string
	add := func(p string) {
		if !strings.HasPrefix(p, "..") && !slices.Contains(includes, p) {
			includes = append(includes, p)
		}
	}
	for _, d := range dirs {
		add(path.Join(d, "*"))
		for _, f := range c.files {
			for _, m := range oracleInclude.FindAllStringSubmatch(string(f.Data), -1) {
				add(path.Join(d, path.Dir(m[1]), "*"))
			}
		}
	}
	return includes
}

// Every case of each corpus reads as Swift Build reads it (the comment
// above), and enough of each read a literal value that the corpus tests
// values and not only refusals. Planted breaks: a // comment kept in the
// value, .xcconfig tried before the name as written, an include of a
// directory read as not there.
func TestOracle(t *testing.T) {
	raw, err := os.ReadFile("testdata/oracle/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var answers struct {
		SwiftBuild string                  `json:"swift_build"`
		Cases      map[string]oracleAnswer `json:"cases"`
	}
	if err := json.Unmarshal(raw, &answers); err != nil {
		t.Fatal(err)
	}
	total := 0
	for i, file := range oracleCorpora {
		corpus := oracleCorpus(t, file)
		total += len(corpus)
		if literal := checkOracleCorpus(t, corpus, answers.Cases); literal < len(corpus)/literalShare[i] {
			t.Errorf("%s: only %d of %d cases read a literal value", file, literal, len(corpus))
		}
	}
	if len(answers.Cases) != total {
		t.Fatalf("answers.json holds %d cases and the corpora %d; run oracle.sh again", len(answers.Cases), total)
	}
}

// literalShare is, for each of oracleCorpora, the share of its cases that
// must read a literal value, as 1/n: a half of the hand written ones, a
// third of the generated ones, many of which hold an include Xcode fails
// on or a reference the files do not resolve.
var literalShare = []int{2, 3}

// checkOracleCorpus fails t for each case of corpus the kind reads
// otherwise than Swift Build's answer, and returns how many read a
// literal value.
func checkOracleCorpus(t *testing.T, corpus map[string]*oracleCase, answers map[string]oracleAnswer) int {
	t.Helper()
	literal := 0
	for name, c := range corpus {
		a, ok := answers[name]
		if !ok {
			t.Errorf("%s: no answer; run oracle.sh again", name)
			continue
		}
		spec, _ := json.Marshal(oracleSpec(c))
		r := ext.Extract(t, string(spec), c.files...)
		if why, ok := refusedOnPurpose[name]; ok {
			if r.Error == nil {
				t.Errorf("%s: read %s, but refusedOnPurpose says it is refused: %s", name, accepttest.JSON(r), why)
			}
			continue
		}
		if slices.ContainsFunc(a.Diagnostics, func(d string) bool { return strings.HasPrefix(d, "error ") }) {
			if r.Error == nil {
				t.Errorf("%s: Swift Build reports %q, and the kind reads %s", name, a.Diagnostics, accepttest.JSON(r))
			}
			continue
		}
		literal += checkOracleCase(t, name, a, r)
	}
	return literal
}

// checkOracleCase fails t unless r, the kind's reply to the case name that
// Swift Build read with no error, agrees with a, and returns 1 for a
// literal value.
func checkOracleCase(t *testing.T, name string, a oracleAnswer, r wire.ExtractReply) int {
	t.Helper()
	switch {
	case r.Error != nil:
		t.Errorf("%s: Swift Build reads it (%q) and the kind refuses it: %s", name, a.Diagnostics, *r.Error)
	case r.NoValue != nil:
		if a.Assigned {
			t.Errorf("%s: Swift Build reads %q at %s:%d, and the kind no value: %s", name, a.Value, a.File, a.Line, *r.NoValue)
		}
	case r.Values[0].NotLiteral:
	case !a.Assigned:
		t.Errorf("%s: Swift Build applies no assignment, and the kind reads %s", name, accepttest.JSON(r.Values[0]))
	default:
		v := r.Values[0]
		if *v.Text != a.Value || v.File != path.Clean(a.File) || v.Line != a.Line {
			t.Errorf("%s: Swift Build reads %q at %s:%d, and the kind %q at %s:%d", name, a.Value, path.Clean(a.File), a.Line, *v.Text, v.File, v.Line)
		}
		return 1
	}
	return 0
}
