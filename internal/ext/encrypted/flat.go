package encrypted

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// A dotenv or INI file holds its SOPS metadata flattened: each value of the
// sops mapping under one key that writes its path, such as
// sops_kms__list_0__map_arn in a dotenv file, or kms__list_0__map_arn in
// the [sops] section of an INI file. sops 3.13.3 reads the dotenv file in
// stores/dotenv/store.go, the INI file with gopkg.in/ini.v1 1.67.3 in
// stores/ini/store.go, and unflattens the metadata in stores/flatten.go.
// The readers here follow them and refuse what they would read otherwise.

// bytesPerLine bounds the lines of a dotenv or INI file the kind turns into
// nodes: one for every 8 bytes of max_bytes, as the json kind allows one
// node for every 8 bytes of JSON. Each line makes a node at most.
const bytesPerLine = 8

// entry is one key and its value as a flat file writes it, with the line
// of the value.
type entry struct {
	key, value string
	line       int
}

// checkFlat refuses a dotenv or INI file errata and sops would split into
// lines differently, or whose lines the kind would hold past max_bytes: a
// lone CR, which errata counts as a line end and sops keeps in the line,
// bytes that are not UTF-8, which a value's text cannot carry, and a byte
// order mark, which the dotenv reader keeps in the first key and the INI
// reader drops.
func checkFlat(file string, data []byte, limit int64) error {
	if bytes.HasPrefix(data, []byte(core.BOM)) {
		return fmt.Errorf("%s:1: the file starts with a byte order mark, which sops's dotenv reader keeps in the first key and its INI reader drops; save the file without it", file)
	}
	if at := invalidUTF8(data); at >= 0 {
		return fmt.Errorf("%s:%d: %s", file, lineend.Line(data, at), core.NotUTF8)
	}
	for i, c := range data {
		if c == '\r' && (i+1 == len(data) || data[i+1] != '\n') {
			return fmt.Errorf("%s:%d: a CR that no LF follows: errata ends a line there, and sops does not", file, lineend.Line(data, i))
		}
	}
	if lines := int64(bytes.Count(data, []byte("\n")) + 1); lines > limit/bytesPerLine {
		return fmt.Errorf("%s: the file has %d lines, over the limit of %d, one for every %d bytes of max_bytes; set max_bytes: higher to read a file this long", file, lines, limit/bytesPerLine, bytesPerLine)
	}
	return nil
}

// invalidUTF8 is the offset of the first byte of data that is not UTF-8,
// or -1 when it all is.
func invalidUTF8(data []byte) int {
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

// lines calls fn with each line of data split at LF, as sops's dotenv
// reader splits it, with the offset it starts at.
func lines(data []byte, fn func(line []byte, at int) error) error {
	for start := 0; start <= len(data); {
		end := bytes.IndexByte(data[start:], '\n')
		if end < 0 {
			end = len(data) - start
		}
		if err := fn(data[start:start+end], start); err != nil {
			return err
		}
		start += end + 1
	}
	return nil
}

// readDotenv is the entries of a dotenv file as sops reads them: each line
// but an empty one and one that starts with #, split at its first =, with
// \n in the value read as a line break. A CR before a line's LF stays in
// its value, as sops keeps it, and makes a line that is otherwise empty one
// with no =. A line with no = is refused, as
// sops refuses it, and so is a key written twice, which sops keeps twice
// and a loader of the decrypted file reads one way or the other.
func readDotenv(file string, data []byte) ([]entry, error) {
	var out []entry
	seen := map[string]int{}
	err := lines(data, func(line []byte, at int) error {
		n := lineend.Line(data, at)
		if len(line) == 0 || line[0] == '#' {
			return nil
		}
		key, value, ok := bytes.Cut(line, []byte("="))
		if !ok {
			return fmt.Errorf("%s:%d: the line has no =, so sops refuses the file", file, n)
		}
		if first, ok := seen[string(key)]; ok {
			return fmt.Errorf("%s:%d: the key %s is written again, first on line %d", file, n, core.Quote(string(key)), first)
		}
		seen[string(key)] = n
		out = append(out, entry{key: string(key), value: strings.ReplaceAll(string(value), `\n`, "\n"), line: n})
		return nil
	})
	return out, err
}

// section is one section of an INI file: its name, its line, and its
// entries.
type section struct {
	name    string
	line    int
	entries []entry
}

// readINI is the sections of an INI file as gopkg.in/ini.v1 reads it with
// the options sops gives it: the keys before any section in DEFAULT, a line
// that starts with # or ; a comment, a section from [ to the last ] of its
// line, and a key from its line's start to the first = or :, its value
// trimmed and cut at a # or ;, with the quotes that surround it whole taken
// off. It refuses what the library reads across lines or reads otherwise
// than this: a value in """ or `, a value that ends in a backslash, a key in
// quotes, the key -, which the library numbers, a line with no = or :, a
// key written twice in a section, which the library keeps once with the
// last value, and a section named twice when the first holds a key, which
// sops keeps twice.
func readINI(file string, data []byte) ([]section, error) {
	secs := []section{{name: "DEFAULT", line: 1}}
	err := lines(data, func(raw []byte, at int) error {
		n := lineend.Line(data, at)
		line := strings.TrimLeftFunc(string(raw), unicode.IsSpace)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
			return nil
		case line[0] == '[':
			s, err := iniSection(file, n, line, secs)
			secs = append(slices.DeleteFunc(secs, func(o section) bool { return o.name == s.name }), s)
			return err
		}
		e, err := iniEntry(file, n, line)
		if err != nil {
			return err
		}
		last := &secs[len(secs)-1]
		if i := slices.IndexFunc(last.entries, func(o entry) bool { return o.key == e.key }); i >= 0 {
			return fmt.Errorf("%s:%d: the key %s is written again in [%s], first on line %d, and the INI reader keeps the last value", file, n, core.Quote(e.key), last.name, last.entries[i].line)
		}
		last.entries = append(last.entries, e)
		return nil
	})
	return secs, err
}

