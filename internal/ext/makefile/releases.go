package makefile

import (
	"fmt"
	"strings"
)

// The bsd dialect holds to each release of bmake it is checked against:
// Debian 13's 20200710, FreeBSD's 20251111 and 20260704, and upstream's
// 20261212. Where they read a line otherwise, the functions here make what
// the line changes not literal, or every value unknown where a later
// release stops on a line 20200710 reads on. Each names the release that
// changed, after bmake 20261212's ChangeLog and sources.

// releaseEnd ends the reading at the line at hand, which the releases
// read otherwise, one stopping where another reads on: what is the line,
// and how they differ.
func (r *reader) releaseEnd(what, how string) {
	r.end(fmt.Sprintf("%s at %s, %s", what, r.at(), how))
}

// bsdDirectives are the names of bmake's directives, after the dot.
var bsdDirectives = setOf("include", "-include", "sinclude", "dinclude", "undef", "export", "export-env", "export-literal",
	"export-all", "unexport", "unexport-env", "info", "warning", "error", "if", "ifdef", "ifndef", "ifmake", "ifnmake",
	"elif", "elifdef", "elifndef", "elifmake", "elifnmake", "else", "endif", "for", "endfor")

// misspelled reports a dot line whose first word starts with a
// directive's name but is none: bmake 20200710 matched a directive by its
// first letters, so .undefX removes X, where releases since 20201212 stop
// on an unknown directive.
func (r *reader) misspelled(word string) bool {
	if word == "" || bsdDirectives[word] || word[0] < 'a' || word[0] > 'z' {
		return false
	}
	for d := range bsdDirectives {
		if strings.HasPrefix(word, d) {
			r.makeOpaque(fmt.Sprintf("the directive .%s at %s, which bmake 20200710 reads as .%s and releases since 20201212 stop on", word, r.at(), d))
			return true
		}
	}
	return false
}

// releaseChecks makes every value unknown for a conditional directive
// word, with rest after it, where the releases read it otherwise or in a
// form errata does not hold to them (condForms), and expands what bmake
// expands in it: the condition of an .if or .elif (bsdCondition), the
// argument of an .ifdef or .ifmake, and a .for's list.
func (r *reader) releaseChecks(word, rest string) {
	switch word {
	case "if", "elif":
		r.conditionSyntax(rest)
		r.bsdCondition(rest)
		r.condForms(rest, false)
	case "ifdef", "ifndef", "ifmake", "ifnmake", "elifdef", "elifndef", "elifmake", "elifnmake":
		r.conditionSyntax(rest)
		r.plainCondition(rest)
	case "for":
		r.loopNames(rest)
		r.bsdFor(rest)
	case "else", "endif":
		r.trailing(word, rest)
	}
}

// trailing makes every value unknown for an .else or .endif with more
// than a comment after it, which releases since 20201220 stop on and bmake
// 20200710 reads on past.
func (r *reader) trailing(word, rest string) {
	if (word == "else" || word == "endif") && strings.TrimSpace(rest) != "" {
		r.releaseEnd("text after ."+word, "which releases since 20201220 stop on")
	}
}

// loopNames makes every value unknown for a .for whose variables are not
// plain names, which releases since 20230509 stop on.
func (r *reader) loopNames(rest string) {
	vars, _, _ := strings.Cut(rest, " in ")
	for _, v := range strings.Fields(vars) {
		if strings.IndexFunc(v, func(c rune) bool { return !isNameByte(c) }) >= 0 {
			r.releaseEnd("the .for variable "+v, "which releases since 20230509 stop on")
			return
		}
	}
}

func isNameByte(c rune) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// conditionSyntax makes every value unknown for a condition with a single
// & or |, or a string never closed, which releases since 20240706 and
// 20250707 stop on.
func (r *reader) conditionSyntax(cond string) {
	quotes := strings.Count(cond, `"`) - strings.Count(cond, `\"`)
	single := strings.ReplaceAll(strings.ReplaceAll(cond, "&&", ""), "||", "")
	if quotes%2 != 0 || strings.ContainsAny(single, "&|") {
		r.releaseEnd("the condition", "whose & or | or quotes releases since 20240706 read otherwise or stop on")
	}
}

