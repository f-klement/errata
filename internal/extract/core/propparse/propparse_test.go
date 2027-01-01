package propparse

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// pairs is what Parse visits in data, each pair as key=value@line, with
// ^ after a key and a value that hold a byte above 0x7F, or the error.
func pairs(data string, o Options) string {
	var out []string
	err := Parse([]byte(data), o, func(p *Pair) error {
		s := fmt.Sprintf("%s=%s@%d", p.Key, p.Value, p.Line)
		if p.KeyHigh {
			s += "^k"
		}
		if p.ValueHigh {
			s += "^v"
		}
		out = append(out, s)
		return nil
	})
	if err != nil {
		out = append(out, "error "+err.Error())
	}
	return strings.Join(out, " ")
}

// The examples of Properties.load's Javadoc, and each rule of its
// LineReader: comments, joined lines, separators, escapes, and the three
// line ends errata counts lines by. The planted breaks: a comment line
// joined to the next, a lone \r not counted as a line end, and a key that
// ends at an escaped separator.
func TestParse(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{"Truth = Beauty\n  Truth:Beauty\nTruth                    :Beauty\n",
			"Truth=Beauty@1 Truth=Beauty@2 Truth=Beauty@3"},
		{"fruits                           apple, banana, pear, \\\n                                  cantaloupe, watermelon, \\\n                                  kiwi, mango\n",
			"fruits=apple, banana, pear, cantaloupe, watermelon, kiwi, mango@1"},
		{"cheeses\n", "cheeses=@1"},
		{"# a \\\nb=1\n! c\n  #d=2\n", "b=1@2"},
		{"a=1\rb=2\r\nc=3", "a=1@1 b=2@2 c=3@3"},
		{"\\:\\= = x\n", ":==x@1"},
		{"k\\ ey  =  v \\t\\n\n", "k ey=v \t\n@1"},
		{"k=\\r\\f\\q\n", "k=\r\fq@1"},
		{"a=x\\\n", "a=x@1"},
		{"a=x\\\\\n", "a=x\\@1"},
		{"a=\\\n\n\nb=1", "a=@1 b=1@4"},
		{"a=\\\r\n  b\n", "a=b@1"},
		{"\n\n  \f\t\n x = 1", "x=1@4"},
		{"\\\n#c\n", ""},
		{"=v\n", "=v@1"},
		{"a b c\n", "a=b c@1"},
		{"a=:=\n", "a=:=@1"},
		{"a:=b\n", "a==b@1"},
		{"a \\u0041\\uD83D\\uDE00\n", "a=A\U0001F600@1"},
		{"a=\\u12\n", `error line 1: the value: a \u is not followed by four hex digits, which Properties.load refuses`},
		{"\\uZZZZ=1\n", `error line 1: the key: a \u is not followed by four hex digits, which Properties.load refuses`},
		{"a=\\uD83D\n", `error line 1: the value: a \uD83D escape is half a surrogate pair, a character Java keeps and UTF-8 cannot hold`},
	} {
		if got := pairs(c.data, Options{}); got != c.want {
			t.Errorf("%q: %s, want %s", c.data, got, c.want)
		}
	}
}

// A byte above 0x7F is kept and marked where it stands, or read as the
// character of its value under Latin1. The planted breaks: the marks
// swapped, and Latin1 keeping the byte.
func TestParseHighBytes(t *testing.T) {
	for _, c := range []struct {
		data   string
		latin1 bool
		want   string
	}{
		{"caf\xe9=1\n", false, "caf\xe9=1@1^k"},
		{"a=caf\xe9\n", false, "a=caf\xe9@1^v"},
		{"\xe9 \xe9\n", false, "\xe9=\xe9@1^k^v"},
		{"a=caf\xe9\n", true, "a=café@1^v"},
		{"a=\\\n \xe9x\xe9\n", true, "a=éxé@1^v"},
		{"a=1\n", true, "a=1@1"},
	} {
		if got := pairs(c.data, Options{Latin1: c.latin1}); got != c.want {
			t.Errorf("%q latin1 %v: %s, want %s", c.data, c.latin1, got, c.want)
		}
	}
}

// meter is a Budget that records what it is charged, and refuses past its
// limit.
type meter struct {
	spent, limit int
}

var errSpent = errors.New("spent")

func (m *meter) Charge(n int) error {
	if m.spent += n; m.spent > m.limit {
		return errSpent
	}
	return nil
}

// A read is charged each byte and LineWork for each line end, the comment
// and blank lines among them, and stops at the budget's error. The planted
// breaks: the lines before a pair not charged, and the budget's error
// dropped.
func TestParseCharges(t *testing.T) {
	data := "# c\n\na=1\nb=2\n"
	m := &meter{limit: 1 << 30}
	if err := Parse([]byte(data), Options{Budget: m, LineWork: 100}, func(*Pair) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if want := len(data) + 4*100; m.spent != want {
		t.Errorf("charged %d, want %d", m.spent, want)
	}
	for limit := 0; limit < len(data)+400; limit += 50 {
		m := &meter{limit: limit}
		visits := 0
		err := Parse([]byte(data), Options{Budget: m, LineWork: 100}, func(*Pair) error { visits++; return nil })
		if !errors.Is(err, errSpent) {
			t.Errorf("a budget of %d: %v, want it spent", limit, err)
		}
		// The lines up to a pair, its own among them, are charged before
		// it is visited: 3 line ends and 9 bytes through a=1, 309 in
		// all, and 4 more bytes and a line end through b=2, 413.
		want := 0
		if limit >= 309 {
			want++
		}
		if limit >= 413 {
			want++
		}
		if visits != want {
			t.Errorf("a budget of %d visited %d pairs, want %d", limit, visits, want)
		}
	}
	stop := errors.New("stop")
	if err := Parse([]byte("a=1\nb=2\n"), Options{}, func(*Pair) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("Parse returned %v, want visit's error", err)
	}
}

// A read past a line of bytes above 0x7F, each two bytes under Latin1,
// grows its buffer once for the line and not once for each byte.
func TestParseGrowsALineOnce(t *testing.T) {
	data := []byte("a=" + strings.Repeat("\xe9", 1<<12))
	allocs := testing.AllocsPerRun(5, func() {
		_ = Parse(data, Options{Latin1: true}, func(*Pair) error { return nil })
	})
	if allocs > 4 {
		t.Errorf("%v allocations, want at most 4", allocs)
	}
}

// A \u escape reads hex digits in either case, and the surrogates of a
// pair at both ends of their ranges. A low surrogate before a second one
// pairs with nothing, nor does a high one at the end, and each is refused.
func TestUnescapeEdges(t *testing.T) {
	for in, want := range map[string]string{
		`\uafAF`:       "\uafaf",
		`\u0f0F`:       "\u0f0f",
		`\uD83D\uDE00`: "\U0001F600",
		`\uD800\uDC00`: "\U00010000",
		`\uDBFF\uDFFF`: "\U0010FFFF",
	} {
		got, err := unescape(nil, []byte(in))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v, want %q", in, got, err, want)
		}
	}
	for in, escape := range map[string]string{`\uDC00\uDC00`: `\uDC00`, `x\uD83D`: `\uD83D`, `\uDFFF`: `\uDFFF`, `\uD83D\uE000`: `\uD83D`, `\uD83D\uDBFF`: `\uD83D`} {
		want := "a " + escape + " escape is half a surrogate pair, a character Java keeps and UTF-8 cannot hold"
		if _, err := unescape(nil, []byte(in)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
}
