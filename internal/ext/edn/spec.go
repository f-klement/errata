package edn

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the edn kind: the path read in each file's form,
// and what it hands over, as the yaml kind's as and fields say.
// respelled is the kinds of key its steps name in a spelling other than
// a file prints the key in (respelling).
type spec struct {
	text      string
	path      core.Path
	as        string
	fields    []wire.KeyValue
	maps      bool
	recordsOf []core.Field
	respelled kinds
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path   *string         `json:"path"`
	As     *string         `json:"as"`
	Fields []wire.KeyValue `json:"fields"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice; the path, as and fields are checked as the
// yaml kind checks its own, once each keyword step is quoted.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required; write $ for the file's whole form")
	}
	s := spec{text: *r.Path, fields: r.Fields}
	if r.As != nil {
		s.as = *r.As
	}
	if err := s.check(); err != nil {
		return spec{}, err
	}
	return s, nil
}

// check reads the path, as and fields with core's checks, and refuses a
// fields key written twice.
func (s *spec) check() error {
	var err error
	if s.path, err = core.CheckPath(Name, keywordSteps(s.text)); err != nil {
		return readAs(err, s.text)
	}
	s.respelled = respelledIn(keywordSteps(s.text))
	if s.maps, err = core.CheckAs(Name, s.as); err != nil {
		return err
	}
	fields := map[string]string{}
	for _, kv := range s.fields {
		if _, ok := fields[kv.Key]; ok {
			return fmt.Errorf("fields names the field %s twice", strconv.Quote(kv.Key))
		}
		fields[kv.Key] = keywordSteps(kv.Value)
		s.respelled |= respelledIn(fields[kv.Key])
	}
	if s.fields == nil {
		fields = nil
	}
	s.recordsOf, err = core.CheckFields(Name, s.as, fields)
	return err
}

// kinds is a set of kinds of form, one bit each.
type kinds uint32

// has reports whether k is in ks.
func (ks kinds) has(k kind) bool { return ks&(1<<k) != 0 }

// collections is every kind of collection: a list equals a vector, so a
// step written as one may name the other.
const collections = kinds(1<<kindVector | 1<<kindList | 1<<kindMap | 1<<kindSet)

// printedAtoms is every kind of scalar whose key a step may name in
// another spelling, whatever the step's text: \u0061 for \a, or
// #inst "2020-01-01" for #inst "2020-01-01T00:00:00Z".
const printedAtoms = kinds(1<<kindString | 1<<kindChar | 1<<kindInst | 1<<kindUUID)

// respelledIn is the kinds of key the quoted steps of path, a path with
// its keyword steps quoted, name in a spelling other than a file prints
// the key in (respelling). A filter's literal is no step: only a
// text alone in its brackets is. core has checked path, so every quote
// closes and every escape is RFC 9535's.
func respelledIn(path string) kinds {
	var ks kinds
	for i := 0; i < len(path); i++ {
		if path[i] != '\'' && path[i] != '"' {
			continue
		}
		end := quoteEnd(path, i)
		if strings.HasSuffix(strings.TrimRight(path[:i], " "), "[") && strings.HasPrefix(strings.TrimLeft(path[end:], " "), "]") {
			ks |= respelling(unescaped(path[i+1 : end-1]))
		}
		i = end - 1
	}
	return ks
}

// respelling is the kinds of key a step named name may name in a
// spelling other than the file prints the key in, none for most:
// clojure.edn finds the key 42 by 42N, +42, 0x2A, 052, 2r101010, 84/2 and
// " 42", and [1 2] by [1N 2] and [1,2] (babashka 1.13.232), where a path
// names a key by its text. A name errata's reader refuses is unreadKinds'.
func respelling(name string) kinds {
	f, err := parse([]byte(name), int64(len(name)+1)*bytesPerForm)
	if err != nil {
		return unreadKinds(name)
	}
	return formKinds(f, name)
}

// formKinds is the kinds of key the step name, read as f, may name in
// another spelling. A step that is a string, a character, an #inst, a
// #uuid or a collection may name a key of its kind written otherwise,
// such as \u0061 for \a, (1) for [1] or #{2 1} for #{1 2}, so it is so
// whatever its text. Any other step is so when it is, or holds, an
// integer written otherwise than normalInt writes it, or is not the text
// it prints as; its kind is then the key's. A float or a decimal finds
// only a key of its kind, whose map numberKey marks already.
func formKinds(f *form, name string) kinds {
	switch {
	case f.kind >= kindVector:
		return collections
	case printedAtoms.has(f.kind):
		return 1 << f.kind
	case !otherInt(f) && printed(f) == name:
		return 0
	}
	return 1 << f.kind
}

// unreadKinds is the kinds of key a step named name, which errata's
// reader refuses, may name: clojure.edn reads more than EDN, and reads a
// name's first form and stops, so it finds [1] by [0x1], [1/1], [\o101]
// or [1] x, (:a) by [:a]x, \u0008 by \backspace, #uuid
// "00000001-0001-0001-0001-000000000001" by #uuid "1-1-1-1-1", "A" by
// "\101", foo by foo bar or ^:m foo, and nil by an empty step (Clojure
// 1.12.8). So it is the kind of the first form and every kind a byte of
// the name may open or write in clojure.edn (unreadMarks), when errata's
// reader reads that form (leading). When it does not, errata cannot tell
// what clojure.edn reads, #_0x1 foo finds foo, so it is every kind.
func unreadKinds(name string) kinds {
	f := leading(name)
	if f == nil {
		return allKinds
	}
	ks := formKinds(f, name)
	for _, m := range unreadMarks {
		if strings.ContainsAny(name, m.bytes) {
			ks |= m.kinds
		}
	}
	return ks
}

// allKinds is every kind of form.
const allKinds = kinds(1<<(kindSet+1) - 1)

// unreadMarks are the kinds of form clojure.edn may read where a name
// holds one of bytes: a digit a number, a bracket a collection, a
// backslash a character, # an #inst or a #uuid, and a quote a string.
var unreadMarks = []struct {
	bytes string
	kinds kinds
}{
	{"0123456789", 1 << kindInt},
	{"([{", collections},
	{`\`, 1 << kindChar},
	{"#", 1<<kindInst | 1<<kindUUID}, // ##Inf is a float (numberKey), #{ and #:a{ hold a brace
	{`"`, 1 << kindString},
}

