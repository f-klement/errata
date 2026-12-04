package proto

import (
	"strconv"
	"strings"
	"unicode/utf8"

	eproto "github.com/emicklei/proto"
)

// addOption reads the option o, set in body, into list. A statement
// option starts at its keyword, an option in brackets at the [ or , before
// its name; either ends at the token after its value: ; for a statement, ,
// or ] in brackets. An option whose name is in parentheses names an
// extension, whose type an imported file may declare and errata does not
// read, so its value is the file's text, not literal; so is an aggregate,
// a value in braces. A builtin option set twice in one list is refused, as
// protoc refuses it, unless the option is repeated.
func (b *builder) addOption(list *[]option, o *eproto.Option, body int) error {
	i, eq, err := b.optionAt(o, body)
	if err != nil {
		return err
	}
	opt := option{name: o.Name}
	v, next, err := b.constant(eq + 1)
	if err != nil {
		return err
	}
	if !b.ends(i, next) {
		return b.differ(i)
	}
	if opt.custom() {
		v = item{text: string(b.data[v.off:b.toks[next-1].end]), off: v.off}
	} else if err := b.once(list, opt.name, i); err != nil {
		return err
	}
	opt.value = v
	*list = append(*list, opt)
	return nil
}

// repeated are the builtin options descriptor.proto declares repeated,
// which protoc lets a list set more than once: each setting is a value.
var repeated = map[string]bool{"targets": true, "edition_defaults": true, "declaration": true, "uninterpreted_option": true}

// once refuses the builtin option name, which the option at token i sets
// in list, when list sets it already and it is not repeated. The names
// each list sets are in b.set, so a list of n options costs n lookups, not
// n squared comparisons.
func (b *builder) once(list *[]option, name string, i int) error {
	if repeated[name] {
		return nil
	}
	k := setting{list, name}
	if b.set[k] {
		return b.errorf(b.offAt(i+1), "the option %s is set twice here, which protoc refuses", name)
	}
	b.set[k] = true
	return nil
}

// optionAt finds the option o in body: the index of its keyword, its [ or
// its , and the index of its =, after a name as emicklei/proto names it.
func (b *builder) optionAt(o *eproto.Option, body int) (int, int, error) {
	i, err := b.tokAt(o.Position.Offset, body)
	if err != nil {
		return 0, 0, err
	}
	if b.word(i) != "option" && b.sym(i) != '[' && b.sym(i) != ',' {
		return 0, 0, b.differ(i)
	}
	eq, err := b.equals(i + 1)
	if err != nil {
		return 0, 0, err
	}
	if b.join(i+1, eq-1) != o.Name {
		return 0, 0, b.differ(i)
	}
	return i, eq, nil
}

// ends reports whether token next ends the option that starts at token i.
func (b *builder) ends(i, next int) bool {
	if b.word(i) == "option" {
		return b.sym(next) == ';'
	}
	return b.sym(next) == ',' || b.sym(next) == ']'
}

// constant reads the value at token i: strings one after another, joined;
// an integer, after a minus sign or not, in decimal; a float or inf or nan
// as written; a name, dots and all; or an aggregate in braces as written,
// not literal. It returns the value and the index after it.
func (b *builder) constant(i int) (item, int, error) {
	switch {
	case b.kind(i) == tString:
		return b.strings(i)
	case b.kind(i) == tIdent:
		v, next := b.fullName(i)
		return v, next, nil
	case b.sym(i) == '{':
		end := b.match[i]
		for j := i; j <= end; j++ {
			b.read[j] = true
		}
		return item{text: string(b.data[b.toks[i].off:b.toks[end].end]), off: b.toks[i].off}, end + 1, nil
	}
	return b.number(i)
}

