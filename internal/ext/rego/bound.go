package rego

import (
	"bytes"
	"slices"

	"github.com/open-policy-agent/opa/v1/ast"
	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// bytesPerRegoByte is k: the Rego of one extract request, every .rego
// file and every string of a template together, may be at most
// max_bytes/k bytes, 256 KiB at the default 32 MiB, as the owner's rule
// derives a plugin's budgets from max_bytes (2026-11-20). Over 27 shapes
// at 256 KiB and 1 MiB, measured on a CI node of 1.5 CPUs on 2026-12-24,
// the two parses and the compile held up to 1353 bytes of heap for each
// byte of Rego, for a chain of additions, and 611 for an array of numbers,
// where the one parse before held 620; heapPerRegoByte is that figure with
// a margin (bounds_test.go). So a request stays near 400 MiB at the bound. The linear
// shapes took up to 8.7 s for 256 KiB there, a chain of additions again.
// OPA's compiler is quadratic in comprehensions in one rule, an else
// chain's length and refs into one rule's value: those took 8, 11 and
// 2.3 s at 256 KiB and 131, 186 and 44 s at 1 MiB, so past the bound the
// deadline is what stops them. A real policy is a few KiB.
const bytesPerRegoByte = 128

// lines places a byte offset of a text on its line as errata counts
// lines, by a search of where each line starts, so placing every value of
// a large file costs n log n and not a count from the start for each.
type lines []int

// linesOf is the starts of the lines of data.
func linesOf(data []byte) lines { return lineend.Starts(data) }

// line is the line, counted from 1, that holds byte offset off, an offset
// past the text on its last line.
func (l lines) line(off int) int {
	i, found := slices.BinarySearch(l, max(off, 0))
	if found {
		return i + 1
	}
	return i
}

// parseDepth is how deeply OPA's parser may call itself for one module,
// below its own 100000, which takes a stack of hundreds of megabytes. The
// parser counts 1 call for each + of a chain, 2 for each level of an
// array or a set, 3 of an object, 4 of a rule body, 8 of parentheses or
// a template string and 10 of a call or a comprehension, so a module may
// nest calls 999 levels deep, near errata's own 1000 (core.MaxDepth,
// which the plugin may not import), and arrays nearly 5000.
const parseDepth = 10000

// aliasedMetadata is the first comment of the first METADATA block whose
// YAML holds an alias, or nil. The blocks are the ones OPA's parser reads
// (metadataBlocks in its parser.go): a comment at column 1 that starts
// with METADATA, and the comments at column 1 on the lines after it, up
// to the next METADATA, each without one leading space. A block that is
// no YAML is left to OPA's parser to refuse.
func aliasedMetadata(comments []*ast.Comment) *ast.Comment {
	for i := 0; i < len(comments); {
		if !ast.IsMetadataComment(comments[i]) {
			i++
			continue
		}
		end := i + 1
		for end < len(comments) && !endsBlock(comments[end], comments[end-1]) {
			end++
		}
		var b bytes.Buffer
		for _, c := range comments[i+1 : end] {
			b.Write(bytes.TrimPrefix(c.Text, []byte(" ")))
			b.WriteByte('\n')
		}
		var doc yaml.Node
		if yaml.Unmarshal(b.Bytes(), &doc) == nil && holdsAlias(&doc) {
			return comments[i]
		}
		i = end
	}
	return nil
}

// endsBlock reports whether c, the comment after prev, starts no line of
// prev's METADATA block, as OPA's blockBuster does.
func endsBlock(c, prev *ast.Comment) bool {
	return c.Location.Col != 1 || c.Location.Row != prev.Location.Row+1 || ast.IsMetadataComment(c)
}

// holdsAlias reports whether a node of the tree at root is an alias. It
// walks the tree yaml.v3 parsed, in which an alias is one node, without
// expanding it.
func holdsAlias(root *yaml.Node) bool {
	stack := []*yaml.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.Kind == yaml.AliasNode {
			return true
		}
		stack = append(stack, n.Content...)
	}
	return false
}
