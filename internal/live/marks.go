package live

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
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
	case len(vs) == 0 && r == provider.Apart:
		return vs, nil
	case len(vs) == 0:
		return nil, fmt.Errorf("%s: the reader selects no value of %s, where %s marks %s: a value the reader would select there is unknown, since %s", Key, f.Path, x.provider.Name(), strings.Join(f.Marks, ", "), why)
	}
	var at []bool
	if r != provider.Under {
		at = x.atMarks(f, vs, maxBytes)
	}
	for i := range vs {
		if at == nil || at[i] {
			vs[i].NotLiteral, vs[i].NotLiteralWhy = true, why
		}
	}
	return vs, nil
}

// reach is where rr's path stands to marks (provider.MarksReach), and
// provider.Under where errata cannot place the reader: one without one
// path alone (onlyPath), or a path provider.Steps does not read.
func (rr replyReader) reach(marks []string) provider.PathReach {
	steps, ok := provider.Steps(rr.onlyPath())
	if !ok {
		return provider.Under
	}
	return provider.MarksReach(steps, marks)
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
