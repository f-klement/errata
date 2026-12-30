package toolconfig

import (
	"strings"
	"testing"
)

// The TOML reader builds the tree TOML 1.0 gives, marks what Python's or
// Rust's readers print otherwise, and refuses what TOML refuses at the
// line that does it.
func TestTOMLReadsAndRefuses(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a = 1.5\nb = inf\nc = -nan\nd = 1e3\n", ".a=1.5!@1 .b=inf!@2 .c=-nan!@3 .d=1e3!@4"},
		{"a = 1979-05-27\nb = 1979-05-27t07:32:00z\nc = 1979-05-27 07:32:00\nd = 07:32:00\n", ".a=1979-05-27!@1 .b=1979-05-27t07:32:00z!@2 .c=1979-05-27 07:32:00!@3 .d=07:32:00!@4"},
		{"[[a]]\nx = 1\n[[a]]\nx = 2\n[a.b]\ny = 3\n", ".a[0].x=1@2 .a[1].b.y=3@6 .a[1].x=2@4"},
		{"[a.b]\nx = 1\n[a]\ny = 2\n", ".a.b.x=1@2 .a.y=2@4"},
		{"a = [{x = 1}, {x = 2}]\nb = {c = \"d\"}\n", ".a[0].x=1@1 .a[1].x=2@1 .b.c=d@2"},
		{"\"a.b\" = 1\n['c'.\"d\"]\ne = 0x1F\n", ".a.b=1@1 .c.d.e=0x1F!@3"},
	} {
		n, err := parseTOML([]byte(c.in))
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got := flatText(n); got != c.want {
			t.Errorf("%q:\ngot  %s\nwant %s", c.in, got, c.want)
		}
	}
	for _, c := range []struct{ in, want string }{
		{"a = 1e400\n", "line 1:"},
		{"a = 2024-13-01\n", "line 1:"},
		{"a = 99999999999999999999\n", "line 1:"},
		{"[a]\n[a]\n", `line 2: "a" is already defined, as a table`},
		{"a = 1\n[a]\n", `line 2: "a" is already defined, as a value`},
		{"a.b = 1\n[a]\n", `line 2: "a" is already defined, as a table by a dotted key`},
		{"[a]\n[[a]]\n", `line 2: "a" is already defined, as a table`},
		{"[[a]]\n[a]\n", `line 2: "a" is already defined, as an array of tables`},
		{"x = 1\n\ny = \n", "line 3:"},
		{"a = 1\na = 2\n", "line 2:"},
	} {
		_, err := parseTOML([]byte(c.in))
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %s", c.in, err, c.want)
		}
	}
}