// iniSection is the section line n opens, line without its leading space,
// or the refusal of a name the library refuses or sops would keep twice.
func iniSection(file string, n int, line string, secs []section) (section, error) {
	end := strings.LastIndexByte(line, ']')
	if end < 0 {
		return section{}, fmt.Errorf("%s:%d: the section has no ], so the INI reader refuses the file", file, n)
	}
	s := section{name: line[1:end], line: n}
	if s.name == "" {
		return s, fmt.Errorf("%s:%d: the section has no name, so the INI reader refuses the file", file, n)
	}
	if i := slices.IndexFunc(secs, func(o section) bool { return o.name == s.name }); i >= 0 && len(secs[i].entries) > 0 {
		return s, fmt.Errorf("%s:%d: the section [%s] is written again, first on line %d, and sops keeps both", file, n, s.name, secs[i].line)
	}
	return s, nil
}

// iniEntry is the key and value of line n, without its leading space.
func iniEntry(file string, n int, line string) (entry, error) {
	if line[0] == '"' || line[0] == '`' {
		return entry{}, fmt.Errorf("%s:%d: the key is in quotes, which errata does not read; sops writes none", file, n)
	}
	at := strings.IndexAny(line, "=:")
	if at <= 0 {
		return entry{}, fmt.Errorf("%s:%d: the line has no key before an = or a :, so the INI reader refuses the file", file, n)
	}
	key := strings.TrimSpace(line[:at])
	if key == "-" {
		return entry{}, fmt.Errorf("%s:%d: the key is -, which the INI reader numbers; errata does not read it", file, n)
	}
	value, err := iniValue(line[at+1:])
	if err != nil {
		return entry{}, fmt.Errorf("%s:%d: %w", file, n, err)
	}
	return entry{key: key, value: value, line: n}, nil
}

