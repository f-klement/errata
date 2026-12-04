package proto

import (
	"strings"

	eproto "github.com/emicklei/proto"
)

// declared is what a .proto file declares that a path can select, each value
// read from errata's own tokens of the file.
type declared struct {
	syntax, edition, pkg *item
	options              []option
	messages             []*message
	enums                []*enumType
	services             []*service
}

// option is one option an element sets: its name as the file writes it,
// without blanks, such as go_package or (my.ext).size, and its value.
type option struct {
	name  string
	value item
}

// custom reports whether o names an extension, in parentheses, whose type
// an imported file may declare.
func (o option) custom() bool { return strings.Contains(o.name, "(") }

// message is a message, or the body of a group.
type message struct {
	name     string
	fields   []*field
	messages []*message
	enums    []*enumType
	options  []option
	reserved reservedSet
	ext      []numRange
}

// field is a field of a message: of a oneof in it too, and a group's.
type field struct {
	name    string
	typ     string // the type as the file writes it, without blanks
	number  item
	num     uint64
	options []option
}

// enumType is an enum.
type enumType struct {
	name     string
	values   []*enumValue
	options  []option
	reserved reservedSet
}

// enumValue is a value of an enum.
type enumValue struct {
	name    string
	number  item
	num     int64
	options []option
}

// service is a service.
type service struct {
	name    string
	options []option
	rpcs    []*rpc
}

// rpc is a method of a service, whose value is its name.
type rpc struct {
	name    item
	options []option
}

// reservedSet is what a message or an enum reserves.
type reservedSet struct {
	numbers []numRange
	names   []item
}

// numRange is a range of numbers a message or an enum reserves, or a
// message's extensions take: from from to to, both included; its item is
// the range written one way, 4, 9 to 11 or 20 to max.
type numRange struct {
	from, to int64
	item     item
}

// holds reports whether r holds n.
func (r numRange) holds(n int64) bool { return r.from <= n && n <= r.to }

// The highest field number and enum value protoc takes.
const (
	maxField = 1<<29 - 1
	maxEnum  = 1<<31 - 1
)

// builder reads a file's model from the tree emicklei/proto parsed and
// errata's own tokens of the file. emicklei/proto gives where each
// statement is and what it is; every value is read from the tokens, and
// every statement is checked against them: its keyword and name, the
// braces around it, and, once the whole tree is read, that no = and no
// reserved, extensions or rpc statement of the file went unread. A
// statement the two read differently makes the file unknown.
type builder struct {
	*src
	toks     []token
	at       map[int]int      // the offset of each token to its index
	match    []int            // for each bracket, the index of the one it pairs with
	brace    []int            // for each token, the index of the innermost { around it, or -1
	read     []bool           // the = and keyword tokens read, and every token of an aggregate
	set      map[setting]bool // the builtin options each list sets
	editions bool             // the file states an edition
	proto3   bool             // the file states syntax proto3
}

// setting is a builtin option's name in the list that sets it.
type setting struct {
	list *[]option
	name string
}

// newBuilder is a builder of s's tokens.
func newBuilder(s *src, toks []token) *builder {
	b := &builder{src: s, toks: toks, at: make(map[int]int, len(toks)), match: make([]int, len(toks)), brace: make([]int, len(toks)), read: make([]bool, len(toks)), set: map[setting]bool{}}
	var open, braces []int
	braces = append(braces, -1)
	for i, t := range toks {
		b.at[t.off] = i
		b.brace[i] = braces[len(braces)-1]
		switch b.sym(i) {
		case '(', '[', '{':
			open = append(open, i)
			if b.sym(i) == '{' {
				braces = append(braces, i)
			}
		case ')', ']', '}':
			o := open[len(open)-1]
			open = open[:len(open)-1]
			b.match[o], b.match[i] = i, o
			if b.sym(i) == '}' {
				braces = braces[:len(braces)-1]
			}
		}
	}
	return b
}

// sym is the symbol token i is, or 0 for any other token or one past the
// file's end.
func (b *builder) sym(i int) byte {
	if i >= len(b.toks) || b.toks[i].kind != tSymbol {
		return 0
	}
	return b.data[b.toks[i].off]
}

// word is the text of token i when it is a name, or "".
func (b *builder) word(i int) string {
	if i >= len(b.toks) || b.toks[i].kind != tIdent {
		return ""
	}
	return b.text(b.toks[i])
}

