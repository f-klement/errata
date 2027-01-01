package qmake

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// maxElements bounds the elements a walk makes, each word of a value and
// each element a reference copies: a list that refers to itself, X +=
// $$X, doubles on each line, and 30 such lines would make 2^30. The
// largest list errata takes is wire.MaxValues, and a real project makes a
// few thousand.
const maxElements = 1 << 20

// assign walks an assignment of l to the variable name with the operator
// op, whose value starts at the byte at, inside a scope or not, as cond
// says. In a scope the elements it adds are only maybe there; the words of
// a -= keep what errata knows of them, since the subtraction itself is
// what may not happen. A list that grows past wire.MaxValues is refused,
// since no reply could carry it.
func (e *evaluator) assign(fl *file, l logical, name, op string, at int, cond bool) error {
	news, err := e.words(fl, l, at)
	if err != nil {
		return err
	}
	if cond && op != "-=" {
		maybe(news)
	}
	v := e.get(name)
	v.apply(op, news, cond)
	if len(v.elems) > wire.MaxValues {
		return fmt.Errorf("the list of %s holds more than %d elements, the limit", name, wire.MaxValues)
	}
	return nil
}

// apply is the assignment op of news to v, in a scope or not.
func (v *variable) apply(op string, news []elem, cond bool) {
	switch op {
	case "=":
		v.set(news, cond)
	case "+=":
		v.elems = append(v.elems, news...)
	case "*=":
		v.unique(news)
	case "-=":
		v.remove(news, cond)
	default:
		v.rewrite(news)
	}
}

// maybe marks each of elems not literal.
func maybe(elems []elem) {
	for i := range elems {
		elems[i].lit = false
	}
}

// rewrite is ~= of news, a regular expression qmake applies to each
// element: after it no element is known, and the list is open.
func (v *variable) rewrite(news []elem) {
	v.open = true
	v.elems = append(v.elems, news...)
	maybe(v.elems)
	v.known = len(v.elems)
}

// set is = of news: the list becomes news, or, in a scope, may still be
// the old one, so the old and the new elements are each only maybe.
func (v *variable) set(news []elem, cond bool) {
	if !cond {
		v.elems, v.open, v.known = news, false, 0
		return
	}
	maybe(v.elems)
	v.elems = append(v.elems, news...)
	v.known = len(v.elems)
}

// unique is *= of news: each is added unless the list holds it already;
// when errata knows it does, the new one is passed over.
func (v *variable) unique(news []elem) {
	has := map[string]bool{}
	for _, e := range v.elems {
		if e.lit {
			has[e.text] = true
		}
	}
	for _, n := range news {
		if !n.lit || !has[n.text] {
			v.elems = append(v.elems, n)
		}
		if n.lit {
			has[n.text] = true
		}
	}
}

// remove is -= of news: each element equal to one of them goes, or, in a
// scope, may go and is no longer literal. An element whose text errata
// does not know may equal any element, which then may go.
func (v *variable) remove(news []elem, cond bool) {
	gone, unknown := goneOf(news)
	kept, known := v.elems[:0], 0
	for i, e := range v.elems {
		if gone[e.text] && !cond {
			continue
		}
		if unknown || gone[e.text] {
			e.lit = false
		}
		if i < v.known {
			known++
		}
		kept = append(kept, e)
	}
	v.elems, v.known = kept, known
}

// goneOf are the texts of the literal elements of news, and whether any
// of news is not literal.
func goneOf(news []elem) (map[string]bool, bool) {
	gone, unknown := map[string]bool{}, false
	for _, n := range news {
		gone[n.text] = gone[n.text] || n.lit
		unknown = unknown || !n.lit
	}
	return gone, unknown
}

// reference is a value that is one variable alone, $$NAME or $${NAME}.
var reference = regexp.MustCompile(`^\$\$(?:([A-Za-z_][A-Za-z0-9_.]*)|\{([A-Za-z_][A-Za-z0-9_.]*)\})$`)

