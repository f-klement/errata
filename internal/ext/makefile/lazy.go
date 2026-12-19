package makefile

import (
	"fmt"
	"strings"
)

// lazy expands a call of if, or or and as make does, whose reference opens
// with open: each argument stripped of its blanks, and expanded only when
// make would reach it. Where an argument errata cannot see decides which
// arguments make reaches, the result is not literal, and the arguments
// after it are expanded as ones make may not expand (expandMaybe).
func (r *reader) lazy(name, args string, open byte) (string, string) {
	if name != "if" {
		return r.orAnd(name == "or", splitArgs(args, open, 0))
	}
	argv := splitArgs(args, open, 3)
	if len(argv) < 2 {
		r.fail(fmt.Errorf("%s: $(if ...) with one argument, which make stops on", r.at()))
		return "", "make stops at $(if ...)"
	}
	return r.ifCall(argv)
}

// ifCall expands $(if cond,then[,else]) from its arguments: then when
// cond expands to anything, else otherwise.
func (r *reader) ifCall(argv []string) (string, string) {
	taken := 2
	if cond := stripSpace(argv[0]); cond != "" {
		text, why := r.expand(cond)
		if why != "" {
			r.expandMaybe(argv[1:])
			return "", why
		}
		if text != "" {
			taken = 1
		}
	}
	if taken < len(argv) {
		return r.expand(argv[taken])
	}
	return "", ""
}

// orAnd expands $(or ...) when or is set, the first argument that expands
// to anything, and $(and ...) otherwise, the last argument when none
// expands to nothing.
func (r *reader) orAnd(or bool, argv []string) (string, string) {
	for i, a := range argv {
		a = stripSpace(a)
		if a == "" {
			if or {
				continue
			}
			return "", ""
		}
		text, why := r.expand(a)
		switch {
		case why != "":
			r.expandMaybe(argv[i+1:])
			return "", why
		case or == (text != ""), !or && i == len(argv)-1:
			return text, ""
		}
	}
	return "", ""
}

// expandMaybe expands args, which make may or may not expand: an eval in
// them makes every value unknown, and what would stop make does too.
func (r *reader) expandMaybe(args []string) {
	r.maybe++
	for _, a := range args {
		r.expand(a)
	}
	r.maybe--
}

// stripSpace is s without the white space make's strip_whitespace drops
// from each end.
func stripSpace(s string) string { return strings.Trim(s, " \t\n\v\f\r") }

// splitArgs splits a function's arguments at each comma that no bracket of
// the reference's own kind, open, holds, as GNU make's find_next_argument
// does; with limit above 0 the last argument takes the rest.
func splitArgs(s string, open byte, limit int) []string {
	closer := byte(')')
	if open == '{' {
		closer = '}'
	}
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s) && (limit == 0 || len(out) < limit-1); i++ {
		switch s[i] {
		case open:
			depth++
		case closer:
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// loop expands $(foreach var,list,text) or $(let vars,list,text), name
// being foreach or let, whose reference opens with open. make binds each
// variable to a word of the list while it expands the text, so a reference
// there to one is not literal, whatever the global of that name holds (F3
// of the #59 verify-6 review). foreach expands the text once for each word,
// and never for an empty list; when errata cannot see the list, as one make
// may not expand at all. let expands it once.
func (r *reader) loop(name, args string, open byte) (string, string) {
	argv := splitArgs(args, open, 3)
	computed := fmt.Sprintf("as $(%s ...) computes it", name)
	if len(argv) < 3 {
		r.fail(fmt.Errorf("%s: $(%s ...) with fewer than three arguments, which make stops on", r.at(), name))
		return "", computed
	}
	vars, why := r.expand(argv[0])
	if why != "" {
		r.makeOpaque(fmt.Sprintf("the $(%s ...) at %s binds a variable whose name is computed %s", name, r.at(), why))
		return "", why
	}
	list, lwhy := r.expand(argv[1])
	names := strings.Fields(vars)
	if name == "foreach" {
		if lwhy == "" && strings.TrimSpace(list) == "" {
			return "", ""
		}
		names = names[:min(len(names), 1)]
		if lwhy != "" {
			r.maybe++
			defer func() { r.maybe-- }()
		}
	}
	r.bind(names, 1)
	r.expand(argv[2])
	r.bind(names, -1)
	return "", computed
}
