package truenas

import (
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
)

// queryGen draws the filters and options of a query entry, as JSON text,
// from the pieces the fuzz targets' seeds and the middleware's validators
// are made of: comparisons with each operator, with C and without, ORs
// nested past the middleware's depth, a branch of one filter or a list of
// them, the forms of a filter the middleware takes that the load does not,
// timestamps beside a .$date in every ISO 8601 form fromisoformat reads
// and broken by a character, ejson's tagged objects in a comparison's
// value, and each option with values of every JSON type around its
// bounds. The differential test runs what it draws through
// the middleware's validators and the load (differential_test.go), and
// FuzzQueryParams starts from a few of its draws.
//
// Each draw is clean or noisy, by a coin: a clean draw writes the forms
// the middleware takes, so that their bounds are reached, and a noisy one
// writes the others too, among which one piece mostly decides the draw.
type queryGen struct {
	r     *rand.Rand
	noisy bool
}

// newQueryGen is a generator whose draws seed fixes.
func newQueryGen(seed uint64) *queryGen {
	return &queryGen{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

// bad is true with probability p in a noisy draw, and never in a clean
// one.
func (g *queryGen) bad(p float64) bool { return g.noisy && g.chance(p) }

// pick is one of xs.
func (g *queryGen) pick(xs ...string) string { return xs[g.r.IntN(len(xs))] }

// chance is true with probability p.
func (g *queryGen) chance(p float64) bool { return g.r.Float64() < p }

// quote is s as a JSON string.
func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// list is the JSON list of n draws of item.
func (g *queryGen) list(n int, item func() string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = item()
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// filters is a filters member, or "" to leave it out. It starts a draw,
// which the coin makes clean or noisy.
func (g *queryGen) filters() string {
	g.noisy = g.chance(0.5)
	switch {
	case g.chance(0.08):
		return ""
	case g.bad(0.08):
		return g.pick(`{}`, `"x"`, `null`, `1`, `{"var":"a"}`)
	}
	return g.list(g.r.IntN(3), func() string { return g.filter(0) })
}

// filter is one member of a filter list, depth ORs deep.
func (g *queryGen) filter(depth int) string {
	switch n := g.r.IntN(20); {
	case n < 10 || depth > 4:
		return g.comparison()
	case n < 16 || !g.noisy:
		return `["OR",` + g.orOperand(depth) + `]`
	}
	return g.pick(`[]`, `["var"]`, `["OR"]`, `["AND",[["var","=","a"]]]`, `["var","=","a","b"]`,
		`"a=b"`, `"a~b"`, `"aC="`, `"ab"`, `"abc"`, `"OR"`, `5`, `null`, `{"a=b":1}`, `{"OR":1,"b":2}`)
}

// orOperand is what follows an OR: mostly a list of branches, each one
// filter or a list of them.
func (g *queryGen) orOperand(depth int) string {
	if g.bad(0.15) {
		return g.pick(`[]`, `"a=b"`, `{"a=b":1}`, `{"abc":1}`, `null`, `1`, `["a=b"]`, `[[]]`, `[["x=y"]]`)
	}
	return g.list(1+g.r.IntN(3), func() string {
		if g.chance(0.3) {
			return g.list(1+g.r.IntN(2), func() string { return g.filter(depth + 1) })
		}
		return g.filter(depth + 1)
	})
}

// operator is the middle of a comparison.
func (g *queryGen) operator() string {
	if g.bad(0.3) {
		return g.pick(`"C"`, `"CC="`, `"C~"`, `"=="`, `""`, `"AND"`, `"OR"`, `5`, `null`, `["="]`, `"c="`, `"Cin"`)
	}
	op := operators[g.r.IntN(len(operators))]
	if g.chance(0.3) {
		op = "C" + op
	}
	return quote(op)
}

// comparison is [field, operator, value], a third of them with a .$date
// on one side and a timestamp on the other.
func (g *queryGen) comparison() string {
	if g.chance(0.4) {
		op := quote(g.pick(timestampOps...))
		if g.bad(0.2) {
			op = g.operator()
		}
		date := quote(g.pick("t.$date", "created.$date", ".$date", "t.$dates"))
		if g.chance(0.2) {
			return "[" + g.timestamp() + "," + op + "," + date + "]"
		}
		return "[" + date + "," + op + "," + g.timestamp() + "]"
	}
	field := g.pick(`"var"`, `"a.b"`, `"OR"`, `"2024-01-01"`)
	if g.bad(0.4) {
		field = g.pick(`""`, `1`, `null`, `true`, `["x"]`, `{"a":1}`)
	}
	value := g.pick(`1`, `-1`, `1.5`, `"a"`, `null`, `true`, `[]`, `["a",1]`, `{}`, `"x.$date"`, `"2024-01-01"`)
	if g.chance(0.3) {
		value = g.tagged()
	}
	return "[" + field + "," + g.operator() + "," + value + "]"
}

// tagged is a value that holds a tagged object of ejson (ejson.go), alone,
// in a list or in an object.
func (g *queryGen) tagged() string {
	v := g.tag()
	switch g.r.IntN(4) {
	case 0:
		return `["a",` + v + `]`
	case 1:
		return `{"a":` + v + `}`
	}
	return v
}

// either is one of good, or in a noisy draw, with probability p, one of
// bad.
func (g *queryGen) either(p float64, good, bad []string) string {
	if g.bad(p) {
		return g.pick(bad...)
	}
	return g.pick(good...)
}

// tag is a tagged object, each tag with values of its form at and past
// their bounds, and of other forms, or an object with a $ key that is no
// tag.
func (g *queryGen) tag() string {
	switch g.r.IntN(7) {
	case 0:
		return `{"$date":` + g.either(0.6,
			[]string{`0`, `-1`, `-0`, `1700000000000`, `-62135596800000`, `253402300799999`},
			[]string{`-62135596800001`, `253402300800000`, `99999999999999999999`, `1.5`, `1e3`, `1e400`, `"2024"`, `true`, `null`, `[]`}) + `}`
	case 1:
		return `{"$time":` + g.timeOfDay() + `}`
	case 2:
		return `{"$set":` + g.either(0.5,
			[]string{`[]`, `[1,"a",null,true,1.5]`, `["a","a"]`},
			[]string{`[[1]]`, `[{"a":1}]`, `[{"$date":0}]`, `[{"$time":"12:00"}]`, `"ab"`, `1`, `null`, `{"a":1}`}) + `}`
	case 3:
		return `{"$ipv4_interface":` + g.ipv4() + `}`
	case 4:
		return `{"$ipv6_interface":` + g.ipv6() + `}`
	case 5:
		return `{"$type":` + g.either(0.2, []string{`"date"`}, []string{`"time"`, `"Date"`, `1`}) + `,"$value":` + g.dateValue() + `}`
	}
	return g.pick(`{"$date":"x","y":1}`, `{"$type":"date"}`, `{"$dates":1}`, `{"$":1}`,
		`{"$type":"x","$value":{"$date":"x"}}`, `{"a":{"$time":"25:00"}}`)
}

// timeOfDay is the value of a $time: a time as a timestamp's, after a T
// or not, or of another type.
func (g *queryGen) timeOfDay() string {
	if g.bad(0.1) {
		return g.pick(`1200`, `null`, `""`, `"T"`)
	}
	s := g.pick("", "T") + g.clock() + g.zone()
	if g.bad(0.4) {
		s = g.mutate(s)
	}
	return quote(s)
}

// ipv4 is the value of an $ipv4_interface: four octets, and a prefix.
func (g *queryGen) ipv4() string {
	if g.bad(0.1) {
		return g.pick(`5`, `null`, `["1.2.3.4"]`)
	}
	n := 4
	if g.bad(0.1) {
		n = g.pick2(3, 5)
	}
	octets := make([]string, n)
	for i := range octets {
		octets[i] = g.either(0.15, []string{"0", "1", "9", "10", "99", "192", "255"}, []string{"256", "01", "00", "1000", "", "x", " 1"})
	}
	return quote(strings.Join(octets, ".") + g.prefix(32))
}

// ipv6 is the value of an $ipv6_interface: groups of hex digits, with ::
// in place of some or not, and a prefix. A clean draw mostly writes eight
// groups, or at most seven around a ::.
func (g *queryGen) ipv6() string {
	double := g.chance(0.6)
	n := 8
	if double {
		n = g.r.IntN(8)
	}
	if g.chance(0.2) {
		// Around the bound, seven to nine groups, in a clean draw too:
		// a noisy draw's other pieces mostly refuse it first.
		n = 7 + g.r.IntN(3)
	}
	groups := make([]string, n)
	for i := range groups {
		groups[i] = g.either(0.1, []string{"0", "1", "db8", "ffff", "ABCD", "fe80", "0db8"}, []string{"", "12345", "g", "192.0.2.1", "1%eth0"})
	}
	s := strings.Join(groups, ":")
	if double {
		i := g.r.IntN(n + 1)
		s = strings.Join(groups[:i], ":") + "::" + strings.Join(groups[i:], ":")
	}
	if g.bad(0.2) {
		s = g.mutate(s)
	}
	return quote(s + g.prefix(128))
}

// prefix is none, or a prefix length of up to most after a slash, or past
// it.
func (g *queryGen) prefix(most int) string {
	if g.bad(0.2) {
		return g.pick("/", "/x", "/-1", "/0032", "/255.255.255.0", "/"+strconv.Itoa(most+1), "/ 1")
	}
	if g.chance(0.5) {
		return ""
	}
	p := strconv.Itoa(g.r.IntN(most + 1))
	if g.chance(0.2) {
		p = "0" + p
	}
	return "/" + p
}

// dateValue is the value of a {$type: date} object: a year, a month and a
// day between dashes, at and past their bounds.
func (g *queryGen) dateValue() string {
	if g.bad(0.1) {
		return g.pick(`20240101`, `null`, `"2024-01"`, `"2024-01-01-01"`, `"+2024-01-01"`)
	}
	y := g.either(0.3, []string{"2024", "2023", "1", "9999", "0001"}, []string{"0", "10000", "02024", "x"})
	m := g.either(0.3, []string{"1", "01", "2", "12"}, []string{"0", "13", "001", ""})
	d := g.either(0.3, []string{"1", "28", "29", "30", "31"}, []string{"0", "32", "001"})
	return quote(y + "-" + m + "-" + d)
}

// timestamp is a JSON value beside a .$date: mostly a string in one of the
// forms fromisoformat reads, at and past each field's bounds, a fifth of
// them with a character inserted, taken out or changed.
func (g *queryGen) timestamp() string {
	if g.bad(0.08) {
		return g.pick(`20240101`, `null`, `["2024-01-01"]`, `true`)
	}
	s := g.date()
	if g.chance(0.6) {
		sep := g.pick("T", "T", " ")
		if g.bad(0.3) {
			sep = g.pick("x", "5", "-", ":", "")
		}
		s += sep + g.clock() + g.zone()
	}
	if g.bad(0.4) {
		s = g.mutate(s)
	}
	text := quote(s)
	if g.bad(0.04) && len(text) > 3 {
		// A lone surrogate, which only an escape can write.
		i := 1 + g.r.IntN(len(text)-2)
		text = text[:i] + `\ud800` + text[i:]
	}
	return text
}

// date is the date of a timestamp: a calendar date or an ISO week date,
// with dashes or without.
func (g *queryGen) date() string {
	year := g.pick("2024", "2020", "2023", "0001", "9999", strconv.Itoa(1000+g.r.IntN(9000)))
	month := g.pick("01", "02", "12", "13", "00")
	day := g.pick("01", "28", "29", "30", "31", "00")
	week := g.pick("01", "52", "53", "00")
	wd := g.pick("1", "5", "6", "7", "8", "0")
	if g.bad(0.3) {
		year, month, week = g.pick("0000", "202x", "24"), g.pick(month, "1", "x1"), g.pick(week, "54", "1")
	}
	return year + g.pick(
		"-"+month+"-"+day, month+day, "-"+month+day, "-"+month,
		"-W"+week, "W"+week, "-W"+week+"-"+wd, "W"+week+wd, "-W"+week+wd)
}

// clock is a time of day, its fields with colons or run together, a
// fraction of one to nine digits, or one after a third colon.
func (g *queryGen) clock() string {
	hh, mm, ss := g.pick("00", "12", "23"), g.pick("00", "34", "59"), g.pick("00", "56", "59")
	if g.bad(0.3) {
		hh, mm, ss = g.pick(hh, "24", "99"), g.pick(mm, "60"), g.pick(ss, "60")
	}
	colon := g.pick(":", "")
	s := hh
	if g.chance(0.8) {
		s += colon + mm
		if g.chance(0.7) {
			s += colon + ss
			if g.chance(0.4) {
				s += g.pick(".", ",", ":") + strings.Repeat("7", 1+g.r.IntN(9))
			}
		}
	}
	return s
}

// zone is a time zone, or none.
func (g *queryGen) zone() string {
	if g.bad(0.3) {
		return g.pick("+24:00", "-24:00", "Zx", "+", "+1", "+123")
	}
	return g.pick("", "", "Z", "+01", "-01:00", "+0530", "+23:59:59.999999", "+05:99",
		"-00:00:00.5", "+01:00:00", "+0100"+g.pick("", "00", "00.5"))
}

// mutate inserts, removes or changes one character of s.
func (g *queryGen) mutate(s string) string {
	c := g.pick("0", "1", "9", "-", ":", "T", "W", "Z", "+", ".", ",", " ", "x", "\x00", "é")
	i := g.r.IntN(len(s) + 1)
	switch {
	case g.chance(0.4):
		return s[:i] + c + s[i:]
	case i == len(s):
		return s
	case g.chance(0.5):
		return s[:i] + s[i+1:]
	}
	return s[:i] + c + s[i+1:]
}

// optionKeys are the keys an options object draws from: the load's six,
// the middleware's other two, and keys neither takes.
var optionKeys = []string{"select", "order_by", "count", "get", "offset", "limit", "extra", "force_sql_filters", "extend", "prefix", "x", ""}

// options is an options member, or "" to leave it out.
func (g *queryGen) options() string {
	switch {
	case g.chance(0.12):
		return ""
	case g.bad(0.08):
		return g.pick(`[]`, `null`, `"x"`, `1`)
	}
	keys := g.r.Perm(6)[:g.r.IntN(4)]
	if g.noisy {
		keys = g.r.Perm(len(optionKeys))[:g.r.IntN(5)]
	}
	if g.chance(0.3) {
		// get beside limit and offset, the pairs options.py:55-63 decides.
		keys = append(keys[:0], 3, g.pick2(4, 5), g.pick2(5, 2))
	}
	seen := map[string]bool{}
	var parts []string
	for _, k := range keys {
		name := optionKeys[k]
		if seen[name] {
			continue
		}
		seen[name] = true
		parts = append(parts, quote(name)+":"+g.optionValue(name))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// pick2 is a or b.
func (g *queryGen) pick2(a, b int) int {
	if g.chance(0.5) {
		return a
	}
	return b
}

// optionValue is a value for the option name, mostly of its type.
func (g *queryGen) optionValue(name string) string {
	switch name {
	case "select":
		if g.bad(0.15) {
			return g.pick(`"var"`, `{}`, `null`)
		}
		return g.list(g.r.IntN(4), func() string {
			if g.chance(0.35) {
				return g.pick(`["a","b"]`, `["a"]`, `["a",1]`, `["",""]`, `["a","b","c"]`, `[`+g.name()+`,"v"]`, `[]`)
			}
			return g.name()
		})
	case "order_by":
		if g.bad(0.15) {
			return g.pick(`"var"`, `{}`, `null`)
		}
		return g.list(g.r.IntN(4), g.name)
	case "count", "get", "force_sql_filters":
		if g.bad(0.4) {
			return g.pick(`1`, `0`, `"true"`, `null`)
		}
		return g.pick(`true`, `false`)
	case "offset", "limit":
		if g.bad(0.4) {
			return g.pick(`-1`, `9007199254740993`, `99999999999999999999`, `1.0`, `1.5`, `1e2`, `"5"`, `true`, `null`)
		}
		return g.pick(`0`, `1`, `2`, `-0`, `10000`, `10001`, `9007199254740992`)
	case "extra":
		return g.pick(`{}`, `{"a":1}`, `[]`, `null`)
	}
	return g.pick(`"x"`, `1`, `{}`, `null`)
}

// name is a selected or ordered name: a field, an empty one, one of
// another type, one with a lone surrogate, U+FFFD or a surrogate pair,
// or one at or past the bound of 1024 characters.
func (g *queryGen) name() string {
	if g.bad(0.3) {
		return g.pick(`""`, `1`, `null`, `"a\ud800"`, `"\udfff"`, `"a\ufffd"`, `"\ud83d\ude00"`)
	}
	return g.pick(`"var"`, `"-var"`, `"nulls_first:-a"`,
		quote(strings.Repeat("x", maxName)), quote(strings.Repeat("x", maxName+1)),
		quote(strings.Repeat("é", maxName)), quote(strings.Repeat("é", maxName+1)))
}
