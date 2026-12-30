package toolconfig

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: 3}

// specOf is the spec of tool and key in dir as a config writes it.
func specOf(tool, key, dir string) string {
	m := map[string]string{"tool": tool, "key": key}
	if dir != "" {
		m["dir"] = dir
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// cells are the values of an extract reply, each as file:line=text with
// ! after a value not literal, or the reply's error or no_value as error:
// and no value:.
func cells(r wire.ExtractReply) string {
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "no value: " + *r.NoValue
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += "!"
		}
		out = append(out, c)
	}
	return strings.Join(out, " ")
}

// files turns path, data pairs into the files of a request, in order.
func files(pairs ...string) []wire.File {
	var out []wire.File
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, accepttest.File(pairs[i], pairs[i+1]))
	}
	return out
}

// got is the cells of an extract of tool and key in dir over files.
func got(t *testing.T, tool, key, dir string, fs ...wire.File) string {
	t.Helper()
	return cells(ext.Extract(t, specOf(tool, key, dir), fs...))
}

// want fails the test unless got starts with want: a whole value list, or
// the start of a message.
func want(t *testing.T, name, got, want string) {
	t.Helper()
	if !strings.HasPrefix(got, want) {
		t.Errorf("%s:\ngot  %s\nwant %s", name, got, want)
	}
}

// The description searches the names each tool tries, in its order, from
// dir, upward for the tools that walk. Planted break: phpstan with walk
// on, which would read a parent's phpstan.neon PHPStan never opens.
func TestDescriptionSearchesTheToolsNames(t *testing.T) {
	for _, c := range []struct{ tool, want string }{
		{"golangci-lint", `[{"dir":"a/b","names":[".golangci.json",".golangci.toml",".golangci.yaml",".golangci.yml"],"up":true}]`},
		{"rustfmt", `[{"dir":"a/b","names":[".rustfmt.toml","rustfmt.toml"],"up":true}]`},
		{"clippy", `[{"dir":"a/b","names":[".clippy.toml","clippy.toml"],"up":true}]`},
		{"cargo", `[{"dir":"a/b","names":[".cargo/config",".cargo/config.toml"],"up":true}]`},
		{"rubocop", `[{"dir":"a/b","names":[".rubocop.yml","Gemfile","gems.rb",".config/.rubocop.yml",".config/rubocop/config.yml"],"up":true}]`},
		{"phpstan", `[{"dir":"a/b","names":["phpstan.neon","phpstan.neon.dist","phpstan.dist.neon"]}]`},
		{"phpunit", `[{"dir":"a/b","names":["phpunit.xml","phpunit.dist.xml","phpunit.xml.dist"]}]`},
	} {
		b := ext.Build(t, specOf(c.tool, "x.y", "a/b/"))
		if b.Error != nil {
			t.Fatalf("%s: %s", c.tool, *b.Error)
		}
		out, _ := json.Marshal(b.Description.Searches)
		if string(out) != c.want || !b.Description.NotLiteral {
			t.Errorf("%s: got %s, want %s", c.tool, out, c.want)
		}
	}
}

// A spec the kind cannot read is refused, naming what to write.
func TestSpecRefusals(t *testing.T) {
	for _, c := range []struct{ spec, want string }{
		{`{"tool":"eslint","key":"a"}`, `tool is "eslint"; write one of golangci-lint, rustfmt, clippy, cargo, rubocop, phpstan, phpunit`},
		{`{"tool":"cargo"}`, "tool and key are required"},
		{`{"tool":"cargo","key":"a..b"}`, `key is "a..b"; write the setting's name`},
		{`{"tool":"cargo","key":"target.'cfg(unix).rustflags"}`, `key is "target.'cfg(unix).rustflags"`},
		{`{"tool":"cargo","key":"a\u0001"}`, `key is "a\x01"`},
		{`{"tool":"cargo","key":"a","dir":"../x"}`, `dir is "../x"; write a directory below the root`},
		{`{"tool":"cargo","key":"a","dir":"/x"}`, `dir is "/x"`},
	} {
		want(t, c.spec, ext.Refusal(t, c.spec), c.want)
	}
}

