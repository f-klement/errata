package dotenv

import (
	"encoding/hex"
	"encoding/json"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Each dialect is compared with its loader through a corpus of generated
// files and what the loader made of each (extracttest.OracleCase): each key
// it set, its value read with no environment and its value read again with
// a sentinel environment, which sets each name of a pool the file does not
// set, all as the hex of their bytes; or the loader's refusal, or the line
// it skipped. None of the loaders is in the CI image, so the oracles are
// programs of their own in testdata/oracle, which pin each loader, and the
// corpora are committed. TestRegenerateOracleCorpora writes them again:
//
//	(cd testdata/oracle/node && npm install)
//	python3 -m venv /tmp/py && /tmp/py/bin/pip install -r testdata/oracle/python/requirements.txt
//	(cd testdata/oracle/ruby && bundle install)
//	ERRATA_DOTENV_NODE_PATH=$PWD/testdata/oracle/node/node_modules \
//	ERRATA_DOTENV_PYTHON=/tmp/py/bin/python ERRATA_DOTENV_RUBYLIB=<dotenv's lib> \
//	go test ./internal/ext/dotenv -run TestRegenerateOracleCorpora

// corpus is one dialect's corpus: the spec it reads with, the file, the
// seed of its inputs, and the oracle's mode.
type corpus struct {
	name, spec string
	seed       uint64
	mode       string
}

var corpora = []corpus{
	{"node", `{"dialect": "node"}`, 61, "node"},
	{"node-expand", `{"dialect": "node", "expand": true}`, 62, "expand"},
	{"vite", `{"dialect": "vite"}`, 63, "vite"},
	{"python", `{"dialect": "python"}`, 64, "interpolate"},
	{"python-raw", `{"dialect": "python", "expand": false}`, 65, "raw"},
	{"ruby", `{"dialect": "ruby"}`, 66, ""},
}

func (c corpus) path() string { return "testdata/oracle/dotenv-" + c.name + ".json" }

// The releases the corpora came from, which each oracle pins. Moving a pin
// without writing the corpora again fails TestOraclesPinTheReleases.
const (
	nodeFrom   = "16.6.1"
	expandFrom = "11.0.7"
	viteFrom   = "7.3.8"
	pythonFrom = "1.0.1"
	rubyFrom   = "3.2.0"
)

// TestOraclesPinTheReleases holds each oracle's pin to the release its
// corpus came from, and the package's doc to both. CI never runs the
// oracles, so a bump of a pin alone would pass every other test. Planted
// break: the python oracle's PIN bumped to 1.0.2.
func TestOraclesPinTheReleases(t *testing.T) {
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	b, err := os.ReadFile("testdata/oracle/node/package.json")
	if err == nil {
		err = json.Unmarshal(b, &pkg)
	}
	if err != nil {
		t.Fatal(err)
	}
	if d := pkg.Dependencies; d["dotenv"] != nodeFrom || d["dotenv-expand"] != expandFrom || d["vite"] != viteFrom {
		t.Errorf("the node oracle pins %v, the corpora came from dotenv %s, dotenv-expand %s and vite %s", d, nodeFrom, expandFrom, viteFrom)
	}
	for file, want := range map[string]string{
		"testdata/oracle/python/requirements.txt": "python-dotenv==" + pythonFrom + "\n",
		"testdata/oracle/python/oracle.py":        `PIN = "` + pythonFrom + `"`,
		"testdata/oracle/ruby/Gemfile":            `gem "dotenv", "` + rubyFrom + `"`,
		"testdata/oracle/ruby/oracle.rb":          `PIN = "` + rubyFrom + `"`,
		"testdata/oracle/node/oracle.mjs":         `dotenv: '` + nodeFrom + `', 'dotenv-expand': '` + expandFrom + `', vite: '` + viteFrom + `'`,
		"dotenv.go":                               "dotenv " + nodeFrom + ", and with expand dotenv-expand " + expandFrom,
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s does not hold %q: write the corpora again (oracle_test.go) and move the releases", file, want)
		}
	}
}

