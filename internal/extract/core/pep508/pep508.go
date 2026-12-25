// Package pep508 reads the parts of a PEP 508 requirement that say which
// versions of a package it takes: the name it starts with, past its extras
// either the URL after an @ or the version specifier up to its marker, and
// the name as PEP 503 folds it. The dependency extractor reads
// pyproject.toml and pip's requirements files with it, and the python-deps
// plugin setup.cfg and the pip list of a conda environment file, so the two
// keep one reading rather than copies that drift. It imports only the
// standard library, so that a plugin can link it (ADR 0024).
package pep508

import (
	"regexp"
	"strings"
	"unicode"
)

// Requirement is what Parse reads of one requirement. Each offset is the
// byte of the requirement's text the part starts at, which a reader turns
// into the line the part is on.
type Requirement struct {
	// Name is the name the requirement starts with, "" for a text that
	// starts with no name.
	Name string
	// HasURL reports a requirement of the package from a URL,
	// name @ https://..., which names no version in the file. URL is the
	// text after the @ up to any marker, trimmed, and URLAt its offset.
	HasURL bool
	URL    string
	URLAt  int
	// Spec is the version specifier after the name and its extras, up to
	// any marker after a ;, without the parentheses PEP 508 allows around
	// it, such as >=2.31,<3; "" for none. SpecAt is its offset.
	Spec   string
	SpecAt int
}

// Parse reads the requirement s.
func Parse(s string) Requirement {
	name, rest := Name(s)
	r := Requirement{Name: name}
	if name == "" {
		return r
	}
	// rest stays a suffix of s, so len(s)-len(rest) is where it starts in
	// s.
	rest = afterExtras(strings.TrimLeftFunc(rest, unicode.IsSpace))
	if url, ok := strings.CutPrefix(rest, "@"); ok {
		url = strings.TrimLeftFunc(url, unicode.IsSpace)
		text, _, _ := strings.Cut(url, ";")
		r.HasURL, r.URL, r.URLAt = true, strings.TrimSpace(text), len(s)-len(url)
		return r
	}
	r.Spec, r.SpecAt = specifier(s, rest)
	return r
}

// afterExtras is rest after the extras a requirement's name may take, such
// as [socks], and the blanks after them.
func afterExtras(rest string) string {
	if r, ok := strings.CutPrefix(rest, "["); ok {
		_, rest, _ = strings.Cut(r, "]")
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	}
	return rest
}

// specifier is the version specifier of the requirement s whose suffix
// rest follows its name and extras, up to any marker, without the
// parentheses PEP 508 allows around it, and the offset in s it starts at.
func specifier(s, rest string) (spec string, start int) {
	p, paren := strings.CutPrefix(rest, "(")
	if paren {
		rest = strings.TrimLeftFunc(p, unicode.IsSpace)
	}
	// The specifier starts where rest does, the last time rest is a
	// suffix of s: what follows cuts its end.
	start = len(s) - len(rest)
	rest, _, _ = strings.Cut(rest, ";")
	spec = strings.TrimSpace(rest)
	if paren {
		spec = strings.TrimSpace(strings.TrimSuffix(spec, ")"))
	}
	return spec, start
}

// Name cuts the name a PEP 508 requirement starts with, after any blanks:
// letters, digits, -, _ and ., ending in a letter or digit. It does not
// check that the name starts with a letter or a digit, as PEP 508's does,
// so -e reads as a name; a reader that must refuse that checks it. It is ""
// for a text with no letter or digit before its first other byte.
func Name(s string) (name, rest string) {
	s = strings.TrimLeft(s, " \t")
	end := 0
	for end < len(s) && (isAlnum(s[end]) || s[end] == '-' || s[end] == '_' || s[end] == '.') {
		end++
	}
	for end > 0 && !isAlnum(s[end-1]) {
		end--
	}
	return s[:end], s[end:]
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// separators are the runs PEP 503 folds to one -.
var separators = regexp.MustCompile(`[-_.]+`)

// Normalize is a Python name as PEP 503 normalizes it: in lower case, with
// each run of -, _ and . read as one -, so Foo_Bar and foo-bar are one
// package.
func Normalize(name string) string {
	return separators.ReplaceAllString(strings.ToLower(name), "-")
}

// CommentAt is where a comment starts in a line of a pip requirements file,
// -1 for none: a # at the start or after a blank, as pip's req_file reads
// one.
func CommentAt(line string) int {
	for i := range len(line) {
		if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return i
		}
	}
	return -1
}

// OptionAt is where the options after a requirement in a line of a pip
// requirements file start, such as --hash=, -1 for none: a - after a blank,
// a space or a tab, as pip splits options at any white space.
func OptionAt(s string) int {
	for i := 1; i < len(s); i++ {
		if s[i] == '-' && (s[i-1] == ' ' || s[i-1] == '\t') {
			return i
		}
	}
	return -1
}
