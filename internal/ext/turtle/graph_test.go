package turtle

import (
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// graphOf is the triples data states, read against base, or the error the
// parser stops on.
func graphOf(data []byte, base string) ([]triple, error) {
	var out []triple
	p := newParser(data, base, 1<<40)
	p.emit = func(t triple) error {
		out = append(out, t)
		return nil
	}
	err := p.document()
	return out, err
}

// nt is t's node as N-Triples writes it, with a blank node as _:b and the
// number names gives it.
func nt(t term, names map[int]int) string {
	switch t.kind {
	case blankTerm:
		return "_:b" + strconv.Itoa(names[t.blank])
	case iriTerm:
		return "<" + t.text + ">"
	case literalTerm:
	}
	s := strconv.Quote(t.text)
	if t.lang != "" {
		return s + "@" + strings.ToLower(t.lang)
	}
	return s + "^^<" + t.datatype + ">"
}

// lines are the triples of g as N-Triples lines, its blank nodes named by
// names, sorted and each once.
func lines(g []triple, names map[int]int) []string {
	out := make([]string, len(g))
	for i, t := range g {
		out[i] = nt(t.s, names) + " " + nt(t.p, names) + " " + nt(t.o, names)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// blanks are the blank nodes of g, each once, in the order g first names
// them.
func blanks(g []triple) []int {
	var out []int
	for _, t := range g {
		for _, x := range []term{t.s, t.o} {
			if x.kind == blankTerm && !slices.Contains(out, x.blank) {
				out = append(out, x.blank)
			}
		}
	}
	return out
}

// isomorphic says whether a and b are one graph, their blank nodes renamed
// (RDF 1.1 Concepts, 3.6). It colours each graph's blank nodes by the
// triples around them until the colours settle, the same way in both, and
// pairs nodes of one colour; where a colour holds several nodes it tries
// each pairing of one, which then gets a colour of its own.
func isomorphic(a, b []triple) bool {
	a, b = dedupe(a), dedupe(b)
	if len(a) != len(b) {
		return false
	}
	return pair(a, b, colours(a), colours(b))
}

// colours gives each blank node of g the empty colour.
func colours(g []triple) map[int]string {
	out := map[int]string{}
	for _, n := range blanks(g) {
		out[n] = ""
	}
	return out
}

// pair is isomorphic for colourings ca and cb, refined first.
func pair(a, b []triple, ca, cb map[int]string) bool {
	ca, cb = refine(a, ca), refine(b, cb)
	if !slices.Equal(sortedColours(ca), sortedColours(cb)) {
		return false
	}
	x, ok := sharedColour(ca)
	if !ok {
		names, nb := map[int]int{}, map[int]int{}
		for n, c := range ca {
			names[n] = len(names)
			for m, d := range cb {
				if d == c {
					nb[m] = names[n]
				}
			}
		}
		return slices.Equal(lines(a, names), lines(b, nb))
	}
	for y, c := range cb {
		if c != ca[x] {
			continue
		}
		ca2, cb2 := maps.Clone(ca), maps.Clone(cb)
		ca2[x], cb2[y] = c+"!", c+"!"
		if pair(a, b, ca2, cb2) {
			return true
		}
	}
	return false
}

// sharedColour is a blank node whose colour another node has too.
func sharedColour(c map[int]string) (int, bool) {
	count := map[string]int{}
	for _, v := range c {
		count[v]++
	}
	for n, v := range c {
		if count[v] > 1 {
			return n, true
		}
	}
	return 0, false
}

func sortedColours(c map[int]string) []string {
	out := slices.Collect(maps.Values(c))
	slices.Sort(out)
	return out
}

// refine recolours each blank node of g by its colour and the triples it
// is in, until the number of colours stops growing.
func refine(g []triple, c map[int]string) map[int]string {
	for {
		sig := map[int][]string{}
		for _, t := range g {
			if t.s.kind == blankTerm {
				sig[t.s.blank] = append(sig[t.s.blank], "s "+coloured(t.p, c)+" "+coloured(t.o, c))
			}
			if t.o.kind == blankTerm {
				sig[t.o.blank] = append(sig[t.o.blank], "o "+coloured(t.s, c)+" "+coloured(t.p, c))
			}
		}
		next := map[int]string{}
		for n := range c {
			slices.Sort(sig[n])
			h := fnv.New64a()
			h.Write([]byte(c[n] + "|" + strings.Join(sig[n], "|")))
			next[n] = strconv.FormatUint(h.Sum64(), 36)
		}
		if len(distinct(next)) == len(distinct(c)) {
			return next
		}
		c = next
	}
}

func distinct(c map[int]string) map[string]bool {
	out := map[string]bool{}
	for _, v := range c {
		out[v] = true
	}
	return out
}

func coloured(t term, c map[int]string) string {
	if t.kind == blankTerm {
		return "_" + c[t.blank]
	}
	return nt(t, nil)
}

// dedupe is g with each triple once: a graph is a set.
func dedupe(g []triple) []triple {
	seen := map[string]bool{}
	var out []triple
	for _, t := range g {
		k := identity(t.s) + "\x00" + identity(t.p) + "\x00" + identity(t.o)
		if !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}