// kind is the kind of token i, or 0 past the file's end.
func (b *builder) kind(i int) byte {
	if i >= len(b.toks) {
		return 0
	}
	return b.toks[i].kind
}

// offAt is the offset of token i, or the file's end past its last.
func (b *builder) offAt(i int) int {
	if i >= len(b.toks) {
		return len(b.data)
	}
	return b.toks[i].off
}

// differ is the error for the statement at token i, which emicklei/proto
// reads another way than errata.
func (b *builder) differ(i int) error {
	return b.errorf(b.offAt(i), "emicklei/proto and errata read the statement here differently, so errata reads nothing of the file")
}

// tokAt is the index of the token at off, which must stand directly in the
// body whose { is token body, -1 for the file's top.
func (b *builder) tokAt(off, body int) (int, error) {
	i, ok := b.at[off]
	if !ok || b.brace[i] != body {
		return 0, b.differ(b.indexNear(off))
	}
	return i, nil
}

// indexNear is the index of the first token at or after off.
func (b *builder) indexNear(off int) int {
	for i, t := range b.toks {
		if t.off >= off {
			return i
		}
	}
	return len(b.toks)
}

// keyword is the index of the token at off, in body, which must be kw.
func (b *builder) keyword(off, body int, kw string) (int, error) {
	i, err := b.tokAt(off, body)
	if err == nil && b.word(i) != kw {
		err = b.differ(i)
	}
	return i, err
}

// opens is the index of the { of the body of the statement whose keyword
// is token kw and whose name, one name, follows it, which must be name.
func (b *builder) opens(kw int, name string) (int, error) {
	if b.word(kw+1) != name || b.sym(kw+2) != '{' {
		return 0, b.differ(kw)
	}
	return kw + 2, nil
}

// bodyAfter is the index of the first { after token i, before any ; or }.
func (b *builder) bodyAfter(i int) (int, error) {
	for j := i + 1; j < len(b.toks); j++ {
		switch b.sym(j) {
		case '{':
			return j, nil
		case ';', '}':
			return 0, b.differ(i)
		}
	}
	return 0, b.differ(i)
}

// equals is the index of the = of the statement that starts at token i,
// the first before any ;, { or }.
func (b *builder) equals(i int) (int, error) {
	for j := i; j < len(b.toks); j++ {
		switch b.sym(j) {
		case '=':
			b.read[j] = true
			return j, nil
		case ';', '{', '}':
			return 0, b.differ(i)
		}
	}
	return 0, b.differ(i)
}

// closes reports whether token i ends a statement: a ;, or options in
// brackets and then a ;.
func (b *builder) closes(i int) bool {
	if b.sym(i) == '[' {
		i = b.match[i] + 1
	}
	return b.sym(i) == ';'
}

// join is the text of tokens from to to, both included, without the blanks
// and comments between them.
func (b *builder) join(from, to int) string {
	var s strings.Builder
	for i := from; i <= to; i++ {
		s.WriteString(b.text(b.toks[i]))
	}
	return s.String()
}

// unread is an error for the first = or statement keyword of the file
// that no statement emicklei/proto parsed took: a statement errata would
// otherwise miss, as a field a message then lacks.
func (b *builder) unread() error {
	for i := range b.toks {
		if !b.read[i] && (b.sym(i) == '=' || b.statement(i)) {
			return b.differ(i)
		}
	}
	return nil
}

// statement reports whether token i is the keyword of a reserved,
// extensions or rpc statement: such a name after a {, a ; or a } or at
// the file's start.
func (b *builder) statement(i int) bool {
	switch b.word(i) {
	case "reserved", "extensions", "rpc":
		return i == 0 || b.sym(i-1) == '{' || b.sym(i-1) == ';' || b.sym(i-1) == '}'
	}
	return false
}

// build reads the model of the file emicklei/proto parsed as p.
func (b *builder) build(p *eproto.Proto) (*declared, error) {
	f := &declared{}
	for _, e := range p.Elements {
		if err := b.top(f, e); err != nil {
			return nil, err
		}
	}
	return f, b.unread()
}

// top reads one element of the file's top.
func (b *builder) top(f *declared, e eproto.Visitee) error {
	switch e := e.(type) {
	case *eproto.Syntax:
		return b.syntax(f, e.Position.Offset)
	case *eproto.Edition:
		return b.edition(f, e.Position.Offset)
	case *eproto.Package:
		return b.pkg(f, e.Position.Offset)
	case *eproto.Option:
		return b.addOption(&f.options, e, -1)
	case *eproto.Message:
		return b.addMessage(&f.messages, e, -1)
	case *eproto.Enum:
		return b.addEnum(&f.enums, e, -1)
	case *eproto.Service:
		return b.addService(f, e)
	}
	return nil
}

