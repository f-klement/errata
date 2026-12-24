package po

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// reading is the values of one extract request, over its files in order.
// nodes counts what the values hold toward wire.MaxValues: each flat value
// one, and each record its every node. The rest is what a reply of no
// value says: the contexts the spec's msgid has where it lacks the spec's,
// and whether any file has a header.
type reading struct {
	s        spec
	maxBytes int64
	out      []wire.Value
	nodes    int
	contexts []string
	headers  int
}

// file adds the values of f.
func (r *reading) file(f wire.File) error {
	cat, err := parse(f.Path, f.Data, r.maxBytes)
	if err != nil {
		return err
	}
	switch r.s.mode() {
	case modeMessage:
		return r.message(f, cat)
	case modeHeader:
		return r.header(f, cat)
	}
	for _, e := range cat.entries {
		node, n := record(e)
		if err := r.add(f, e.line, n); err != nil {
			return err
		}
		r.out = append(r.out, wire.Value{File: f.Path, Line: e.line, Data: node})
	}
	return nil
}

// add counts n more nodes, at line of f, refusing more than
// wire.MaxValues.
func (r *reading) add(f wire.File, line, n int) error {
	if r.nodes += n; r.nodes > wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; name a message or a header field, or fewer files", f.Path, line, wire.MaxValues)
	}
	return nil
}

// message adds the msgstr forms of the spec's message in cat, each with
// its key: msgstr, or msgstr[n] for a plural form.
func (r *reading) message(f wire.File, cat *catalog) error {
	for _, e := range cat.entries {
		if e.id.text != *r.s.msgid {
			continue
		}
		if !sameContext(e.ctx, r.s.msgctxt) {
			r.contexts = append(r.contexts, contextName(e.ctx))
			continue
		}
		for i, form := range e.forms {
			if err := r.add(f, form.line, 1); err != nil {
				return err
			}
			key := "msgstr"
			if e.plural != nil {
				key = "msgstr[" + strconv.Itoa(i) + "]"
			}
			r.out = append(r.out, wire.Value{Text: &form.text, File: f.Path, Line: form.line, NotLiteral: e.fuzzy, Key: &key})
		}
	}
	return nil
}

// sameContext reports whether an entry's context, nil without msgctxt, is
// the spec's.
func sameContext(ctx *str, want *string) bool {
	if ctx == nil || want == nil {
		return ctx == nil && want == nil
	}
	return ctx.text == *want
}

// contextName names a context in a message.
func contextName(ctx *str) string {
	if ctx == nil {
		return "without msgctxt"
	}
	return "with msgctxt " + strconv.Quote(ctx.text)
}

// header adds the spec's field of cat's header.
func (r *reading) header(f wire.File, cat *catalog) error {
	h := cat.header
	if h == nil {
		return nil
	}
	r.headers++
	fd, ok, err := h.field(f.Path, *r.s.header)
	if err != nil || !ok {
		return err
	}
	if err := r.add(f, fd.line, 1); err != nil {
		return err
	}
	r.out = append(r.out, wire.Value{Text: &fd.value, File: f.Path, Line: fd.line, NotLiteral: h.fuzzy, Key: r.s.header})
	return nil
}

// nothing says why the spec found no value in files.
func (r *reading) nothing(files []wire.File) string {
	in := filesText(files)
	if r.s.mode() == modeHeader {
		if r.headers == 0 {
			return in + " has no header entry, the message whose msgid is \"\""
		}
		return "the header of " + in + " sets no field " + *r.s.header
	}
	why := "no message of " + in + " has " + r.s.message()
	if len(r.contexts) > 0 {
		why += "; it has that msgid " + strings.Join(dedupe(r.contexts), ", ") + ", so name its msgctxt"
	}
	return why
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path
	}
	return "the " + strconv.Itoa(len(files)) + " files"
}

// dedupe is names with each name once, in their first order.
func dedupe(names []string) []string {
	var out []string
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// record is e as a record's node, and the nodes it holds, itself included.
func record(e *entry) (*wire.Node, int) {
	var flags, refs, comments []wire.Node
	for _, c := range e.comments {
		switch c.kind {
		case ',', '!':
			flags = append(flags, scalars(words(c.text, ", \t"), c.line)...)
		case ':':
			refs = append(refs, scalars(references(c.text), c.line)...)
		case '.':
			comments = append(comments, scalar(strings.TrimPrefix(c.text, " "), c.line))
		}
	}
	forms := make([]wire.Node, len(e.forms))
	for i, f := range e.forms {
		forms[i] = scalar(f.text, f.line)
	}
	pairs := []wire.Pair{
		{Key: "msgctxt", Value: list(optional(e.ctx), e.line)},
		{Key: "msgid", Value: scalar(e.id.text, e.id.line)},
		{Key: "msgid_plural", Value: list(optional(e.plural), e.line)},
		{Key: "msgstr", Value: list(forms, e.line)},
		{Key: "flags", Value: list(flags, e.line)},
		{Key: "comments", Value: list(comments, e.line)},
		{Key: "references", Value: list(refs, e.line)},
	}
	n := 1 + len(pairs) + len(forms) + len(flags) + len(comments) + len(refs)
	if e.ctx != nil {
		n++
	}
	if e.plural != nil {
		n++
	}
	return &wire.Node{Line: e.line, Map: pairs}, n
}

// scalar is a scalar node of text at line.
func scalar(text string, line int) wire.Node { return wire.Node{Line: line, Scalar: &text} }

// scalars are a scalar node at line for each of texts.
func scalars(texts []string, line int) []wire.Node {
	out := make([]wire.Node, len(texts))
	for i, t := range texts {
		out[i] = scalar(t, line)
	}
	return out
}

// optional is the nodes of s: none for nil, else its one string.
func optional(s *str) []wire.Node {
	if s == nil {
		return []wire.Node{}
	}
	return []wire.Node{scalar(s.text, s.line)}
}

// list is a list node of items, at its first item's line, or at line when
// it has none.
func list(items []wire.Node, line int) wire.Node {
	if items == nil {
		items = []wire.Node{}
	}
	if len(items) > 0 {
		line = items[0].Line
	}
	return wire.Node{Line: line, List: items}
}

// words are the words of text between any of the bytes of seps.
func words(text, seps string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(seps, r) })
}

// references are the words of a "#:" comment, split at blanks, but for a
// file name gettext 0.22 and later writes between U+2068 and U+2069 because
// it holds a blank, which stays one word with what follows it, such as
// "\u2068a b.c\u2069:3".
func references(text string) []string {
	var out []string
	for text = strings.TrimLeft(text, " \t"); text != ""; text = strings.TrimLeft(text, " \t") {
		end := strings.IndexAny(text, " \t")
		if strings.HasPrefix(text, "\u2068") {
			if close := strings.Index(text, "\u2069"); close >= 0 {
				end = close + strings.IndexAny(text[close:]+" ", " \t")
			}
		}
		if end < 0 {
			end = len(text)
		}
		out = append(out, text[:end])
		text = text[end:]
	}
	return out
}
