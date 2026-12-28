package rustframework

import (
	"fmt"
	"strconv"
	"strings"
)

// spelling is what a framework reads a key's part by besides the part
// itself, given the parts above it: alias, another name its serde model
// declares for the same setting, which it reads as the part; or hint, a
// name the reader may have meant, which the framework reads apart and the
// plugin names when the part is not there. Both are "" for none.
type spelling func(above []string, part string) (alias, hint string)

// noSpelling is the spelling of a framework that reads each key only as
// written.
func noSpelling([]string, string) (string, string) { return "", "" }

// lookup is the node the spec's key selects in root, which is in what (a
// file, or the files merged), or why there is none. A part that is a
// number selects an item of a list. A table that sets both a part and an
// alias of it is an error, since serde refuses a field set twice.
func (s spec) lookup(root *node, what string, spell spelling) (*node, string, error) {
	cur := root
	for i, part := range s.path {
		var next *node
		switch cur.shape {
		case meeting:
			return nil, "", cur.err
		case table:
			var why string
			var err error
			if next, why, err = s.field(cur, i, what, spell); next == nil {
				return nil, why, err
			}
		case list:
			var ok bool
			if next, ok = cur.index(part); !ok {
				return nil, fmt.Sprintf("%s holds %d items at %s, and %s names none of them: %s", s.partsText(i), len(cur.items), cur.where(), strconv.Quote(part), s.unset(what)), nil
			}
		default:
			return nil, fmt.Sprintf("%s is a scalar at %s, which holds no %s: %s", s.scalarText(i), cur.where(), strconv.Quote(part), s.unset(what)), nil
		}
		cur = next
	}
	return cur, "", nil
}

// field is the node of the table t that part i of the key names, read
// under its alias when only that is set; or why there is none; or an error
// when t sets both.
func (s spec) field(t *node, i int, what string, spell spelling) (*node, string, error) {
	part := s.path[i]
	alias, hint := spell(s.path[:i], part)
	v, ok := t.field[part]
	if a, err := s.alias(t, i, alias, v); a != nil || err != nil {
		return a, "", err
	}
	h, hok := t.field[hint]
	hok = hok && hint != ""
	switch {
	case ok && hok:
		return nil, "", fmt.Errorf("%s and %s set %s under both of its spellings, %s and %s; %s refuses a setting set twice where its model names the two one setting, and errata does not know which it does", v.where(), h.where(), s.partsText(i+1), strconv.Quote(part), strconv.Quote(hint), s.fw.title)
	case ok:
		return v, "", nil
	}
	why := s.unset(what)
	if hok {
		why += fmt.Sprintf("; %s sets %s, which %s reads as a key of its own unless its model names it an alias of %s", h.where(), strconv.Quote(hint), s.fw.title, strconv.Quote(part))
	}
	return nil, why, nil
}

// alias is the node of t under the alias of part i, when the framework's
// model declares one and t sets it, or an error when t also sets the part
// itself, v.
func (s spec) alias(t *node, i int, alias string, v *node) (*node, error) {
	a, ok := t.field[alias]
	switch {
	case alias == "" || !ok:
		return nil, nil
	case v != nil:
		return nil, fmt.Errorf("%s and %s set %s twice, as %s and as its alias %s, and %s refuses a field set twice", v.where(), a.where(), s.partsText(i+1), strconv.Quote(s.path[i]), strconv.Quote(alias), s.fw.title)
	}
	return a, nil
}

// scalarText names the scalar that the first n parts of the key select,
// for a message: the configuration itself when n is 0.
func (s spec) scalarText(n int) string {
	if n == 0 {
		return "the configuration"
	}
	return s.partsText(n)
}

// partsText is the first n parts of the key, quoted, for a message: the
// whole key when n is all of them.
func (s spec) partsText(n int) string { return strconv.Quote(strings.Join(s.path[:n], ".")) }

// unset is why the key has no value in what.
func (s spec) unset(what string) string {
	return fmt.Sprintf("%s sets no %s, so %s uses its default or a value from its environment", what, strconv.Quote(s.key), s.fw.title)
}
