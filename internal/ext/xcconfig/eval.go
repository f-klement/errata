package xcconfig

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The evaluation below follows Swift Build's MacroEvaluationScope: the
// assignments of a setting are searched newest first for the first whose
// conditions all hold, and a reference to a setting is evaluated in the
// same way, except that $(inherited), or a reference to a setting being
// evaluated further out, takes the next assignment of that setting below
// the one being evaluated. Where that depends on what the files do not
// show, the value is not literal and the reason says why.

// maxSteps is the most references one evaluation expands, and so bounds a
// value whose references double it at each step.
const maxSteps = 100_000

// errTooLong is the error of an evaluation past maxSteps or the entry's
// max_bytes.
var errTooLong = errors.New("expanding the setting's references passes errata's bound")

// evaluator evaluates settings over a loader's assignments.
type evaluator struct {
	s        spec
	byName   map[string][]assignment
	steps    int
	maxBytes int64
}

// frame is the assignment of a setting being evaluated, its index in the
// setting's assignments.
type frame struct {
	name string
	at   int
}

// first is the index of the newest assignment of name below index below
// whose conditions hold, or -1 for none; or the index of the one whether
// it holds depends on what the files do not show, and why.
func (e *evaluator) first(name string, below int) (int, string) {
	list := e.byName[name]
	for k := below - 1; k >= 0; k-- {
		ok, why := e.holds(name, list[k])
		switch {
		case why != "":
			return k, why
		case ok:
			return k, ""
		}
	}
	return -1, ""
}

// holds reports whether every condition of a, an assignment of name,
// holds for the entry's parameters: false when one does not, else why one
// may or may not.
func (e *evaluator) holds(name string, a assignment) (bool, string) {
	why := ""
	for i, c := range a.conds {
		ok, unsure := e.condition(name, c)
		if unsure == "" && slicesHasParam(a.conds[:i], c.param) {
			unsure = "it names the parameter " + c.param + " twice in one assignment"
		}
		switch {
		case unsure != "":
			if why == "" {
				why = fmt.Sprintf("whether %s:%d applies is unknown: %s", a.file, a.line, unsure)
			}
		case !ok:
			return false, ""
		}
	}
	return why == "", why
}

// slicesHasParam reports whether conds names param.
func slicesHasParam(conds []condition, param string) bool {
	for _, c := range conds {
		if c.param == param {
			return true
		}
	}
	return false
}

// condition reports whether c holds for the entry's parameters, or why that
// is unknown. A pattern of * holds whatever the parameter is. A pattern
// with a byte beyond plain ASCII, or with ? [ ] or \, is unknown: Swift
// Build matches it as fnmatch with Swift's characters, which this reader
// does not repeat. An SDK is unknown unless one assignment of the setting
// names a pattern the entry's SDK matches: otherwise Xcode tries the SDK's
// fallback names, which errata cannot know.
func (e *evaluator) condition(name string, c condition) (bool, string) {
	if c.pattern == "*" {
		return true, ""
	}
	if why := e.unmatchable(name, c); why != "" {
		return false, why
	}
	return glob(c.pattern, e.s.params[c.param]), ""
}

// unmatchable is why errata cannot match c as Xcode does, or "" when it can.
func (e *evaluator) unmatchable(name string, c condition) string {
	value, given := e.s.params[c.param]
	switch {
	case c.param != "sdk" && c.param != "config" && c.param != "arch":
		return "errata does not know the parameter " + strconv.Quote(c.param)
	case !given:
		return "the entry gives no " + c.param
	case strings.ContainsFunc(c.pattern, unmatched):
		return "the pattern " + strconv.Quote(c.pattern) + " holds a character errata does not match as Xcode does"
	case c.param == "sdk" && !e.sdkBound(name):
		return "no assignment of " + name + " matches the sdk " + value + " itself, so Xcode tries the SDK's fallback names, which errata cannot know"
	}
	return ""
}

