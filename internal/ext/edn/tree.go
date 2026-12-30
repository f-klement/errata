package edn

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/extract/core"
)

// instant is the #inst element of line whose form is inner: a string
// clojure.instant reads as a date, as its text. errata refuses one past
// what it reads alike: a year before 1583, which Java's calendar counts in
// the Julian calendar, and a leap second.
func instant(inner *form, line int) (*form, error) {
	if inner.kind != kindString {
		return nil, readError{line, "#inst tags a string, such as #inst \"2026-12-22T10:00:00Z\""}
	}
	if _, err := instMillis(inner.text); err != nil {
		return nil, readError{line, fmt.Sprintf("#inst %s: %v", core.Quote(inner.text), err)}
	}
	return &form{kind: kindInst, line: line, text: inner.text}, nil
}

// uuidText is the form of a UUID errata reads: 8-4-4-4-12 hexadecimal
// digits. Java reads others, such as 1-1-1-1-1, as another text.
var uuidText = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// uuid is the #uuid element of line whose form is inner: a string of a
// UUID's 36 characters, as its text.
func uuid(inner *form, line int) (*form, error) {
	if inner.kind != kindString || !uuidText.MatchString(inner.text) {
		return nil, readError{line, "#uuid tags a string of 32 hexadecimal digits in groups of 8, 4, 4, 4 and 12, such as #uuid \"f81d4fae-7dec-11d0-a765-00a0c91e6bf6\""}
	}
	return &form{kind: kindUUID, line: line, text: inner.text}, nil
}

// instReader reads the text of an #inst by clojure.instant's grammar:
// YYYY, then -MM, -DD, THH, :MM, :SS and .fraction each after the one
// before, then Z or an offset ±HH:MM, each part left out from where one is.
type instReader struct {
	s string
	i int
}

