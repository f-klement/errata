package jsonnet

import (
	"errors"
	"fmt"
	"slices"

	"github.com/google/go-jsonnet/ast"
	"github.com/google/go-jsonnet/formatter"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// parse is the file name's syntax as it is written, before go-jsonnet
// desugars it, with the place of every node.
func parse(name string, data []byte) (ast.Node, error) {
	tree, _, err := formatter.SnippetToRawAST(name, string(data))
	return tree, err
}

// refusal is why the plugin refuses to evaluate the file name, whose bytes
// are data and whose syntax is tree, or nil. It refuses what would make
// the value depend on more than the files errata sent and the entry's
// arguments:
//
//   - std.native(name) is null, not an error, for a name nobody
//     registered, so code that tests it takes another branch than under a
//     tool that registers natives, as Tanka does. The plugin registers
//     none, and takes std.native only called at once with a literal name
//     and its function called at once, std.native('x')(...), which then
//     fails as calling null does.
//   - std used as a value, std[e] with a computed e, or std aliased, which
//     could reach std.native past the check above.
//   - std.thisFile, whose text is the path the tool was given, which
//     errata does not know.
//
// It returns too the paths the file imports as code, read in the same
// walk.
func refusal(name string, data []byte, tree ast.Node) (imports, error) {
	var err error
	var above []ast.Node
	code := imports{paths: map[string]bool{}}
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		if err != nil || n == nil {
			return
		}
		code.add(n)
		if v, ok := n.(*ast.Var); ok && v.Id == "std" {
			if err = stdUse(v, above); err != nil {
				err = fmt.Errorf("%s:%d: %w", name, line(data, v.Loc().Begin), err)
			}
			return
		}
		above = append(above, n)
		for _, c := range children(n) {
			walk(c)
		}
		above = above[:len(above)-1]
	}
	walk(tree)
	return code, err
}

// up is the node k levels above the end of above, the nearest first, or
// nil.
func up(above []ast.Node, k int) ast.Node {
	if k > len(above) {
		return nil
	}
	return above[len(above)-k]
}

// stdUse is why the reference v to std, below the nodes above, is
// refused, or nil.
func stdUse(v *ast.Var, above []ast.Node) error {
	ix, ok := up(above, 1).(*ast.Index)
	if !ok || ix.Target != ast.Node(v) {
		return errors.New("std stands as a value, which errata does not evaluate: name a function of it, such as std.length")
	}
	field, ok := stdField(ix)
	if !ok {
		return errors.New("std is indexed by a computed name or one with an escape, which errata does not evaluate")
	}
	switch field {
	case "thisFile":
		return errors.New("std.thisFile is the path the tool was given, which errata does not know")
	case "native":
		if !calledAtOnce(ix, up(above, 2), up(above, 3)) {
			return errors.New("std.native is taken other than as std.native('name')(...), and errata registers no native function, so a test of it would read null")
		}
	}
	return nil
}

// stdField is the name of std's field the index ix names, and whether it
// names one by a literal name without an escape: std.name or std['name'].
func stdField(ix *ast.Index) (string, bool) {
	if ix.Id != nil {
		return string(*ix.Id), true
	}
	if s, ok := ix.Index.(*ast.LiteralString); ok {
		return literalText(s)
	}
	return "", false
}

// calledAtOnce reports whether call calls ix with one literal name and
// nothing else, and outer calls what that returns: std.native('x')(...).
// Calling the null an unregistered native is fails, so the value is
// unknown, while a test of it would read null.
func calledAtOnce(ix *ast.Index, call, outer ast.Node) bool {
	c, ok := call.(*ast.Apply)
	if !ok || c.Target != ast.Node(ix) || len(c.Arguments.Positional) != 1 || len(c.Arguments.Named) != 0 {
		return false
	}
	if _, lit := c.Arguments.Positional[0].Expr.(*ast.LiteralString); !lit {
		return false
	}
	o, ok := outer.(*ast.Apply)
	return ok && o.Target == call
}

// line is the line, as errata counts lines, of the place loc in data,
// whose line go-jsonnet counts by LF alone and whose column is a byte
// from 1.
func line(data []byte, loc ast.Location) int { return newPlacer(data).line(loc) }

// placer places go-jsonnet's locations in one file as errata counts
// lines, with the starts of the file's lines, as each counts them, read
// once: a read of many values places each in time logarithmic in the
// file.
type placer struct {
	size   int
	lf     []int // the start of each line go-jsonnet counts, after each LF
	starts []int // the start of each line errata counts (lineend.Starts)
}

// newPlacer is the placer of data.
func newPlacer(data []byte) placer {
	p := placer{size: len(data), lf: []int{0}, starts: lineend.Starts(data)}
	for i, c := range data {
		if c == '\n' {
			p.lf = append(p.lf, i+1)
		}
	}
	return p
}

// line is the line, as errata counts lines, of loc: a line before the
// first is the first, and a place past the end of the file is on its last
// byte's line.
func (p placer) line(loc ast.Location) int {
	if loc.Line < 1 {
		return 1
	}
	off := p.size
	if loc.Line <= len(p.lf) {
		off = p.lf[loc.Line-1]
	}
	off += loc.Column - 1
	off = max(0, min(off, p.size))
	if off == p.size && off > 0 {
		off--
	}
	n, _ := slices.BinarySearch(p.starts, off+1)
	return n
}

// imports are the paths a file imports as code: those its import
// expressions write, or all when one of them writes its path with an
// escape, which the raw parse leaves undecoded.
type imports struct {
	paths map[string]bool
	all   bool
}

// add records the path n imports as code, when n is an import.
func (c *imports) add(n ast.Node) {
	if im, ok := n.(*ast.Import); ok {
		p, ok := literalText(im.File)
		c.paths[p] = true
		c.all = c.all || !ok
	}
}