// builtins are the variables qmake's evaluator gives a value of its own
// (the VarName list of qmakeevaluator.cpp). A project may assign one, and
// qmake 5 and 6 then give their own value for some, such as _LINE_ and
// LITERAL_HASH, and the project's for others, such as PWD: errata reads
// a reference to any of them as not literal.
var builtins = map[string]bool{
	"LITERAL_DOLLAR": true, "LITERAL_HASH": true, "LITERAL_WHITESPACE": true, "DIRLIST_SEPARATOR": true, "DIR_SEPARATOR": true,
	"OUT_PWD": true, "PWD": true, "IN_PWD": true, "_FILE_": true, "_LINE_": true, "_PRO_FILE_": true, "_PRO_FILE_PWD_": true,
	"QMAKE_HOST.arch": true, "QMAKE_HOST.name": true, "QMAKE_HOST.os": true, "QMAKE_HOST.version": true,
	"QMAKE_HOST.version_string": true, "_DATE_": true, "_QMAKE_CACHE_": true, "_QMAKE_SUPER_CACHE_": true, "QMAKE_DIR_SEP": true,
}

// words are the elements of the value of l from the byte at, split at
// blanks outside quotes and the parentheses of a function. qmake's parser
// drops the quotes, so the element 'a b' is a b, and a"b c"d is ab cd. A
// word that is one reference to a variable whose every element is
// literal and whose list is closed is that list, unless qmake gives the
// variable a value of its own (builtins); a word that holds any other $,
// a \ or a parenthesis is not literal, and so is one qmake's quotes leave
// errata unsure of (unquote) and a quoted one a continued line splits. A { or a } outside $${} is refused: qmake
// reads it as a scope's. A walk that makes more than maxElements elements
// is refused.
func (e *evaluator) words(fl *file, l logical, at int) ([]elem, error) {
	var out []elem
	for _, w := range split(l.text, at) {
		raw := l.text[w[0]:w[1]]
		if strings.ContainsAny(strings.NewReplacer("${", "", "}", "").Replace(raw), "{}") || strings.Count(raw, "{") != strings.Count(raw, "}") {
			return nil, errors.New("a { or a } in a value, which qmake reads as a scope's")
		}
		at := wordAt(fl, l, w)
		before := len(out)
		if m := reference.FindStringSubmatch(raw); m != nil && !builtins[m[1]+m[2]] {
			out = append(out, e.expand(m[1]+m[2], at)...)
		} else {
			out = append(out, at)
		}
		if e.made += len(out) - before; e.made > maxElements {
			return nil, fmt.Errorf("the project makes more than %d elements, the limit", maxElements)
		}
	}
	return out, nil
}

// wordAt is the element the word w of l in fl is before any expansion:
// its text without qmake's quotes when it is literal, and else as written.
func wordAt(fl *file, l logical, w [2]int) elem {
	raw := l.text[w[0]:w[1]]
	text, sure := unquote(raw)
	at := elem{text: text, file: fl.path, line: l.lineAt(w[0]), lit: sure && !strings.ContainsAny(raw, `$\()`) && l.lineAt(w[0]) == l.lineAt(w[1]-1)}
	if !at.lit {
		at.text = raw
	}
	return at
}

// unquote is word with the quotes qmake's parser drops taken out, and
// whether errata is sure of the element: not when a quote is left in it,
// as one of the other kind inside quotes, or nothing is left of it.
func unquote(word string) (string, bool) {
	var b strings.Builder
	var quote byte
	for i := range len(word) {
		switch c := word[i]; {
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case c == quote:
			quote = 0
		default:
			b.WriteByte(c)
		}
	}
	text := b.String()
	return text, text != "" && !strings.ContainsAny(text, `"'`)
}

// expand is the list of the variable name for the word at, a reference to
// it: its elements, each at the line that writes it, when the list is
// closed and each is literal, and else the word, not literal.
func (e *evaluator) expand(name string, at elem) []elem {
	v, ok := e.vars[name]
	if !ok || v.open {
		return []elem{at}
	}
	for _, el := range v.elems {
		if !el.lit {
			return []elem{at}
		}
	}
	return append([]elem(nil), v.elems...)
}

// split is the offsets of each word of text from at: a run of bytes
// between blanks, where a quoted run and the parentheses after a $$name
// keep their blanks.
func split(text string, at int) [][2]int {
	var out [][2]int
	var s scanner
	start := -1
	for i := at; i < len(text); i++ {
		c := text[i]
		if s.next(c) && (c == ' ' || c == '\t') {
			out, start = word(out, start, i), -1
			continue
		}
		if start < 0 {
			start = i
		}
	}
	return word(out, start, len(text))
}

// word is out with the word from start to end added, when start is one.
func word(out [][2]int, start, end int) [][2]int {
	if start >= 0 {
		out = append(out, [2]int{start, end})
	}
	return out
}
