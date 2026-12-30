//go:build ignore

// Command gen writes the cases the edn kind's oracle asks clojure.edn
// about, and merges its answers into the file the tests replay. From
// internal/ext/edn/testdata/oracle:
//
//	go run gen.go cases <dir>                       # write <dir>/<n>.edn, one case each
//	clojure -M oracle.clj <dir> >clj.txt            # Clojure 1.12.8 (clojure:temurin-21-tools-deps-1.12.8.1686-bookworm-slim)
//	bb oracle.clj <dir> >bb.txt                     # babashka 1.13.232 (babashka/babashka:1.13.232)
//	go run gen.go merge <dir> clj.txt bb.txt        # write ../oracle.json
//
// The two readers ran in pods, never on a workstation (ci/README.md). The
// cases are seeded, so a run writes the same files. Each case is a file
// drawn from EDN's grammar and from the forms Clojure's reader has beside
// it: every number form, characters, strings with escapes, symbols and
// keywords, discards, tags, sets and maps whose members are often equal,
// and Clojure's reader macros. The answer is every form the file holds,
// encoded by oracle.clj, or that the reader failed.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// tcase is one case and the two readers' answers.
type tcase struct {
	Text string `json:"text"`
	Clj  string `json:"clj"`
	BB   string `json:"bb"`
}

const count = 4000

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) == 5 && os.Args[1] == "merge":
		check(merge(os.Args[2], os.Args[3], os.Args[4]))
	default:
		fmt.Fprintln(os.Stderr, "usage: go run gen.go cases <dir> | merge <dir> <clj answers> <bb answers>")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var r = rand.New(rand.NewSource(303))

func pick(list []string) string { return list[r.Intn(len(list))] }

var numbers = []string{
	"0", "-0", "+0", "42", "-42", "+42", "007", "0x1F", "0X1f", "-0x10", "017", "08", "2r101", "36rZZ", "1/2", "-1/2", "4/2",
	"42N", "-0N", "0N", "+7N", "9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
	"123456789012345678901234567890", "1.5", "-1.5", "+1.5", "1.", "1.e5", ".5", "-.5", "1e3", "1E3", "1e+3", "1e-3", "1.5e10",
	"1.50M", "1M", "1.0M", "-0.0M", "0.00M", "1e5M", "1.5e-3M", "-1.25E+2M", "1e9999999999M", "1.5N", "1N5", "1a", "1_000",
	"-0.0", "0.0", "0.1", "100.0", "1e400", "-1e400", "1e-400", "4.9e-324", "2.2250738585072014E-308", "1.7976931348623157e308",
	"01.5", "00", "1e", "1e+", "1.5.5", "0.5e-0", "12345678901234567890.123456789", "1M5", "1MN",
}

var strs = []string{
	`""`, `"a"`, `"a\"b"`, `"\t\n\r\\"`, `"\b\f"`, `"\u0041"`, `"\u00e9"`, `"\uD83D\uDE00"`, `"\ud83d\ude00"`, `"\uD800"`, `"\uDC00x"`,
	`"\uD83Dx"`, `"\u12"`, `"\u12G4"`, `"\0"`, `"\101"`, `"\q"`, "\"multi\nline\"", "\"crlf\r\nline\"", `"é😀"`, `"\/"`, `"\'"`,
	`"a;b"`, `"#_x"`, `"\u0000"`, "\"tab\there\"", `"a\`, `"open`, `"\u"`, `"\uD83D\u0041"`,
}

var chars = []string{
	`\a`, `\A`, `\(`, `\)`, `\,`, `\\`, `\"`, `\newline`, `\space`, `\tab`, `\return`, `\backspace`, `\formfeed`, `\u0041`,
	`\uD800`, `\u004`, `\u00411`, `\o101`, `\o`, `\ab`, `\é`, `\😀`, `\u`, `\n`, "\\ ", `\1`, `\;`, `\#`, `\:`, `\x#`, `\{`,
}