// syntax reads the syntax statement at off, which must be the file's
// first: proto2 or proto3.
func (b *builder) syntax(f *declared, off int) error {
	v, err := b.first(off, "syntax")
	if err == nil && v.text != "proto2" && v.text != "proto3" {
		err = b.errorf(v.off, "the syntax is %q; protoc reads proto2 and proto3", v.text)
	}
	f.syntax, b.proto3 = &v, v.text == "proto3"
	return err
}

// edition reads the edition statement at off, which must be the file's
// first, such as 2023.
func (b *builder) edition(f *declared, off int) error {
	v, err := b.first(off, "edition")
	f.edition, b.editions = &v, true
	return err
}

// first reads the statement at off, kw = "string";, which protoc takes
// only as the file's first statement.
func (b *builder) first(off int, kw string) (item, error) {
	i, err := b.keyword(off, -1, kw)
	if err != nil {
		return item{}, err
	}
	if i != 0 {
		return item{}, b.errorf(off, "the %s statement comes after another; protoc takes it only as the file's first", kw)
	}
	eq, err := b.equals(i)
	if err != nil || b.kind(eq+1) != tString {
		return item{}, b.differ(i)
	}
	v, next, err := b.strings(eq + 1)
	if err == nil && b.sym(next) != ';' {
		err = b.differ(i)
	}
	return v, err
}

// pkg reads the package statement at off, of which a file has one.
func (b *builder) pkg(f *declared, off int) error {
	i, err := b.keyword(off, -1, "package")
	if err != nil {
		return err
	}
	if f.pkg != nil {
		return b.errorf(off, "a second package statement, which protoc refuses")
	}
	v, next := b.fullName(i + 1)
	if v.text == "" || b.sym(next) != ';' {
		return b.differ(i)
	}
	f.pkg = &v
	return nil
}

// addMessage reads the message or extend m in body into list; an extend
// adds fields to a message an imported file may declare, so it is read
// and checked against the tokens, and kept out of list.
func (b *builder) addMessage(list *[]*message, m *eproto.Message, body int) error {
	kw := "message"
	if m.IsExtend {
		kw = "extend"
	}
	i, err := b.keyword(m.Position.Offset, body, kw)
	if err != nil {
		return err
	}
	inner, err := b.messageBrace(i, m)
	if err != nil {
		return err
	}
	if m.IsExtend {
		return b.extend(m, inner)
	}
	msg := &message{name: m.Name}
	if err := b.elements(msg, m.Elements, inner); err != nil {
		return err
	}
	*list = append(*list, msg)
	return nil
}

// extend reads the extend m, whose { is token body, and keeps nothing of
// it. A group in it is refused: protoc declares the group's message beside
// the extend, where a path would select it, and errata does not keep it.
func (b *builder) extend(m *eproto.Message, body int) error {
	for _, e := range m.Elements {
		if g, ok := e.(*eproto.Group); ok {
			return b.errorf(g.Position.Offset, "a group in an extend, whose message protoc declares beside the extend and errata does not read")
		}
	}
	return b.elements(&message{}, m.Elements, body)
}

// messageBrace is the { of m, whose keyword is token i: after its one name
// for a message, after the name of the message it extends for an extend.
func (b *builder) messageBrace(i int, m *eproto.Message) (int, error) {
	if m.IsExtend {
		return b.bodyAfter(i)
	}
	return b.opens(i, m.Name)
}

// elements reads the elements of a message's body, whose { is token body,
// into m.
func (b *builder) elements(m *message, list []eproto.Visitee, body int) error {
	for _, e := range list {
		if err := b.element(m, e, body); err != nil {
			return err
		}
	}
	return nil
}

// element reads one element of a message's body.
func (b *builder) element(m *message, e eproto.Visitee, body int) error {
	switch e := e.(type) {
	case *eproto.NormalField:
		return b.addField(m, e.Field, body)
	case *eproto.MapField:
		return b.addField(m, e.Field, body)
	case *eproto.Group:
		return b.group(m, e, body)
	case *eproto.Oneof:
		return b.oneof(m, e, body)
	}
	return b.declaration(m, e, body)
}

