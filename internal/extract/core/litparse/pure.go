package litparse

import (
	"slices"
	"strings"
)

// impure reports whether t, in a row with Invokes, reaches a member that
// is not pure: after a ::, any member but one the row's PureTypes lists
// for the type literal before it, so
// [delegate]::CreateDelegate, [string]::Create and $t::M count; a .
// after a type literal of a type that is not one of PureTypes, as
// [AppDomain].Assembly; and after a . or a ?., the PSObject member or a
// member called whose name is not one of Pure, as .GetType() or
// .Set('x', 'b'). The member is the token after the mark past blanks,
// comments and a backtick that ends its line, where pwsh reads it.
func (p *parser) impure(t token) bool {
	switch {
	case p.t.is(t, "::"):
		return p.impureStatic(t)
	case p.t.is(t, "."):
		if name, ok := p.typeBefore(t); ok && !p.pureType(name) {
			return true
		}
	}
	return p.impureMember(t)
}

// impureStatic reports whether t, a ::, reaches a static member that is
// not pure: anything after a value, or a member the row's PureTypes does
// not list for the type literal before t.
func (p *parser) impureStatic(t token) bool {
	name, ok := p.typeBefore(t)
	n := p.memberAfter()
	return !ok || n.kind != tIdent || !p.pureStatic(name, p.t.text(n))
}

// impureMember reports whether t, a . or a ?., reaches the
// PSObject member or a call impureCall reports. A . with a blank on each
// side, as . ./defs.ps1, is a Source, which sources reads.
func (p *parser) impureMember(t token) bool {
	n := p.memberAfter()
	switch {
	case !p.t.is(t, ".") && !p.t.is(t, "?."):
		return false
	case p.t.is(t, ".") && !t.glued && !n.glued:
		return false
	case n.kind == tIdent && foldsTo(p.t.text(n), "psobject"):
		return true
	}
	return p.impureCall(n)
}

// memberAfter is the token after the mark being read that names its
// member: the next token, or past a backtick that ends its line, the one
// on the next line, as pwsh reads $o.` then GetType() on the next line.
func (p *parser) memberAfter() token {
	if n := p.peek(); !p.t.is(n, "`") || !p.peekAt(1).line {
		return n
	}
	return p.peekAt(1)
}

// impureCall reports whether t, a word or a string after a member's mark,
// is called and is not one of Pure, outside a type literal or an attribute.
func (p *parser) impureCall(t token) bool {
	return (t.kind == tIdent || t.kind == tString) && p.callsMember(t) && !p.pure(t) && !p.inTypeLiteral()
}

// inTypeLiteral reports whether the innermost bracket open is a [ with no
// operand glued before it, a type literal or an attribute, as
// [System.Diagnostics.DebuggerHidden()], whose dotted name reaches no
// member.
func (p *parser) inTypeLiteral() bool {
	n := len(p.open)
	if n == 0 || p.open[n-1].close != ']' {
		return false
	}
	at := p.open[n-1].at
	return at == 0 || !operandByte(p.src[at-1])
}

// operandByte reports whether b may end an operand a [ glued after it
// indexes, as $a[0], f()[0] or 'ab'[0].
func operandByte(b byte) bool {
	return identByte(b) || strings.IndexByte("$)]}'\"", b) >= 0
}

// typeLimit bounds the bytes a type literal or a generic method's type
// list is looked for in, so a file of nested brackets reads in linear
// time; a longer one reads as no type.
const typeLimit = 256

// typeBefore returns the type of the literal t stands glued after, as
// System.String in [System.String]::Join, and reports whether one does: a
// ] that closes a [ with no operand glued before it, around a type's name.
// An index, as $a[0] or (f)[0], is no type literal.
func (p *parser) typeBefore(t token) (string, bool) {
	end := t.start - 1
	if end < 0 || p.src[end] != ']' {
		return "", false
	}
	open := matchingOpen(p.src, end)
	if open < 0 || open > 0 && operandByte(p.src[open-1]) {
		return "", false
	}
	name := p.src[open+1 : end]
	if name == "" || !identStart(name[0]) || strings.Trim(name, typeBytes) != "" {
		return "", false
	}
	return name, true
}

// typeBytes are the bytes a type literal's name is written with, as
// System.Collections.Generic.List[string].
const typeBytes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.,[] "

// matchingOpen returns where the [ that the ] at end closes stands in src,
// or -1 past typeLimit bytes or the start of src.
func matchingOpen(src string, end int) int {
	depth := 0
	for i := end; i >= 0 && i > end-typeLimit; i-- {
		switch src[i] {
		case ']':
			depth++
		case '[':
			depth--
		}
		if depth == 0 {
			return i
		}
	}
	return -1
}

// matchingClose returns where the ] that closes the [ that s starts with
// stands, or -1 when s starts with no [ or it closes past typeLimit bytes.
func matchingClose(s string) int {
	if !strings.HasPrefix(s, "[") {
		return -1
	}
	depth := 0
	for i := 0; i < len(s) && i < typeLimit; i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth == 0 {
			return i
		}
	}
	return -1
}

// pureType reports whether name, a type literal's, is one of the row's
// PureTypes, with or without System. and the [] of an array.
func (p *parser) pureType(name string) bool {
	_, ok := p.syn.PureTypes[typeKey(name)]
	return ok
}

// pureStatic reports whether member is one the row's PureTypes lists for
// the type name.
func (p *parser) pureStatic(name, member string) bool {
	return slices.ContainsFunc(p.syn.PureTypes[typeKey(name)], func(w string) bool { return foldsTo(member, w) })
}

// typeKey is name, a type literal's, as PureTypes writes it: in lower
// case, without System. and the [] of an array.
func typeKey(name string) string {
	return strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(name), "[]"), "system.")
}

// callsMember reports whether t, a member's name, is called: a ( or a {
// glued after it, or after a generic method's types, as .M[string](. A
// block in place of the paren is the call's one argument, as
// $l.ConvertAll{ $_ } (tokenizer.cs, GetInvokeMemberOpenParen).
func (p *parser) callsMember(t token) bool {
	rest := p.src[t.end:]
	if i := matchingClose(rest); i > 0 {
		rest = rest[i+1:]
	}
	return strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "{")
}

// pure reports whether t, a word or a string, names one of the row's Pure.
func (p *parser) pure(t token) bool {
	name := strings.Trim(p.src[t.start:t.end], "'\""+typographicQuotes)
	return slices.ContainsFunc(p.syn.Pure, func(w string) bool { return foldsTo(name, w) })
}

// callsLookup reports whether one of the row's Calls starts at t.
func (p *parser) callsLookup(t token) bool {
	return slices.ContainsFunc(p.syn.Calls, func(w string) bool { return p.lookupAt(t, w) })
}

// impureName reads t, an argument of a lookup, and reports whether it
// names a member the lookup calls that is not one of the row's Pure: in a
// Calls lookup, the first word or string that is no parameter's name, as
// Set in % Set x b or 'Set' in .ForEach('Set', 'x', 'b'). A block before
// it calls no member.
func (p *parser) impureName(t token) bool {
	s := &p.obs.lookup
	switch {
	case !s.calls || s.named:
		return false
	case t.kind == tOpen:
		s.named = true // ForEach-Object { ... } calls the block
		return false
	case t.kind != tIdent && t.kind != tString || t.glued && p.t.is(p.prev, "-"):
		return false
	}
	s.named = true
	return !p.pure(t)
}
