package toolconfig

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The NEON reader is compared with nette/neon, the reader it ports,
// through a corpus of generated files and what Nette made of each
// (extracttest.OracleCase): every leaf of the value as [path, kind, text],
// or Nette's refusal. PHP is not in the CI image, so the corpus is
// committed, and TestRegenerateOracleCorpora writes it again where PHP and
// Composer are installed:
//
//	(cd testdata/oracle/php && composer install)
//	ERRATA_PHP=php go test ./internal/ext/tool-config -run TestRegenerateOracleCorpora
//
// The corpus of this commit came from nette/neon 3.4.10 on PHP 8.4.

const neonCorpus = "testdata/oracle/nette-neon.json"

// neonFrom is the release of nette/neon the corpus came from, which the
// oracle pins. Moving it without writing the corpus again fails
// TestNEONOraclePinsTheRelease.
const neonFrom = "3.4.10"

// TestNEONOraclePinsTheRelease holds the oracle's pin, and the reader's
// doc, to the release the corpus came from. CI never runs the oracle, so a
// bump of a pin alone would pass every other test.
func TestNEONOraclePinsTheRelease(t *testing.T) {
	for file, want := range map[string]string{
		"testdata/oracle/php/composer.json": `"nette/neon": "` + neonFrom + `"`,
		"testdata/oracle/php/oracle.php":    `const PIN = '` + neonFrom + `';`,
		"neon.go":                           "nette/neon v" + neonFrom + "'s Lexer and Parser",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s does not hold %q: write the corpus again (neon_oracle_test.go) and move the release", file, want)
		}
	}
}

// TestRegenerateOracleCorpora writes the corpus again from the oracle.
func TestRegenerateOracleCorpora(t *testing.T) {
	php := os.Getenv("ERRATA_PHP")
	if php == "" {
		t.Skip("set ERRATA_PHP to write the NEON oracle corpus again")
	}
	extracttest.WriteCorpus(t, neonCorpus, neonInputs(), php, "testdata/oracle/php/oracle.php")
}

// The pieces generated NEON files are made of: keys and values Nette
// reads, with the forms the review found Nette reads otherwise than a
// reader of examples would, and keys, values and pieces it refuses, with
// every byte its lexer treats on its own.
var (
	neonGenUnits = []string{"  ", "  ", "    ", "\t", "\t", " ", "\t ", " \t"}
	neonGenKeys  = []string{"a", "b", "c", "paths", "level", "'q k'", `"d"`, "x-y", "null", "yes", "k#", "a b", "a.b", "é",
		`"A"`, "a!", "on", "1_0", "true"}
	neonGenBadKeys = []string{"1", "'1'", "0x1", "Foo(1)", "[a]", "-k", ":k", "1.5", "'a' b", "a:b:"}
	neonGenValues  = []string{"x", "x", "src", "1", "-1", "0", "120", "true", "false", "it's # c", `x"y # c`, "1.", "007",
		"-0", "+1", "1e3", ".5", "1.0", "3.10", "1_000", "0x1F", "0X1F", "0o17", "0b101", "0x", "yes", "Yes", "on", "Off",
		"TRUE", "tRUE", "null", "NULL", "~", "2024-01-01", "2024-01-01 10:00:00", "2024-1-1T1:00:00Z", "2024-13-45",
		"2024-01-01x", "[a, b]", "{a: 1}", "{x}", "[x=1]", "(x)", "[a,\n b]", "[\n a: 1\n]", "[a: 1\n b: 2]", "Foo(1)",
		"Foo(1) bar", "Foo (a: 1)", "Foo(1)Bar(2)", "'it''s'", `"a\tb"`, `"é"`, `"😀"`, `"\_"`, "a:b",
		"http://x/y", "a #b", "a#b", "-a", "--x", "a  b", "a\tb", "@service", "%rootDir%/x", "[]", "{}", "''", `""`, "'#'",
		"a'", "x::y", "é", "a\u00a0b", "[[[x]]]", "{a: {b: [c]}}", "x # c", "x#", "['a' 'b']", "[a # c\n]", "(a)(b)",
		"[1, 2,]", "{a = 1}", "[x]y", "1:20", "5m"}
	neonGenBadValues = []string{"x=y", "foo:", "x)", "- x", "'x", `"x`, `"\q"`, `"\ud800"`, `"\U0041"`, "[", "]", "}",
		"`x`", "a,b", "[a, b: 1]", "[a: 1, a: 2]", "[1,,2]", "a: b", "x:", "'''", `"""`}
	neonGenPieces = []string{"a", "b", "1", "x", " ", " ", "\t", "\n", "\n", "\r\n", ":", ": ", "-", "- ", "#", "'", `"`,
		",", "=", "[", "]", "{", "}", "(", ")", ".", "\\", "`", "é", "  ", "\t-", "''", "0x"}
)