// number reads the number at token i, after a minus sign or not.
func (b *builder) number(i int) (item, int, error) {
	start := i
	neg := b.sym(i) == '-'
	if neg {
		i++
	}
	sign := strings.Repeat("-", btoi(neg))
	switch t := b.kind(i); {
	case t == tInt:
		n, err := intValue(b.text(b.toks[i]))
		if err != nil {
			return item{}, i, b.errorf(b.toks[i].off, "the integer %s does not fit in 64 bits", b.text(b.toks[i]))
		}
		return item{text: signed(n, neg), off: b.offAt(start), literal: true, kind: tInt}, i + 1, nil
	case t == tFloat || neg && (b.word(i) == "inf" || b.word(i) == "nan"):
		return item{text: sign + b.text(b.toks[i]), off: b.offAt(start), literal: true, kind: tFloat}, i + 1, nil
	}
	return item{}, i, b.errorf(b.offAt(start), "an option's value is none of a string, a number, a name and an aggregate")
}

// strings reads the strings that start at token i, one after another,
// as one string with their escapes read. A string that is not UTF-8 then,
// such as the bytes "\xff", is the file's text, not literal: a value is
// text, which those bytes are not. One whose text is not UTF-8 either is
// refused.
func (b *builder) strings(i int) (item, int, error) {
	var s strings.Builder
	start := i
	for ; b.kind(i) == tString; i++ {
		s.WriteString(unquote(b.text(b.toks[i])))
	}
	v := item{text: s.String(), off: b.toks[start].off, literal: true, kind: tString}
	if utf8.ValidString(v.text) {
		return v, i, nil
	}
	v.text, v.literal = string(b.data[v.off:b.toks[i-1].end]), false
	if !utf8.ValidString(v.text) {
		return v, i, b.errorf(v.off, "a string that is not UTF-8, as the file writes it or once its escapes are read, which errata cannot return as text")
	}
	return v, i, nil
}

// fullName reads the name at token i, with each dot and name after it,
// and returns it and the index after it: "" when token i is no name.
func (b *builder) fullName(i int) (item, int) {
	start := i
	for b.kind(i) == tIdent {
		if b.sym(i+1) != '.' || b.kind(i+2) != tIdent {
			i++
			break
		}
		i += 2
	}
	if i == start {
		return item{}, i
	}
	return item{text: b.join(start, i-1), off: b.toks[start].off, literal: true, kind: tIdent}, i
}

// reserved reads the reserved statement at off in body into r: numbers
// and ranges from lo to hi, max being hi, or names, which protoc takes as
// strings in proto2 and proto3 and as names under editions.
func (b *builder) reserved(r *reservedSet, off, body int, lo, hi int64) error {
	i, err := b.keyword(off, body, "reserved")
	if err != nil {
		return err
	}
	b.read[i] = true
	if k := b.kind(i + 1); k == tString || k == tIdent {
		return b.names(r, i+1)
	}
	next, err := b.ranges(&r.numbers, i+1, lo, hi)
	if err == nil && b.sym(next) != ';' {
		err = b.differ(i)
	}
	return err
}

// names reads the reserved names from token i on, a comma between each,
// up to the ;.
func (b *builder) names(r *reservedSet, i int) error {
	want, other := byte(tString), "names"
	if b.editions {
		want, other = tIdent, "strings"
	}
	for ; ; i += 2 {
		if b.kind(i) != want {
			return b.errorf(b.offAt(i), "reserved %s, which protoc refuses in a file of this syntax or edition", other)
		}
		v := item{text: b.text(b.toks[i]), off: b.toks[i].off, literal: true}
		if want == tString {
			v.text = unquote(v.text)
		}
		r.names = append(r.names, v)
		if b.sym(i+1) != ',' {
			return b.endsAt(i + 1)
		}
	}
}

// endsAt is nil when token i is the ; that ends a statement.
func (b *builder) endsAt(i int) error {
	if b.sym(i) != ';' {
		return b.differ(i)
	}
	return nil
}

// ranges reads ranges from token i on, a comma between each, and returns
// the index after the last.
func (b *builder) ranges(list *[]numRange, i int, lo, hi int64) (int, error) {
	for {
		r, next, err := b.numRange(i, lo, hi)
		if err != nil {
			return next, err
		}
		*list = append(*list, r)
		if b.sym(next) != ',' {
			return next, nil
		}
		i = next + 1
	}
}

