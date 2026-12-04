package msbuild

import (
	"fmt"
	"path"
	"strings"
)

// expand is s with each $(Name) replaced by the property's value, as
// MSBuild expands a property, an item's metadata or a condition, or s as
// written with why it is not literal.
func (p *project) expand(s, file string) (string, string) {
	return p.expandAt(s, file, false)
}

// expandAt is expand, in an import's path when paths is set: there
// MSBuildThisFileDirectory and MSBuildProjectDirectory name directories of
// the repository, which join reads from its top.
func (p *project) expandAt(s, file string, paths bool) (string, string) {
	var b strings.Builder
	for i := 0; i < len(s); {
		j := strings.IndexAny(s[i:], "$@%")
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+j])
		n, text, why := p.reference(s[i+j:], file, paths)
		if why != "" {
			return s, why
		}
		b.WriteString(text)
		i += j + n
	}
	if p.fs.bytes -= int64(b.Len()); p.fs.bytes < 0 && p.err == nil {
		p.err = fmt.Errorf("%s: the values the projects expand hold more than %d bytes in all, the entry's max_bytes; set max_bytes higher", p.path, p.fs.maxBytes)
	}
	return b.String(), ""
}

// reference reads what s starts with, a $, @ or %: how many bytes it takes,
// the text it stands for, or why it is not literal.
func (p *project) reference(s, file string, paths bool) (int, string, string) {
	open := len(s) > 1 && s[1] == '('
	switch {
	case s[0] == '$' && open:
		end := strings.IndexByte(s, ')')
		if end < 0 || !propertyName.MatchString(s[2:end]) {
			return 0, "", "a property function, which MSBuild computes"
		}
		text, why := p.lookup(s[2:end], file, paths)
		return end + 1, text, why
	case open:
		return 0, "", "an item list or item metadata, which MSBuild fills in as it evaluates items"
	case escaped(s):
		return 0, "", "an escaped character, " + s[:3] + ", which MSBuild reads back where the value is used"
	}
	return 1, s[:1], ""
}

// escaped reports whether s starts with an escaped character: a % and two
// hexadecimal digits.
func escaped(s string) bool {
	return s[0] == '%' && len(s) > 2 && hex(s[1]) && hex(s[2])
}

// hex reports whether c is a hexadecimal digit.
func hex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// lookup is the value of the property name, in file, or why it is not
// literal.
func (p *project) lookup(name, file string, paths bool) (string, string) {
	key := lower(name)
	if paths && key == "msbuildthisfiledirectory" {
		return rootMark + path.Dir(file) + "/", ""
	}
	if paths && key == "msbuildprojectdirectory" {
		return rootMark + path.Dir(p.path), ""
	}
	if text, ok := reserved(key, file, p.path); ok {
		return text, ""
	}
	if v, ok := p.props[key]; ok {
		return v.text, v.why
	}
	return "", p.unset(name)
}

// reserved is the value of a property MSBuild sets from the name of the
// project or of the file it is evaluating, which no file may set.
func reserved(key, file, project string) (string, bool) {
	for _, r := range []struct{ prefix, f string }{{"msbuildproject", project}, {"msbuildthis", file}} {
		base := path.Base(r.f)
		switch key {
		case r.prefix + "file":
			return base, true
		case r.prefix + "name":
			return strings.TrimSuffix(base, path.Ext(base)), true
		case r.prefix + "extension":
			return path.Ext(base), true
		}
	}
	return "", false
}

// unset is why a property no file of the entry sets is not literal.
func (p *project) unset(name string) string {
	switch {
	case p.global != "":
		return p.global + ", and one may set $(" + name + ")"
	case p.opaque != "":
		return p.opaque + ", may set $(" + name + ")"
	case len(p.toolset) > 0:
		return fmt.Sprintf("no file of the entry sets $(%s), and %s, or the environment, may", name, p.toolset[0])
	}
	return fmt.Sprintf("no file of the entry sets $(%s), so MSBuild reads it from the environment or a global property", name)
}