// digits reads n ASCII digits.
func (r *instReader) digits(n int) (int, bool) {
	if r.i+n > len(r.s) {
		return 0, false
	}
	v := 0
	for _, c := range []byte(r.s[r.i : r.i+n]) {
		if !isDigit(c) {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	r.i += n
	return v, true
}

// next reads c when it stands next.
func (r *instReader) next(c byte) bool {
	if r.i < len(r.s) && r.s[r.i] == c {
		r.i++
		return true
	}
	return false
}

// instFields are the year, month, day, hour, minute and second of an
// #inst, and its nanoseconds and offset in minutes east of UTC.
type instFields struct {
	at     [6]int
	nanos  int
	offset int
}

// instMillis is the milliseconds since 1970 UTC that clojure.edn reads s,
// an #inst's text, as, or why errata refuses it.
func instMillis(s string) (int64, error) {
	r := &instReader{s: s}
	f, ok := r.fields()
	if !ok || r.i != len(s) {
		return 0, errors.New("not a date clojure.instant reads, such as 2026-12-22 or 2026-12-22T10:00:00.5+01:00")
	}
	if err := f.check(); err != nil {
		return 0, err
	}
	t := time.Date(f.at[0], time.Month(f.at[1]), f.at[2], f.at[3], f.at[4], f.at[5], 0, time.UTC)
	return t.UnixMilli() + int64(f.nanos/1e6) - int64(f.offset)*60000, nil
}

// fields reads every part of the text that is there.
func (r *instReader) fields() (instFields, bool) {
	f := instFields{at: [6]int{0, 1, 1, 0, 0, 0}}
	var ok bool
	if f.at[0], ok = r.digits(4); !ok {
		return f, false
	}
	k := 1
	for ; k < 6 && r.next("--T::"[k-1]); k++ {
		if f.at[k], ok = r.digits(2); !ok {
			return f, false
		}
	}
	if k == 6 && r.next('.') {
		if f.nanos, ok = r.fraction(); !ok {
			return f, false
		}
	}
	f.offset, ok = r.zone()
	return f, ok
}

// fraction reads the digits of a fraction of a second, as nanoseconds
// from its first nine.
func (r *instReader) fraction() (int, bool) {
	start := r.i
	for r.i < len(r.s) && isDigit(r.s[r.i]) {
		r.i++
	}
	if r.i == start {
		return 0, false
	}
	v, _ := strconv.Atoi((r.s[start:r.i] + "000000000")[:9])
	return v, true
}

// zone reads Z, an offset, or nothing, as minutes east of UTC.
func (r *instReader) zone() (int, bool) {
	if r.i == len(r.s) || r.next('Z') {
		return 0, true
	}
	sign := map[byte]int{'+': 1, '-': -1}[r.s[r.i]]
	r.i++
	h, okH := r.digits(2)
	colon := r.next(':')
	m, okM := r.digits(2)
	ok := sign != 0 && okH && colon && okM
	return sign * (h*60 + m), ok && h <= 23 && m <= 59
}

// check refuses a part out of its range, as clojure.instant does, and a
// year before 1583 or a leap second.
func (f instFields) check() error {
	days := time.Date(f.at[0], time.Month(f.at[1])+1, 0, 0, 0, 0, 0, time.UTC).Day()
	switch {
	case f.at[0] < 1583:
		return errors.New("a year before 1583, which Java's calendar counts in the Julian calendar")
	case f.at[1] < 1 || f.at[1] > 12, f.at[2] < 1 || f.at[2] > days:
		return errors.New("no such day")
	case f.at[3] > 23 || f.at[4] > 59 || f.at[5] > 59:
		return errors.New("no such time of day; errata reads no leap second")
	}
	return nil
}

// equality is f's sum: two forms clojure.edn reads as equal have the same
// one, so a set or a map that holds two refuses. Unequal forms with one sum
// would need a collision of FNV-128a, which makes a refusal too and never a
// value.
func (f *form) equality() [16]byte {
	if f.sum == nil {
		h := fnv.New128a()
		f.writeEquality(h)
		var s [16]byte
		h.Sum(s[:0])
		f.sum = &s
	}
	return *f.sum
}

// writeEquality writes to h what decides f's equality: its class and the
// value it reads as, then its items' sums, in order for a list or a
// vector, which are equal to each other, and sorted for a map or a set.
func (f *form) writeEquality(h io.Writer) {
	class, text := f.value()
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(text)))
	_, _ = h.Write([]byte{class})
	_, _ = h.Write(n[:])
	_, _ = h.Write([]byte(text))
	var sums [][16]byte
	switch f.kind {
	case kindMap:
		for i := 0; i < len(f.items); i += 2 {
			k, v := f.items[i].equality(), f.items[i+1].equality()
			sums = append(sums, fnvOf(k[:], v[:]))
		}
		slices.SortFunc(sums, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
	case kindSet:
		for _, it := range f.items {
			sums = append(sums, it.equality())
		}
		slices.SortFunc(sums, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
	default:
		for _, it := range f.items {
			sums = append(sums, it.equality())
		}
	}
	for _, s := range sums {
		_, _ = h.Write(s[:])
	}
}

// fnvOf is the FNV-128a sum of parts written one after the other.
func fnvOf(parts ...[]byte) [16]byte {
	h := fnv.New128a()
	for _, p := range parts {
		h.Write(p)
	}
	var s [16]byte
	h.Sum(s[:0])
	return s
}

// value is f's class of equality and the text of its value in it: an
// integer's digits, whether written with N or not; a double's bits, 0.0
// and -0.0 alike; a decimal's digits without trailing zeros, so 1.0M is
// 1M; an #inst's milliseconds, as Java's Date holds it; a UUID in lower
// case.
func (f *form) value() (byte, string) {
	switch f.kind {
	case kindInt:
		return 'i', normalInt(f.text)
	case kindFloat:
		return 'd', doubleBits(f.text)
	case kindDecimal:
		return 'm', normalDecimal(f.text)
	case kindChar:
		r, _ := charValue(f.text)
		return 'c', string(r)
	case kindInst:
		ms, _ := instMillis(f.text)
		return 'I', strconv.FormatInt(ms, 10)
	case kindUUID:
		return 'u', strings.ToLower(f.text)
	case kindTagged:
		return 't', f.tag
	default:
		return classes[f.kind], f.text
	}
}

// classes are the classes of equality of the kinds value names none for:
// a form of one is equal only to a form of the same class and text, which
// is "" for a collection. A list and a vector are of one class.
var classes = map[kind]byte{kindNil: 'n', kindBool: 'b', kindString: 's', kindKeyword: 'k', kindSymbol: 'y', kindVector: 'q', kindList: 'q', kindMap: 'M', kindSet: 'S'}

// doubleBits is the bits of the double a float's text reads as, in
// hexadecimal, -0.0 read as 0.0, which is no other key here.
func doubleBits(text string) string {
	v, _ := strconv.ParseFloat(text, 64)
	if v == 0 {
		v = 0
	}
	return strconv.FormatUint(math.Float64bits(v), 16)
}

// normalInt is an integer's digits with its sign, without + or N, and 0
// for -0.
func normalInt(text string) string {
	text = strings.TrimSuffix(strings.TrimPrefix(text, "+"), "N")
	if text == "-0" {
		return "0"
	}
	return text
}

// normalDecimal is a decimal's value as digits without leading or
// trailing zeros and the power of ten they are multiplied by.
func normalDecimal(text string) string {
	n, _ := splitNumber(text)
	exp, _ := strconv.ParseInt(strings.TrimPrefix(n.exp, "+"), 10, 64)
	digits := strings.TrimLeft(n.whole+n.frac, "0")
	exp -= int64(len(n.frac))
	for strings.HasSuffix(digits, "0") {
		digits = digits[:len(digits)-1]
		exp++
	}
	if digits == "" {
		return "0"
	}
	sign := ""
	if n.sign == "-" {
		sign = "-"
	}
	return sign + digits + "e" + strconv.FormatInt(exp, 10)
}

// printed is f written as one text, as a path names a map key that is no
// keyword, string or symbol: a scalar as written, a string in quotes, a
// tagged element as its tag, a space and the form it tags printed, and a
// collection's items printed with one space between.
func printed(f *form) string {
	var sb strings.Builder
	printTo(&sb, f)
	return sb.String()
}

// printTo writes f printed to sb. Every level writes into the one sb, so a
// key nested a thousand levels deep costs its size once; a text built at
// each level and copied into the level above cost the depth times the
// size (806 times a key of 10 KB in 800 vectors).
func printTo(sb *strings.Builder, f *form) {
	if br, ok := brackets[f.kind]; ok {
		sb.WriteString(br[0])
		for i, it := range f.items {
			if i > 0 {
				sb.WriteByte(' ')
			}
			printTo(sb, it)
		}
		sb.WriteString(br[1])
		return
	}
	switch f.kind {
	case kindTagged:
		sb.WriteString("#" + f.tag + " ")
		printTo(sb, f.items[0])
	case kindString:
		writeQuoted(sb, f.text)
	case kindInst:
		sb.WriteString("#inst ")
		writeQuoted(sb, f.text)
	case kindUUID:
		sb.WriteString("#uuid ")
		writeQuoted(sb, f.text)
	default:
		sb.WriteString(f.text)
	}
}

// brackets open and close each kind of collection as printed.
var brackets = map[kind][2]string{kindVector: {"[", "]"}, kindList: {"(", ")"}, kindMap: {"{", "}"}, kindSet: {"#{", "}"}}

// printedEscapes are a string's escapes as printed: its quote, backslash and
// line ends.
var printedEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)

// writeQuoted writes s to sb as an EDN string, quoted and escaped.
func writeQuoted(sb *strings.Builder, s string) {
	sb.WriteByte('"')
	_, _ = printedEscapes.WriteString(sb, s)
	sb.WriteByte('"')
}

// segment is the path step that names the map key k: a string's content,
// and any other key printed, so a keyword as written, its colon included,
// and a symbol as written.
func segment(k *form) string {
	if k.kind == kindString {
		return k.text
	}
	return printed(k)
}

// spot is where a value a reply carries stands: its line and its text, ""
// for a collection.
type spot struct {
	line int
	text string
}

// builder turns forms into core's tree, and keeps the tag chains of each
// node it marks not literal, which name the condition of its value, and
// the spots of the maps it marks for their keys alone (keyMarked), with ""
// as the text, when it marks the map for a number key (numberKey) or for
// a step spelled otherwise (respelled). mapNotes holds
// why it marked the map of each such line, computedMaps the lines of the
// maps it marks for another reason. spots holds each spot's tags once
// condition has asked for them, shared by every spot of the same chains
// (sets), and spent is the reading's, which the work of the conditions is
// charged to.
type builder struct {
	tags         map[spot][]*tagChain
	marked       map[spotChain]bool
	chains       map[chainKey]*tagChain
	keyMarked    map[spot]bool
	mapNotes     map[int]string
	computedMaps map[int]bool
	spots        map[spot]*spotChains
	sets         map[string]*spotChains
	respelled    kinds
	spent        *core.Spent
}

// tagChain is the tags that make a node not literal: one tagged
// element's tag, or the tags of the computed keys of one map, and up, the
// chain of the computed keys that map stands under. Every node under a map
// shares its chain, so a key of a thousand tags costs its size once, not
// once for each value under it: a copy of the tags at each node cost the
// tags times the values (31 MB for a file of 6 KB), and a search of each
// spot's copy their square. id is its place among the builder's chains.
type tagChain struct {
	tags  []string
	up    *tagChain
	depth int
	id    int
}

// chainKey is a chain's identity: the chain above it and its own tags,
// joined by a space, which no tag holds. Two maps with the same computed
// keys under one chain share theirs, so a spot many such maps mark holds
// one chain and not one for each map.
type chainKey struct {
	up   *tagChain
	tags string
}

// spotChain is a chain kept at a spot, kept once.
type spotChain struct {
	s spot
	c *tagChain
}

// newBuilder is a builder with nothing marked yet, charging a reading of
// its own.
func newBuilder() *builder {
	return &builder{tags: map[spot][]*tagChain{}, marked: map[spotChain]bool{}, chains: map[chainKey]*tagChain{}, keyMarked: map[spot]bool{},
		mapNotes: map[int]string{}, computedMaps: map[int]bool{}, spots: map[spot]*spotChains{}, sets: map[string]*spotChains{}, spent: &core.Spent{}}
}

// chain is the chain of tags under up, made once.
func (b *builder) chain(up *tagChain, tags []string) *tagChain {
	k := chainKey{up, strings.Join(tags, " ")}
	c, ok := b.chains[k]
	if !ok {
		c = &tagChain{tags: tags, up: up, depth: depthOf(up) + 1, id: len(b.chains)}
		b.chains[k] = c
	}
	return c
}

// depthOf is the links of chain c, 0 for none.
func depthOf(c *tagChain) int {
	if c == nil {
		return 0
	}
	return c.depth
}

// spotChains is the tags of the chains of a spot that holds two or more:
// shared, the deepest chain all of them stand under (nil for none), and
// below, the tags of the links under it, each once, the outermost first
// and the chains in the order they were marked.
type spotChains struct {
	shared *tagChain
	below  []string
}

// spotTags is the tags of the chains at s, which holds two or more,
// worked out once for every spot that holds the same chains in the same
// order. The spots of a line that stand both inside and outside a big
// computed key map hold the same chains, and working out each spot's
// below anew copied that map's tags once for each text on the line (2.7 GB
// for 80 KB on one line). Each link and tag it walks, and each step of
// sharedChain, is charged to b.spent, which bounds spots whose chains
// differ but share a deep chain below their shared one; it stops once
// past the limit, and condition refuses.
func (b *builder) spotTags(s spot) *spotChains {
	if st, ok := b.spots[s]; ok {
		return st
	}
	cs := b.tags[s]
	var key []byte
	for _, c := range cs {
		key = binary.AppendVarint(key, int64(c.id))
	}
	st, ok := b.sets[string(key)]
	if !ok {
		st = b.tagsBelow(cs)
		b.sets[string(key)] = st
	}
	b.spots[s] = st
	return st
}

// tagsBelow is the spotChains of the chains cs.
func (b *builder) tagsBelow(cs []*tagChain) *spotChains {
	shared, steps := sharedChain(cs)
	b.spent.Expanded += steps
	st := &spotChains{shared: shared}
	walked, seen := map[*tagChain]bool{st.shared: true}, map[string]bool{}
	for _, c := range cs {
		var links []*tagChain
		for ; !walked[c] && !b.over(); c = c.up {
			walked[c] = true
			links = append(links, c)
			b.spent.Expanded += 1 + len(c.tags)
		}
		for _, c := range slices.Backward(links) {
			for _, t := range c.tags {
				if !seen[t] {
					seen[t] = true
					st.below = append(st.below, t)
				}
			}
		}
	}
	return st
}

// over reports whether the conditions have spent more than the
// reading's limit, core.MaxExpanded.
func (b *builder) over() bool {
	return b.spent.Expanded > core.MaxExpanded
}

// sharedChain is the deepest chain every chain of cs stands under or is,
// nil for none, and the steps it took. It lifts the deepest links a level
// at a time, each link once, until one is left.
func sharedChain(cs []*tagChain) (*tagChain, int) {
	at, open, deepest := map[int][]*tagChain{}, map[*tagChain]bool{}, 0
	for _, c := range cs {
		if !open[c] {
			open[c] = true
			at[c.depth] = append(at[c.depth], c)
			deepest = max(deepest, c.depth)
		}
	}
	left, steps := len(open), 0
	for d := deepest; left > 1; d-- {
		for _, c := range at[d] {
			steps++
			left--
			if !open[c.up] {
				open[c.up] = true
				at[d-1] = append(at[d-1], c.up)
				left++
			}
		}
		at[d] = nil
	}
	for d := deepest; d > 0; d-- {
		steps++
		if len(at[d]) == 1 {
			return at[d][0], steps
		}
	}
	return nil, steps
}

// node is f as core's node. under is the chain of the computed keys f
// stands under, which make all of it not literal. It spends f: each item
// is dropped from f once its node is built, so the collector may take the
// forms while the rest of the tree is built, and a dense file never holds
// its forms and its whole tree at once (about 1.8 times the json reader's
// peak when it did).
func (b *builder) node(f *form, under *tagChain) (*core.Node, error) {
	if under != nil && f.kind >= kindVector {
		b.mark(spot{f.line, ""}, under)
	}
	switch f.kind {
	case kindVector, kindList, kindSet:
		n := &core.Node{Shape: core.Sequence, Line: f.line, NotLiteral: under != nil, Items: make([]*core.Node, 0, len(f.items))}
		for i, it := range f.items {
			c, err := b.node(it, under)
			if err != nil {
				return nil, err
			}
			f.items[i] = nil
			n.Items = append(n.Items, c)
		}
		return n, nil
	case kindMap:
		return b.mapping(f, under)
	default:
		return b.scalar(f, under), nil
	}
}

// scalarTypes are the types a filter compares scalars by; every other
// scalar, a keyword, a symbol and a character among them, is a string.
var scalarTypes = map[kind]core.ScalarType{kindNil: core.TypeNull, kindBool: core.TypeBool, kindInt: core.TypeNumber, kindFloat: core.TypeNumber, kindDecimal: core.TypeNumber}

// numberForms marks each kind of number as Clojure's; every other scalar
// is core.FormText.
var numberForms = map[kind]core.Form{kindInt: core.FormClojure, kindFloat: core.FormClojure, kindDecimal: core.FormClojure}

// scalar is the scalar f as core's node, marked not literal when it is a
// tagged element or stands under a computed key. A number is of
// core.FormClojure, so a filter compares it as Clojure's = and == do:
// 42N equals 42, and 1.50M against 1.5 is unknown.
func (b *builder) scalar(f *form, under *tagChain) *core.Node {
	n := &core.Node{Shape: core.Scalar, Type: scalarTypes[f.kind], Form: numberForms[f.kind], Text: f.text, Line: f.line}
	tags := under
	if f.kind == kindTagged {
		tags = b.chain(under, []string{f.tag})
	}
	if tags != nil {
		n.NotLiteral = true
		b.mark(spot{f.line, f.text}, tags)
	}
	return n
}

// suffixed reports whether f is a number written with a suffix: an
// integer with N, or a decimal, whose M is always written.
func suffixed(f *form) bool {
	return f.kind == kindDecimal || f.kind == kindInt && strings.HasSuffix(f.text, "N")
}

// numberKey reports whether f is, or holds, a number a path would not
// name by its value: one suffixed, an integer written otherwise than
// normalInt writes it, such as +42 or -0, or a float, which clojure.edn
// finds by its double, 1.50 by 1.5 and 1e3 by 1000.0.
func numberKey(f *form) bool {
	if suffixed(f) || f.kind == kindFloat || f.kind == kindInt && normalInt(f.text) != f.text {
		return true
	}
	return slices.ContainsFunc(f.items, numberKey)
}

// mark keeps c as a chain of the value at s.
func (b *builder) mark(s spot, c *tagChain) {
	if k := (spotChain{s, c}); !b.marked[k] {
		b.marked[k] = true
		b.tags[s] = append(b.tags[s], c)
	}
}

// mapping is the map f as core's mapping, each key named by its segment.
// A key that holds a tagged element is computed: the program may compute
// any key, the one a step names among them, and so replace the value the
// file writes under it. So a map with a computed key is marked not
// literal, and so is every value in it, each with the tags of the map's
// computed keys: a step that finds no key there refuses, and a value a
// step finds is not the file's either. A map with a number key
// (numberKey) is marked not literal too, its spot kept in keyMarked: a
// path names that key as written, 42N or +42, where clojure.edn finds it
// by 42 as well, so a step that finds no key there refuses rather than
// read the file as holding none. So is a map with a key of a kind the
// path names by a step spelled otherwise, 42N for the key 42 or [1,2]
// for [1 2] (spec.respelled), which clojure.edn finds there and a path
// does not. A map marked for another reason has its line kept in
// computedMaps, so keyNote gives no map on that line the number's or
// the spelling's reason. Two keys with one segment are refused, since a path could
// not tell them apart.
func (b *builder) mapping(f *form, under *tagChain) (*core.Node, error) {
	m := core.NewMapping(f.line)
	childTags, numbered := b.keys(f, under)
	m.NotLiteral = childTags != nil || numbered
	for i := 0; i < len(f.items); i += 2 {
		k, v := f.items[i], f.items[i+1]
		seg := segment(k)
		if _, ok := m.Field[seg]; ok {
			return nil, readError{k.line, fmt.Sprintf("the map opened at line %d holds two keys that a path names %s, such as a string and a symbol of one text; errata cannot tell them apart", f.line, core.Quote(seg))}
		}
		c, err := b.node(v, childTags)
		if err != nil {
			return nil, err
		}
		f.items[i], f.items[i+1] = nil, nil
		m.Set(seg, c)
	}
	return m, nil
}

// keys reads the keys of the map f, under the chain under: the chain its
// values stand under, and whether the map refuses a miss for its keys
// alone: for a number key, or for a key of a kind the path names by a
// step spelled otherwise (spec.respelled). It keeps the map's spot in
// keyMarked and its note in mapNotes for such a map, and its line in
// computedMaps for a chain. A line's last map so marked gives its note.
func (b *builder) keys(f *form, under *tagChain) (*tagChain, bool) {
	var keyTags []string
	numbered, respelled := false, false
	for i := 0; i < len(f.items); i += 2 {
		keyTags = tagsIn(f.items[i], keyTags)
		numbered = numbered || numberKey(f.items[i])
		respelled = respelled || b.respelled.has(f.items[i].kind)
	}
	childTags := under
	if keyTags != nil {
		childTags = b.chain(under, distinct(keyTags))
	}
	if childTags != nil {
		b.computedMaps[f.line] = true
	}
	return childTags, b.markKeys(f.line, numbered, respelled)
}

// markKeys keeps the spot and the note of the map at line when it has a
// number key or a key the path names by another spelling, and reports
// whether it has either.
func (b *builder) markKeys(line int, numbered, respelled bool) bool {
	switch {
	case numbered:
		b.mapNotes[line] = numberKeyNote
	case respelled:
		b.mapNotes[line] = respelledNote
	default:
		return false
	}
	b.keyMarked[spot{line, ""}] = true
	return true
}

// distinct is tags with each tag once, in the order of its first.
func distinct(tags []string) []string {
	seen := make(map[string]bool, len(tags))
	out := tags[:0]
	for _, t := range tags {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// tagsIn adds the tags of the tagged elements f holds, or is, to tags.
func tagsIn(f *form, tags []string) []string {
	if f.kind == kindTagged {
		return append(tags, f.tag)
	}
	for _, it := range f.items {
		tags = tagsIn(it, tags)
	}
	return tags
}
