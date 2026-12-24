package turtle

import "strings"

// Resolving a relative IRI against a base, as RFC 3986 section 5.2 has it,
// which Turtle names (section 6.3). An IRI with a scheme is left as written:
// RDF compares IRIs as strings, with no normalisation.

// hasScheme says whether s starts with a scheme and its colon, rule
// scheme of RFC 3986 section 3.1: a letter, then letters, digits, +, - and
// dots.
func hasScheme(s string) bool {
	for i := range len(s) {
		if s[i] == ':' {
			return i > 0
		}
		if !schemeChar(s[i], i == 0) {
			return false
		}
	}
	return false
}

// schemeChar says whether c goes in a scheme, first when it would be its
// first character, which must be a letter.
func schemeChar(c byte, first bool) bool {
	return isLetter(c) || !first && (isDigit(rune(c)) || c == '+' || c == '-' || c == '.')
}

// parts are an IRI's five components, RFC 3986 Appendix B. A component
// that is absent differs from one that is empty: "a:?" has an empty query.
type parts struct {
	scheme, authority, path, query, fragment string
	hasAuthority, hasQuery, hasFragment      bool
}

// split is s in its components. s has a scheme when hasScheme says so.
func split(s string) parts {
	var c parts
	if hasScheme(s) {
		i := strings.IndexByte(s, ':')
		c.scheme, s = s[:i], s[i+1:]
	}
	if i := strings.IndexByte(s, '#'); i >= 0 {
		c.fragment, c.hasFragment, s = s[i+1:], true, s[:i]
	}
	if i := strings.IndexByte(s, '?'); i >= 0 {
		c.query, c.hasQuery, s = s[i+1:], true, s[:i]
	}
	if strings.HasPrefix(s, "//") {
		s = s[2:]
		i := strings.IndexByte(s, '/')
		if i < 0 {
			i = len(s)
		}
		c.authority, c.hasAuthority, s = s[:i], true, s[i:]
	}
	c.path = s
	return c
}

// resolve is the relative reference ref resolved against base, an IRI
// with a scheme: RFC 3986 section 5.2.2, the strict parser.
func resolve(ref, base string) string {
	r, b := split(ref), split(base)
	t := parts{scheme: b.scheme, fragment: r.fragment, hasFragment: r.hasFragment}
	switch {
	case r.hasAuthority:
		t.authority, t.hasAuthority = r.authority, true
		t.path, t.query, t.hasQuery = removeDots(r.path), r.query, r.hasQuery
	case r.path == "":
		t.authority, t.hasAuthority, t.path = b.authority, b.hasAuthority, b.path
		t.query, t.hasQuery = b.query, b.hasQuery
		if r.hasQuery {
			t.query, t.hasQuery = r.query, true
		}
	default:
		t.authority, t.hasAuthority = b.authority, b.hasAuthority
		t.path, t.query, t.hasQuery = removeDots(merge(b, r.path)), r.query, r.hasQuery
	}
	return t.String()
}

// merge is section 5.2.3: the reference's path after the base's
// directory, or after / when the base has an authority and no path.
func merge(b parts, path string) string {
	switch {
	case strings.HasPrefix(path, "/"):
		return path
	case b.hasAuthority && b.path == "":
		return "/" + path
	}
	return b.path[:strings.LastIndexByte(b.path, '/')+1] + path
}

// removeDots is remove_dot_segments, section 5.2.4.
func removeDots(in string) string {
	var out []string
	for in != "" {
		in, out = dotStep(in, out)
	}
	return strings.Join(out, "")
}

// dotStep is one turn of the loop of section 5.2.4, step 2: it takes the
// rule of A to D that the input starts with, or else E, which moves the
// first segment to the output.
func dotStep(in string, out []string) (string, []string) {
	switch {
	case strings.HasPrefix(in, "../"):
		return in[3:], out
	case strings.HasPrefix(in, "./"), strings.HasPrefix(in, "/./"):
		return in[2:], out
	case in == "/.":
		return "/", out
	case strings.HasPrefix(in, "/../"):
		return in[3:], dropLast(out)
	case in == "/..":
		return "/", dropLast(out)
	case in == "." || in == "..":
		return "", out
	}
	i := strings.IndexByte(in[1:], '/') + 1
	if i == 0 {
		i = len(in)
	}
	return in[i:], append(out, in[:i])
}

func dropLast(out []string) []string {
	if len(out) == 0 {
		return out
	}
	return out[:len(out)-1]
}

// String recomposes the components, section 5.3.
func (c parts) String() string {
	var b strings.Builder
	b.WriteString(c.scheme)
	b.WriteByte(':')
	if c.hasAuthority {
		b.WriteString("//")
		b.WriteString(c.authority)
	}
	b.WriteString(c.path)
	if c.hasQuery {
		b.WriteByte('?')
		b.WriteString(c.query)
	}
	if c.hasFragment {
		b.WriteByte('#')
		b.WriteString(c.fragment)
	}
	return b.String()
}
