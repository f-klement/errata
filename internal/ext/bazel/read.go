package bazel

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bazel-contrib/buildtools/v10/build"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// found is what one file gave a read: its values and the bytes of their
// text, the calls that matched the spec, and the files a MODULE.bazel
// includes, each by its path from the root, or by its label when it names
// another repository.
type found struct {
	values   []wire.Value
	text     int64
	calls    int
	includes []include
}

// include is a file a MODULE.bazel includes: the MODULE.bazel's path, and
// the included file's path from the root, or its label when it names
// another repository.
type include struct{ from, path string }

// room is what a read may still add: values up to wire.MaxValues, and
// bytes of their text up to the request's max_bytes, which errata holds
// a reply's values to in all (docs/plugin-protocol.md, Bounds). A value
// the file computes is its text as written, and calls nested in a call's
// argument each return the text of the ones inside them, so without the
// bound that text grows with the square of the file.
type room struct {
	values int
	text   int64
}

// read is what s finds in f: the values of the arg of each call s names,
// in the file's order, each at the line its expression starts on. A
// value past left, what the request's earlier files left of room, is an
// error, and read stops there. So is a file that is
// not UTF-8, is no Bazel file by its name, does not parse, or holds what
// Bazel refuses (checker); one that may make more tokens than maxBytes
// allows, one for every bytesPerToken, or nests more than maxDepth levels
// deep is an error before it is parsed.
func (s spec) read(f wire.File, left room, maxBytes int64) (found, error) {
	r := &reader{s: s, f: f, left: left}
	kind, ok := kindOf(f.Path)
	if !ok {
		return found{}, fmt.Errorf("%s: no Bazel file by its name; the kind reads %s", f.Path, kindsText)
	}
	if err := r.bounded(maxBytes); err != nil {
		return found{}, err
	}
	parsed, err := build.Parse(f.Path, slices.Clip(f.Data))
	if err != nil {
		return found{}, r.parseError(err)
	}
	parsed.Type = kind
	first, rebinds := check(parsed)
	if first != nil {
		return found{}, fmt.Errorf("%s:%d: %s", f.Path, r.line(first.at), first.why)
	}
	r.rebinds = rebinds
	r.module = kind == build.TypeModule
	build.Walk(parsed, r.node)
	return r.found, r.err
}

// bounded is an error naming the first bound r's file passes that the
// parser would not hold it to: UTF-8, the tokens it may make, counted
// before it is parsed, the depth it nests and what that depth costs.
func (r *reader) bounded(maxBytes int64) error {
	if !utf8.Valid(r.f.Data) {
		return fmt.Errorf("%s is not UTF-8", r.f.Path)
	}
	if n, limit := tokens(r.f.Data), maxBytes/bytesPerToken; int64(n) > limit {
		return fmt.Errorf("%s: may make %d tokens, past the limit of %d, one for every %d bytes of max_bytes; raise max_bytes to read a file this dense", r.f.Path, n, limit, bytesPerToken)
	}
	switch n := nestAt(r.f.Data, maxBytes<<costShift); {
	case n.deep:
		return fmt.Errorf("%s:%d: nested more than %d levels deep, the limit, counting each bracket and, until its expression ends, each operator, dot and keyword", r.f.Path, r.line(n.at), maxDepth)
	case n.costly:
		return fmt.Errorf("%s:%d: nested so deep, so often, that its depth summed over its tokens passes %d, %d for every byte of max_bytes, past which placing its comments takes too long; raise max_bytes to read it", r.f.Path, r.line(n.at), maxBytes<<costShift, 1<<costShift)
	}
	return nil
}

// reader is one file's read: what it found so far and the first error,
// after which it adds nothing.
type reader struct {
	s       spec
	f       wire.File
	left    room
	starts  []int // where each line of f starts, as errata counts lines; made when first needed
	rebinds map[string]bool
	module  bool // a MODULE.bazel or a segment, where include() includes
	found
	err error
}

// node reads x, whose ancestors are stk, outermost first: a call the spec
// names, or a MODULE.bazel's include.
func (r *reader) node(x build.Expr, stk []build.Expr) {
	call, ok := x.(*build.CallExpr)
	if !ok || r.err != nil {
		return
	}
	r.include(call)
	if slices.Equal(calleeName(call.X), r.s.call) {
		r.call(call, sure(stk, x))
	}
}

