package provider

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// identityKeys are the keys a selector reads an object, a container, a port
// or a volume by: kind and apiVersion, and the name and namespace of an
// object or of a member of one.
var identityKeys = map[string]bool{"apiVersion": true, "kind": true, "name": true, "namespace": true}

// Selects reports whether m, a pointer of Object.Marks, ends at a key a
// selector reads by: apiVersion, kind, name or namespace, at any depth. A
// value there may decide which object, container, port or volume a rule
// reads, so the whole object is not literal, not the one path.
func Selects(m string) bool {
	i := strings.LastIndexByte(m, '/')
	return i >= 0 && identityKeys[m[i+1:]]
}

// Find is the node of doc that the pointer p names, and an error when p is
// no RFC 6901 pointer or names no node of doc: a member that is absent, an
// index that is not a decimal of no leading zero or is past the end, or a
// step into a scalar.
func Find(doc any, p string) (any, error) {
	tokens, err := tokensOf(p)
	if err != nil {
		return nil, err
	}
	node := doc
	for _, t := range tokens {
		if node, err = step(node, t); err != nil {
			return nil, fmt.Errorf("the pointer %s: %w", strconv.Quote(p), err)
		}
	}
	return node, nil
}

// Replace sets the node of doc that p names to v, and reports whether p
// names one other than doc itself.
func Replace(doc any, p string, v any) bool {
	tokens, err := tokensOf(p)
	if err != nil || len(tokens) == 0 {
		return false
	}
	parent, err := Find(doc, p[:len(p)-len(escape(tokens[len(tokens)-1]))-1])
	if err != nil {
		return false
	}
	last := tokens[len(tokens)-1]
	switch c := parent.(type) {
	case map[string]any:
		if _, ok := c[last]; ok {
			c[last] = v
			return true
		}
	case []any:
		if i, err := index(last, len(c)); err == nil {
			c[i] = v
			return true
		}
	}
	return false
}

// tokensOf are the reference tokens of p, each unescaped: ~1 as / and ~0 as
// ~. A pointer other than "" starts with /, and a ~ is followed by 0 or 1.
func tokensOf(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	if p[0] != '/' {
		return nil, fmt.Errorf("the pointer %s does not start with /", strconv.Quote(p))
	}
	parts := strings.Split(p[1:], "/")
	for i, t := range parts {
		for j := range len(t) {
			if t[j] == '~' && (j+1 == len(t) || t[j+1] != '0' && t[j+1] != '1') {
				return nil, fmt.Errorf("the pointer %s holds a ~ followed by neither 0 nor 1", strconv.Quote(p))
			}
		}
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

// escape is the token t as a pointer writes it.
func escape(t string) string {
	return strings.ReplaceAll(strings.ReplaceAll(t, "~", "~0"), "/", "~1")
}

// step is the child t of node.
func step(node any, t string) (any, error) {
	switch c := node.(type) {
	case map[string]any:
		v, ok := c[t]
		if !ok {
			return nil, fmt.Errorf("no member %s", strconv.Quote(t))
		}
		return v, nil
	case []any:
		i, err := index(t, len(c))
		if err != nil {
			return nil, err
		}
		return c[i], nil
	}
	return nil, fmt.Errorf("%s steps into a scalar", strconv.Quote(t))
}

// index is the token t as an index of a sequence of n elements.
func index(t string, n int) (int, error) {
	i, err := strconv.Atoi(t)
	switch {
	case err != nil || i < 0 || t != strconv.Itoa(i):
		return 0, fmt.Errorf("%s is no index of a sequence", strconv.Quote(t))
	case i >= n:
		return 0, errors.New("index " + t + " is past the end of a sequence of " + strconv.Itoa(n))
	}
	return i, nil
}