// iniValue is the value text after a key's = or :, as the INI reader reads
// one on a single line.
func iniValue(text string) (string, error) {
	v := strings.TrimLeftFunc(text, unicode.IsSpace)
	if v == "" {
		return "", nil
	}
	if strings.HasPrefix(v, `"""`) && len(v) > 3 || v[0] == '`' {
		return "", fmt.Errorf("the value is in %s, which the INI reader may read across lines; errata does not read it", v[:min(len(v), 3)])
	}
	v = strings.TrimSpace(v)
	if strings.HasSuffix(v, `\`) {
		return "", errors.New("the value ends in a backslash, which the INI reader joins to the next line; errata does not read it")
	}
	if i := strings.IndexAny(v, "#;"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	if surrounded(v, '\'') || surrounded(v, '"') {
		v = v[1 : len(v)-1]
	}
	return v, nil
}

// surrounded reports whether v starts and ends with q and holds no other,
// as the INI reader's hasSurroundedQuote does.
func surrounded(v string, q byte) bool {
	return len(v) >= 2 && v[0] == q && v[len(v)-1] == q && strings.IndexByte(v[1:], q) == len(v)-2
}

// scalar is a node of text at line, as a flat file's every value is.
func scalar(text string, line int) *core.Node {
	return &core.Node{Shape: core.Scalar, Type: core.TypeString, Text: text, Line: line}
}

// mapping is an empty mapping that starts at line.
func mapping(line int) *core.Node {
	return &core.Node{Shape: core.Mapping, Line: line, Field: map[string]*core.Node{}}
}

// put adds key and v to the mapping m.
func put(m *core.Node, key string, v *core.Node) {
	m.Keys = append(m.Keys, key)
	m.Vals = append(m.Vals, v)
	m.Field[key] = v
}

// The separators of a flattened metadata key, stores/flatten.go's.
const (
	mapSeparator  = "__map_"
	listSeparator = "__list_"
)

// token is one step of a flattened key: a key of a mapping, or a position
// in a list when list is set.
type token struct {
	key  string
	pos  int
	list bool
}

// tokenize is the steps of a flattened key, as flatten.go's tokenize reads
// it: the text before the first separator is a key, and each separator
// starts a key or a position. A position that is not a number is 0, as
// tokenize drops strconv.Atoi's error.
func tokenize(path string) []token {
	var out []token
	state, last := "", 0
	finish := func(i int) {
		switch state {
		case mapSeparator:
			out = append(out, token{key: path[last+len(mapSeparator) : i]})
		case listSeparator:
			pos, _ := strconv.Atoi(path[last+len(listSeparator) : i])
			out = append(out, token{pos: pos, list: true})
		default:
			out = append(out, token{key: path[last:i]})
		}
		last = i
	}
	for i := 0; i < len(path); {
		switch {
		case strings.HasPrefix(path[i:], mapSeparator):
			finish(i)
			state, i = mapSeparator, i+len(mapSeparator)
		case strings.HasPrefix(path[i:], listSeparator):
			finish(i)
			state, i = listSeparator, i+len(listSeparator)
		default:
			i++
		}
	}
	finish(len(path))
	return out
}

// flatNode is a node of the metadata tree unflatten builds: a value, or
// keys, or positions, with the line of its first entry.
type flatNode struct {
	value   *core.Node
	keys    map[string]*flatNode
	indices map[int]*flatNode
	line    int
}

// unflatten is the metadata mapping that entries write flattened, as
// flatten.go's unflattenTreeBranch builds it: a mapping's keys sorted, a
// list's items by position. It refuses what it refuses: a path written
// twice, a node that is a value and a mapping or a list at once, and a
// list whose positions are not 0 to its length. escaped reads \n in a
// value as a line break, as the INI store asks it to.
func unflatten(file string, entries []entry, escaped bool, line int) (*core.Node, error) {
	root := &flatNode{line: line}
	for _, e := range entries {
		at := root
		for _, t := range tokenize(e.key) {
			at = at.child(t, e.line)
		}
		if at.value != nil {
			return nil, fmt.Errorf("%s:%d: the sops metadata's %s is written twice, so sops refuses the file", file, e.line, core.Quote(e.key))
		}
		v := e.value
		if escaped {
			v = strings.ReplaceAll(v, `\n`, "\n")
		}
		at.value = scalar(v, e.line)
	}
	return root.node(file)
}

// child is the node t steps to from f, made when it is new, with the line
// of the first entry that reaches it.
func (f *flatNode) child(t token, line int) *flatNode {
	if t.list {
		if f.indices == nil {
			f.indices = map[int]*flatNode{}
		}
		if f.indices[t.pos] == nil {
			f.indices[t.pos] = &flatNode{line: line}
		}
		return f.indices[t.pos]
	}
	if f.keys == nil {
		f.keys = map[string]*flatNode{}
	}
	if f.keys[t.key] == nil {
		f.keys[t.key] = &flatNode{line: line}
	}
	return f.keys[t.key]
}

// node is f as errata's tree holds it.
func (f *flatNode) node(file string) (*core.Node, error) {
	kinds := 0
	for _, has := range []bool{f.value != nil, len(f.keys) > 0, len(f.indices) > 0} {
		if has {
			kinds++
		}
	}
	switch {
	case kinds > 1:
		return nil, fmt.Errorf("%s:%d: the sops metadata writes a value and a mapping or a list at one place, so sops refuses the file", file, f.line)
	case f.value != nil:
		return f.value, nil
	case len(f.indices) > 0:
		return f.list(file)
	}
	m := mapping(f.line)
	for _, k := range slices.Sorted(maps.Keys(f.keys)) {
		n, err := f.keys[k].node(file)
		if err != nil {
			return nil, err
		}
		put(m, k, n)
	}
	return m, nil
}

// list is f, whose children are positions, as a sequence.
func (f *flatNode) list(file string) (*core.Node, error) {
	seq := &core.Node{Shape: core.Sequence, Line: f.line}
	for i := range len(f.indices) {
		c := f.indices[i]
		if c == nil {
			return nil, fmt.Errorf("%s:%d: a list of the sops metadata has no item %d, so sops refuses the file", file, f.line, i)
		}
		n, err := c.node(file)
		if err != nil {
			return nil, err
		}
		seq.Items = append(seq.Items, n)
	}
	return seq, nil
}