// declaration reads an element of a message's body that is no field.
func (b *builder) declaration(m *message, e eproto.Visitee, body int) error {
	switch e := e.(type) {
	case *eproto.Message:
		return b.addMessage(&m.messages, e, body)
	case *eproto.Enum:
		return b.addEnum(&m.enums, e, body)
	case *eproto.Option:
		return b.addOption(&m.options, e, body)
	case *eproto.Reserved:
		return b.reserved(&m.reserved, e.Position.Offset, body, 1, maxField)
	case *eproto.Extensions:
		return b.extensions(m, e, body)
	}
	return nil
}

// addField reads the field f, whose statement is in body, into m.
func (b *builder) addField(m *message, f *eproto.Field, body int) error {
	i, err := b.tokAt(f.Position.Offset, body)
	if err != nil {
		return err
	}
	fd, eq, err := b.field(i, f.Name)
	if err != nil {
		return err
	}
	if !b.closes(eq + 2) {
		return b.differ(i)
	}
	fd.typ = b.join(i, eq-2)
	m.fields = append(m.fields, fd)
	return b.fieldOptions(fd, f.Options, body)
}

// field reads the field whose statement emicklei/proto places at token i,
// its type or group, up to its number: its name before the =, which must
// be name, and its number after it. It returns the field and the index of
// the =.
func (b *builder) field(i int, name string) (*field, int, error) {
	eq, err := b.equals(i)
	if err != nil {
		return nil, 0, err
	}
	if eq < i+2 || b.word(eq-1) != name || b.kind(eq+1) != tInt {
		return nil, 0, b.differ(i)
	}
	// emicklei/proto refuses a field number past 64 bits before this.
	n, _ := intValue(b.text(b.toks[eq+1]))
	return &field{name: name, number: item{text: signed(n, false), off: b.toks[eq+1].off, literal: true}, num: n}, eq, nil
}

// fieldOptions reads the options in brackets after fd into it, and checks
// its default.
func (b *builder) fieldOptions(fd *field, list []*eproto.Option, body int) error {
	for _, o := range list {
		if err := b.addOption(&fd.options, o, body); err != nil {
			return err
		}
		if last := &fd.options[len(fd.options)-1]; last.name == "default" {
			if err := b.checkDefault(fd, last); err != nil {
				return err
			}
		}
	}
	return nil
}

// group reads the group g in body: a field named as protoc names it, its
// name in lower case, and a message of its name with its body's elements.
func (b *builder) group(m *message, g *eproto.Group, body int) error {
	i, err := b.keyword(g.Position.Offset, body, "group")
	if err != nil {
		return err
	}
	fd, eq, err := b.field(i, g.Name)
	if err != nil {
		return err
	}
	fd.name, fd.typ = strings.ToLower(g.Name), "group"
	m.fields = append(m.fields, fd)
	inner, err := b.bodyAfter(eq)
	if err != nil {
		return err
	}
	msg := &message{name: g.Name}
	m.messages = append(m.messages, msg)
	return b.elements(msg, g.Elements, inner)
}

// oneof reads the oneof o in body: its fields are m's, and its options are
// read and checked but no path selects them.
func (b *builder) oneof(m *message, o *eproto.Oneof, body int) error {
	i, err := b.keyword(o.Position.Offset, body, "oneof")
	if err != nil {
		return err
	}
	inner, err := b.opens(i, o.Name)
	if err != nil {
		return err
	}
	var discard []option
	for _, e := range o.Elements {
		if err := b.oneofElement(m, e, inner, &discard); err != nil {
			return err
		}
	}
	return nil
}

// oneofElement reads one element of a oneof's body, its option into opts,
// the one list of the oneof's options, so that a singular option set twice
// in the body is refused.
func (b *builder) oneofElement(m *message, e eproto.Visitee, body int, opts *[]option) error {
	switch e := e.(type) {
	case *eproto.OneOfField:
		return b.addField(m, e.Field, body)
	case *eproto.Group:
		return b.group(m, e, body)
	case *eproto.Option:
		return b.addOption(opts, e, body)
	}
	return nil
}

// addEnum reads the enum e in body into list.
func (b *builder) addEnum(list *[]*enumType, e *eproto.Enum, body int) error {
	i, err := b.keyword(e.Position.Offset, body, "enum")
	if err != nil {
		return err
	}
	inner, err := b.opens(i, e.Name)
	if err != nil {
		return err
	}
	en := &enumType{name: e.Name}
	*list = append(*list, en)
	for _, el := range e.Elements {
		if err := b.enumElement(en, el, inner); err != nil {
			return err
		}
	}
	return nil
}

