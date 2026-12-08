package encrypted

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
)

// leaf is a scalar of a document, with the steps from the document to it:
// a key of a mapping, or an index of a sequence (key -1 marks a step by
// index).
type leaf struct {
	node  *core.Node
	steps []step
}

// step is one step from a node to its child: by key, or by index when
// index is 0 or more.
type step struct {
	key   string
	index int
}

// leaves calls fn with every scalar under n, in the file's order, and the
// steps to it from n. A mapping or a sequence that holds nothing is no
// leaf: it has no value, and so no key a rule could read.
func leaves(n *core.Node, steps []step, fn func(leaf) error) error {
	switch n.Shape {
	case core.Mapping:
		for i, k := range n.Keys {
			if err := leaves(n.Vals[i], append(steps, step{key: k, index: -1}), fn); err != nil {
				return err
			}
		}
	case core.Sequence:
		for i, it := range n.Items {
			if err := leaves(it, append(steps, step{index: i}), fn); err != nil {
				return err
			}
		}
	default:
		return fn(leaf{node: n, steps: steps})
	}
	return nil
}

// pathText writes steps in errata's path grammar, so that the path read
// with read: values selects the leaf: the first key bare, each other key
// after a dot, a key the grammar does not read bare as ['key'], and an
// index as [n].
func pathText(steps []step) string {
	var b strings.Builder
	for i, s := range steps {
		switch {
		case s.index >= 0:
			b.WriteString("[" + strconv.Itoa(s.index) + "]")
		case !bare(s.key):
			b.WriteString(quoted(s.key))
		case i > 0:
			b.WriteString("." + s.key)
		default:
			b.WriteString(s.key)
		}
	}
	return b.String()
}

// quoted is key as ['key'], with a quote, a backslash and a control
// character escaped as the path grammar reads them.
func quoted(key string) string {
	var b strings.Builder
	b.WriteString("['")
	for _, r := range key {
		switch {
		case r == '\'' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString("']")
	return b.String()
}

// bare reports whether the path grammar reads key written after a dot: a
// letter, an underscore or a character past ASCII first, and after it
// those, digits and hyphens.
func bare(key string) bool {
	for i, r := range key {
		if !nameFirst(r) && (i == 0 || !nameNext(r)) {
			return false
		}
	}
	return key != ""
}

// nameFirst reports whether a bare key can start with r.
func nameFirst(r rune) bool {
	return r == '_' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || r >= utf8.RuneSelf
}

// nameNext reports whether a bare key holds r after its first character,
// though it cannot start with it.
func nameNext(r rune) bool {
	return '0' <= r && r <= '9' || r == '-'
}
