package qmake

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// maxIncludes is how deep include() may nest before the plugin refuses the
// project, so a file that includes itself ends. qmake refuses such a cycle
// too.
const maxIncludes = 32

// elem is one element of a variable's list: its text as the file writes
// it, the file and line it is written at, and whether every qmake run
// gives it there, which a scope, a reference errata cannot resolve or a
// statement errata does not follow takes away.
type elem struct {
	text, file string
	line       int
	lit        bool
}

// variable is a variable's list as the walk knows it. open says the list
// may hold elements errata does not know as well: ones qmake set before
// the project, as the QT and CONFIG every project starts with, or ones a
// statement errata does not follow may have added. No element before
// known is literal, and dirty says an assignment changed the list since
// the last statement errata does not follow, so taint visits only the
// lists and elements that can still be literal.
type variable struct {
	elems []elem
	open  bool
	known int
	dirty bool
}

// evaluator walks a project file and the files it includes, in qmake's
// order, keeping every variable's list. stopped is set past an error() or
// a requires(), after which qmake may run no more of the project, so what
// follows is as a scope's. dirty are the lists an assignment changed since
// the last taint, and made counts the elements the walk has made, which
// maxElements bounds.
type evaluator struct {
	files   *sent.Files
	vars    map[string]*variable
	dirty   []*variable
	made    int
	depth   int
	stopped bool
}

// newEvaluator is an evaluator of the files a request carries.
func newEvaluator(files *sent.Files) *evaluator {
	return &evaluator{files: files, vars: map[string]*variable{}}
}

// get is the variable name, a new open one when the walk has not set it,
// since qmake may have, marked as one an assignment changes.
func (e *evaluator) get(name string) *variable {
	v, ok := e.vars[name]
	if !ok {
		v = &variable{open: true}
		e.vars[name] = v
	}
	if !v.dirty {
		v.dirty = true
		e.dirty = append(e.dirty, v)
	}
	return v
}

// taint is a statement errata does not follow, which may set any variable:
// every element so far is no longer literal, and every list open. A list
// no assignment changed since the last taint is so already, so only the
// changed lists are visited, from their first element that may be
// literal: a project of many such statements and long lists is read in
// time in proportion to its elements, not their product.
func (e *evaluator) taint() {
	for _, v := range e.dirty {
		v.open, v.dirty = true, false
		maybe(v.elems[v.known:])
		v.known = len(v.elems)
	}
	e.dirty = e.dirty[:0]
}

// file is the walk of one file: its path, the directory a path it writes
// is relative to, and how many scopes are open.
type file struct {
	path, dir string
	open      int
}

// evalFile walks f, whose statements run only maybe when cond is set, as
// in a scope or a file a scope includes.
func (e *evaluator) evalFile(f wire.File, cond bool) error {
	lines, err := lex(f)
	if err != nil {
		return err
	}
	fl := &file{path: f.Path, dir: path.Dir(f.Path)}
	for _, l := range lines {
		if err := e.statement(fl, l, 0, cond); err != nil {
			return fmt.Errorf("%s:%d: %w", f.Path, l.first, err)
		}
	}
	if fl.open > 0 {
		return fmt.Errorf("%s: a scope is never closed, which qmake refuses", f.Path)
	}
	return nil
}

// assignment is an assignment's start: a variable's name and the
// operator after it.
var assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.]*)[ \t]*(\+=|-=|\*=|~=|=)`)

// call is a statement that calls a function: its name and its arguments.
var call = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)[ \t]*\((.*)\)[ \t]*$`)

// statement walks the statement of l that starts at the byte at, inside a
// scope or not, as cond says.
func (e *evaluator) statement(fl *file, l logical, at int, cond bool) error {
	at = skipBlanks(l.text, at)
	text := l.text[at:]
	cond = cond || fl.open > 0 || e.stopped
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if text[0] == '}' {
		return e.closer(fl, l, at+1)
	}
	if m := assignment.FindStringSubmatchIndex(text); m != nil {
		return e.assign(fl, l, text[m[2]:m[3]], text[m[4]:m[5]], at+m[1], cond)
	}
	if m := call.FindStringSubmatch(text); m != nil && !strings.ContainsAny(m[2], "{}") {
		return e.function(fl, m[1], m[2], cond)
	}
	return e.scope(fl, l, at)
}

// skipBlanks is the offset of the first byte of text from at that is no
// blank.
func skipBlanks(text string, at int) int {
	for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
		at++
	}
	return at
}

