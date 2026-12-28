package dockerbuild

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"unicode"

	"github.com/distribution/reference"
	"github.com/moby/buildkit/frontend/dockerfile/linter"
	"github.com/moby/buildkit/frontend/dockerfile/parser"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A parser directive is a comment of the form # name=value at the top of a
// Dockerfile, before any instruction or other comment. BuildKit reads each
// directive its own way, and the kind reads each as BuildKit does, through
// BuildKit's own functions:
//
//   - syntax, the frontend image, with DetectSyntax (the dockerfile
//     builder's first step): past a #! line, then in # comments, then in
//     // comments, then as a key of a JSON object that is the whole file;
//     of its value the builder takes the first word, DetectSyntax's first
//     result, as the image (forwardGateway in the dockerfile builder), and
//     hands the whole value to that image as its command line;
//   - check, the build checks, with ParseDirective, which reads # comments
//     past a #! line, and of whose value the dockerfile frontend reads only
//     the first word (newRuleLinter in dockerfile2llb), which it hands to
//     the linter's ParseLintOptions;
//   - escape, with the DirectiveParser that Parse runs over each line as
//     Parse splits them, each with its blanks before it trimmed, and no #!
//     line skipped, so a #! line ends the directives there.
//
// A Containerfile is a Dockerfile under another name, which BuildKit reads
// alike, so the kind reads any file the entry names.

// directive is one directive the kind read: its name, its value as
// BuildKit reads it, and the line of BuildKit's count it stands on, 0 for
// a JSON file, which BuildKit places at no line; and why BuildKit refuses
// the value, "" when it takes it.
type directive struct {
	name, value string
	line        int
	refused     string
}

// readDirectives is the directives s names in f, in the order syntax,
// escape, check, each at its line as errata counts lines. A Dockerfile in
// which BuildKit's parser refuses a directive, as it refuses one written
// twice or an escape other than \ and `, is an error naming the line.
func (s spec) readDirectives(f wire.File, room int) ([]wire.Value, error) {
	starts := lineend.Starts(f.Data)
	found, bad := directivesOf(f.Data)
	if bad != nil {
		return nil, fmt.Errorf("%s:%d: %s", f.Path, errataLine(f.Data, starts, bad.line), bad.value)
	}
	values := []wire.Value{}
	for _, d := range found {
		if s.name != "*" && s.name != d.name {
			continue
		}
		if d.refused != "" {
			return nil, fmt.Errorf("%s:%d: %s", f.Path, errataLine(f.Data, starts, d.line), d.refused)
		}
		if len(values) == room {
			return nil, fmt.Errorf("%s: the files hold more than %d values, the limit", f.Path, wire.MaxValues)
		}
		text, key := d.value, d.name
		v := wire.Value{Text: &text, File: f.Path, Line: errataLine(f.Data, starts, d.line), Key: &key}
		if s.fans() {
			cond := "directive." + d.name
			v.Condition = &cond
		}
		values = append(values, v)
	}
	return values, nil
}

// directivesOf is the directives data sets, each read as BuildKit reads
// it, or the line Parse refuses and why, as a directive's line and value.
func directivesOf(data []byte) ([]directive, *directive) {
	var out []directive
	if ref, _, loc, ok := parser.DetectSyntax(data); ok {
		out = append(out, syntaxOf(ref, firstLine(loc)))
	}
	escape, bad := escapeOf(data)
	if bad != nil {
		return nil, bad
	}
	if escape != nil {
		out = append(out, *escape)
	}
	if value, _, loc, ok := parser.ParseDirective("check", data); ok {
		out = append(out, checkOf(value, firstLine(loc)))
	}
	return out, nil
}

// syntaxOf is the syntax directive whose image is ref, at line, and
// whether BuildKit takes it: the builder parses the image with
// distribution/reference's ParseNormalizedNamed (NamedContext, then the
// gateway), and a build whose image it refuses fails, unless the build
// sets the frontend another way.
func syntaxOf(ref string, line int) directive {
	d := directive{name: "syntax", value: ref, line: line}
	if _, err := reference.ParseNormalizedNamed(ref); err != nil {
		d.refused = fmt.Sprintf("BuildKit refuses the syntax directive %s: %v", strconv.Quote(ref), err)
	}
	return d
}

// checkOf is the check directive whose first word is value, at line, and
// whether BuildKit's linter takes it: a build of a Dockerfile whose check
// it refuses fails, unless the build sets the checks another way.
func checkOf(value string, line int) directive {
	d := directive{name: "check", value: value, line: line}
	if _, err := linter.ParseLintOptions(value); err != nil {
		d.refused = fmt.Sprintf("BuildKit refuses the check directive %s: %v", strconv.Quote(value), err)
	}
	return d
}

// firstLine is the line loc starts on, 0 for none.
func firstLine(loc []parser.Range) int {
	if len(loc) == 0 {
		return 0
	}
	return loc[0].Start.Line
}

// escapeOf is the escape directive as Parse reads it, nil for none: each
// line at \n, the first without a byte order mark, without its line end
// and its leading blanks, handed to BuildKit's DirectiveParser, which
// reads none once it has read a line that is no directive. The second
// result is a line Parse refuses, with why: a directive written twice, or
// an escape Parse does not take.
func escapeOf(data []byte) (*directive, *directive) {
	var p parser.DirectiveParser
	var escape *directive
	for n, line := range lines(data) {
		if n == 0 {
			line = bytes.TrimPrefix(line, []byte("\uFEFF"))
		}
		d, err := p.ParseLine(bytes.TrimLeftFunc(bytes.TrimRight(line, "\r\n"), unicode.IsSpace))
		switch {
		case err != nil:
			return nil, &directive{value: err.Error(), line: n + 1}
		case d == nil || d.Name != "escape":
		case d.Value != "`" && d.Value != `\`:
			return nil, &directive{value: fmt.Sprintf("invalid escape token '%s' does not match ` or \\", d.Value), line: n + 1}
		default:
			escape = &directive{name: "escape", value: d.Value, line: n + 1}
		}
	}
	return escape, nil
}

// lines is data split after each \n, as BuildKit's scanner splits it, each
// with its line end.
func lines(data []byte) [][]byte {
	if len(data) == 0 {
		return nil
	}
	out := bytes.SplitAfter(data, []byte("\n"))
	if len(out[len(out)-1]) == 0 {
		out = out[:len(out)-1]
	}
	return out
}

// errataLine is the line errata counts for BuildKit's line n of data, a
// count of \n alone from 1, whose start may hold a lone \r before it:
// line 0, a JSON file's, is the file's first line.
func errataLine(data []byte, starts []int, n int) int {
	off := 0
	for i := 1; i < n; i++ {
		j := bytes.IndexByte(data[off:], '\n')
		if j < 0 {
			break
		}
		off += j + 1
	}
	line, _ := slices.BinarySearch(starts, off+1)
	return max(line, 1)
}