// rustfmt and Clippy read the nearest file of their names alone, the
// dotted name first, as rustfmt 1.11.0 and Clippy 1.100.1 did in a pod.
// Planted break: resolveNearest going on above a file that leaves the key
// out, which read the parent's tab_spaces.
func TestRustfmtAndClippyReadTheNearestFile(t *testing.T) {
	fs := files("rustfmt.toml", "max_width = 90\ntab_spaces = 2\n", ".rustfmt.toml", "max_width = 80\n", "a/rustfmt.toml", "# x\nmax_width = 60\n")
	want(t, "both in one directory", got(t, "rustfmt", "max_width", "", fs...), ".rustfmt.toml:1=80")
	want(t, "nearest", got(t, "rustfmt", "max_width", "a", fs...), "a/rustfmt.toml:2=60")
	want(t, "the nearest file alone", got(t, "rustfmt", "tab_spaces", "a", fs...), "no value: a/rustfmt.toml, which rustfmt reads, does not set tab_spaces")
	want(t, "walk", got(t, "rustfmt", "max_width", "b/c", files("rustfmt.toml", "max_width = 70\n")...), "rustfmt.toml:1=70")
	want(t, "none", got(t, "rustfmt", "max_width", "b"), "no value: no .rustfmt.toml or rustfmt.toml in b or a directory above it up to the root")
	fs = files("clippy.toml", "too-many-arguments-threshold = 1\n", ".clippy.toml", "too-many-arguments-threshold = 7\n")
	want(t, "clippy", got(t, "clippy", "too-many-arguments-threshold", "", fs...), ".clippy.toml:1=7")
	want(t, "a number not written in plain decimal", got(t, "clippy", "x", "", files("clippy.toml", "x = 0x10\n")...), "clippy.toml:1=0x10!")
	want(t, "a list", got(t, "clippy", "doc-valid-idents", "", files("clippy.toml", "doc-valid-idents = [\"A\",\n\"B\"]\n")...), "clippy.toml:1=A clippy.toml:2=B")
	want(t, "a table", got(t, "rustfmt", "a", "", files("rustfmt.toml", "[a]\nb = 1\n")...), "error: rustfmt.toml: line 1: a is a table")
	want(t, "a file that does not parse", got(t, "rustfmt", "a", "", files("rustfmt.toml", "a = 1\na = 2\n")...), "error: rustfmt.toml: line 2:")
}

// Cargo merges every .cargo/config from the root down, as cargo config get
// showed in a pod (Cargo nightly, -Zunstable-options): the nearer number wins, arrays join the
// farther items first, and .cargo/config beats .cargo/config.toml in one
// directory. Planted breaks: merge with listsReplace, which lost -Ctop;
// the walk in the other order, which took jobs from the root.
func TestCargoMergesTheConfigsUpTheTree(t *testing.T) {
	fs := files(".cargo/config.toml", "[build]\njobs = 2\nrustflags = [\"-Ctop\"]\n[env]\nA = \"top\"\nB = \"top\"\n",
		"mid/.cargo/config.toml", "[build]\njobs = 3\nrustflags = [\"-Cmid\"]\n[env]\nA = \"mid\"\n")
	for _, c := range []struct{ key, dir, want string }{
		{"build.jobs", "", ".cargo/config.toml:2=2"},
		{"build.jobs", "mid/leaf", "mid/.cargo/config.toml:2=3"},
		{"build.rustflags", "mid", ".cargo/config.toml:3=-Ctop mid/.cargo/config.toml:3=-Cmid"},
		{"env.A", "mid", "mid/.cargo/config.toml:5=mid"},
		{"env.B", "mid", ".cargo/config.toml:6=top"},
		{"env.C", "mid", "no value: none of .cargo/config.toml, mid/.cargo/config.toml sets env.C"},
	} {
		want(t, c.key+" in "+c.dir, got(t, "cargo", c.key, c.dir, fs...), c.want)
	}
	both := files("x/.cargo/config", "[build]\njobs = 4\n", "x/.cargo/config.toml", "[build]\njobs = 5\n")
	want(t, "config before config.toml", got(t, "cargo", "build.jobs", "x", both...), "x/.cargo/config:2=4")
	want(t, "a quoted part", got(t, "cargo", "target.'cfg(unix)'.rustflags", "", files(".cargo/config.toml", "[target.'cfg(unix)']\nrustflags = [\"-Cx\"]\n")...), ".cargo/config.toml:2=-Cx")
	want(t, "include", got(t, "cargo", "build.jobs", "", files(".cargo/config.toml", "include = \"other.toml\"\n")...), "error: .cargo/config.toml: line 1: include loads another file")
	want(t, "none", got(t, "cargo", "build.jobs", ""), "no value: no .cargo/config or .cargo/config.toml in the root")
	// Cargo 1.100.1 failed to load the configuration for each of these
	// pairs; a nearer string over a farther number it read as the string.
	for _, c := range []struct{ name, top, mid, key, want string }{
		{"array and string", "[build]\nrustflags = [\"-Ctop\"]\n", "[build]\nrustflags = \"-Cmid\"\n", "build.rustflags",
			"error: m/.cargo/config.toml: line 2: build.rustflags is a value here and an array in .cargo/config.toml, which Cargo fails to merge"},
		{"string and array", "[alias]\nb = \"build --top\"\n", "[alias]\nb = [\"build\", \"--mid\"]\n", "alias.b",
			"error: m/.cargo/config.toml: line 2: alias.b is an array here and a value in .cargo/config.toml"},
		{"table and string", "[env]\nA = \"top\"\n", "env = \"x\"\n", "env.A",
			"error: m/.cargo/config.toml: line 1: env is a value here and a table in .cargo/config.toml"},
		{"number and string", "[build]\njobs = 2\n", "[build]\njobs = \"3\"\n", "build.jobs", "m/.cargo/config.toml:2=3"},
	} {
		want(t, c.name, got(t, "cargo", c.key, "m", files(".cargo/config.toml", c.top, "m/.cargo/config.toml", c.mid)...), c.want)
	}
}

