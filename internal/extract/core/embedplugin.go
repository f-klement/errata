package core

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
)

// maxKeyBytes is the most of a synthetic path's key a step sends: the
// plugin's messages print the path, and errata bounds a reply's stdout by
// its longest path for each value (docs/plugin-protocol.md, Bounds), so a
// key of a megabyte would lift that bound past use. A longer key keeps its
// end, where a file name's extension is.
const maxKeyBytes = 256

// fromPlugin sends the strings nodes are, each at the lineMap at its index
// and with the key at its index in names, to st's plugin in one extract
// request, and returns the plugin's values, each at the line of the outer
// file where its string starts, and not literal where the plugin or the
// file marks it (ADR 0040). No string starts no plugin, so allow_empty
// decides. A string selected twice, as through an alias, is sent once and
// its values are returned for each selection.
func (r *reading) fromPlugin(st pluginStep, nodes []*Node, at []lineMap, names []string) ([]check.Value, error) {
	if len(nodes) == 0 {
		return []check.Value{}, nil
	}
	// path.Clean and no filepath.ToSlash: a plugin built from this repository
	// links core, and may link no function that reaches out of its request
	// beyond the rows its tests read (plugintest.Plugin.HoldOffline). A
	// config writes a file with /.
	s := stringSet{outer: path.Clean(r.File), fileOf: map[*Node]int{}, used: map[string]bool{}}
	for i, n := range nodes {
		line := r.line(at[i], n.Line)
		if err := r.isText(n, line, st.format); err != nil {
			return nil, err
		}
		if err := r.send(&s, n, names[i], line); err != nil {
			return nil, err
		}
	}
	vs, err := st.reader.ReadStrings(r.ctx, s.files, r.limit)
	if none := (*check.NoValue)(nil); errors.As(err, &none) {
		if k := slices.IndexFunc(nodes, func(n *Node) bool { return n.NotLiteral }); k >= 0 {
			return nil, r.computedString(s.lines[k])
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", r.File, r.chain, err)
	}
	return r.placed(&s, nodes, vs)
}

// computedString refuses a plugin's step that finds no value in a string
// at line the file only computes, as one under a tag errata does not know:
// the plugin read what the file wrote, not what the loader makes of it,
// so no value is not the file's, as a built in step refuses a path that
// selects nothing in such a node (missed).
func (r *reading) computedString(line int) error {
	return fmt.Errorf("%s: %s: the plugin finds no value in the string at line %d, a string the file only computes, so that it holds nothing there is not the file's; select a value outside it", r.File, r.chain, line)
}

// stringSet is the strings a plugin's step sends: the files so far, the
// file each string node is sent as, the paths taken, and for each node
// selected, its file and its line in the outer file, whose path is outer.
type stringSet struct {
	outer  string
	files  []StringFile
	fileOf map[*Node]int
	used   map[string]bool
	sel    []int
	lines  []int
}

// send adds n, a string at line with the key name, to s, as a file of its
// own unless s holds it already, its bytes counted against max_bytes with
// every document in a string the reading parsed.
func (r *reading) send(s *stringSet, n *Node, name string, line int) error {
	i, ok := s.fileOf[n]
	if !ok {
		if r.bytes += int64(len(n.Text)); r.bytes > r.limit {
			return fmt.Errorf("%s: %s: the strings sent to the plugin and the documents in strings hold more than %d bytes in all, the extractor's max_bytes; narrow the paths, or set max_bytes: higher", r.File, r.chain, r.limit)
		}
		i = len(s.files)
		s.fileOf[n] = i
		s.files = append(s.files, StringFile{Path: s.path(name), Data: []byte(n.Text)})
	}
	s.sel = append(s.sel, i)
	s.lines = append(s.lines, line)
	return nil
}

// path is the synthetic path of a string with the key name: the outer
// file, then the key's names as path segments, so a plugin that reads a
// file's extension or base name reads the key's last name, as a
// ConfigMap's data key config.hcl. A key s already sent under, as the same
// key in two documents of the outer file, takes #2, #3 and so on after it.
func (s *stringSet) path(name string) string {
	if name == "" {
		name = "$"
	}
	if len(name) > maxKeyBytes {
		name = ".../" + keyEnd(name)
	}
	p := s.outer + "/" + name
	for n := 2; s.used[p]; n++ {
		p = s.outer + "/" + name + "#" + strconv.Itoa(n)
	}
	s.used[p] = true
	return p
}

// byFile is vs, the plugin's values, by the file of s each is in, or the
// refusal of a value in none of them.
func (r *reading) byFile(s *stringSet, vs []check.Value) ([][]check.Value, error) {
	byFile := make([][]check.Value, len(s.files))
	index := make(map[string]int, len(s.files))
	for i, f := range s.files {
		index[f.Path] = i
	}
	for _, v := range vs {
		i, ok := index[v.At.File]
		if !ok {
			return nil, fmt.Errorf("%s: %s: the plugin returned a value in %s, which is none of the strings sent", r.File, r.chain, strconv.Quote(v.At.File))
		}
		byFile[i] = append(byFile[i], v)
	}
	return byFile, nil
}

// keyEnd is the end of name, a name longer than maxKeyBytes, in at most
// maxKeyBytes bytes: its last segments whole, or when its last segment
// alone is longer, that segment's end from the start of a character. So
// the cut makes no empty segment, no . and no .., which a path drops or
// reads as a step up: keySegment writes none, and the end of a segment
// longer than maxKeyBytes keeps at least maxKeyBytes-3 of its bytes. A
// name is UTF-8, since keySegment escapes any other byte, so a character
// starts at most 3 bytes after the cut.
func keyEnd(name string) string {
	cut := len(name) - maxKeyBytes
	if name[cut-1] == '/' {
		return name[cut:]
	}
	if i := strings.IndexByte(name[cut:], '/'); i >= 0 {
		return name[cut+i+1:]
	}
	for !utf8.RuneStart(name[cut]) {
		cut++
	}
	return name[cut:]
}

// placed is vs, the plugin's values in s's files, in the order of the
// selections, each selection's values at the outer file and the line its
// string starts on, every node of a value's data too, and not literal
// when the string node is.
func (r *reading) placed(s *stringSet, nodes []*Node, vs []check.Value) ([]check.Value, error) {
	byFile, err := r.byFile(s, vs)
	if err != nil {
		return nil, err
	}
	out := []check.Value{}
	for k, i := range s.sel {
		if len(byFile[i]) == 0 && nodes[k].NotLiteral {
			return nil, r.computedString(s.lines[k])
		}
		for _, v := range byFile[i] {
			at := check.Location{File: r.File, Line: s.lines[k]}
			v.At, v.NotLiteral = at, v.NotLiteral || nodes[k].NotLiteral
			v.Data = dataAt(v.Data, at)
			out = append(out, v)
		}
		if len(out) > MaxValues {
			return nil, TooManyValues(r.File)
		}
	}
	return out, nil
}

// dataAt is a copy of d with it and every node below it at at, nil for
// nil. A copy, since a string selected twice shares its values' data.
func dataAt(d *check.Data, at check.Location) *check.Data {
	if d == nil {
		return nil
	}
	c := *d
	c.At = at
	c.Items = make([]*check.Data, len(d.Items))
	for i, it := range d.Items {
		c.Items[i] = dataAt(it, at)
	}
	return &c
}

// keyNames is the key of each of sel, nodes of the documents roots, after
// prefix: the keys of the mappings and the indexes of the sequences on the
// way to it from its root, each a path segment (keySegment), the first path
// a walk in document order finds. A node no walk reaches, which no path
// selects, has prefix alone. A name keeps no more of its end than path
// reads (keyTail), and the walk keeps each node's parent, not its name,
// and stops at the last node of sel, so a long key above many members
// costs time and memory linear in the documents.
func keyNames(roots, sel []*Node, prefix string) []string {
	want := make(map[*Node]int, len(sel))
	for _, n := range sel {
		want[n] = -1
	}
	w := keyWalk{want: want, seen: map[*Node]bool{}}
	for _, root := range roots {
		if w.found == len(want) {
			break
		}
		w.walk(root)
	}
	segs := map[int]string{}
	out := make([]string, len(sel))
	for i, n := range sel {
		out[i] = prefix
		if k := want[n]; k >= 0 {
			out[i] = w.name(k, prefix, segs)
		}
	}
	return out
}

// keyWalk is keyNames's walk: each node visited, in document order, with
// its parent's index among them, the index in want of each node of sel
// visited, and how many of them the walk has found.
type keyWalk struct {
	visits []visit
	want   map[*Node]int
	seen   map[*Node]bool
	found  int
}

// visit is a node on keyNames's walk: its parent's index among the visits,
// -1 for a root, and its index among the parent's members, an item of a
// sequence when item.
type visit struct {
	n      *Node
	parent int
	at     int
	item   bool
}

// walk visits root and every node below it in document order, each once,
// until every node of want is found. A frame is a visit's index and its
// next member, so the walk holds the way down, not every member of it.
func (w *keyWalk) walk(root *Node) {
	type frame struct{ k, next int }
	var frames []frame
	add := func(v visit) {
		if w.seen[v.n] {
			return
		}
		w.seen[v.n] = true
		k := len(w.visits)
		w.visits = append(w.visits, v)
		if _, ok := w.want[v.n]; ok {
			w.want[v.n], w.found = k, w.found+1
		}
		frames = append(frames, frame{k, 0})
	}
	add(visit{n: root, parent: -1})
	for len(frames) > 0 && w.found < len(w.want) {
		f := &frames[len(frames)-1]
		n := w.visits[f.k].n
		switch i := f.next; {
		case i < len(n.Vals):
			f.next++
			add(visit{n: n.Vals[i], parent: f.k, at: i})
		case i < len(n.Items):
			f.next++
			add(visit{n: n.Items[i], parent: f.k, at: i, item: true})
		default:
			frames = frames[:len(frames)-1]
		}
	}
}

// name is the key of the visit at k after prefix, built from k up and
// cut once it is longer than path keeps (keyTail). segs holds the segment
// of each visit already built, so a long key above many members is
// escaped once.
func (w *keyWalk) name(k int, prefix string, segs map[int]string) string {
	name := ""
	for ; w.visits[k].parent >= 0 && len(name) <= maxKeyBytes; k = w.visits[k].parent {
		seg, ok := segs[k]
		if !ok {
			seg = w.segment(k)
			segs[k] = seg
		}
		name = keyTail(joinKey(keyTail(seg), name))
	}
	if len(name) <= maxKeyBytes {
		name = keyTail(joinKey(keyTail(prefix), name))
	}
	return name
}

// segment is the path segment of the visit at k: its key in its parent's
// mapping, or its index in its parent's sequence.
func (w *keyWalk) segment(k int) string {
	v := w.visits[k]
	if v.item {
		return "[" + strconv.Itoa(v.at) + "]"
	}
	return keySegment(w.visits[v.parent].n.Keys[v.at])
}

// keyTail is the last maxKeyBytes+1 bytes of name, or name when it is no
// longer: what path reads of a name, which cuts one longer than
// maxKeyBytes by its last maxKeyBytes and the byte before them, so a name
// keyNames cuts makes the path the whole name would.
func keyTail(name string) string {
	if len(name) > maxKeyBytes+1 {
		return name[len(name)-maxKeyBytes-1:]
	}
	return name
}

// joinKey is name, then a /, then rest, or either alone when the other is
// empty, as a root's name is its prefix.
func joinKey(name, rest string) string {
	switch {
	case name == "":
		return rest
	case rest == "":
		return name
	}
	return name + "/" + rest
}

// keySegment is key as one segment of a synthetic path. A byte a path cannot
// hold or a plugin could read as more than a name is written %XX, as a
// URL writes it: /, which would split the key, \, a separator on Windows,
// a control character, a direction control or a line or paragraph
// separator, which would act on a terminal that prints a message naming
// the path, a byte that is not UTF-8, which JSON cannot carry, and % and
// #, which the escapes and a second string's suffix write. The empty key,
// . and .., which a path would drop or read as a step up, are written ”
// and %2E.
func keySegment(key string) string {
	switch key {
	case "":
		return "''"
	case ".", "..":
		return strings.Repeat("%2E", len(key))
	}
	var b strings.Builder
	for i := 0; i < len(key); {
		c, size := utf8.DecodeRuneInString(key[i:])
		if escaped(c, size) {
			for _, x := range []byte(key[i : i+size]) {
				fmt.Fprintf(&b, "%%%02X", x)
			}
		} else {
			b.WriteString(key[i : i+size])
		}
		i += size
	}
	return b.String()
}

// escaped is whether keySegment writes the rune c, size bytes long, as %XX.
func escaped(c rune, size int) bool {
	return c == utf8.RuneError && size == 1 || strings.ContainsRune(`/\%#`, c) || check.HoldsControl(string(c))
}