// escapedSemicolon makes every value unknown for a rule line with a \;,
// which releases before 20260609 keep in a source and later ones take as
// the start of the script.
func (r *reader) escapedSemicolon(raw string) bool {
	if strings.Contains(raw, `\;`) {
		r.releaseEnd(`a \; in the rule`, "which releases before 20260609 keep in a source and later ones take as the start of the script")
		return true
	}
	return false
}

// sourceShapes makes every value unknown for a rule with a source that
// has the shape of an assignment, which releases since 20220126 read as a
// variable of the target's own, to the end of the line.
func (r *reader) sourceShapes(words []string) bool {
	for _, w := range words {
		if strings.Contains(w, "=") {
			r.releaseEnd("the source "+w, "which releases since 20220126 read as an assignment to a variable of the target's own")
			return true
		}
	}
	return false
}

// globbed is why the source w is not literal when bmake expands it into
// files: a wildcard matches the files of the directory, braces give each
// of their words, nested braces otherwise in 20200710 than since, and
// lib(a.o b.o) names the archive members lib(a.o) and lib(b.o).
func globbed(w string) string {
	if strings.ContainsAny(w, "*?[{()") {
		return "as bmake expands the wildcard, braces or archive member in it"
	}
	return ""
}

// safeModifiers are the modifiers whose syntax every release reads the
// same; bmake 20200710 reports an error in any other and reads on, where
// releases since 20201101 stop on one they cannot parse.
var safeModifiers = "UDMNQqEHRTLPOu"

// modifiers makes every value unknown for a reference's modifiers mods,
// which bmake expands as it reads, unless each is one every release reads
// the same: one of safeModifiers, with no [ in a pattern nor a \ that ends
// it, or :S and :C with all three delimiters. A modifier with a reference
// in it is one only after :U or :D, whose text is a value: in a pattern
// the expansion may hold what a release stops on (:M${Y} with Y = [[).
//
// Every modifier is first checked for a shell and for an assignment, as
// one after a modifier the kind does not know still runs (the #59
// verify-7 review, G4): a shell ends the reading, and an assignment
// makes every value unknown (assigns). A reference outside the value of
// :U or :D and the pattern of :M or :N, which runs to the next : in every
// release, makes every value unknown: bmake applies an indirect modifier,
// ${V:${M}}, as the modifiers M expands to, which may set a variable or
// run a shell, and the kind expands it only as text (the #59 verify-8
// review, H2). Every value unknown covers what a shell could write.
func (r *reader) modifiers(mods string) {
	parts := splitTop(mods, ':')
	for i, m := range parts {
		if indirect(m) {
			r.makeOpaque(fmt.Sprintf("the modifier :%s at %s, which may expand to any modifier, one that sets or removes a variable among them", m, r.at()))
		}
		if strings.HasPrefix(m, "!") || strings.HasPrefix(m, "sh") {
			r.written(fmt.Sprintf("the shell the modifier :%s at %s runs while make reads, and a later line may read what it writes", m, r.at()))
		}
		if assigns(parts[i:]) {
			r.makeOpaque(fmt.Sprintf("the modifiers :%s at %s set or remove a variable while bmake reads, whatever line set it before", mods, r.at()))
		}
	}
	for _, m := range parts {
		if !safeModifier(m) || !valueReference(m) {
			r.releaseEnd("the modifier :"+m, "which releases since 20201101 may stop on where bmake 20200710 reads on")
			return
		}
	}
}

