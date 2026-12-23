package live

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/provider"
)

// sentinel is the text atMarks writes at each marked node of a reply's
// file. A file that already holds it is read as marked whole.
const sentinel = "errata-not-literal-path-sentinel"

// marked are vs, the values the entry's reader read from f, a file of the
// provider's reply, with each value that holds a path f.Marks names not
// literal, and why (ADR 0043). A file with no marks leaves vs as they are.
// A reader that selects no value of a marked file reads none only where
// its path is apart from every mark; anywhere else a value it would select
// may be one the plugin could not read, so the read is an error naming the
// plugin (reach). Every value of a read whose path goes below a mark is
// not literal, since a value missing there would change what it selects.
func (x *ownExtractor) marked(f provider.File, vs []check.Value, maxBytes int64) ([]check.Value, error) {
	if len(f.Marks) == 0 {
		return vs, nil
	}
	why := x.provider.Name() + " could not read it for sure"
	r := x.reader.reach(f.Marks)
	switch {
	case len(vs) == 0 && r == apart:
		return vs, nil
	case len(vs) == 0:
		return nil, fmt.Errorf("%s: the reader selects no value of %s, where %s marks %s: a value the reader would select there is unknown, since %s", Key, f.Path, x.provider.Name(), strings.Join(f.Marks, ", "), why)
	}
	var at []bool
	if r != under {
		at = x.atMarks(f, vs, maxBytes)
	}
	for i := range vs {
		if at == nil || at[i] {
			vs[i].NotLiteral, vs[i].NotLiteralWhy = true, why
		}
	}
	return vs, nil
}

// reach is where the path of an entry's reader stands to the pointers a
// file of the reply marks.
type reach int

const (
	// apart: at some step the path leaves each marked pointer, so no value
	// it selects holds a marked path, and a read of none means nothing is
	// there.
	apart reach = iota
	// over: the path stops at a marked node or above one, so a value that
	// holds a marked path holds the sentinel in atMarks' second read.
	over
	// under: the path goes on below a marked node, or errata cannot place
	// the reader (placed), so what it selects there, or fails to, depends
	// on values the plugin could not read.
	under
)

// reach is where rr's path stands to marks, the farthest of each mark's
// (stepsReach).
func (rr replyReader) reach(marks []string) reach {
	steps, ok := rr.placed()
	if !ok {
		return under
	}
	out := apart
	for _, m := range marks {
		out = max(out, stepsReach(steps, pointerTokens(m)))
	}
	return out
}

// pathSteps is core's path read as steps with pathstep's grammar, a name
// being everything up to the next . or [. core has already refused a path
// with a character no name holds, so the names are core's; what pathstep
// does not read, such as a negative index or a quoted name with an escape
// it does not take, leaves the reader unplaced.
var pathSteps = pathstep.Grammar{Noun: "path", Empty: "path is empty", Example: "a.b", Name: func(text string, i int) (int, error) {
	n := strings.IndexAny(text[i:], ".[")
	switch n {
	case -1:
		return len(text), nil
	case 0:
		return i, errors.New("a name is empty")
	}
	return i + n, nil
}}

// placed is the steps of rr's path, and false where errata cannot tell
// from it which nodes it selects: a reader without one path alone
// (onlyPath), or a path pathSteps does not read, such as one with a
// filter ([?...]), which selects by a value a mark may change. A path of
// $ alone is no step, the whole document.
func (rr replyReader) placed() ([]pathstep.Step, bool) {
	path := rr.onlyPath()
	if path == "" {
		return nil, false
	}
	if rest, ok := strings.CutPrefix(path, "$"); ok {
		path = strings.TrimPrefix(rest, ".")
	}
	if path == "" {
		return nil, true
	}
	steps, err := pathSteps.Parse(path)
	return steps, err == nil
}

// onlyPath is the path rr reads, or "" where it has none or a key that
// selects more than the path does: fields, embedded or a reader's own.
// as, which says only how a value is handed over, and placeKeys do not.
func (rr replyReader) onlyPath() string {
	var path string
	for k, v := range rr.spec {
		switch {
		case k == "path":
			if json.Unmarshal(v, &path) != nil {
				return ""
			}
		case k != "as" && !slices.Contains(placeKeys, k) && !unset(v):
			return ""
		}
	}
	return path
}

// stepsReach is where steps stand to tokens, a marked pointer's: apart
// where a step selects another key or item than the token beside it, under
// where steps go on past the last token, and over otherwise. [*] takes any
// token, and a name or an index the token that spells it.
func stepsReach(steps []pathstep.Step, tokens []string) reach {
	for i, t := range tokens {
		if i == len(steps) {
			return over
		}
		switch st := steps[i]; st.Kind {
		case pathstep.All:
			// [*] takes any token.
		case pathstep.Name:
			if st.Name != t {
				return apart
			}
		case pathstep.Index:
			if strconv.Itoa(st.Index) != t {
				return apart
			}
		}
	}
	if len(steps) > len(tokens) {
		return under
	}
	return over
}

// pointerTokens are the reference tokens of p, an RFC 6901 pointer the
// plugin host has checked, unescaped: none for "", the whole document.
func pointerTokens(p string) []string {
	if p == "" {
		return nil
	}
	out := strings.Split(p[1:], "/")
	for i, t := range out {
		out[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
	}
	return out
}

// atMarks reports, for each value of vs, whether it holds a path f marks.
// It writes f again with each marked node replaced by sentinel and reads
// that with the entry's reader, as the rendered kind does (ADR 0041): a
// value whose text, or a key or a scalar of whose data, holds sentinel
// holds a marked path. It is nil where errata cannot tell value by value,
// and every value of f is then not literal: a file that holds sentinel
// already, and a second read that fails or that reads other values or
// lines than the first. marked does not ask it of a reader whose path goes
// below a mark, or that errata cannot place, such as one with a filter.
func (x *ownExtractor) atMarks(f provider.File, vs []check.Value, maxBytes int64) []bool {
	if bytes.Contains(f.Data, []byte(sentinel)) {
		return nil
	}
	again, ok := sentinelled(f)
	if !ok {
		return nil
	}
	rd, err := x.reader.at(f.Path, maxBytes)
	if err != nil {
		return nil
	}
	ws, err := rd.FromShared(again, &core.Spent{})
	if err != nil || len(ws) != len(vs) {
		return nil
	}
	out := make([]bool, len(vs))
	for i := range vs {
		if ws[i].At.Line != vs[i].At.Line {
			return nil
		}
		out[i] = ws[i].AnyText(func(s string) bool { return strings.Contains(s, sentinel) })
	}
	return out
}

// sentinelled is f's bytes with each node its marks name written as the
// JSON string sentinel, and false when the marks name no node of it
// (provider.Spans), which the plugin host already refuses. A mark inside
// another's node goes with it.
func sentinelled(f provider.File) ([]byte, bool) {
	spans, err := provider.Spans(f.Data, f.Marks)
	if err != nil {
		return nil, false
	}
	slices.SortFunc(spans, func(a, b provider.Span) int { return a.Start - b.Start })
	quoted := strconv.Quote(sentinel)
	var out []byte
	at := 0
	for _, s := range spans {
		if s.Start < at {
			continue
		}
		out = append(out, f.Data[at:s.Start]...)
		out = append(out, quoted...)
		at = s.End
	}
	return append(out, f.Data[at:]...), true
}
