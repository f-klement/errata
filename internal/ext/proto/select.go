package proto

import (
	"fmt"
	"slices"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// walk is one file's selection: the values found so far and the first
// error, after which the walk stops.
type walk struct {
	s      spec
	src    *src
	room   int
	values []wire.Value
	err    error
}

// along is the steps a walk took to where it stands, each [*] written as
// the name it matched.
type along []step

// then is a, one step further on, naming name.
func (a along) then(st step, name string) along {
	return append(slices.Clip(a), step{word: st.word, name: name})
}

// matches reports whether st selects name.
func (st step) matches(name string) bool { return st.all || st.name == name }

// top walks the path from the file's top.
func (w *walk) top(f *declared) {
	st, rest := w.s.steps[0], w.s.steps[1:]
	switch st.word {
	case "package", "syntax", "edition":
		w.single(st, map[string]*item{"package": f.pkg, "syntax": f.syntax, "edition": f.edition}[st.word])
	case "option":
		w.options(f.options, st, nil)
	case "message":
		w.messages(f.messages, st, rest, nil)
	case "enum":
		w.enums(f.enums, st, rest, nil)
	case "service":
		w.services(f.services, st, rest)
	}
}

// single adds v, the file's package, syntax or edition, when it states one.
func (w *walk) single(st step, v *item) {
	if v != nil {
		w.add(*v, st.word, along{st})
	}
}

// options adds the options list sets that st selects.
func (w *walk) options(list []option, st step, a along) {
	for _, o := range list {
		if st.matches(o.name) {
			w.add(o.value, o.name, a.then(st, o.name))
		}
	}
}

// messages walks rest into each of list that st selects.
func (w *walk) messages(list []*message, st step, rest []step, a along) {
	for _, m := range list {
		if st.matches(m.name) {
			w.message(m, rest, a.then(st, m.name))
		}
	}
}

// message walks steps from m.
func (w *walk) message(m *message, steps []step, a along) {
	st, rest := steps[0], steps[1:]
	switch st.word {
	case "field":
		for _, fd := range m.fields {
			if st.matches(fd.name) {
				w.member(fd.number, fd.name, fd.options, rest, a.then(st, fd.name))
			}
		}
	case "message":
		w.messages(m.messages, st, rest, a)
	case "enum":
		w.enums(m.enums, st, rest, a)
	case "option":
		w.options(m.options, st, a)
	case "reserved":
		w.reserved(m.reserved, st, a)
	}
}

// member adds v, a field's number, an enum value's or a method's name, as
// the value of what is named name, or walks steps into its options.
func (w *walk) member(v item, name string, options []option, steps []step, a along) {
	if len(steps) == 0 {
		w.add(v, name, a)
		return
	}
	w.options(options, steps[0], a)
}

// reserved adds the numbers or the names r reserves, as st selects.
func (w *walk) reserved(r reservedSet, st step, a along) {
	a = append(slices.Clip(a), st)
	if st.name == "name" {
		for _, n := range r.names {
			w.add(n, "reserved", a)
		}
		return
	}
	for _, n := range r.numbers {
		w.add(n.item, "reserved", a)
	}
}

// enums walks rest into each of list that st selects.
func (w *walk) enums(list []*enumType, st step, rest []step, a along) {
	for _, e := range list {
		if !st.matches(e.name) {
			continue
		}
		at, next := a.then(st, e.name), rest[0]
		switch next.word {
		case "value":
			for _, v := range e.values {
				if next.matches(v.name) {
					w.member(v.number, v.name, v.options, rest[1:], at.then(next, v.name))
				}
			}
		case "option":
			w.options(e.options, next, at)
		case "reserved":
			w.reserved(e.reserved, next, at)
		}
	}
}

// services walks rest into each of list that st selects.
func (w *walk) services(list []*service, st step, rest []step) {
	for _, sv := range list {
		if !st.matches(sv.name) {
			continue
		}
		at, next := along{}.then(st, sv.name), rest[0]
		if next.word == "option" {
			w.options(sv.options, next, at)
			continue
		}
		for _, r := range sv.rpcs {
			if next.matches(r.name.text) {
				w.member(r.name, r.name.text, r.options, rest[1:], at.then(next, r.name.text))
			}
		}
	}
}

// add appends v, set under key, unless the file already gave room values.
func (w *walk) add(v item, key string, a along) {
	if w.err != nil {
		return
	}
	line := w.src.line(v.off)
	if len(w.values) == w.room {
		w.err = fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the path or the files", w.src.path, line, wire.MaxValues)
		return
	}
	text := v.text
	out := wire.Value{Text: &text, File: w.src.path, Line: line, NotLiteral: !v.literal, Key: &key}
	if w.s.fans() {
		cond := pathText(a)
		out.Condition = &cond
	}
	w.values = append(w.values, out)
}
