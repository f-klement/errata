// Package helmfilestate holds what Helmfile 1.9 refuses in one state file
// alone, for the two readers of Helmfile states: the helmfile plugin
// (internal/ext/helmfile), which reads a state as Helmfile resolves it,
// and the dependency kind's helmfile rows, which read one file for the
// versions it pins. Since no reader imports another, the checks both need
// live here, below core, so that both refuse the same files: Helmfile's
// checks of the order of a file's top keys (CheckPolicy), its strict
// decode of each document into its own types (CheckDocument, from
// schema.go, generated from Helmfile's source), and its refusal of two
// releases of one name, namespace and kube context (Twice), with the
// order in which Helmfile gives a release its kube context (Contexts).
//
// It reads core's nodes and the file's text and opens nothing; how the
// fields of a release are found, through templates, bases and .gotmpl
// parts, is each reader's own.
package helmfilestate

import "strings"

// Field is a field of a release as a reader found it: its text as the
// state writes it, whether the state sets it to something other than null
// or empty, and whether its text is what Helmfile takes, no template
// computing it.
type Field struct {
	Text    string
	Set     bool
	Literal bool
}

// Unknown is a field the state may set to anything, as far as the reader
// can tell.
var Unknown = Field{Set: true}

// Release is what tells two releases apart to Helmfile: its name, its
// namespace after the top namespace: and its kube context after
// Contexts.Of.
type Release struct {
	Name, Namespace, Context Field
}

// Contexts are the kube contexts Helmfile gives a release besides its own:
// the top kubeContext:, which overrides every release's, the default
// environment's kubeContext and helmDefaults' kubeContext, which fill one
// a release does not set, in that order.
type Contexts struct {
	Override, Environment, Defaults Field
}

// Of is the kube context of a release whose own is own, as Helmfile's
// getKubeContext gives it: the override, else the release's own, else the
// environment's, else the defaults'. Helmfile takes the first that is not
// empty, so a field a template computes, which may render empty, makes
// the context unknown unless one before it is literal and set.
func (c Contexts) Of(own Field) Field {
	for _, f := range []Field{c.Override, own, c.Environment, c.Defaults} {
		switch {
		case f.Set && f.Literal:
			return f
		case f.Set:
			return Unknown
		}
	}
	return Field{Literal: true}
}

// Twice is Helmfile's refusal of two releases of rs that are one to it, of
// one name, namespace and kube context. at is the index of the later
// release of the first such pair that is sure, every field of both
// literal, and -1 when none is; maybe is whether some pair may be one,
// when a field of it is not literal.
func Twice(rs []Release) (at int, maybe bool) {
	for i := range rs {
		for _, o := range rs[:i] {
			same, sure := sameRelease(rs[i], o)
			if same && sure {
				return i, true
			}
			maybe = maybe || same
		}
	}
	return -1, maybe
}

// sameRelease reports whether a and b may be one release to Helmfile, and
// whether that is sure, every field of both literal.
func sameRelease(a, b Release) (same, sure bool) {
	sure = true
	for _, f := range []struct {
		x, y Field
		trim bool
	}{{a.Name, b.Name, true}, {a.Namespace, b.Namespace, true}, {a.Context, b.Context, false}} {
		x, y := f.x, f.y
		if x.Set && !x.Literal || y.Set && !y.Literal {
			sure = false
			continue
		}
		if text(x, f.trim) != text(y, f.trim) {
			return false, true
		}
	}
	return true, sure
}

// text is a literal field's text as Helmfile compares it, "" for one not
// set. A name and a namespace are trimmed (trim); a kube context is
// compared as written, so `"a"` and `" a"` are two contexts to Helmfile
// 1.9 and its two releases two releases.
func text(f Field, trim bool) string {
	switch {
	case !f.Set:
		return ""
	case trim:
		return strings.TrimSpace(f.Text)
	}
	return f.Text
}
