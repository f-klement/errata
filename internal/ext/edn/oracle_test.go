package edn

import (
	"encoding/json"
	"math"
	"math/big"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what clojure.edn
// under Clojure and under babashka read from it (testdata/oracle/oracle.clj).
type oracleCase struct {
	Text string `json:"text"`
	Clj  string `json:"clj"`
	BB   string `json:"bb"`
}

// Every file errata reads, clojure.edn reads too, under Clojure 1.12.8 and
// babashka 1.13.232, as one form, and to the same value: each number of
// its class and value, each string, character, keyword and symbol of its
// characters, each tag of its form, maps and sets of their members, an
// #inst at its millisecond. errata refuses every file either refuses, and
// some they read, which EDN has no such form for. Planted breaks:
// splitNumber passing a leading 0; checkName passing a name that ends
// with a colon; a decimal read as a double; check passing a leap second.
func TestOracleClojureReadsWhatErrataReads(t *testing.T) {
	raw, err := os.ReadFile("testdata/oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	var both, refusedOnly, neither int
	for i, c := range cases {
		f, err := parse([]byte(c.Text), 1<<30)
		switch {
		case err == nil:
			both++
			want := "ok " + encoded(f)
			if c.Clj != want || c.BB != want {
				t.Errorf("case %d, %q: errata reads %q\nclojure  %q\nbabashka %q", i, c.Text, want, c.Clj, c.BB)
			}
		case strings.HasPrefix(c.Clj, "ok "):
			refusedOnly++
		default:
			neither++
		}
	}
	t.Logf("%d cases: %d read alike, %d refused that clojure.edn reads, %d refused by both", len(cases), both, refusedOnly, neither)
	if both < len(cases)/4 || neither < len(cases)/10 {
		t.Errorf("the cases no longer cover both sides: %d read, %d refused by both", both, neither)
	}
}

// encoded is f as oracle.clj encodes the value clojure.edn reads.
func encoded(f *form) string {
	switch f.kind {
	case kindNil, kindBool:
		return f.text
	case kindInt:
		return encodedInt(f.text)
	case kindFloat:
		v, _ := strconv.ParseFloat(f.text, 64)
		return "D" + strconv.FormatInt(int64(math.Float64bits(v)), 10)
	case kindDecimal:
		return encodedDecimal(f.text)
	case kindString:
		return "S" + units(f.text)
	case kindChar:
		r, _ := charValue(f.text)
		return "C" + strconv.FormatInt(int64(r), 16)
	case kindKeyword:
		return "K" + units(f.text[1:])
	case kindSymbol:
		return "Y" + units(f.text)
	case kindInst:
		ms, _ := instMillis(f.text)
		return "I" + strconv.FormatInt(ms, 10)
	case kindUUID:
		return "U" + strings.ToLower(f.text)
	case kindTagged:
		return "T" + units(f.tag) + " " + encoded(f.items[0])
	default:
		return encodedCollection(f)
	}
}

// encodedCollection is a collection f as oracle.clj encodes it: a map's
// entries and a set's members sorted.
func encodedCollection(f *form) string {
	var parts []string
	if f.kind == kindMap {
		for i := 0; i < len(f.items); i += 2 {
			parts = append(parts, encoded(f.items[i])+"="+encoded(f.items[i+1]))
		}
	} else {
		for _, it := range f.items {
			parts = append(parts, encoded(it))
		}
	}
	if f.kind == kindMap || f.kind == kindSet {
		slices.Sort(parts)
	}
	open := map[kind]string{kindVector: "[", kindList: "(", kindMap: "{", kindSet: "#{"}[f.kind]
	return open + strings.Join(parts, " ") + map[kind]string{kindVector: "]", kindList: ")", kindMap: "}", kindSet: "}"}[f.kind]
}

// encodedInt is an integer as Clojure reads it: a Long when it is written
// without N and fits in one, else a BigInt.
func encodedInt(text string) string {
	n := normalInt(text)
	if _, err := strconv.ParseInt(n, 10, 64); err == nil && !strings.HasSuffix(text, "N") {
		return "L" + n
	}
	return "N" + n
}

// encodedDecimal is a decimal as Java's BigDecimal reads it: its unscaled
// value and its scale.
func encodedDecimal(text string) string {
	n, _ := splitNumber(text)
	unscaled, _ := new(big.Int).SetString(n.sign+n.whole+n.frac, 10)
	exp, _ := strconv.Atoi(strings.TrimPrefix(n.exp, "+"))
	return "M" + unscaled.String() + "s" + strconv.Itoa(len(n.frac)-exp)
}

// units is s's UTF-16 units in hexadecimal, joined by dots.
func units(s string) string {
	var parts []string
	for _, u := range utf16.Encode([]rune(s)) {
		parts = append(parts, strconv.FormatInt(int64(u), 16))
	}
	return strings.Join(parts, ".")
}
