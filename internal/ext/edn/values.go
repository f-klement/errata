package edn

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// reading is the values of one extract request, over its files in order.
// Its counts hold the values together to wire.MaxValues and max_bytes, and
// its spent shares the filter work of core's path reading across the
// files, as a file set's files share it in the yaml kind.
type reading struct {
	s      spec
	limit  int64
	spent  *core.Spent
	out    []wire.Value
	values int
	bytes  int64
}

// newReading is a reading of s with the request's max_bytes.
func newReading(s spec, maxBytes int64) *reading {
	return &reading{s: s, limit: maxBytes, spent: &core.Spent{}, out: []wire.Value{}}
}

// file adds the values of f: its one form read, made core's tree, and the
// spec's path read in it.
func (r *reading) file(f wire.File) error {
	doc, err := parse(f.Data, r.limit)
	if err != nil {
		return fmt.Errorf("%s:%w", f.Path, lineFirst(err))
	}
	b := newBuilder()
	b.spent, b.respelled = r.spent, r.s.respelled
	root, err := b.node(doc, nil)
	if err != nil {
		return fmt.Errorf("%s:%w", f.Path, lineFirst(err))
	}
	vs, err := core.Source{File: f.Path, Limit: r.limit}.EmbeddedValues(r.s.path, core.Embedding{}, core.Reading{Last: core.LastLine(f.Data), Maps: r.s.maps, Fields: r.s.recordsOf}, r.spent, root)
	if err != nil {
		return b.keyNote(err)
	}
	for _, v := range vs {
		if err := r.add(v, b); err != nil {
			return err
		}
	}
	return nil
}

// lineFirst is a reader's refusal as file:line: reason writes it after
// the file, the line first.
func lineFirst(err error) error {
	var re readError
	if errors.As(err, &re) {
		return fmt.Errorf("%d: %s", re.line, re.why)
	}
	return fmt.Errorf(" %w", err)
}

// add adds v to the reply with its condition, the tags of what it holds
// that the program computes, and refuses the values past wire.MaxValues or
// max_bytes in all, counted as errata counts them: each node of a mapping,
// and the bytes of its keys and scalars and of the condition.
func (r *reading) add(v check.Value, b *builder) error {
	w := wire.Value{File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral}
	nodes, size := 1, int64(len(v.Text))
	if v.Data != nil {
		w.Data = toNode(v.Data)
		nodes, size = v.Data.Size()
	} else {
		text := v.Text
		w.Text = &text
	}
	if v.NotLiteral {
		cond, err := b.condition(v)
		if err != nil {
			return err
		}
		if cond != "" {
			w.Condition, size = &cond, size+int64(len(cond))
		} else if b.holdsKeyMarked(v) {
			w.NotLiteral = false
		}
	}
	if r.values += nodes; r.values > wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the path", w.File, w.Line, wire.MaxValues)
	}
	if r.bytes += size; r.bytes > r.limit {
		return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; narrow the path, or set max_bytes: higher", w.File, w.Line, r.limit)
	}
	r.out = append(r.out, w)
	return nil
}

// condition is the tags of what v, a value the program computes, holds,
// each with its #, such as #env or #ig/ref: a scalar's own, and in a
// mapping each scalar's and each collection's, which hold the tags of
// the computed keys they stand under, the outermost first. Each chain is
// read once for v, and the tags of each set of chains at a spot
// (spotTags) once, however many spots hold that set: a spot many maps on
// one line mark holds a chain for each map, and reading every chain of
// the spot for each value cost the values times the maps (18 s for 4000
// maps of 30 tags on a line). A tag merged that v already holds is
// charged to the reading's spent, as spotTags charges each tag it
// walks; a tag new to v is a byte of the reply, held by max_bytes. Past
// core.MaxExpanded the value is refused.
func (b *builder) condition(v check.Value) (string, error) {
	m := &merge{b: b, seen: map[string]bool{}, spots: map[spot]bool{}, read: map[*tagChain]bool{}, sets: map[*spotChains]bool{}}
	if v.Data == nil {
		m.spot(spot{v.At.Line, v.Text})
	} else {
		walkData(v.Data, m.spot)
	}
	if b.over() {
		return "", fmt.Errorf("%s:%d: working out which tags the values hold takes more than %d steps, the limit; narrow the path", v.At.File, v.At.Line, core.MaxExpanded)
	}
	return strings.Join(m.tags, ", "), nil
}

