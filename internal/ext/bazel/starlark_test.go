package bazel

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Parse gives another plugin the tree of a Starlark file and errata's
// line of a byte, and refuses what the bazel kind's bounds refuse and a
// file buildtools does not parse, naming the file and the line. Planted
// breaks: Parse skipping the bounds; Parse passing a parse error as a
// tree; Parse calling build.ParseDefault without the comment retry.
func TestParseGivesTheTreeAndItsLines(t *testing.T) {
	f := wire.File{Path: "Tiltfile", Data: []byte("# a\r\ndocker_build('a', '.')\n")}
	parsed, line, err := Parse(f, 1<<20)
	if err != nil || len(parsed.Stmt) != 1 {
		t.Fatalf("got %v, %v", parsed, err)
	}
	start, _ := parsed.Stmt[0].Span()
	if got := line(start.Byte); got != 2 {
		t.Errorf("the call's line: got %d, want 2", got)
	}
	for data, msg := range map[string]string{
		"x = (\n":    "Tiltfile:",
		"\xff = 1\n": "Tiltfile is not UTF-8",
	} {
		if _, _, err := Parse(wire.File{Path: "Tiltfile", Data: []byte(data)}, 1<<20); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: got %v, want an error naming %q", data, err, msg)
		}
	}
	// A comment line before an elif, which Starlark reads as nothing.
	if parsed, _, err := Parse(wire.File{Path: "Tiltfile", Data: []byte("if True: a('x')\n# c\nelif False: pass\n")}, 1<<20); err != nil || len(parsed.Stmt) != 1 {
		t.Errorf("a comment before elif: got %v, %v", parsed, err)
	}
	if _, _, err := Parse(wire.File{Path: "Tiltfile", Data: []byte("a(1, 2, 3, 4, 5)\n")}, 16); err == nil || !strings.Contains(err.Error(), "tokens") {
		t.Errorf("past the tokens of max_bytes: got %v", err)
	}
}
