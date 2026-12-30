package jvm

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// canonical is a property name in Spring Boot's canonical form: elements of
// lower case letters, digits and -, joined by dots, each starting with a
// letter or a digit, and list indexes in brackets
// (ConfigurationPropertyName.isValid). An element of digits alone is
// written as an index.
var canonical = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*|\[[0-9]+\])*$`)

// checkSpringKey refuses a spring key that is not a canonical name, which
// Environment.getProperty reads by its exact text and not as the binder
// does, or that names an element of digits alone.
func checkSpringKey(key string) error {
	el, ok := elems(key)
	if !canonical.MatchString(key) || !ok || strings.HasPrefix(el[0], "[") {
		return fmt.Errorf("key is %s; write the property in Spring Boot's canonical form, lower case with dots, dashes and [n] for a list's item, such as server.port or my.hosts[0]", strconv.Quote(key))
	}
	return nil
}

// elems is a property name split into the elements Spring Boot compares
// when it binds a name: each element lower case with every - and _ left out,
// and an index as [n]. So my.propName, my.prop-name and my.prop_name are
// one property, as the probes of oracle_test.go showed Spring reading
// them. ok is false for a name the plugin does not compare as Spring does:
// an empty element, an element of digits alone, which Spring reads as an
// index, a bracket that holds anything but digits, and any character but
// ASCII letters, digits, - and _ in an element (Spring leaves some out and
// keeps others); such a name is irregular.
func elems(name string) ([]string, bool) {
	if !nameShape.MatchString(name) {
		return nil, false
	}
	parts := namePart.FindAllString(name, -1)
	out := make([]string, len(parts))
	for i, p := range parts {
		if p[0] == '[' {
			out[i] = p
			continue
		}
		e, ok := element(p)
		if !ok {
			return nil, false
		}
		out[i] = e
	}
	return out, true
}

// nameShape is a name of elements between dots, each followed by any
// indexes, an index of digits without a leading zero; namePart is one
// element or one index of such a name.
var (
	nameShape = regexp.MustCompile(`^[^.\[\]]+(?:\[(?:0|[1-9][0-9]*)\])*(?:\.[^.\[\]]+(?:\[(?:0|[1-9][0-9]*)\])*)*$`)
	namePart  = regexp.MustCompile(`\[[0-9]+\]|[^.\[\]]+`)
)

// element is one element of a name as Spring compares it: lower case, its
// - and _ left out; ok is false for one the plugin does not compare.
func element(e string) (string, bool) {
	if !elementChars.MatchString(e) {
		return "", false
	}
	out := strings.ToLower(dropDashes.Replace(e))
	return out, out != "" && !allDigits(out)
}

var (
	elementChars = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
	dropDashes   = strings.NewReplacer("-", "", "_", "")
)

func allDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// loose is a name with every character but a letter or a digit left out,
// lower case: what an irregular name could at most mean to Spring, which
// leaves some characters out of a name.
func loose(name string) string {
	var b strings.Builder
	for i := range len(name) {
		switch c := name[i]; {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + 'a' - 'A')
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		}
	}
	return b.String()
}

// A relation is how a file's property relates to the name a lookup asks
// for.
type relation uint8

const (
	unrelated relation = iota
	same               // the name itself
	item               // an item of the name's list, or below one
	member             // a key of the name's map, or below one
)

// relate is how the property of elements el relates to the name of
// elements q.
func relate(el, q []string) relation {
	if len(el) < len(q) {
		return unrelated
	}
	for i := range q {
		if el[i] != q[i] {
			return unrelated
		}
	}
	switch {
	case len(el) == len(q):
		return same
	case strings.HasPrefix(el[len(q)], "["):
		return item
	}
	return member
}
