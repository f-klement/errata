package rustframework

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Each framework is compared with its own loader through a corpus of
// generated trees and what the loader made of each (extracttest.OracleCase):
// Rocket's Config::figment(), tauri-utils' read_from for each platform, and
// `trunk config show`. None of them is in the CI image, so the oracle is a
// Rust program of its own in testdata/oracle, which pins each loader, and
// the corpora are committed. TestRegenerateOracleCorpora writes them again,
// in a pod with Rust's image and trunk's release on the PATH:
//
//	(cd testdata/oracle && cargo build --release)
//	ERRATA_RUSTFW_ORACLE=$PWD/testdata/oracle/target/release/rust-framework-oracle \
//	go test ./internal/ext/rust-framework -run TestRegenerateOracleCorpora

// corpus is one framework's corpus: its seed and its generator.
type corpus struct {
	name string
	seed uint64
	gen  func(*rand.Rand) string
}

var corpora = []corpus{
	{"rocket", 81, genRocket},
	{"tauri", 82, genTauri},
	{"trunk", 83, genTrunk},
}

func (c corpus) path() string { return "testdata/oracle/" + c.name + ".json" }

func (c corpus) inputs() []string { return extracttest.GenerateCorpus(c.seed, c.gen) }

// oraclePin is the releases the corpora came from, which the oracle pins.
const oraclePin = "rocket 0.5.4, figment 0.10.19, tauri-utils 2.11.1, trunk 0.22.3"

// TestOraclePinsTheReleases holds the oracle's pins to the releases its
// corpora came from. CI never runs the oracle, so a bump of a pin alone
// would pass every other test. Planted break: the oracle's rocket pin
// moved to =0.5.5.
func TestOraclePinsTheReleases(t *testing.T) {
	for file, wants := range map[string][]string{
		"testdata/oracle/Cargo.toml":  {`rocket = { version = "=0.5.4"`, `tauri-utils = { version = "=2.11.1"`, `figment = "=0.10.19"`},
		"testdata/oracle/src/main.rs": {`const PIN: &str = "` + oraclePin + `"`},
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s does not hold %q: write the corpora again (oracle_test.go) and move the releases", file, want)
			}
		}
	}
}

// TestRegenerateOracleCorpora writes the corpora again from the oracle.
func TestRegenerateOracleCorpora(t *testing.T) {
	oracle := os.Getenv("ERRATA_RUSTFW_ORACLE")
	if oracle == "" {
		t.Skip("set ERRATA_RUSTFW_ORACLE to the built oracle to write the corpora again")
	}
	for _, c := range corpora {
		extracttest.WriteCorpus(t, c.path(), c.inputs(), oracle, c.name)
	}
}

// oracleCase is one generated tree: its files by path, the directory the
// framework runs in, Rocket's profile, and the keys read.
type oracleCase struct {
	Files   map[string]string `json:"files"`
	Dir     string            `json:"dir"`
	Profile string            `json:"profile,omitempty"`
	Keys    []string          `json:"keys"`
}

func (c oracleCase) String() string {
	b, _ := json.Marshal(c)
	return string(b)
}

func (c oracleCase) wireFiles() []wire.File {
	names := make([]string, 0, len(c.Files))
	for n := range c.Files {
		names = append(names, n)
	}
	slices.Sort(names)
	out := make([]wire.File, len(names))
	for i, n := range names {
		out[i] = accepttest.File(n, c.Files[n])
	}
	return out
}

// direct is the reply to an extract of spec over files, read in the
// test's process without the protocol's round trip, which a corpus of tens
// of thousands of reads cannot afford; the unit tests send the protocol's.
func direct(t *testing.T, spec string, files []wire.File) wire.ExtractReply {
	t.Helper()
	s, err := parseSpec(json.RawMessage(spec))
	if err != nil {
		t.Fatal(err)
	}
	return extract(s, wire.ExtractRequest{Files: files, MaxBytes: 1 << 20})
}

func pick[T any](r *rand.Rand, from []T) T { return from[r.IntN(len(from))] }

// tally counts the outcomes of a corpus's comparison.
type tally struct{ compared, unset, notLiteral, refused, own int }

func (n tally) String() string {
	return strconv.Itoa(n.compared) + " values compared, " + strconv.Itoa(n.unset) + " unset, " + strconv.Itoa(n.notLiteral) +
		" not literal, " + strconv.Itoa(n.refused) + " refusals, " + strconv.Itoa(n.own) + " of the plugin's own"
}

// readCorpus is a corpus's cases with their trees.
func readCorpus(t *testing.T, c corpus) ([]extracttest.OracleCase, []oracleCase) {
	t.Helper()
	cases := extracttest.ReadCorpus(t, c.path(), c.inputs())
	trees := make([]oracleCase, len(cases))
	for i, oc := range cases {
		if err := json.Unmarshal(oc.File(), &trees[i]); err != nil {
			t.Fatal(err)
		}
	}
	return cases, trees
}

// agrees reports whether the plugin's reply holds the value the loader
// read, as JSON: a table is refused as one, a list is its scalars, and a
// scalar is its text, a number compared as a number. A value marked not
// literal agrees with any.
func agrees(want string, got wire.ExtractReply) (ok, notLiteral bool) {
	var v any
	d := json.NewDecoder(strings.NewReader(want))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return false, false
	}
	if got.Error != nil {
		return refusedAsShape(v, *got.Error), false
	}
	if got.NoValue != nil {
		return false, false
	}
	items := []any{v}
	if l, isList := v.([]any); isList {
		items = l
	}
	if len(items) != len(got.Values) {
		return false, false
	}
	for i, item := range items {
		g := got.Values[i]
		if g.NotLiteral {
			notLiteral = true
			continue
		}
		if !scalarAgrees(item, *g.Text) {
			return false, false
		}
	}
	return true, notLiteral
}

// refusedAsShape reports whether msg is the plugin's refusal of a value of
// v's shape: a table, or a list that holds a table or a list.
func refusedAsShape(v any, msg string) bool {
	switch v := v.(type) {
	case map[string]any:
		return strings.Contains(msg, "selects a table")
	case []any:
		return slices.ContainsFunc(v, func(i any) bool {
			_, m := i.(map[string]any)
			_, l := i.([]any)
			return m || l
		}) && strings.Contains(msg, "holds a table or a list")
	}
	return false
}

// scalarAgrees reports whether the text the plugin read is the scalar v.
func scalarAgrees(v any, text string) bool {
	switch v := v.(type) {
	case string:
		return v == text
	case bool:
		return strconv.FormatBool(v) == text
	case nil:
		return text == "null"
	case json.Number:
		return numberAgrees(string(v), text)
	}
	return false
}

// numberAgrees reports whether a number the file wrote as text is n: an
// integer in any base TOML and JSON5 write, with _ between digits, or a
// float.
func numberAgrees(n, text string) bool {
	t := strings.TrimPrefix(text, "+")
	if strings.HasPrefix(t, "-0x") || strings.HasPrefix(t, "-0X") {
		if i, err := strconv.ParseInt("-"+t[1:], 0, 64); err == nil {
			return strconv.FormatInt(i, 10) == n
		}
	}
	if i, err := strconv.ParseInt(t, 0, 64); err == nil {
		return strconv.FormatInt(i, 10) == n
	}
	want, err1 := strconv.ParseFloat(n, 64)
	got, err2 := strconv.ParseFloat(strings.ReplaceAll(t, "_", ""), 64)
	if err1 != nil || err2 != nil {
		return false
	}
	return got == want || math.Abs(got-want) <= 1e-12*math.Abs(want)
}