// calleeName is the name a call calls, its identifiers in order, such as
// [maven install]; nil for a callee that is no name, such as f()().
func calleeName(x build.Expr) []string {
	switch x := x.(type) {
	case *build.Ident:
		return []string{x.Name}
	case *build.DotExpr:
		if head := calleeName(x.X); head != nil {
			return append(head, x.Name)
		}
	}
	return nil
}

// sure reports whether x, whose ancestors are stk, runs once each time
// Bazel reads the file: it is a statement of the file, or the value of an
// assignment there, or inside one of those only as an argument of a call
// or an item of a list, a tuple, a dict or parentheses. Anything else,
// such as a def's body, a comprehension, an if expression, a lambda or an
// operand, may run more than once or not at all, or is only part of a
// value the file computes.
func sure(stk []build.Expr, x build.Expr) bool {
	chain := append(slices.Clip(stk[1:]), x)
	for i, child := range chain[1:] {
		if !carries(chain[i], child) {
			return false
		}
	}
	return true
}

// carries reports whether parent runs child once each time it runs.
func carries(parent, child build.Expr) bool {
	switch p := parent.(type) {
	case *build.AssignExpr:
		return p.Op == "=" && p.RHS == child
	case *build.CallExpr, *build.ListExpr, *build.TupleExpr, *build.DictExpr, *build.KeyValueExpr, *build.ParenExpr:
		return true
	}
	return false
}

// include notes the include of a MODULE.bazel or a segment, by the path
// of the file it names. Bazel reads //pkg:name from the repository's root
// in every segment, and the request's paths are from that root (ADR 0008),
// so it is pkg/name whichever file includes it. The checker has refused
// every other form of include.
func (r *reader) include(call *build.CallExpr) {
	if id, ok := call.X.(*build.Ident); !ok || id.Name != "include" || !r.module || r.rebinds["include"] {
		return
	}
	switch label, known, _ := includeLabel(call.List); {
	case known:
		r.includes = append(r.includes, include{r.f.Path, labelPath(label)})
	default:
		r.fail(call, "the include's label is a value the file computes, which the plugin does not evaluate, so the file it includes, and the calls there, are unknown")
	}
}

// labelPath is the path from the repository's root of the file the label
// //pkg:name names, pkg/name; //pkg names pkg/pkg, its last element.
func labelPath(label string) string {
	pkg, name, ok := strings.Cut(strings.TrimPrefix(label, "//"), ":")
	if !ok {
		name = path.Base(pkg)
	}
	return path.Join(pkg, name)
}

// lookup is how a call passes the keyword argument name: written, as the
// expression it passes; absent; or unknown, when positional arguments, a
// *args or a **kwargs may pass it, which only the callee's signature or
// evaluation tells.
func lookup(call *build.CallExpr, name string) (build.Expr, bool, bool) {
	unknown := false
	for _, arg := range call.List {
		switch a := arg.(type) {
		case *build.AssignExpr:
			if a.LHS.(*build.Ident).Name == name {
				return a.RHS, true, false
			}
		default:
			unknown = true
		}
	}
	return nil, false, unknown
}

// call reads a call of the spec's name, which runs once each time Bazel
// reads the file when certain holds: whether it passes each where key the
// value where asks, and then its arg.
func (r *reader) call(call *build.CallExpr, certain bool) {
	match, sure := r.matches(call)
	if !match {
		return
	}
	certain = certain && sure
	r.calls++
	e, written, unknown := lookup(call, r.s.arg)
	switch {
	case written:
		r.value(e, certain)
	case unknown:
		r.add(call, r.text(call), false)
	}
}

// matches reports whether call may pass each where key the value where
// asks, and whether it surely does: it writes each as a literal.
func (r *reader) matches(call *build.CallExpr) (match, sure bool) {
	sure = true
	for _, kv := range r.s.where {
		e, written, unknown := lookup(call, kv.Key)
		switch {
		case written:
			text, literal := r.literal(e)
			if literal && text != kv.Value {
				return false, false
			}
			sure = sure && literal
		case !unknown:
			return false, false
		default:
			sure = false
		}
	}
	return true, sure
}

