// Package npmrange is how npm reads a range in a package.json: the
// sections that name one, an alias that installs a package under another
// name, and a range npm reads from somewhere other than its text. It is
// the dependency extractor's, kept apart and importing only the standard
// library, so that the js-deps plugin can link it (ADR 0024) and the two
// keep one rule rather than copies that drift.
package npmrange

import "strings"

// Sections are the parts of a package.json that name a range of each
// package, in the order npm documents them.
var Sections = []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"}

// Alias is the package and the range of an npm alias, npm:name@range,
// which installs name under another key; false for any other text.
func Alias(v string) (name, r string, ok bool) {
	rest, ok := strings.CutPrefix(v, "npm:")
	if !ok {
		return "", "", false
	}
	name, r = SplitAt(rest)
	return name, r, name != ""
}

// SplitAt splits a descriptor such as name@1.2.3 or @scope/name@npm:^1 at
// the @ after the name, which a scoped name starts with too; "" for none.
func SplitAt(d string) (name, rest string) {
	i := strings.IndexByte(d[min(1, len(d)):], '@')
	if i < 0 {
		return "", ""
	}
	i += min(1, len(d))
	return d[:i], d[i+1:]
}

// NotLiteral reports whether npm reads the range v from somewhere other
// than the text: a protocol or a path holds a : or a /, which no range of
// versions holds, and a dist-tag starts with a letter, which a range
// starts with only as x, as in x or x.1, or as the v of v1.2. An empty
// range, which npm reads as any version, is not literal too.
func NotLiteral(v string) bool {
	if v == "" || strings.ContainsAny(v, ":/") {
		return true
	}
	c := v[0] | 0x20 // lower case, for a letter
	if c < 'a' || c > 'z' {
		return false
	}
	return tag(c, v)
}

// tag reports whether v, a range whose first byte is the letter c in lower
// case, is a dist-tag: any word but x or v as a range writes them.
func tag(c byte, v string) bool {
	switch c {
	case 'x':
		return len(v) > 1 && v[1] != '.' && v[1] != ' '
	case 'v':
		return len(v) == 1 || v[1] < '0' || v[1] > '9'
	}
	return true
}
