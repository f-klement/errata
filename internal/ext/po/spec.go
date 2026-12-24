package po

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the po kind: the message whose translation is the
// value (msgid, and msgctxt when the message has a context), or the header
// field whose text is the value, or neither, for a record of every entry.
type spec struct {
	msgid   *string
	msgctxt *string
	header  *string
}

// What an entry of the kind returns.
const (
	modeMessage = iota // the msgstr forms of one message
	modeHeader         // one field of the header
	modeRecords        // a record of each entry
)

// recordFields are the fields of every record, in order. msgctxt and
// msgid_plural are lists of none or one string, since gettext tells a
// message without a context from one whose context is empty; msgstr is the
// list of the forms, one for a message without msgid_plural.
var recordFields = []string{"msgctxt", "msgid", "msgid_plural", "msgstr", "flags", "comments", "references"}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Msgid   *string `json:"msgid"`
	Msgctxt *string `json:"msgctxt"`
	Header  *string `json:"header"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	s := spec{msgid: r.Msgid, msgctxt: r.Msgctxt, header: r.Header}
	return s, s.check()
}

// check refuses a spec that names both a message and a header field, a
// context without a message, the header's empty msgid as a message, and a
// header field no header line can hold.
func (s spec) check() error {
	switch {
	case s.msgid != nil && s.header != nil:
		return errors.New("msgid and header are both set; write msgid for a message's translation or header for a field of the header")
	case s.msgctxt != nil && s.msgid == nil:
		return errors.New("msgctxt is set without msgid; write the msgid of the message the context belongs to")
	case s.msgid != nil && *s.msgid == "" && s.msgctxt == nil:
		return errors.New("msgid is \"\", the header entry's; write header and the name of a field, such as header: Plural-Forms")
	case s.header != nil:
		return checkField(*s.header)
	}
	return nil
}

// checkField refuses a header field name that no header line can hold:
// empty, or holding a colon, which ends a field's name, or a blank or a
// control character.
func checkField(name string) error {
	ok := name != "" && utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool {
		return r == ':' || unicode.IsSpace(r) || unicode.IsControl(r)
	})
	if !ok {
		return fmt.Errorf("header is %s; write the name of a header field, such as Plural-Forms, without its colon", strconv.QuoteToASCII(name))
	}
	return nil
}

// mode is what an entry of the spec returns.
func (s spec) mode() int {
	switch {
	case s.msgid != nil:
		return modeMessage
	case s.header != nil:
		return modeHeader
	}
	return modeRecords
}

// description is what the spec's values are. A message's translation and a
// header field are flat, and not literal when the entry is fuzzy, since
// msgfmt leaves a fuzzy entry out without --use-fuzzy. A record is literal:
// it carries the fuzzy flag itself.
func (s spec) description() wire.Description {
	if s.mode() == modeRecords {
		return wire.Description{Label: Name, Shape: wire.ShapeRecord, Fields: append([]string(nil), recordFields...), Reads: []string{}}
	}
	return wire.Description{Label: Name, NotLiteral: true, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
}

// written is the spec as a build reply carries it: each member the spec
// sets, and no other.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Msgid   *string `json:"msgid,omitempty"`
		Msgctxt *string `json:"msgctxt,omitempty"`
		Header  *string `json:"header,omitempty"`
	}{s.msgid, s.msgctxt, s.header})
	return out
}

// message names the spec's message in a message: its msgid, and its
// context or that it has none.
func (s spec) message() string {
	if s.msgctxt == nil {
		return "msgid " + strconv.Quote(*s.msgid) + " without msgctxt"
	}
	return "msgid " + strconv.Quote(*s.msgid) + " with msgctxt " + strconv.Quote(*s.msgctxt)
}