// runsPast reports whether bmake may read the bracket errata ends a
// reference at, the } or ) after its modifiers mods, as text of a modifier
// and read on past it, where a later modifier may set a variable (the #59
// verify-9 review, J3). errata ends a reference at the first bracket of
// open's kind that no other of that kind holds (closeOf), but bmake parses
// the modifiers in place: the body of :S, :C, :@, :!...!, :[...] and the
// first branch of :? runs to its own delimiter, a \ escapes the bracket
// in :U, :D, ::=, a System V substitution and :ts, and a pattern of :M or
// :N escapes with \ and nests over ( and { alike. Coarse: any such body
// short of its delimiters, a trailing \, and any \ or bracket of the
// other kind in a pattern count.
func runsPast(mods string, open byte) bool {
	if n := len(mods) - len(strings.TrimRight(mods, `\`)); n%2 == 1 {
		return true
	}
	escapes := `\()`
	if open == '(' {
		escapes = `\{}`
	}
	start := 0
	for _, part := range splitTop(mods, ':') {
		if openBody(part, mods[start:], escapes) {
			return true
		}
		start += len(part) + 1
	}
	return false
}

// openBody reports whether the modifier part, which starts rest, the
// modifiers from it to the end, ends before its body does: rest holds
// fewer delimiters than its syntax takes, or part is a pattern of :M or :N
// with one of escapes, at which bmake may read past a bracket.
func openBody(part, rest, escapes string) bool {
	switch {
	case part == "":
		return false
	case part[0] == 'S' || part[0] == 'C':
		return len(rest) < 2 || delimiters(rest[2:], rest[1]) < 2
	case part[0] == 'M' || part[0] == 'N':
		return strings.ContainsAny(part, escapes)
	}
	if i := strings.IndexByte("@!?[", part[0]); i >= 0 {
		return delimiters(rest[1:], "@!:]"[i]) < [...]int{2, 1, 1, 1}[i]
	}
	return false
}

// delimiters counts the bytes d in s that no \ escapes. A delimiter
// inside a reference counts too: a reference in a body makes every value
// unknown in any case (indirect, assigns).
func delimiters(s string, d byte) int {
	n := 0
	for p := 0; p < len(s); p++ {
		switch s[p] {
		case '\\':
			p++
		case d:
			n++
		}
	}
	return n
}

// assigns reports whether the first of parts, a reference's modifiers
// split at each :, sets or removes a variable: ::=, ::?=, ::+= and ::!=
// (an empty part, then one that starts with the operator), :_ and :_=V,
// which set _ or V, and :@V@...@, which every release measured leaves V
// unset (the #59 verify-7 review, G1, probes b09, b48 to b52 and u1 to
// u3, on 20200710, 20251111, 20260704 and 20261212).
func assigns(parts []string) bool {
	m := parts[0]
	switch {
	case m == "_" || strings.HasPrefix(m, "_=") || strings.HasPrefix(m, "@"):
		return true
	case m != "" || len(parts) < 2:
		return false
	}
	next := parts[1]
	return strings.HasPrefix(next, "=") || len(next) > 1 && next[1] == '=' && strings.ContainsRune("?+!", rune(next[0]))
}

// sysV reports whether m is a System V substitution, :old=new, of the
// shape every release was measured to read alike (the #59 fix-6 seat's
// probes, 22 forms on 20200710, 20251111, 20260704 and 20261212): old
// and new of letters, digits and . _ - / and blanks, one =, and old
// starting with a . or with a letter that starts no modifier of any
// release, as :c=o. bmake takes any modifier it does not know that holds
// an = for one, to the end of the reference, and the releases agree on
// those forms, a :Q after one taken as text too.
func sysV(m string) bool {
	old, repl, ok := strings.Cut(m, "=")
	if !ok || strings.Contains(repl, "=") || old != "" && strings.ContainsRune("!:?@CDEgHhLlMmNOPQqRrSsTtUu[_", rune(old[0])) {
		return false
	}
	return strings.IndexFunc(old+repl, func(c rune) bool { return !isNameByte(c) && !strings.ContainsRune("._-/ ", c) }) < 0
}

// splitTop splits s at each sep outside a reference.
func splitTop(s string, sep byte) []string {
	var out []string
	for {
		i := topLevel(s, sep)
		if i < 0 {
			return append(out, s)
		}
		out, s = append(out, s[:i]), s[i+1:]
	}
}

// indirect reports whether the modifier m holds a reference that bmake
// may apply as modifiers: one outside the value of :U or :D and the
// pattern of :M or :N, which runs to the next : in every release.
func indirect(m string) bool {
	return !valueReference(m) && m[0] != 'M' && m[0] != 'N'
}

// valueReference reports whether the modifier m, which safeModifier
// passed, holds no reference or holds one in the value of :U or :D.
func valueReference(m string) bool {
	return !strings.Contains(m, "$") || m[0] == 'U' || m[0] == 'D'
}

func safeModifier(m string) bool {
	if m == "" {
		return false
	}
	if sysV(m) {
		return true
	}
	switch m[0] {
	case 'S', 'C':
		return len(m) > 1 && strings.Count(m, m[1:2]) >= 3
	case 'M', 'N':
		return !strings.Contains(m, "[") && !strings.HasSuffix(m, `\`)
	case 'U', 'D':
		return true
	}
	return len(m) == 1 && strings.Contains(safeModifiers, m)
}