// TestRegenerateOracleCorpora writes the corpora again from the oracles.
func TestRegenerateOracleCorpora(t *testing.T) {
	nodePath, python, rubyLib := os.Getenv("ERRATA_DOTENV_NODE_PATH"), os.Getenv("ERRATA_DOTENV_PYTHON"), os.Getenv("ERRATA_DOTENV_RUBYLIB")
	if nodePath == "" || python == "" || rubyLib == "" {
		t.Skip("set ERRATA_DOTENV_NODE_PATH, ERRATA_DOTENV_PYTHON and ERRATA_DOTENV_RUBYLIB to write the oracle corpora again")
	}
	for _, c := range corpora {
		var command []string
		switch c.name {
		case "python", "python-raw":
			command = []string{python, "-I", "testdata/oracle/python/oracle.py", c.mode}
		case "ruby":
			command = []string{"ruby", "-I", rubyLib, "testdata/oracle/ruby/oracle.rb"}
		default:
			// The oracle's environment is extracttest.OracleEnv's alone, so
			// node is given NODE_PATH in its command.
			command = []string{"env", "NODE_PATH=" + nodePath, "node", "testdata/oracle/node/oracle.mjs", c.mode}
		}
		extracttest.WriteCorpus(t, c.path(), c.inputs(), command...)
	}
}

// pieces are what generated files are made of: each quote, escape, comment
// and reference form of the four dialects, the white space and line breaks
// each reads apart, and the names each loader treats on its own.
var pieces = []string{
	"A", "B", "Z", "x.y", "a-b", "K_1", "1", "=", ":", ": ", " ", "\t", "\n", "\n", "\r\n", "\r", "#", " #", "export ",
	"'", "\"", "`", "\\", "\\'", "\\\"", "\\`", "\\\\", "\\n", "\\r", "\\t", "\\$", "\\a", "\\x",
	"$", "$$", "${", "}", "{", "(", ")", "$A", "${A}", "${A:-d}", "${Z:-d}", "${A-d}", "${A:+y}", "${Z+y}", "${A}$B",
	"$(x)", "\\$(x)", "${A:-${B}}", "${null}", "$&", "$'", "$`", "$1",
	"é", "\u00a0", "\u0085", "\u3000", "\v", "\f", "\x1c", "\x00", "\ufeff", "\u2028", "\xff",
}