// neonGen draws generated files: most are documents of blocks, each
// indented its own way, of mappings and lists with a value or a block
// below each item; some hold a line drawn apart, a value or key Nette
// refuses, or a CR alone; and some are pieces strung together.
type neonGen struct {
	r *rand.Rand
	b strings.Builder
}

func (g *neonGen) pick(from []string) string { return from[g.r.IntN(len(from))] }

// value is a value Nette reads, now and then one it refuses.
func (g *neonGen) value() string {
	if g.r.IntN(25) == 0 {
		return g.pick(neonGenBadValues)
	}
	return g.pick(neonGenValues)
}

// key is the key of the i-th item of a mapping.
func (g *neonGen) key(i int) string {
	switch n := g.r.IntN(30); {
	case n == 0:
		return g.pick(neonGenBadKeys)
	case n < 10:
		return "k" + strconv.Itoa(i)
	}
	return g.pick(neonGenKeys)
}

// end ends a line.
func (g *neonGen) end() {
	switch n := g.r.IntN(60); {
	case n == 0:
		g.b.WriteString("\r")
	case n < 6:
		g.b.WriteString("\r\n")
	case n < 11:
		g.b.WriteString(" # c\n")
	case n < 14:
		g.b.WriteString("\n\n" + g.pick([]string{"", "  ", "\t"}) + "# c\n")
	default:
		g.b.WriteString("\n")
	}
}

// block writes a block at indent, depth levels below the top.
func (g *neonGen) block(indent string, depth int) {
	list := g.r.IntN(3) == 0
	for i := range 1 + g.r.IntN(4) {
		if g.r.IntN(25) == 0 {
			g.b.WriteString(indent + g.pick(neonGenUnits[:3]) + neonGenLine(g.r, g.pick))
			g.end()
		}
		g.b.WriteString(indent)
		if list {
			g.b.WriteString(g.pick([]string{"- ", "- ", "-\t", "-  "}))
		}
		keyed := !list || g.r.IntN(3) == 0
		if keyed {
			g.b.WriteString(g.key(i))
		}
		if depth < 3 && g.r.IntN(3) == 0 {
			if keyed {
				g.b.WriteString(":")
			} else {
				g.b.WriteString("-")
			}
			g.end()
			g.block(indent+g.pick(neonGenUnits), depth+1)
			continue
		}
		if keyed {
			g.b.WriteString(g.pick([]string{": ", ": ", ": ", " = ", ":\t"}))
		}
		g.b.WriteString(g.value())
		g.end()
	}
}

// neonInputs are the corpus's files.
func neonInputs() []string {
	return extracttest.GenerateCorpus(72, func(r *rand.Rand) string {
		g := &neonGen{r: r}
		if r.IntN(16) == 0 {
			g.b.WriteString("\ufeff")
		}
		switch r.IntN(10) {
		case 0:
			for range 1 + r.IntN(25) {
				g.b.WriteString(g.pick(neonGenPieces))
			}
		case 1:
			// Two blocks, each indented its own way: Nette compares an
			// indentation with its block's alone.
			for _, k := range []string{"a", "c"} {
				ind := g.pick(neonGenUnits)
				g.b.WriteString(k + ":\n" + ind + "b: " + g.value() + "\n")
				if r.IntN(2) == 0 {
					g.b.WriteString(ind + g.pick(neonGenUnits) + "- " + g.value() + "\n")
				}
			}
		default:
			g.block(g.pick([]string{"", "", "", "  ", "\t"}), 0)
		}
		return g.b.String()
	})
}

// neonGenLine draws the content of a line apart from the blocks around it.
func neonGenLine(r *rand.Rand, pick func([]string) string) string {
	switch r.IntN(6) {
	case 0:
		return pick(neonGenKeys) + ":"
	case 1:
		return pick([]string{"-", "- - ", "-\t", "- -"}) + pick(neonGenValues)
	case 2:
		return pick([]string{"# c", "", "#"})
	case 3:
		return pick(neonGenValues)
	}
	return pick(neonGenKeys) + ": " + pick(neonGenValues)
}

// neonOwnRefusals are the refusals of the reader's own: a file Nette reads,
// which the reader does not, since it cannot vouch for the value errata
// would build from it.
var neonOwnRefusals = []string{"a multi-line string", "a CR that ends no line", "mixes - items with keys",
	"mixes items with keys", "a key that is not text", "only when PHP has the bcmath extension"}

