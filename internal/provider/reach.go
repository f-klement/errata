package provider

import (
	"errors"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
)

// PathReach is where a reader's path stands to the pointers a provider marks,
// in a file of a reply or in a rendered object: the live kind and the
// rendered kind read an empty read by it (ADR 0041, ADR 0043).
type PathReach int

const (
	// Apart is where at some step the path leaves each marked pointer, so
	// no value it selects holds a marked path, and a read of none means
	// nothing is there.
	Apart PathReach = iota
	// Over is where the path stops at a marked node or above one, so a
	// value that holds a marked path holds the sentinel of a second read.
	Over
	// Under is where the path goes on below a marked node, or errata
	// cannot place the reader (Steps), so what it selects there, or fails
	// to, depends on values the provider could not vouch for.
	Under
)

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

// Steps is path, a path of core's, as steps, and false where errata cannot
// tell from it which nodes it selects: no path, or one pathSteps does not
// read, such as one with a filter ([?...]), which selects by a value a
// mark may change. A path of $ alone is no step, the whole document.
func Steps(path string) ([]pathstep.Step, bool) {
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

// MarksReach is where steps stand to marks, the farthest of each mark's
// (TokensReach). A mark that is no RFC 6901 pointer is Under.
func MarksReach(steps []pathstep.Step, marks []string) PathReach {
	out := Apart
	for _, m := range marks {
		tokens, err := tokensOf(m)
		if err != nil {
			return Under
		}
		out = max(out, TokensReach(steps, tokens))
	}
	return out
}

// TokensReach is where steps stand to tokens, a marked pointer's
// unescaped: Apart where a step selects another key or item than the
// token beside it, Under where steps go on past the last token, and Over
// otherwise. [*] takes any token, and a name or an index the token that
// spells it.
func TokensReach(steps []pathstep.Step, tokens []string) PathReach {
	for i, t := range tokens {
		if i == len(steps) {
			return Over
		}
		switch st := steps[i]; st.Kind {
		case pathstep.All:
			// [*] takes any token.
		case pathstep.Name:
			if st.Name != t {
				return Apart
			}
		case pathstep.Index:
			if strconv.Itoa(st.Index) != t {
				return Apart
			}
		}
	}
	if len(steps) > len(tokens) {
		return Under
	}
	return Over
}

// Tokens are the reference tokens of p, an RFC 6901 pointer, unescaped,
// and false when p is none: no tokens for "", the whole document.
func Tokens(p string) ([]string, bool) {
	tokens, err := tokensOf(p)
	return tokens, err == nil
}