// otherInt reports whether f is, or holds, an integer written otherwise
// than normalInt writes it, such as 42N, +42 or -0.
func otherInt(f *form) bool {
	return f.kind == kindInt && normalInt(f.text) != f.text || slices.ContainsFunc(f.items, otherInt)
}

// unescaped is the text of a quoted step whose content is body, its
// escapes read as core reads them: those of a JSON string, and \' for '.
func unescaped(body string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c == '\\' && body[i+1] == '\'':
			b.WriteByte('\'')
			i++
		case c == '\\':
			b.WriteString(body[i : i+2])
			i++
		case c == '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	var s string
	_ = json.Unmarshal([]byte(b.String()), &s)
	return s
}

// readAs adds to err, core's refusal of a path, how errata read text when
// it quoted a keyword step of it.
func readAs(err error, text string) error {
	if quoted := keywordSteps(text); quoted != text {
		return fmt.Errorf("%w (errata reads the path %s as %s, each keyword step quoted)", err, core.Quote(text), core.Quote(quoted))
	}
	return err
}

// keywordSteps is the path text with each keyword step written bare, a
// colon at the path's start or after a dot and the keyword's name, written
// in brackets and quotes, as core's grammar reads a key with a colon:
// :aliases.:test reads as [':aliases'][':test']. A keyword's name here
// holds letters, digits and *+-_?$%&#:/, and no ., which separates steps,
// and no =, <, > or !, which a filter compares with; write any other
// keyword quoted, such as [':a.b']. Quoted text is left as it is.
func keywordSteps(text string) string {
	var b []byte
	for i := 0; i < len(text); {
		end := i + 1
		switch c := text[i]; {
		case c == '\'' || c == '"':
			end = quoteEnd(text, i)
			b = append(b, text[i:end]...)
		case keywordStep(text, i):
			end = keywordEnd(text, i+1)
			b = append(dropDot(b), "['"+text[i:end]+"']"...)
		default:
			b = append(b, c)
		}
		i = end
	}
	return string(b)
}

// dropDot is b without the dot that ends it, which a keyword step in
// brackets does not take, but whole when two dots end it: .. is a
// recursive descent, which core then refuses as such.
func dropDot(b []byte) []byte {
	if bytes.HasSuffix(b, []byte("..")) {
		return b
	}
	return bytes.TrimSuffix(b, []byte("."))
}

// keywordStep reports whether a keyword step written bare starts at byte
// i of text: a colon at the start or after a dot, before a character a
// keyword's name holds.
func keywordStep(text string, i int) bool {
	return text[i] == ':' && (i == 0 || text[i-1] == '.') && keywordRune(firstRune(text[i+1:]))
}

// quoteEnd is the byte after the quoted text that opens at byte i, or the
// end of text when nothing closes it. A backslash escapes the byte after
// it.
func quoteEnd(text string, i int) int {
	for j := i + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case text[i]:
			return j + 1
		}
	}
	return len(text)
}

// keywordEnd is the byte after the keyword name that starts at byte i.
func keywordEnd(text string, i int) int {
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !keywordRune(r) {
			break
		}
		i += size
	}
	return i
}

// keywordRune reports whether a keyword step written bare holds r.
func keywordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("*+-_?$%&#:/", r)
}

// firstRune is the first character of s, utf8.RuneError when s is empty,
// which no keyword holds.
func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// fieldMap is fields as core takes them, as written, nil when the spec
// sets none.
func (s spec) fieldMap() map[string]string {
	if s.fields == nil {
		return nil
	}
	m := make(map[string]string, len(s.fields))
	for _, kv := range s.fields {
		m[kv.Key] = kv.Value
	}
	return m
}

// description is what the spec's values are: flat, mappings or records as
// its as says, and some of them not literal, since a tagged element is.
func (s spec) description() wire.Description {
	_, names := core.TreeShape(s.as, s.fieldMap())
	if names == nil {
		names = []string{}
	}
	shape := wire.ShapeFlat
	switch s.as {
	case "map":
		shape = wire.ShapeMap
	case "record":
		shape = wire.ShapeRecord
	}
	return wire.Description{Label: Name, Shape: shape, Fields: names, Reads: []string{}, NotLiteral: true}
}

// written is the spec as a build reply carries it: as and fields only
// when the spec sets them.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path   string          `json:"path"`
		As     string          `json:"as,omitempty"`
		Fields []wire.KeyValue `json:"fields,omitempty"`
	}{s.text, s.as, s.fields})
	return out
}

// nothing is why the spec found no value in files: nothing matches its
// path.
func (s spec) nothing(files []wire.File) string {
	return "nothing in " + serve.FilesText(files) + " matches the path " + core.Quote(s.text)
}