// keys, seps and lineValues make lines of a key, a separator and a value, so a
// corpus holds files each loader reads besides those it refuses.
var (
	keys = []string{"A", "A", "B", "Z", "K_1", "x.y", "a-b", "export A", "export B", "1", "10", "toString",
		"NODE_ENV", "BROWSER", "VITE_USER_NODE_ENV", "DOTENV_LINEBREAK_MODE", "  A"}
	// rare are keys, separators and values one loader or another skips.
	rare       = []string{"", "'q k'", "a b", "export", "A ", `\`, "A:", "\"open\n"}
	seps       = []string{"=", "=", "=", " = ", "= ", ": "}
	lineValues = []string{"", "1", "x y", "x  #c", "x#c", "'a b'", "\"a b\"", "`a b`", "\"a\nb\"", "'a\nb'", "`a\nb`",
		"\"a\\nb\"", "'a\\nb'", "\"it\\\"s\"", "'it\\'s'", "\"\\t\\\\\"", "$A", "${A}", "${A}x", "\"${A}\"", "'${A}'",
		"$Z", "${Z}", "${Z:-d}", "${A:-d}", "${Z-d}", "${A:+y}", "${Z:+y}", "\\$A", "\"\\$A\"", "$(x)", "\\$(x)",
		"${A:-${B}}", "$B$A", "$&$A", "${toString}", "legacy", "\"x\" y", "'x' #c", "${null}",
		"${A}${A}", "${A", "$A}", "$1", "$B$B"}
)

// inputs are the corpus's files. Python reads no separator :, so its
// files hold one only where they are rare.
func (c corpus) inputs() []string {
	seps := seps
	if strings.HasPrefix(c.name, "python") {
		seps = seps[:len(seps)-1]
	}
	return extracttest.GenerateCorpus(c.seed, func(r *rand.Rand) string {
		var b strings.Builder
		if r.IntN(8) == 0 {
			for range r.IntN(30) {
				b.WriteString(pieces[r.IntN(len(pieces))])
			}
			return b.String()
		}
		// Half the files set A and B first, which the references name.
		if r.IntN(2) == 0 {
			b.WriteString("A=" + lineValues[r.IntN(5)] + "\nB=" + lineValues[r.IntN(len(lineValues))] + "\n")
		}
		for range 1 + r.IntN(7) {
			if r.IntN(25) == 0 {
				b.WriteString(rare[r.IntN(len(rare))])
			}
			b.WriteString(keys[r.IntN(len(keys))] + seps[r.IntN(len(seps))] + lineValues[r.IntN(len(lineValues))])
			if r.IntN(12) == 0 {
				b.WriteString(pieces[r.IntN(len(pieces))])
			}
			b.WriteString([]string{"\n", "\n", "\n", "\r\n", " # c\n", "\n\n"}[r.IntN(6)])
		}
		return b.String()
	})
}

// refusals are the refusals of the plugin's own: a file its loader reads,
// which the plugin does not, since it cannot vouch for the value. The
// corpora are read at a max_bytes of 64 KiB, so a file whose references
// grow without end, which Vite reads until it runs out of memory, costs
// the budget of a small file and not of 32 MiB.
var refusals = []string{"not UTF-8", "Object.prototype", "U+2028", "__proto__", "levels deep", "times max_bytes", "NUL", "Vite looks up", "reference cycle"}

// Each dialect reads every file of its corpus as its loader read it: each
// literal value is the loader's, with no environment and with the
// sentinel one; the plugin sets no key the loader does not, and the loader
// none the plugin does not; and the plugin refuses each file the loader
// refused or skipped a line of. A value the plugin marks not literal is
// not compared; neither is a file the plugin refuses for a reason of its
// own, which is one of refusals. Planted break: nodeValueOf taking off
// quotes that differ, as in 'x".
func TestDialectsAgreeWithTheirLoaders(t *testing.T) {
	for _, c := range corpora {
		t.Run(c.name, func(t *testing.T) {
			s, err := parseSpec(json.RawMessage(c.spec))
			if err != nil {
				t.Fatal(err)
			}
			cases := extracttest.ReadCorpus(t, c.path(), c.inputs())
			compared, notLiteral, refused, own := 0, 0, 0, 0
			for i, oc := range cases {
				bs, err := s.bindings(oc.File(), 1<<16)
				switch {
				case oc.Refused != "" && err == nil:
					t.Errorf("case %d %q: the loader refuses it (%s) and the plugin reads %+v", i, oc.Input, oc.Refused, bs)
					continue
				case oc.Refused != "":
					refused++
					continue
				case err != nil:
					if !ownRefusal(err) {
						t.Errorf("case %d %q: the loader reads %q and the plugin refuses it: %v", i, oc.Input, oc.Entries, err)
					}
					own++
					continue
				}
				got := map[string]binding{}
				for _, b := range bs {
					got[b.key] = b
				}
				for _, e := range oc.Entries {
					k, _ := hex.DecodeString(e[0])
					b, ok := got[string(k)]
					if !ok {
						t.Errorf("case %d %q: the loader sets %q and the plugin reads no such key", i, oc.Input, k)
						continue
					}
					delete(got, string(k))
					if !b.literal {
						notLiteral++
						continue
					}
					for _, w := range e[1:] {
						v, err := hex.DecodeString(w)
						if err != nil || string(v) != b.text {
							t.Errorf("case %d %q: the plugin reads %q=%q, literal, and the loader %q", i, oc.Input, k, b.text, v)
						}
					}
					if len(e) < 3 {
						t.Errorf("case %d %q: the plugin reads %q=%q, literal, and the loader sets no %q with the sentinel environment", i, oc.Input, k, b.text, k)
					}
					compared++
				}
				for k := range got {
					t.Errorf("case %d %q: the plugin reads %q and the loader sets no such key", i, oc.Input, k)
				}
			}
			// The corpus must hold each outcome in number, or it compares little.
			if compared < extracttest.OracleCases || refused < extracttest.OracleCases/20 {
				t.Errorf("the corpus compares %d values, %d not literal, with %d refusals and %d of the plugin's own", compared, notLiteral, refused, own)
			}
			if testing.Verbose() {
				t.Logf("%d values compared, %d not literal, %d refusals, %d of the plugin's own", compared, notLiteral, refused, own)
			}
		})
	}
}

func ownRefusal(err error) bool {
	for _, r := range refusals {
		if strings.Contains(err.Error(), r) {
			return true
		}
	}
	return false
}