// The reader reads every file of the corpus as Nette read it: the same
// leaves at the same paths, in the same order, each literal value Nette's
// text, true, false or the integer it writes, each null Nette's null; and
// it refuses every file Nette refused. A value the reader marks computed
// is not compared but must be a scalar to Nette too. A file Nette reads is
// refused only for a reason of the reader's own (neonOwnRefusals). Planted
// break: the literal ending at #, wherever it stands, as the reader before
// this port did.
func TestNEONAgreesWithNette(t *testing.T) {
	cases := extracttest.ReadCorpus(t, neonCorpus, neonInputs())
	compared, refused, own := 0, 0, 0
	for i, c := range cases {
		n, err := parseNEON(c.File(), 1<<20)
		switch {
		case c.Refused != "" && err == nil:
			t.Errorf("case %d: Nette refused (%s), the reader read %s\n%q", i, c.Refused, flatText(n), c.Input)
		case c.Refused != "":
			refused++
		case err != nil && !ownRefusal(err.Error()):
			t.Errorf("case %d: Nette read %v, the reader refused: %v\n%q", i, c.Entries, err, c.Input)
		case err != nil:
			own++
		default:
			compared++
			if diff := neonDiff(n, c.Entries); diff != "" {
				t.Errorf("case %d: %s\n%q", i, diff, c.Input)
			}
		}
	}
	t.Logf("%d files compared, %d refused by both, %d refused by the reader alone", compared, refused, own)
	if compared < extracttest.OracleCases/4 || refused < extracttest.OracleCases/4 || own > compared/4 {
		t.Errorf("the corpus no longer exercises the reader: %d compared, %d refused by both, %d by the reader alone", compared, refused, own)
	}
}

func ownRefusal(msg string) bool {
	for _, r := range neonOwnRefusals {
		if strings.Contains(msg, r) {
			return true
		}
	}
	return false
}

// neonLeaf is one leaf of a parsed file: its path, written as neonPath
// writes Nette's, and its node.
type neonLeaf struct {
	path string
	n    *node
}

// leavesOf is n's leaves in order: each scalar, and each empty list or
// table, at its path of list indexes and table keys.
func leavesOf(n *node, path []string, out *[]neonLeaf) {
	switch {
	case n.shape == list && len(n.items) > 0:
		for i, item := range n.items {
			leavesOf(item, append(path, strconv.Itoa(i)), out)
		}
	case n.shape == table && len(n.keys) > 0:
		for _, k := range n.keys {
			leavesOf(n.field[k], append(path, strconv.Quote(k)), out)
		}
	default:
		*out = append(*out, neonLeaf{path: "[" + strings.Join(path, ",") + "]", n: n})
	}
}

// neonPath writes the path Nette's oracle gave as JSON the way leavesOf
// writes one: an integer key as its digits, a string key quoted.
func neonPath(raw string) string {
	d := json.NewDecoder(bytes.NewReader([]byte(raw)))
	d.UseNumber()
	var parts []any
	if err := d.Decode(&parts); err != nil {
		return "unreadable " + raw
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		if s, ok := p.(string); ok {
			out[i] = strconv.Quote(s)
		} else {
			out[i] = p.(json.Number).String()
		}
	}
	return "[" + strings.Join(out, ",") + "]"
}

// neonDiff is how the reader's tree n differs from Nette's leaves, "" when
// it does not.
func neonDiff(n *node, entries [][]string) string {
	var leaves []neonLeaf
	leavesOf(n, nil, &leaves)
	if n.shape == table && len(n.keys) == 0 && len(entries) == 1 && entries[0][1] == "null" {
		return "" // a file of comments alone: Nette's null, the reader's empty mapping
	}
	if len(leaves) != len(entries) {
		return "the reader made " + strconv.Itoa(len(leaves)) + " leaves, Nette " + strconv.Itoa(len(entries))
	}
	for i, e := range entries {
		l := leaves[i]
		if p := neonPath(e[0]); p != l.path {
			return "leaf " + strconv.Itoa(i) + " is at " + l.path + ", Nette's at " + p
		}
		if !sameLeaf(l.n, e[1], e[2]) {
			return "at " + l.path + " the reader has " + strconv.Quote(l.n.text) + leafMark(l.n) + ", Nette " + e[1] + " " + strconv.Quote(e[2])
		}
	}
	return ""
}

// sameLeaf reports whether the reader's leaf n agrees with Nette's value of
// kind and text.
func sameLeaf(n *node, kind, text string) bool {
	switch {
	case n.shape != scalar:
		return kind == "empty"
	case n.null:
		return kind == "null"
	case n.computed:
		return kind != "empty"
	}
	return (kind == "string" || kind == "int" || kind == "bool") && text == n.text
}

func leafMark(n *node) string {
	switch {
	case n.null:
		return " (null)"
	case n.computed:
		return " (computed)"
	}
	return ""
}
