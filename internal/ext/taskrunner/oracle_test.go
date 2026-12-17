package taskrunner

import (
	"encoding/json"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with each query's
// answer from the tool itself (testdata/oracle/oracle.sh asked it).
type oracleCase struct {
	Files   map[string]string `json:"files"`
	Queries []struct {
		What    string  `json:"what"`
		Name    string  `json:"name"`
		In      string  `json:"in"`
		Refused bool    `json:"refused"`
		Value   *string `json:"value"`
		Expr    bool    `json:"expr"`
		Varies  bool    `json:"varies"`
	} `json:"queries"`
}

// oracleRoots are the file each format's case starts from.
var oracleRoots = map[format]string{formatJust: "justfile", formatTask: "Taskfile.yml", formatNinja: "build.ninja"}

// oracleTally counts how the kind's reading of a format's cases compares
// with the tool's: agreements, refusals of a file the tool reads, which
// cost a value and never give a wrong one, and disagreements, each named.
type oracleTally struct {
	agree, overRefused int
	wrong, over        []string
}

// replayOracle reads every query of the format's cases as the kind does
// and tallies it against the tool's answer.
func replayOracle(t *testing.T, f format) oracleTally {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata", "oracle", string(f)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var tally oracleTally
	step := 1
	if extracttest.RaceEnabled {
		// The race detector makes a read about ten times slower; every
		// eighth case keeps the replay inside the package's time.
		step = 8
	}
	for ci, c := range cases {
		if ci%step != 0 {
			continue
		}
		files, context := oracleFiles(f, c.Files)
		// just --dump answers a recipe's parameters and the settings;
		// when it answers one, a refused --evaluate is a backtick that
		// failed when it ran, which no reading of the file can know.
		dumped := false
		for _, q := range c.Queries {
			dumped = dumped || f == formatJust && q.What != "var" && !q.Refused
		}
		for _, q := range c.Queries {
			s := spec{format: f, what: what(q.What), name: q.Name, in: q.In, hasIn: q.In != "" && q.In != "-top", context: context}
			if q.What == "param" {
				s.what = readVar
			}
			values, err := s.read(files)
			verdict := judge(values, err, q.Refused, q.Expr, q.Value)
			if q.Varies {
				verdict = judgeVaries(values, err)
			}
			if dumped && q.What == "var" && q.Refused {
				verdict = ""
			}
			if q.What == "setting" && err == nil && len(values) > 1 {
				// just's dump joins an interpreter's words with NUL, where
				// the kind gives each word.
				var words []string
				for _, v := range values {
					words = append(words, *v.Text)
				}
				// The shell's command substitution drops the NULs.
				text := strings.Join(words, "")
				values = []wire.Value{{Text: &text, File: values[0].File, Line: values[0].Line, NotLiteral: values[0].NotLiteral}}
				verdict = judge(values, err, q.Refused, q.Expr, q.Value)
			}
			if q.What == "setting" && err == nil && len(values) == 0 && q.Value != nil && *q.Value == "false" {
				// just's dump gives a bool setting the file leaves out
				// as false, its default, where the kind gives no value.
				verdict = ""
			}
			switch verdict {
			case "":
				tally.agree++
			case "over":
				tally.overRefused++
				tally.over = append(tally.over, string(f)+" case "+strconv.Itoa(ci)+": "+err.Error())
			default:
				tally.wrong = append(tally.wrong, string(f)+" case "+strconv.Itoa(ci)+" "+q.What+" "+q.Name+" in "+q.In+": "+verdict+"\n"+c.Files[oracleRoots[f]])
			}
		}
	}
	return tally
}

// oracleFiles is a case's files as a request carries them, the root first,
// and the others as context. The .env a Taskfile's dotenv names is the
// tool's alone, and the kind never reads it.
func oracleFiles(f format, files map[string]string) ([]wire.File, []string) {
	root := oracleRoots[f]
	out := []wire.File{{Path: root, Data: []byte(files[root])}}
	var context []string
	for _, name := range sortedKeys(files) {
		if name == root || name == ".env" {
			continue
		}
		out = append(out, wire.File{Path: name, Data: []byte(files[name])})
		context = append(context, name)
	}
	return out, context
}

// judgeVaries is the verdict on a reading of a name whose value the tool
// gave differently in runs of one case, as go-task does for a var that
// sibling includes set: only a refusal or a value that is not literal
// agrees.
func judgeVaries(values []wire.Value, err error) string {
	if err == nil && len(values) > 0 && !values[0].NotLiteral {
		return "the tool's answer varies between runs, and the kind gives the literal " + quote(*values[0].Text)
	}
	if err == nil && len(values) == 0 {
		return "the tool's answer varies between runs, and the kind says nothing sets the name"
	}
	return ""
}

// judge compares the kind's reading with the tool's answer, and is empty
// when they agree, "over" when the kind refuses what the tool reads, and
// else what is wrong. The tool ran on Linux with no environment but PATH,
// so of a value with a condition only one that holds on Linux, or that
// holds unless the environment sets the name, counts.
func judge(values []wire.Value, err error, refused, expr bool, want *string) string {
	values = slices.DeleteFunc(slices.Clone(values), func(v wire.Value) bool {
		return v.Condition != nil && strings.HasPrefix(*v.Condition, "on ") && !strings.Contains(*v.Condition, "linux")
	})
	switch {
	case err != nil && refused:
		return ""
	case err != nil:
		return "over"
	case refused && len(values) > 0:
		return "the tool refuses the file, and the kind reads " + *values[0].Text
	case refused:
		return "the tool refuses the file, and the kind says nothing sets the name"
	case len(values) > 1:
		return "the kind gives more than one value on Linux"
	case len(values) == 0 && want != nil && *want != "":
		return "the tool gives " + quote(*want) + ", and the kind no value"
	case len(values) == 0:
		return ""
	case values[0].NotLiteral:
		return ""
	case expr:
		return "the tool keeps an expression, and the kind gives the literal " + quote(*values[0].Text)
	case want == nil:
		return "the tool sets nothing, and the kind gives the literal " + quote(*values[0].Text)
	case *values[0].Text != *want:
		return "the tool gives " + quote(*want) + ", and the kind the literal " + quote(*values[0].Text)
	}
	return ""
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// checkOracle fails the test on every query the kind reads otherwise than
// the tool, and when the kind refuses more of the files the tool reads
// than the count measured when the cases were last answered.
func checkOracle(t *testing.T, f format, overRefusedAtMost int) {
	t.Helper()
	tally := replayOracle(t, f)
	if os.Getenv("ORACLE_DUMP") != "" {
		_ = os.WriteFile(os.Getenv("ORACLE_DUMP"), []byte(strings.Join(tally.wrong, "\n====\n")), 0o644)
		_ = os.WriteFile(os.Getenv("ORACLE_DUMP")+".over", []byte(strings.Join(tally.over, "\n")), 0o644)
	}
	for i, w := range tally.wrong {
		if i == 10 {
			t.Errorf("and %d more", len(tally.wrong)-10)
			break
		}
		t.Errorf("%s", w)
	}
	if tally.overRefused > overRefusedAtMost {
		t.Errorf("the kind refuses %d queries the tool answers, more than the %d measured", tally.overRefused, overRefusedAtMost)
	}
	t.Logf("%s: %d agree, %d refused where the tool answers, %d wrong", f, tally.agree, tally.overRefused, len(tally.wrong))
}

// The kind reads every case testdata/oracle/gen.go wrote as just 1.43.1
// does, or refuses it, and refuses no more of them than the 514 measured:
// 492 import? a file the case does not hold, which the kind cannot tell
// from one the entry does not send, 16 a recipe of another system that
// names an undefined variable, which just checks only on that system, and
// 6 a mod. Planted break: valueOf's twin for just, exprFound, taking an x
// string for a literal.
func TestJustAgreesWithJust(t *testing.T) { checkOracle(t, formatJust, 514) }

// The kind reads every case as go-task 3.45.5 does, or refuses it, and
// refuses no more than the 1182 measured: 909 a name a dotenv file may
// set, which the kind does not read; 136 a var that is a mapping of a
// key other than sh, ref and map, which go-task did not refuse in those
// cases; 137 a name two bindings set whose winner depends on go-task's
// merge order. A value
// that changed between go-task's five runs of a case agrees only when the
// kind refuses it or gives it as not literal. Planted breaks: vars
// reading a task's own env entry as a var; direct taking every included
// Taskfile.
func TestTaskAgreesWithGoTask(t *testing.T) { checkOracle(t, formatTask, 1182) }

// The kind reads every case as ninja 1.13.2 does, or refuses it, and
// refuses none ninja reads. Planted break: ruleCycle passing a name
// already in the chain.
func TestNinjaAgreesWithNinja(t *testing.T) { checkOracle(t, formatNinja, 0) }