// enumElement reads one element of an enum's body.
func (b *builder) enumElement(en *enumType, e eproto.Visitee, body int) error {
	switch e := e.(type) {
	case *eproto.EnumField:
		return b.enumValue(en, e, body)
	case *eproto.Option:
		return b.addOption(&en.options, e, body)
	case *eproto.Reserved:
		return b.reserved(&en.reserved, e.Position.Offset, body, -maxEnum-1, maxEnum)
	}
	return nil
}

// enumValue reads the value v of an enum, name = number, and its options.
func (b *builder) enumValue(en *enumType, v *eproto.EnumField, body int) error {
	i, err := b.tokAt(v.Position.Offset, body)
	if err != nil {
		return err
	}
	eq, err := b.equals(i)
	if err != nil || eq != i+1 || b.word(i) != v.Name {
		return b.differ(i)
	}
	n, next, err := b.integer(eq+1, -maxEnum-1, maxEnum)
	if err != nil {
		return err
	}
	if !b.closes(next) {
		return b.differ(i)
	}
	ev := &enumValue{name: v.Name, number: item{text: signed(abs(n), n < 0), off: b.offAt(eq + 1), literal: true}, num: n}
	en.values = append(en.values, ev)
	return b.elementOptions(&ev.options, v.Elements, body)
}

// elementOptions reads the options among elements, an enum value's in its
// brackets, into list.
func (b *builder) elementOptions(list *[]option, elements []eproto.Visitee, body int) error {
	for _, el := range elements {
		if o, ok := el.(*eproto.Option); ok {
			if err := b.addOption(list, o, body); err != nil {
				return err
			}
		}
	}
	return nil
}

// abs is the magnitude of n.
func abs(n int64) uint64 {
	if n < 0 {
		return uint64(-n)
	}
	return uint64(n)
}

// integer reads the integer at token i, after a minus sign or not, which
// must lie from lo to hi, and returns it and the index after it.
func (b *builder) integer(i int, lo, hi int64) (int64, int, error) {
	neg := b.sym(i) == '-'
	if neg {
		i++
	}
	if b.kind(i) != tInt {
		return 0, i, b.errorf(b.offAt(i), "an integer is missing here")
	}
	text := b.text(b.toks[i])
	u, err := intValue(text)
	if err != nil || u > 1<<63 {
		return 0, i, b.errorf(b.toks[i].off, "the number %s lies outside %d to %d", b.join(i-btoi(neg), i), lo, hi)
	}
	n := int64(u) //nolint:gosec // u is at most 1<<63, checked above
	if neg {
		n = -n
	}
	if n < lo || n > hi {
		return 0, i, b.errorf(b.toks[i].off, "the number %s lies outside %d to %d", b.join(i-btoi(neg), i), lo, hi)
	}
	return n, i + 1, nil
}

// btoi is 1 for true and 0 for false.
func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}

// addService reads the service s at the file's top.
func (b *builder) addService(f *declared, s *eproto.Service) error {
	i, err := b.keyword(s.Position.Offset, -1, "service")
	if err != nil {
		return err
	}
	inner, err := b.opens(i, s.Name)
	if err != nil {
		return err
	}
	sv := &service{name: s.Name}
	f.services = append(f.services, sv)
	for _, e := range s.Elements {
		if err := b.serviceElement(sv, e, inner); err != nil {
			return err
		}
	}
	return nil
}

// serviceElement reads one element of a service's body.
func (b *builder) serviceElement(sv *service, e eproto.Visitee, body int) error {
	switch e := e.(type) {
	case *eproto.Option:
		return b.addOption(&sv.options, e, body)
	case *eproto.RPC:
		return b.addRPC(sv, e, body)
	}
	return nil
}

// addRPC reads the method r in body, its name and the options in its body.
func (b *builder) addRPC(sv *service, r *eproto.RPC, body int) error {
	i, err := b.keyword(r.Position.Offset, body, "rpc")
	if err != nil {
		return err
	}
	if b.word(i+1) != r.Name {
		return b.differ(i)
	}
	b.read[i] = true
	m := &rpc{name: item{text: r.Name, off: b.toks[i+1].off, literal: true}}
	sv.rpcs = append(sv.rpcs, m)
	if len(r.Options) == 0 {
		return nil
	}
	inner, err := b.bodyAfter(i)
	if err != nil {
		return err
	}
	for _, o := range r.Options {
		if err := b.addOption(&m.options, o, inner); err != nil {
			return err
		}
	}
	return nil
}