// numRange reads one range at token i: a number, or two with to between
// them, the second of which may be max, which is hi.
func (b *builder) numRange(i int, lo, hi int64) (numRange, int, error) {
	from, next, err := b.integer(i, lo, hi)
	if err != nil {
		return numRange{}, next, err
	}
	r := numRange{from: from, to: from, item: item{text: strconv.FormatInt(from, 10), off: b.toks[i].off, literal: true}}
	if b.word(next) != "to" {
		return r, next, nil
	}
	if b.word(next+1) == "max" {
		r.to, r.item.text = hi, r.item.text+" to max"
		return r, next + 2, nil
	}
	if r.to, next, err = b.integer(next+1, lo, hi); err != nil {
		return r, next, err
	}
	if r.to < r.from {
		return r, next, b.errorf(r.item.off, "the range %s to %d ends before it starts", r.item.text, r.to)
	}
	if r.to > r.from {
		r.item.text += " to " + strconv.FormatInt(r.to, 10)
	}
	return r, next, nil
}

// extensions reads the extensions statement e of m in body: its ranges,
// which no field of m may take, and its options, which no path selects.
func (b *builder) extensions(m *message, e *eproto.Extensions, body int) error {
	i, err := b.keyword(e.Position.Offset, body, "extensions")
	if err != nil {
		return err
	}
	b.read[i] = true
	next, err := b.ranges(&m.ext, i+1, 1, maxField)
	if err != nil {
		return err
	}
	if !b.closes(next) {
		return b.differ(i)
	}
	var discard []option
	for _, o := range e.Options {
		if err := b.addOption(&discard, o, body); err != nil {
			return err
		}
	}
	return nil
}

// scalar is what a default of a scalar type may be: the kind of its token
// and, for an integer, its bits and whether it may be negative.
type scalar struct {
	kind   byte
	bits   int
	signed bool
}

// scalars are protoc's scalar types. bool takes a name, true or false.
var scalars = map[string]scalar{
	"int32": {tInt, 32, true}, "sint32": {tInt, 32, true}, "sfixed32": {tInt, 32, true},
	"int64": {tInt, 64, true}, "sint64": {tInt, 64, true}, "sfixed64": {tInt, 64, true},
	"uint32": {tInt, 32, false}, "fixed32": {tInt, 32, false},
	"uint64": {tInt, 64, false}, "fixed64": {tInt, 64, false},
	"float": {kind: tFloat}, "double": {kind: tFloat},
	"bool": {kind: tIdent}, "string": {kind: tString}, "bytes": {kind: tString},
}

// checkDefault checks the default o of fd. proto3 has no default, so protoc
// refuses a file that writes one. A default of a scalar type must suit the
// type. Any other type is an enum or a message an imported file may
// declare, so its default's value is the file's text, not literal.
func (b *builder) checkDefault(fd *field, o *option) error {
	if b.proto3 {
		return b.errorf(o.value.off, "a default in proto3, which protoc refuses")
	}
	sc, ok := scalars[fd.typ]
	if !ok {
		o.value.literal = false
		return nil
	}
	if !suits(sc, o.value) {
		return b.errorf(o.value.off, "the default %s does not suit the type %s", strconv.Quote(o.value.text), fd.typ)
	}
	return nil
}

// suits reports whether v may be the default of a field of type sc.
func suits(sc scalar, v item) bool {
	switch sc.kind {
	case tInt:
		return v.kind == tInt && fits(v.text, sc)
	case tFloat:
		return v.kind == tInt || v.kind == tFloat || v.text == "inf" || v.text == "nan"
	case tIdent:
		return v.text == "true" || v.text == "false"
	}
	return v.kind == tString
}

// fits reports whether the integer text fits an integer of sc's bits, and
// is not negative when sc is unsigned.
func fits(text string, sc scalar) bool {
	if sc.signed {
		_, err := strconv.ParseInt(text, 10, sc.bits)
		return err == nil
	}
	_, err := strconv.ParseUint(text, 10, sc.bits)
	return err == nil
}