// value adds e, the arg a call passes, as values: each item of a list or
// a tuple, or e itself. A dict, or a list or a tuple in a list, holds no
// value to compare and is an error.
func (r *reader) value(e build.Expr, certain bool) {
	items := []build.Expr{e}
	switch l := e.(type) {
	case *build.ListExpr:
		items = l.List
	case *build.TupleExpr:
		items = l.List
	}
	for _, item := range items {
		switch item.(type) {
		case *build.DictExpr, *build.ListExpr, *build.TupleExpr:
			r.fail(item, "the arg %s holds a dict, or a list in a list, which is no value to compare", r.s.arg)
			return
		}
		text, literal := r.literal(item)
		if !literal {
			text = r.text(item)
		}
		r.add(item, text, literal && certain)
	}
}

// literal is the text of e and whether it is literal: a string, its
// escapes read as Bazel reads them; an int, in decimal, a minus sign
// before it included; True, False and None where the file does not bind
// them. Anything else, a float among them, is not literal, and its text
// is what the caller takes as written: a where key's comparison takes
// none, so calls nested in one another's where keys copy no text.
func (r *reader) literal(e build.Expr) (string, bool) {
	switch e := e.(type) {
	case *build.StringExpr:
		return okText(stringValue(e.Token))
	case *build.LiteralExpr:
		return okText(numberValue(e.Token))
	case *build.UnaryExpr:
		return negative(e)
	case *build.Ident:
		if constants[e.Name] && !r.rebinds[e.Name] {
			return e.Name, true
		}
	}
	return "", false
}

// negative is the decimal text of e when it is a minus sign before an
// int Bazel reads, and whether it is.
func negative(e *build.UnaryExpr) (string, bool) {
	if n, ok := e.X.(*build.LiteralExpr); ok && e.Op == "-" {
		if text, literal, _ := numberValue(n.Token); literal {
			return negate(text), true
		}
	}
	return "", false
}

// okText is text when it is literal, else "".
func okText(text string, literal bool, _ error) (string, bool) {
	if !literal {
		return "", false
	}
	return text, true
}

// negate is the decimal text of the negative of the int whose decimal
// text is n: -0 is 0.
func negate(n string) string {
	if n == "0" {
		return n
	}
	return "-" + n
}

// text is e as the file wrote it, or "" past the text left, which add
// then refuses: the text is not copied.
func (r *reader) text(e build.Expr) string {
	start, end := e.Span()
	if int64(end.Byte-start.Byte) > r.left.text-r.found.text {
		return string(r.f.Data[start.Byte : start.Byte+int(r.left.text-r.found.text)+1])
	}
	return string(r.f.Data[start.Byte:end.Byte])
}

// add appends a value of text at the line e starts on, unless the
// request's files already gave the values or the text room holds.
func (r *reader) add(e build.Expr, text string, literal bool) {
	start, _ := e.Span()
	line := r.line(start.Byte)
	switch {
	case len(r.values) == r.left.values:
		r.err = fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow where or the files", r.f.Path, line, wire.MaxValues)
		return
	case int64(len(text)) > r.left.text-r.found.text:
		r.err = fmt.Errorf("%s:%d: the values' text passes the request's max_bytes, the most errata takes of a reply's values in all; narrow where or the files, or raise max_bytes", r.f.Path, line)
		return
	}
	r.found.text += int64(len(text))
	v := wire.Value{Text: &text, File: r.f.Path, Line: line, NotLiteral: !literal, Key: &r.s.arg}
	if len(r.s.where) > 0 {
		cond := r.s.condition()
		v.Condition = &cond
	}
	r.values = append(r.values, v)
}

// fail stops the read with what the spec selects at e.
func (r *reader) fail(e build.Expr, format string, args ...any) {
	start, _ := e.Span()
	r.err = fmt.Errorf("%s:%d: %s", r.f.Path, r.line(start.Byte), fmt.Sprintf(format, args...))
}

// parseError is buildtools' error, at the line errata counts for its
// place.
func (r *reader) parseError(err error) error {
	var pe build.ParseError
	if !errors.As(err, &pe) {
		return fmt.Errorf("%s: %w", r.f.Path, err)
	}
	return fmt.Errorf("%s:%d: %s", r.f.Path, r.line(pe.Pos.Byte), pe.Message)
}

// line is the line, counted from 1 as errata counts lines, that holds byte
// off of the file.
func (r *reader) line(off int) int {
	if r.starts == nil {
		r.starts = lineend.Starts(r.f.Data)
	}
	n, _ := slices.BinarySearch(r.starts, min(off, len(r.f.Data))+1)
	return n
}