// closer walks what follows a } that closes a scope: nothing, or an else
// with a scope or a statement of its own, which runs only maybe.
func (e *evaluator) closer(fl *file, l logical, at int) error {
	if fl.open == 0 {
		return errors.New("a } that closes no scope, which qmake refuses")
	}
	fl.open--
	rest := strings.TrimLeft(l.text[at:], " \t")
	if rest == "" {
		return nil
	}
	after, ok := strings.CutPrefix(rest, "else")
	if !ok {
		return errors.New("a statement after a } other than else, which errata does not read")
	}
	return e.scope(fl, l, len(l.text)-len(after))
}

// scope walks a statement that tests a condition: the condition, then a
// { that opens a scope, which a } on the same line may close, or a : and
// the statement it guards, which it walks as one that may not run.
// Anything else is a statement errata does not follow.
func (e *evaluator) scope(fl *file, l logical, at int) error {
	i := separator(l.text, at)
	if i < 0 {
		e.taint()
		return nil
	}
	if l.text[i] == ':' {
		return e.statement(fl, l, i+1, true)
	}
	fl.open++
	inner := strings.TrimRight(l.text[i+1:], " \t")
	if !strings.HasSuffix(inner, "}") {
		return e.statement(fl, l, i+1, true)
	}
	one := l
	one.text = l.text[:i+1+len(inner)-1]
	if err := e.statement(fl, one, i+1, true); err != nil {
		return err
	}
	fl.open--
	return nil
}

// separator is the offset of the first : or { in text from at that is
// outside quotes and parentheses, which ends a condition, or -1, as for a
// $${} first, which a condition does not hold.
func separator(text string, at int) int {
	var s scanner
	for i := at; i < len(text); i++ {
		if s.quote == 0 && strings.HasPrefix(text[i:], "${") {
			return -1
		}
		if s.next(text[i]) && (text[i] == ':' || text[i] == '{') {
			return i
		}
	}
	return -1
}

// scanner follows the quotes and parentheses of a line a byte at a time,
// and the \ escapes of qmake's parser: a \ before one of escapable makes
// that byte plain, so an escaped quote opens no quote.
type scanner struct {
	quote  byte
	depth  int
	escape bool
}

// escapable are the bytes a \ escapes in qmake's parser (qmakeparser.cpp).
const escapable = "[]{}()$\\'\""

// next moves s past c and reports whether c stands outside quotes and
// parentheses and is none of them itself.
func (s *scanner) next(c byte) bool {
	if s.escape {
		s.escape = false
		if strings.IndexByte(escapable, c) >= 0 {
			return false
		}
	}
	switch {
	case c == '\\':
		s.escape = true
		return false
	case s.quote != 0:
		if c == s.quote {
			s.quote = 0
		}
		return false
	}
	return s.bare(c)
}

// bare moves s past c, which stands outside quotes and after no \, and
// reports whether c is outside parentheses and none of them or a quote.
func (s *scanner) bare(c byte) bool {
	switch {
	case c == '"' || c == '\'':
		s.quote = c
		return false
	case c == '(':
		s.depth++
		return false
	case c == ')' && s.depth > 0:
		s.depth--
		return false
	}
	return s.depth == 0
}

// function walks a statement that calls name with args: include() of a
// file the request carries, walked in place; message(), warning() and
// log(), which set nothing; error() and requires(), past which qmake may
// stop. Any other is a statement errata does not follow.
func (e *evaluator) function(fl *file, name, args string, cond bool) error {
	switch name {
	case "message", "warning", "log":
		return nil
	case "error", "requires":
		e.stopped = true
		return nil
	case "include":
		return e.include(fl, strings.TrimSpace(args), cond)
	}
	e.taint()
	return nil
}

// include walks the file the include() of fl names with arg, relative to
// fl's directory. An include whose path errata cannot read, or that takes
// more arguments, is a statement errata does not follow; a file the
// request does not carry, or one outside the repository, is an error.
func (e *evaluator) include(fl *file, arg string, cond bool) error {
	p := strings.Trim(arg, `"`)
	if p == "" || strings.ContainsAny(p, "$,\\'\" \t()") {
		e.taint()
		return nil
	}
	f, err := e.files.Resolve(fl.dir, p)
	var notSent *sent.NotSent
	switch {
	case errors.As(err, &notSent):
		return fmt.Errorf("the project includes %s; add it to the entry's files", notSent.Error())
	case err != nil:
		return err
	case e.depth == maxIncludes:
		return fmt.Errorf("include() nests more than %d deep, the limit", maxIncludes)
	}
	e.depth++
	defer func() { e.depth-- }()
	return e.evalFile(f, cond)
}