// Cargo 1.101.0 loaded no configuration when a file held a float, a date
// or a time, under any key ("unsupported TOML configuration type
// `datetime`"), and cargo build failed on a rustflags item that is not a
// string; the other keys of such a file it read. Planted breaks:
// cargoUnloadable passing over a table's keys, and cargoStrings taking
// every item.
func TestCargoRefusesWhatCargoDoesNotLoad(t *testing.T) {
	for _, c := range []struct{ name, top, mid, key, want string }{
		{"date", "[x]\nd = 1979-05-27\n[build]\njobs = 2\n", "", "build.jobs",
			"error: .cargo/config.toml: line 2: x.d is a date or time, a TOML type Cargo does not load"},
		{"time below", "[build]\njobs = 2\n", "[x]\nt = 07:32:00\n", "build.jobs", "error: m/.cargo/config.toml: line 2: x.t is a date or time"},
		{"float", "[build]\njobs = 2\n[x]\nf = 1.5\n", "", "build.jobs", "error: .cargo/config.toml: line 4: x.f is a float"},
		{"in a list", "[x]\nl = [\"a\", 1.5]\n", "", "build.jobs", "error: .cargo/config.toml: line 2: x.l[1] is a float"},
		{"in an inline table", "x = { y = { d = 1979-05-27T07:32:00Z } }\n", "", "build.jobs", "error: .cargo/config.toml: line 1: x.y.d is a date or time"},
		{"integer", "[build]\nrustflags = [\"-Ca\", 1]\njobs = 2\n", "", "build.rustflags",
			"error: .cargo/config.toml: line 2: build.rustflags holds an item that is not a string"},
		{"boolean below", "[build]\nrustflags = [\"-Ca\"]\n", "[build]\nrustflags = [true]\n", "build.rustflags", "error: m/.cargo/config.toml: line 2: build.rustflags holds an item"},
		{"other key", "[build]\nrustflags = [\"-Ca\", 1]\njobs = 2\n", "", "build.jobs", ".cargo/config.toml:3=2"},
		{"strings", "[build]\nrustflags = [\"-Ca\", \"1\"]\n", "", "build.rustflags", ".cargo/config.toml:2=-Ca .cargo/config.toml:2=1"},
	} {
		fs := files(".cargo/config.toml", c.top)
		if c.mid != "" {
			fs = append(fs, files("m/.cargo/config.toml", c.mid)...)
		}
		want(t, c.name, got(t, "cargo", c.key, "m", fs...), c.want)
	}
}
