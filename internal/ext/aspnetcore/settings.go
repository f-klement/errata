package aspnetcore

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// setting is one key a configuration source sets: the key as the source
// writes it, its parts joined by :, and its value, nil for null; the file
// and line that set it; and why it is not literal, "" when it is.
type setting struct {
	key   string
	value *string
	file  string
	line  int
	why   string
}

// fold is a key as .NET's StringComparer.OrdinalIgnoreCase compares it:
// each rune by its simple upper case, but ı (U+0131) and ſ (U+017F), which
// OrdinalIgnoreCase keeps apart from I and S, so that {"ı": 1, "I": 2} is
// two keys and {"σ": 1, "ς": 2} one.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 'ı' || r == 'ſ' {
			return r
		}
		return unicode.ToUpper(r)
	}, s)
}

// keyBytesPerByte bounds the bytes of the keys a file flattens into, for
// each byte of max_bytes: a key repeats the names of every object above
// it, so a long name over many members costs its length once for each.
const keyBytesPerByte = 16

// flatten is the keys of a parsed appsettings file as
// JsonConfigurationFileParser 10.0 writes them, in the file's order: each
// scalar at the path of names and array indexes above it, joined by :; a
// boolean as True or False and a number as the file writes it; null as
// null; an empty object as null and an empty array as the empty string, at
// its own key. A scalar, null among them, whose key an earlier one of the
// file already holds in any case is refused, as the parser refuses it
// ("A duplicate key"), and so is a file whose top-level value is no
// object. An empty object or array sets its key whatever the file held
// there. budget is the most bytes the keys may hold together.
func flatten(file string, root *node, budget int64) ([]setting, error) {
	if root.kind != kindObject {
		return nil, fmt.Errorf("%s:%d: the top-level value is %s, and a configuration file holds an object", file, root.line, kindName(root.kind))
	}
	f := &flattener{file: file, at: map[string]int{}, left: budget}
	if err := f.members(root); err != nil {
		return nil, err
	}
	return f.out, nil
}

// kindName names a kind of value for a message.
func kindName(k kind) string {
	return [...]string{"an object", "an array", "a string", "a number", "true", "false", "null"}[k]
}

type flattener struct {
	file string
	out  []setting
	at   map[string]int // each key's index in out, by fold
	left int64
}

// members flattens the members of the top-level object, each at its own
// name, since the top level has no key: {"": 1} sets the key "".
func (f *flattener) members(root *node) error {
	for _, m := range root.members {
		if err := f.value(m.value, m.name, m.line); err != nil {
			return err
		}
	}
	return nil
}

func (f *flattener) value(n *node, key string, line int) error {
	f.left -= int64(len(key))
	switch {
	case f.left < 0:
		return fmt.Errorf("%s:%d: the keys of the file hold more than %d bytes for each byte of max_bytes, the limit; a long name above many members repeats in each key below it", f.file, line, keyBytesPerByte)
	case n.kind == kindObject:
		return f.object(n, key)
	case n.kind == kindArray:
		return f.array(n, key)
	}
	if _, ok := f.at[fold(key)]; ok {
		return fmt.Errorf("%s:%d: the key %s is set twice, in this case or another, which ASP.NET Core refuses (\"A duplicate key\")", f.file, line, strconv.Quote(key))
	}
	f.set(key, scalarText(n), n.line)
	return nil
}

// object flattens an object at key: each member below it, or null at the
// key when it has none.
func (f *flattener) object(n *node, key string) error {
	if len(n.members) == 0 {
		f.set(key, nil, n.line)
	}
	for _, m := range n.members {
		if err := f.value(m.value, key+":"+m.name, m.line); err != nil {
			return err
		}
	}
	return nil
}

// array flattens an array at key: each item below it by its index, or
// the empty string at the key when it has none.
func (f *flattener) array(n *node, key string) error {
	if len(n.items) == 0 {
		empty := ""
		f.set(key, &empty, n.line)
	}
	for i, item := range n.items {
		if err := f.value(item, key+":"+strconv.Itoa(i), item.line); err != nil {
			return err
		}
	}
	return nil
}

// set gives key its value at line: a key the file holds already keeps its
// place and its spelling, as a .NET Dictionary keeps a key it sets again.
func (f *flattener) set(key string, value *string, line int) {
	s := setting{key: key, value: value, file: f.file, line: line}
	if i, ok := f.at[fold(key)]; ok {
		s.key = f.out[i].key
		f.out[i] = s
		return
	}
	f.at[fold(key)] = len(f.out)
	f.out = append(f.out, s)
}

// scalarText is a scalar's value as JsonElement.ToString writes it, nil for
// null.
func scalarText(n *node) *string {
	var s string
	switch n.kind {
	case kindNull:
		return nil
	case kindTrue:
		s = "True"
	case kindFalse:
		s = "False"
	default:
		s = n.text
	}
	return &s
}

// merged is the configuration of several sources, the later over the
// earlier, as ConfigurationRoot reads a key from the last source that holds
// it: each key once, by fold, with the setting of the last source that
// sets it, null too.
type merged struct {
	by map[string]setting
}

// merge lays the layers over one another, the first lowest.
func merge(layers ...[]setting) merged {
	m := merged{by: map[string]setting{}}
	for _, l := range layers {
		for _, s := range l {
			m.by[fold(s.key)] = s
		}
	}
	return m
}

// values are the settings that hold a value, null left out, in the order
// ConfigurationKeyComparer sorts their keys.
func (m merged) values() []setting {
	out := make([]setting, 0, len(m.by))
	for _, s := range m.by {
		if s.value != nil {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b setting) int { return compareKeys(a.key, b.key) })
	return out
}

// compareKeys orders two keys as ConfigurationKeyComparer does, part by
// part: two parts that are both integers by their value, an integer before
// any other part, and other parts by OrdinalIgnoreCase; a key before the
// keys below it. The order decides nothing but the order of a reply.
func compareKeys(a, b string) int {
	pa, pb := strings.Split(a, ":"), strings.Split(b, ":")
	for i := range min(len(pa), len(pb)) {
		if c := comparePart(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(len(pa), len(pb)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func comparePart(a, b string) int {
	na, ea := strconv.Atoi(a)
	nb, eb := strconv.Atoi(b)
	switch {
	case ea == nil && eb == nil:
		return cmp.Compare(na, nb)
	case ea == nil:
		return -1
	case eb == nil:
		return 1
	}
	return strings.Compare(fold(a), fold(b))
}
