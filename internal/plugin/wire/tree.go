package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
)

// A value handed over whole is read in one pass over its tokens. Read
// through strict, each level of a tree read its own bytes four times
// (their member names, the decode, the required members and their count),
// and each of those reads went down through every level below it, which
// encoding/json then handed to the next level's own read: a tree d levels
// deep cost about d squared, 186 MB for 400 levels around a 10 KB string
// (#424). treeReader reads the tokens of a node, and of every node and
// pair below it, once, and holds each level to what strict held it to, in
// the same order, with the same errors (TestTheTreeIsRefusedAsStrictDid).
//
// What strict did to one level, and treeReader does in its place, as
// encoding/json reads with Go 1.27 (on encoding/json/v2, in its v1 mode):
//
//   - A value that is not an object is refused ("an object is required").
//   - A member written twice or named in another case is refused before
//     anything else of the level (namesWritten), wherever it stands.
//   - Then the first error of the decode of the members, in their order:
//     a member the level does not define, a member of the wrong JSON type,
//     or the refusal of a node or pair below. A null leaves its member
//     unset. encoding/json returns the error of a type's own UnmarshalJSON
//     as it is, so the refusal of a node deep in a tree names the struct
//     and member of that node alone, such as "json: cannot unmarshal
//     string into Go struct field plain.line of type int", and its offset
//     counts from the start of that node.
//   - Then a required member left out is refused, and a node that holds
//     other than two members.
type treeReader struct {
	d *json.Decoder
	// err is the first error of the tokens themselves, which ends the
	// read. encoding/json hands UnmarshalJSON only a valid JSON value, so
	// only a caller that calls it by hand can meet one.
	err error
}

// plainName is the name of the struct encoding/json read a node or a pair
// into through strict, the type plain each UnmarshalJSON declared, which
// a type error names as the struct its member is in.
const plainName = "plain"

// The member names of a node and of a pair, as their json tags name them.
var (
	nodeNames = jsonNames(reflect.TypeFor[Node]())
	pairNames = jsonNames(reflect.TypeFor[Pair]())
)

// The types of a node's and a pair's members, as a type error names them.
var (
	intType    = reflect.TypeFor[int]()
	stringType = reflect.TypeFor[string]()
)

// readTree reads data, one JSON value, with read, which reads the value
// from its first token.
func readTree[T any](data []byte, v *T, read func(*treeReader, json.Token, *T) error) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	r := &treeReader{d: d}
	err := read(r, r.token(), v)
	if r.err != nil {
		return r.err
	}
	return err
}

// level is what treeReader learns of one object, a node or a pair, as it
// reads it: where it starts in the input, its member names in their
// order, and the first error of the decode of its members, after which
// treeReader only reads past them.
type level struct {
	start int64
	names []string
	err   error
}

// fail makes err, when not nil, the level's error. Once it has one,
// object reads no more of its members, so it is the first.
func (l *level) fail(err error) {
	if err != nil {
		l.err = err
	}
}

// verdict is the level's error, in strict's order: a name written twice or
// in another case of names, then the decode's error, then a member of
// required left out.
func (l *level) verdict(names []string, required ...string) error {
	if err := namesWritten(l.names, names); err != nil {
		return err
	}
	if l.err != nil {
		return l.err
	}
	for _, n := range required {
		if !slices.Contains(l.names, n) {
			return fmt.Errorf("the member %q is missing", n)
		}
	}
	return nil
}

// token is the next token, nil once the tokens have failed.
func (r *treeReader) token() json.Token {
	if r.err != nil {
		return nil
	}
	tok, err := r.d.Token()
	if err != nil {
		r.err = err
		return nil
	}
	return tok
}

// more says whether the object or array being read holds another member.
func (r *treeReader) more() bool {
	return r.err == nil && r.d.More()
}

// skip reads past the rest of the value tok starts.
func (r *treeReader) skip(tok json.Token) {
	for depth := nesting(tok); depth > 0 && r.err == nil; {
		depth += nesting(r.token())
	}
}

// open starts a level at tok, which must open an object; when it does not,
// open reads past the value and refuses it.
func (r *treeReader) open(tok json.Token) (*level, error) {
	if tok != json.Delim('{') {
		r.skip(tok)
		return nil, errors.New("an object is required")
	}
	return &level{start: r.d.InputOffset() - 1}, nil
}

// member reads the next member's name into l and returns it with the first
// token of its value.
func (r *treeReader) member(l *level) (string, json.Token) {
	name, _ := r.token().(string)
	l.names = append(l.names, name)
	return name, r.token()
}

// unknown keeps the refusal of a member the level does not define and
// reads past its value.
func (r *treeReader) unknown(l *level, name string, tok json.Token) {
	l.fail(fmt.Errorf("json: unknown field %q", name))
	r.skip(tok)
}