var keywords = []string{
	":a", ":a/b", ":a.b/c", "::a", ":1", ":a:", ":/", ":a/b/c", ":a::b", ":a:b", ":-a", ":+1", ":-1", ":.5", ":.a", ":é", ":a#b",
	":a'b", ":", ":a/", ":mvn/version", ":paths", ":deps", ":extra-deps", ":a?", ":*", ":<=", ":a/:b", ":a:/b", ":nil", ":true",
}

var symbols = []string{
	"a", "a/b", "org.clojure/clojure", "+", "-", ".", "..", "/", "a/", "/a", "a/b/c", ".a", ".5x", "a:b", "a::b", "a:", "a#b",
	"a'b", "'a", "`a", "~a", "@a", "a|b", "é", "nil/a", "true/false", "*ns*", "<=", "!x", "?x", "$x", "%x", "&x", "a.b", "ab0",
	"a-1", "a+1", "NaN", "Infinity", "-a", "+a", "-.a", "+-", "a/1", "a/-1", "a/.5", "a/+b", "é/ü", "x٣", "nil", "true", "false",
}

var insts = []string{
	`"2020-01-01T00:00:00Z"`, `"2020"`, `"2020-02-30"`, `"2020-02-29"`, `"2019-02-29"`, `"1985-04-12T23:20:50.52Z"`,
	`"1985-04-12T23:20:50.123456789-08:00"`, `"2020-01-01T23:59:60Z"`, `"2020-01-01T23:58:60Z"`, `"2020-12-31T23:59:59+23:59"`,
	`"1500-01-01"`, `"1583-01-01"`, `"2020-01-01T10"`, `"2020-05:00"`, `"2020-01-01T10:00:00.Z"`, `1`, `"x"`, `"2020-13-01"`,
	`"2020-00-10"`, `"2020-01-01T24:00"`, `"2020-01-01T10:60"`, `"2020-01-01+24:00"`, `"9999-12-31T23:59:59.999Z"`,
	`"2020-01-01T00:00:00.0001Z"`, `"2020-01-01T01:00+01:00"`, `"2020-1-01"`, `"20201"`, `"2020-01-01t10"`,
}

var uuids = []string{
	`"f81d4fae-7dec-11d0-a765-00a0c91e6bf6"`, `"F81D4FAE-7DEC-11D0-A765-00A0C91E6BF6"`, `"1-1-1-1-1"`, `"x"`, `1`,
	`"f81d4fae7dec11d0a76500a0c91e6bf6"`, `"f81d4fae-7dec-11d0-a765-00a0c91e6bf"`, `"g81d4fae-7dec-11d0-a765-00a0c91e6bf6"`,
}

var tags = []string{"env", "ig/ref", "shadow/env", "profile", "a.b/c", "or", "ref", "include", "1a", "-a", "é", "x#y", "a:"}

var oddities = []string{
	"##Inf", "##-Inf", "##NaN", "#:a{:b 1}", "#::{:b 1}", "#?(:clj 1)", "#?@(:clj [1])", "^:m [1]", "^{:a 1} [1]", "#^:m [1]",
	"#'a", "#(+ 1)", `#"re"`, "#=(+ 1 2)", "#<x>", "#!x", "#", "#{", "}", "]", ")", "{:a}", "{:a 1 :b}", "[", "(", "#_", "#_ ]",
	"#{1 1}", "{:a 1 :a 2}", "[1 #_ 2]", "#_ #_ 1 2 3", "#env", "#inst", "{#_ :a :b 1}", "#{#_ 1}",
}

// equals are forms clojure.edn may read as equal, drawn for map keys and
// set members.
var equals = []string{
	"1", "1N", "+1", "1.0", "-0.0", "0.0", "0", "-0", "0N", "1M", "1.0M", "1.00M", "10M", "1e1M", "[1 2]", "(1 2)", "[1, 2]",
	"{:a 1 :b 2}", "{:b 2 :a 1}", "#{1 2}", "#{2 1}", `"a"`, "a", ":a", `\a`, "nil", "true", `#inst "2020-01-01"`,
	`#inst "2020-01-01T00:00:00Z"`, `#inst "2020-01-01T00:00:00.0001Z"`, `#inst "2020-01-01T01:00:00+01:00"`,
	`#uuid "f81d4fae-7dec-11d0-a765-00a0c91e6bf6"`, `#uuid "F81D4FAE-7DEC-11D0-A765-00A0C91E6BF6"`, `#env "A"`, `#env  "A"`,
	`#env ["A"]`, "#x 1", "#x 1N", "1e3", "1000.0", `\newline`, `\u000a`, `\space`, `\u0020`, "[]", "()", "{}", "#{}", `"1"`,
	"[\"a\" a]", "[:a]", "(:a)",
}

