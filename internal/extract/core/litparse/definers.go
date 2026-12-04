package litparse

import (
	"strings"
	"unicode/utf8"
)

// definer reports whether t, prev standing before it, is w, one of the
// row's Definers: a command, or a word, a string or a variable on a drive,
// as $alias:s or ${function:s}; a string that names the command, as
// & 'Set-Alias'; after ::, the static member w names, or a string; or
// after ., a member w names, as .Drive.
func (p *parser) definer(t, prev token, w string) bool {
	if m, ok := strings.CutPrefix(w, "::"); ok {
		return p.static(t, m)
	}
	if m, ok := strings.CutPrefix(w, "."); ok {
		return p.t.is(prev, ".") && t.kind == tIdent && foldsTo(p.t.text(t), m)
	}
	return p.namesDefiner(t, prev, w)
}

// namesDefiner reports whether t, prev standing before it, is w, one of
// the row's Definers written as neither a static member nor a member: a
// variable on the drive w names, as $alias:s; after the row's sigil, a
// variable of that name in any scope; or a command, or a string that
// names it.
func (p *parser) namesDefiner(t, prev token, w string) bool {
	switch {
	case strings.HasSuffix(w, ":"):
		return p.onDrive(t, w, true)
	case p.syn.Sigil != 0 && w[0] == p.syn.Sigil:
		return p.variable(t) && foldsTo(p.bareName(t), w[1:])
	}
	return p.setter(t, prev, w) || p.names(t, w)
}

// static reports whether t is a :: before the static member m, as
// $sb::Create, or before a string, as {}::'Create', which PowerShell reads
// as the member it names. A member named at run time, as {}::$m, counts
// through the row's Invokes.
func (p *parser) static(t token, m string) bool {
	if !p.t.is(t, "::") {
		return false
	}
	rest := p.src[t.end:]
	r, _ := utf8.DecodeRuneInString(rest)
	word := len(rest) >= len(m) && foldsTo(rest[:len(m)], m) && (len(rest) == len(m) || !identByte(rest[len(m)]))
	return word || strings.ContainsRune(`'"`+typographicQuotes, r)
}

// names reports whether t is a string whose text is w, or a name that ends
// with w after a . or a \, as 'System.Management.Automation.ScriptBlock'
// or 'Microsoft.PowerShell.Utility\Set-Alias'.
func (p *parser) names(t token, w string) bool {
	if t.kind != tString {
		return false
	}
	s := strings.Trim(p.src[t.start:t.end], "@'\"\r\n"+typographicQuotes)
	n := len(s) - len(w)
	return n >= 0 && foldsTo(s[n:], w) && (n == 0 || s[n-1] == '.' || s[n-1] == '\\')
}

// constraint reports whether t, a word, is the type of a type constraint or
// of a variable's cast, as [scriptblock]$a or [scriptblock[]] $a: a ], after
// [] for an array, then blanks on its line and a variable. PowerShell makes
// no script block from a string by conversion, so the type defines nothing.
func (p *parser) constraint(t token) bool {
	rest, ok := strings.CutPrefix(strings.TrimPrefix(p.src[t.end:], "[]"), "]")
	rest = strings.TrimLeft(rest, " \t")
	return ok && len(rest) > 1 && rest[0] == '$' && (identStart(rest[1]) || rest[1] == '{')
}

// unreadName reports whether t, prev standing before it, makes a command's
// name the reader cannot read as written: a backtick glued after a word, as
// Set-Var`iable, which PowerShell reads as the byte after it, but not one
// before a blank or a line end, which continues the line; or a string glued
// after a word, as Set-Var'iable'.
func (p *parser) unreadName(t, prev token) bool {
	inWord := t.glued && (prev.kind == tIdent || p.t.is(prev, "-"))
	switch {
	case !inWord:
		return false
	case t.kind == tString:
		return true
	}
	next := p.src[t.end:min(t.end+1, len(p.src))]
	return p.t.is(t, "`") && !strings.ContainsAny(next, " \t\r\n")
}