// mistyped keeps the type error of field, whose value tok starts, read as
// value into t, and reads past the value. Its offset is where encoding/json
// would have stopped in the level's own bytes: past a literal, or past the
// opening of an object or an array.
func (r *treeReader) mistyped(l *level, field string, tok json.Token, value string, t reflect.Type) {
	l.fail(&json.UnmarshalTypeError{Value: value, Type: t, Offset: r.d.InputOffset() - l.start, Struct: plainName, Field: field})
	r.skip(tok)
}

// kind is the JSON type of the value tok starts, as a type error names it.
func kind(tok json.Token) string {
	switch tok.(type) {
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "bool"
	}
	if tok == json.Delim('[') {
		return "array"
	}
	return "object"
}

// object reads the members of the object tok opens, each with member,
// until one fails: from there on it only reads past them, so the level's
// error is the first of its decode.
func (r *treeReader) object(tok json.Token, member func(l *level, name string, tok json.Token)) (*level, error) {
	l, err := r.open(tok)
	if err != nil {
		return nil, err
	}
	for r.more() {
		name, tok := r.member(l)
		if l.err != nil {
			r.skip(tok)
			continue
		}
		member(l, name, tok)
	}
	r.token()
	return l, nil
}

// node reads into n a node whose first token is tok, and every node below
// it.
func (r *treeReader) node(tok json.Token, n *Node) error {
	l, err := r.object(tok, func(l *level, name string, tok json.Token) { r.nodeMember(l, name, tok, n) })
	if err != nil {
		return err
	}
	if err := l.verdict(nodeNames, "line"); err != nil {
		return err
	}
	if len(l.names) != 2 {
		return errors.New("a node holds line and exactly one of scalar, map and list")
	}
	return nil
}

// nodeMember reads the member name of a node, whose value tok starts,
// into n.
func (r *treeReader) nodeMember(l *level, name string, tok json.Token, n *Node) {
	switch name {
	case "line":
		r.line(l, tok, n)
	case "scalar":
		r.scalar(l, tok, n)
	case "map":
		n.Map = readList(r, l, name, tok, (*treeReader).pair)
	case "list":
		n.List = readList(r, l, name, tok, (*treeReader).node)
	default:
		r.unknown(l, name, tok)
	}
}

// line reads a node's line, an int, from tok.
func (r *treeReader) line(l *level, tok json.Token, n *Node) {
	switch t := tok.(type) {
	case nil:
	case json.Number:
		v, err := strconv.ParseInt(string(t), 10, strconv.IntSize)
		if err != nil {
			r.mistyped(l, "line", tok, "number "+string(t), intType)
			return
		}
		n.Line = int(v)
	default:
		r.mistyped(l, "line", tok, kind(tok), intType)
	}
}

// scalar reads a node's scalar, a string or null, from tok.
func (r *treeReader) scalar(l *level, tok json.Token, n *Node) {
	switch t := tok.(type) {
	case nil:
		n.Scalar = nil
	case string:
		n.Scalar = &t
	default:
		r.mistyped(l, "scalar", tok, kind(tok), stringType)
	}
}

// readList reads the member field of l, a list whose first token is tok,
// each element with read: nil for null, empty and not nil for []. An
// element read refuses ends the decode of l's members with its error.
func readList[T any](r *treeReader, l *level, field string, tok json.Token, read func(*treeReader, json.Token, *T) error) []T {
	if tok == nil {
		return nil
	}
	if tok != json.Delim('[') {
		r.mistyped(l, field, tok, kind(tok), reflect.TypeFor[[]T]())
		return nil
	}
	out := []T{}
	for r.more() {
		var e T
		if err := read(r, r.token(), &e); err != nil {
			l.fail(err)
			r.skip(json.Delim('['))
			return nil
		}
		out = append(out, e)
	}
	r.token()
	return out
}

// pair reads into p a pair of a mapping node whose first token is tok, and
// every node below it.
func (r *treeReader) pair(tok json.Token, p *Pair) error {
	l, err := r.object(tok, func(l *level, name string, tok json.Token) {
		switch name {
		case "key":
			r.key(l, tok, p)
		case "value":
			l.fail(r.node(tok, &p.Value))
		default:
			r.unknown(l, name, tok)
		}
	})
	if err != nil {
		return err
	}
	return l.verdict(pairNames, "key", "value")
}

// key reads a pair's key, a string, from tok.
func (r *treeReader) key(l *level, tok json.Token, p *Pair) {
	switch t := tok.(type) {
	case nil:
	case string:
		p.Key = t
	default:
		r.mistyped(l, "key", tok, kind(tok), stringType)
	}
}