var seps = []string{" ", " ", " ", ",", "\n", "  ", " ; c\n", "\r\n", "\t", "", ", ", "\f", "\r", " ;c\r", "\u2028"}

func sep() string {
	if r.Intn(4) == 0 {
		return pick(seps)
	}
	return " "
}

func scalar() string {
	switch r.Intn(10) {
	case 0, 1:
		return pick(numbers)
	case 2:
		return pick(strs)
	case 3:
		return pick(chars)
	case 4, 5:
		return pick(keywords)
	case 6:
		return pick(symbols)
	case 7:
		return "#inst" + sep() + pick(insts)
	case 8:
		return "#uuid" + sep() + pick(uuids)
	}
	return pick(equals)
}

func items(n, depth int, from func(int) string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(sep())
		}
		b.WriteString(from(depth))
	}
	return b.String()
}

func eq(int) string { return pick(equals) }

func key(depth int) string {
	if r.Intn(3) == 0 {
		return value(depth + 1)
	}
	return pick(append(keywords[:6:6], `"a"`, "a", ":a", ":b", `"b"`, "b", "1", "1N", "[1]"))
}

func value(depth int) string {
	if depth > 3 || r.Intn(3) > 0 {
		return scalar()
	}
	n := r.Intn(4)
	switch r.Intn(10) {
	case 0:
		return "[" + sep() + items(n, depth+1, value) + sep() + "]"
	case 1:
		return "(" + items(n, depth+1, value) + ")"
	case 2, 3:
		var b strings.Builder
		b.WriteString("{")
		for i := 0; i < n; i++ {
			b.WriteString(sep() + key(depth) + sep() + value(depth+1))
		}
		return b.String() + "}"
	case 4:
		return "#{" + items(n, depth+1, eq) + "}"
	case 5:
		return "{" + items(2*r.Intn(3), depth+1, eq) + "}"
	case 6:
		return "#" + pick(tags) + sep() + value(depth+1)
	case 7:
		return "#_" + sep() + value(depth+1) + sep() + value(depth+1)
	case 8:
		return pick(oddities)
	}
	return "[" + items(n, depth+1, eq) + "]"
}

func document() string {
	switch r.Intn(20) {
	case 0:
		return value(0) + sep() + value(0)
	case 1:
		return pick([]string{"", " ", "; only a comment\n", "#_ 1", ",,,"})
	case 2:
		return "; deps\n" + value(0) + "\n; end"
	case 3:
		return "\ufeff" + value(0)
	}
	return value(0)
}

func writeCases(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)+".edn"), []byte(document()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func answers(path string) (map[int]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[int]string{}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<24)
	for s.Scan() {
		n, rest, _ := strings.Cut(s.Text(), " ")
		i, err := strconv.Atoi(n)
		if err != nil {
			return nil, fmt.Errorf("%s: %q", path, s.Text())
		}
		out[i] = rest
	}
	return out, s.Err()
}

func merge(dir, cljPath, bbPath string) error {
	clj, err := answers(cljPath)
	if err != nil {
		return err
	}
	bb, err := answers(bbPath)
	if err != nil {
		return err
	}
	var cases []tcase
	for i := 0; i < count; i++ {
		text, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(i)+".edn"))
		if err != nil {
			return err
		}
		c, ok1 := clj[i]
		b, ok2 := bb[i]
		if !ok1 || !ok2 {
			return fmt.Errorf("case %d has no answer", i)
		}
		cases = append(cases, tcase{Text: string(text), Clj: c, BB: b})
	}
	out, err := json.MarshalIndent(cases, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile("../oracle.json", append(out, '\n'), 0o644)
}