// unmatched reports whether a pattern holding r is one errata does not
// match as Swift Build's fnmatch does: r is beyond printable ASCII, or one
// of ? [ ] and \.
func unmatched(r rune) bool {
	return r < ' ' || r > '~' || strings.ContainsRune(`?[]\`, r)
}

// sdkBound reports whether an assignment of name has an sdk condition, its
// first, that the entry's SDK matches, so Xcode binds the setting to the
// SDK's own name and not to a fallback (bindConditionParameter).
func (e *evaluator) sdkBound(name string) bool {
	for _, a := range e.byName[name] {
		for _, c := range a.conds {
			if c.param == "sdk" {
				if c.pattern == "*" || !strings.ContainsAny(c.pattern, `?[]\`) && glob(c.pattern, e.s.params["sdk"]) {
					return true
				}
				break
			}
		}
	}
	return false
}

// glob reports whether value matches pattern, in which * matches any run of
// bytes and every other byte itself.
func glob(pattern, value string) bool {
	star, back := -1, 0
	p, v := 0, 0
	for v < len(value) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, back = p, v
			p++
		case p < len(pattern) && pattern[p] == value[v]:
			p++
			v++
		case star >= 0:
			back++
			p, v = star+1, back
		default:
			return false
		}
	}
	return strings.TrimLeft(pattern[p:], "*") == ""
}

// expand is the text of a, the assignment of the frame on top of stack,
// with each reference replaced by its value; or why it is not literal.
func (e *evaluator) expand(a assignment, stack []frame) (string, string, error) {
	text := a.value
	if !strings.Contains(text, "$") {
		return text, "", nil
	}
	if strings.Contains(text, `\`) {
		return "", "it holds a $ and a \\, which Xcode reads as an escape in some settings and not in others", nil
	}
	var out strings.Builder
	for {
		i := strings.IndexByte(text, '$')
		if i < 0 {
			out.WriteString(text)
			return out.String(), "", nil
		}
		out.WriteString(text[:i])
		ref, rest, ok := reference(text[i:])
		if !ok {
			return "", "it holds a $ that is no $(NAME) or ${NAME} errata reads", nil
		}
		v, why, err := e.lookup(ref, stack)
		if why != "" || err != nil {
			return "", why, err
		}
		out.WriteString(v)
		if int64(out.Len()) > e.maxBytes {
			return "", "", errTooLong
		}
		text = rest
	}
}

// reference is the name of the reference $(NAME) or ${NAME} text starts
// with, and the text after it; false when it starts with no such
// reference, as with $NAME, $$, an operator, a nested reference or a name
// that is no setting's.
func reference(text string) (string, string, bool) {
	if len(text) < 2 || text[1] != '(' && text[1] != '{' {
		return "", "", false
	}
	end := byte(')')
	if text[1] == '{' {
		end = '}'
	}
	j := strings.IndexByte(text, end)
	if j < 0 || !isName(text[2:j]) {
		return "", "", false
	}
	return text[2:j], text[j+1:], true
}

// lookup is the value of the reference to name in the frame on top of
// stack: $(inherited) is the frame's own setting. A setting a frame
// further out evaluates takes its next assignment below that frame's;
// any other, its newest assignment that holds.
func (e *evaluator) lookup(name string, stack []frame) (string, string, error) {
	if e.steps++; e.steps > maxSteps {
		return "", "", errTooLong
	}
	if name == "value" {
		return "", "it refers to $(value), which Xcode fills in where it evaluates the setting", nil
	}
	if name == "inherited" {
		name = stack[len(stack)-1].name
	}
	below := len(e.byName[name])
	for k := len(stack) - 1; k >= 0; k-- {
		if stack[k].name == name {
			below = stack[k].at
			break
		}
	}
	k, why := e.first(name, below)
	switch {
	case why != "":
		return "", why, nil
	case k < 0:
		return "", "it refers to " + name + ", which the files set no value of here, so Xcode takes it from the project, the target or its defaults", nil
	}
	return e.expand(e.byName[name][k], append(stack, frame{name, k}))
}
