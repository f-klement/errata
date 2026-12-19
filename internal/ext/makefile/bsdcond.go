package makefile

import (
	"fmt"
	"strings"
)

// The conditions and loop heads of the bsd dialect: the forms every
// release of bmake reads alike, held to a grammar narrow enough that each
// form was run against them, and what bmake expands in each as it reads.

// condFunctions are the functions of a .if condition (cond.c).
var condFunctions = setOf("defined", "make", "exists", "target", "commands", "empty")

// condForms ends the reading at a condition outside the forms
// the kind reads as every release does: terms joined by && and ||, each
// after any !, a condition in parentheses, a function of condFunctions
// with an argument, a bare word alone, or a reference or a quoted string,
// alone or compared by == or != with a reference, a quoted string or a
// bare word. With plain, for .ifdef, .ifmake and their kin, a term is a
// bare word alone. Releases stop on a bare word before an operator, on <
// and > between strings, and on two words where one is due.
func (r *reader) condForms(cond string, plain bool) {
	c := &condScanner{s: cond, plain: plain}
	if !c.expr() || !c.end() {
		r.end(fmt.Sprintf("the condition at %s, a form errata does not read as every release of bmake does", r.at()))
	}
}

// plainCondition reads the argument of an .ifdef, .ifmake or one of their
// kin. Every release expands a reference in it, and they read the result
// otherwise (a value, or a name), so one ends the reading once the kind
// has expanded it.
func (r *reader) plainCondition(cond string) {
	if !strings.Contains(cond, "$") {
		r.condForms(cond, true)
		return
	}
	r.expand(cond)
	r.end(fmt.Sprintf("the condition at %s holds a reference, which releases of bmake read otherwise after a .ifdef or .ifmake", r.at()))
}

// emptyArgs are the arguments of the empty functions in cond, each the
// name and modifiers of a variable bmake expands.
func emptyArgs(cond string) []string {
	var out []string
	for i := strings.Index(cond, "empty("); i >= 0; {
		open := i + len("empty")
		end := closing(cond, open)
		if end < 0 {
			break
		}
		if i == 0 || !isNameByte(rune(cond[i-1])) {
			out = append(out, cond[open+1:end])
		}
		j := strings.Index(cond[end:], "empty(")
		i = -1
		if j >= 0 {
			i = end + j
		}
	}
	return out
}

// condScanner reads a condition for condForms.
type condScanner struct {
	s     string
	i     int
	plain bool
}

func (c *condScanner) blanks() {
	for c.i < len(c.s) && isBlank(c.s[c.i]) {
		c.i++
	}
}

func (c *condScanner) end() bool {
	c.blanks()
	return c.i == len(c.s)
}

// eat takes tok after blanks, and reports whether it stood there.
func (c *condScanner) eat(tok string) bool {
	c.blanks()
	if strings.HasPrefix(c.s[c.i:], tok) {
		c.i += len(tok)
		return true
	}
	return false
}

func (c *condScanner) expr() bool {
	for {
		if !c.term() {
			return false
		}
		if !c.eat("&&") && !c.eat("||") {
			return true
		}
	}
}

func (c *condScanner) term() bool {
	for c.eat("!") {
	}
	if c.eat("(") {
		return c.expr() && c.eat(")")
	}
	return c.leaf()
}

// leaf takes a function, a bare word or a comparison.
func (c *condScanner) leaf() bool {
	c.blanks()
	word := c.word()
	switch {
	case word == "":
		return !c.plain && c.operand(false) && (!c.comparison() || c.operand(true))
	case c.plain:
		return true
	case c.i < len(c.s) && c.s[c.i] == '(':
		return condFunctions[word] && c.argument()
	}
	return !c.comparison()
}

// word takes a bare word: letters, digits, _, ., / and -, but no - first,
// which every release reads as a number's sign and stops on (-a).
func (c *condScanner) word() string {
	start := c.i
	for c.i < len(c.s) && (isNameByte(rune(c.s[c.i])) || strings.IndexByte("./", c.s[c.i]) >= 0 || c.s[c.i] == '-' && c.i > start) {
		c.i++
	}
	return c.s[start:c.i]
}

// argument takes a function's argument between parentheses: one word,
// blanks around it, as every release stops on a blank inside it
// (exists(a b)), and bmake 20261212 on a & or | (ParseWord).
func (c *condScanner) argument() bool {
	end := closing(c.s, c.i)
	if end < 0 {
		return false
	}
	arg := strings.TrimSpace(c.s[c.i+1 : end])
	c.i = end + 1
	return arg != "" && topLevelAny(arg, " \t&|") < 0
}

func (c *condScanner) comparison() bool {
	return c.eat("==") || c.eat("!=")
}

// operand takes a reference or a quoted string, or on the right of a
// comparison a bare word.
func (c *condScanner) operand(right bool) bool {
	c.blanks()
	rest := c.s[c.i:]
	switch {
	case strings.HasPrefix(rest, "${") || strings.HasPrefix(rest, "$("):
		end := closing(c.s, c.i+1)
		c.i = end + 1
		return end >= 0
	case strings.HasPrefix(rest, `"`):
		end := strings.IndexByte(rest[1:], '"')
		c.i += end + 2
		return end >= 0 && !strings.Contains(rest[1:end+1], `\`)
	}
	return right && c.word() != ""
}

// bsdFor reads the head of a .for, rest after its name, as every release
// does: variables, the word in, and a list bmake expands as it reads.
// Every release stops on a head with no in or no variable, and on a list
// whose words do not fill each variable as often; a list errata cannot
// count makes every value unknown.
func (r *reader) bsdFor(rest string) {
	vars, list, ok := forParts(rest)
	if !ok || vars == 0 {
		r.fail(fmt.Errorf("%s: a .for with no variable or no in, which make stops on", r.at()))
		return
	}
	items, why := r.expand(list)
	switch {
	case vars == 1:
	case why != "" || strings.ContainsAny(items, `"'`):
		r.end(fmt.Sprintf("the .for at %s gives %d variables a list errata cannot count", r.at(), vars))
	case len(strings.Fields(items))%vars != 0:
		r.fail(fmt.Errorf("%s: a .for of %d variables over %d words, which make stops on", r.at(), vars, len(strings.Fields(items))))
	}
}

// forVars are the variables a .for head, rest after its name, names
// before its in.
func forVars(rest string) []string {
	var out []string
	for {
		word, after := firstWord(rest)
		if word == "" || word == "in" {
			return out
		}
		out, rest = append(out, word), after
	}
}

// forParts are how many variables a .for head names before its in, the
// list after it, and false when it has no in.
func forParts(rest string) (int, string, bool) {
	n := 0
	for {
		word, after := firstWord(rest)
		switch word {
		case "":
			return n, "", false
		case "in":
			return n, after, true
		}
		n++
		rest = after
	}
}