// merge is the condition of one value as condition works it out: its
// tags so far, each once, and the spots, chains and sets of chains it has
// read.
type merge struct {
	b     *builder
	tags  []string
	seen  map[string]bool
	spots map[spot]bool
	read  map[*tagChain]bool
	sets  map[*spotChains]bool
}

// spot merges the tags of the chains at s, when it has not yet and the
// reading is not past its limit.
func (m *merge) spot(s spot) {
	if m.spots[s] || m.b.over() {
		return
	}
	m.spots[s] = true
	cs := m.b.tags[s]
	if len(cs) < 2 {
		for _, c := range cs {
			m.chain(c)
		}
		return
	}
	st := m.b.spotTags(s)
	if m.sets[st] {
		return
	}
	m.sets[st] = true
	m.chain(st.shared)
	for _, t := range st.below {
		m.tag(t)
	}
}

// chain merges the tags of c's links not read yet, the outermost first.
// Every link above a read one is read too, so the walk stops at the
// first.
func (m *merge) chain(c *tagChain) {
	var unread []*tagChain
	for ; c != nil && !m.read[c]; c = c.up {
		m.read[c] = true
		unread = append(unread, c)
	}
	for _, c := range slices.Backward(unread) {
		for _, t := range c.tags {
			m.tag(t)
		}
	}
}

// tag merges t, or charges it when the value holds it already.
func (m *merge) tag(t string) {
	if m.seen[t] {
		m.b.spent.Expanded++
		return
	}
	m.seen[t] = true
	m.tags = append(m.tags, "#"+t)
}

// keyNote adds to err, core's refusal of a path, why errata marked the
// map it names not literal, when it names one builder.mapping marked for
// a number key or the path's spelling alone: core calls such a node one
// the file only computes, and the reader should learn the reason. A map's
// refusal names only its line, so the note goes to a map only when no map
// on that line is marked for another reason.
func (b *builder) keyNote(err error) error {
	msg := err.Error()
	for line, note := range b.mapNotes {
		if !b.computedMaps[line] && strings.Contains(msg, "a mapping at line "+strconv.Itoa(line)+", a node the file only computes") {
			return fmt.Errorf("%w; %s", err, note)
		}
	}
	return err
}

// The notes keyNote gives a map marked for a number key, and for a
// step spelled otherwise than its key.
const (
	numberKeyNote = "errata marks a map so when a key is, or holds, a number written with N or M, an integer written with + or as -0, or a float, since a path names that key as written, 42N and not 42, where clojure.edn finds it by its value"
	respelledNote = "errata marks a map so when the path names a key of its kind in a spelling other than the file prints it in, such as 42N, +42 or 0x2A for 42, since a path names a key as written, where clojure.edn finds it by its value; write the key as the file does"
)

// holdsKeyMarked reports whether v holds a map builder.mapping marked for
// its keys alone. reading.add asks it of a value with no tag in its
// condition, whose one reason to be not literal is then that mark: the
// value is the file's text as written, and only a step that finds no key
// would read it otherwise.
func (b *builder) holdsKeyMarked(v check.Value) bool {
	found := false
	visit := func(s spot) { found = found || b.keyMarked[s] }
	if v.Data == nil {
		visit(spot{v.At.Line, v.Text})
	} else {
		walkData(v.Data, visit)
	}
	return found
}

// walkData calls visit with the spot of each node of d, a collection's
// with no text.
func walkData(d *check.Data, visit func(spot)) {
	visit(spot{d.At.Line, d.Text})
	for _, it := range d.Items {
		walkData(it, visit)
	}
}

// toNode is d as a reply carries it.
func toNode(d *check.Data) *wire.Node {
	n := &wire.Node{Line: d.At.Line}
	switch d.Kind {
	case check.DataScalar:
		text := d.Text
		n.Scalar = &text
	case check.DataMap:
		n.Map = make([]wire.Pair, len(d.Keys))
		for i, k := range d.Keys {
			n.Map[i] = wire.Pair{Key: k, Value: *toNode(d.Items[i])}
		}
	default:
		n.List = make([]wire.Node, len(d.Items))
		for i, it := range d.Items {
			n.List[i] = *toNode(it)
		}
	}
	return n
}
