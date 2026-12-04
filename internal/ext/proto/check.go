package proto

import "slices"

// check refuses a file protoc refuses for a number or a name a field or
// an enum value takes: a field number outside 1 to 536870911 or in 19000
// to 19999, which protoc keeps for itself; a number or a name two fields
// of a message take; an enum number two values take without allow_alias;
// and a number or a name the message or the enum reserves, or, for a
// field, that its extensions take. A file that reuses a reserved number
// does not compile, so no value of it describes a program, and the rule is
// unknown, naming both lines.
func (b *builder) check(f *declared) error {
	for _, m := range f.messages {
		if err := b.checkMessage(m); err != nil {
			return err
		}
	}
	return b.checkEnums(f.enums)
}

// checkEnums checks each of list.
func (b *builder) checkEnums(list []*enumType) error {
	for _, e := range list {
		if err := b.checkEnum(e); err != nil {
			return err
		}
	}
	return nil
}

// checkMessage checks m's fields, and the messages and enums in it.
func (b *builder) checkMessage(m *message) error {
	c := fieldCheck{numbers: map[uint64]*field{}, names: map[string]*field{}, ext: indexRanges(m.ext), reserved: reservationsOf(m.reserved)}
	for _, fd := range m.fields {
		if err := b.checkField(&c, fd); err != nil {
			return err
		}
	}
	for _, inner := range m.messages {
		if err := b.checkMessage(inner); err != nil {
			return err
		}
	}
	return b.checkEnums(m.enums)
}

// fieldCheck is what the fields of one message are checked against: the
// fields before, by number and by name, the message's extension ranges and
// what it reserves. Each is a map or an index, so a message of n fields
// and n reservations costs n lookups, not n squared comparisons.
type fieldCheck struct {
	numbers  map[uint64]*field
	names    map[string]*field
	ext      rangeIndex
	reserved reservations
}

// checkField checks fd against protoc's range and c.
func (b *builder) checkField(c *fieldCheck, fd *field) error {
	at := fd.number.off
	switch prev := c.numbers[fd.num]; {
	case fd.num < 1 || fd.num > maxField:
		return b.errorf(at, "the field %s's number %d lies outside 1 to %d, which protoc refuses", fd.name, fd.num, maxField)
	case fd.num >= 19000 && fd.num <= 19999:
		return b.errorf(at, "the field %s's number %d lies in 19000 to 19999, which protoc keeps for itself", fd.name, fd.num)
	case prev != nil:
		return b.errorf(at, "the field %s takes the number %d, which the field %s on line %d takes already", fd.name, fd.num, prev.name, b.line(prev.number.off))
	case c.names[fd.name] != nil:
		return b.errorf(at, "a second field named %s; the first is on line %d", fd.name, b.line(c.names[fd.name].number.off))
	}
	c.numbers[fd.num], c.names[fd.name] = fd, fd
	if r, ok := c.ext.holder(int64(fd.num)); ok {
		return b.errorf(at, "the field %s takes the number %d, which the message's extensions take on line %d", fd.name, fd.num, b.line(r.item.off))
	}
	return b.reuse(c.reserved, "the field "+fd.name, at, int64(fd.num), fd.name)
}

// reservations is what a message or an enum reserves, indexed: its ranges,
// and its names, each at its first statement.
type reservations struct {
	numbers rangeIndex
	names   map[string]item
}

// reservationsOf indexes r.
func reservationsOf(r reservedSet) reservations {
	names := make(map[string]item, len(r.names))
	for _, n := range r.names {
		if _, ok := names[n.text]; !ok {
			names[n.text] = n
		}
	}
	return reservations{numbers: indexRanges(r.numbers), names: names}
}

// reuse refuses a number or a name that r reserves, taken by what, whose
// number is at offset at.
func (b *builder) reuse(r reservations, what string, at int, num int64, name string) error {
	if n, ok := r.numbers.holder(num); ok {
		return b.errorf(at, "%s takes the number %d, which is reserved on line %d", what, num, b.line(n.item.off))
	}
	if n, ok := r.names[name]; ok {
		return b.errorf(at, "%s takes the name %s, which is reserved on line %d", what, name, b.line(n.off))
	}
	return nil
}

// rangeIndex is a list of ranges sorted by where they start, and for each
// the index of the one that reaches furthest among it and those before it.
type rangeIndex struct {
	sorted []numRange
	widest []int
}

// indexRanges indexes list.
func indexRanges(list []numRange) rangeIndex {
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, func(p, q numRange) int { return startsBefore(p, q.from) })
	widest := make([]int, len(sorted))
	for i := range sorted {
		widest[i] = i
		if i > 0 && sorted[widest[i-1]].to >= sorted[i].to {
			widest[i] = widest[i-1]
		}
	}
	return rangeIndex{sorted: sorted, widest: widest}
}

// startsBefore compares where r starts with from: -1 before it, 0 at it,
// 1 after it.
func startsBefore(r numRange, from int64) int {
	switch {
	case r.from < from:
		return -1
	case r.from > from:
		return 1
	}
	return 0
}

// holder is a range of x that holds n, and whether there is one: of the
// ranges that start at n or before, the one that reaches furthest, which
// holds n when any of them does.
func (x rangeIndex) holder(n int64) (numRange, bool) {
	k, _ := slices.BinarySearchFunc(x.sorted, n+1, startsBefore)
	if k == 0 {
		return numRange{}, false
	}
	r := x.sorted[x.widest[k-1]]
	return r, r.holds(n)
}

// checkEnum checks e's values against the values before them and what e
// reserves.
func (b *builder) checkEnum(e *enumType) error {
	alias := false
	for _, o := range e.options {
		alias = alias || o.name == "allow_alias" && o.value.text == "true"
	}
	seen, reserved := map[int64]*enumValue{}, reservationsOf(e.reserved)
	for _, v := range e.values {
		if prev := seen[v.num]; prev != nil && !alias {
			return b.errorf(v.number.off, "the value %s takes the number %d, which the value %s on line %d takes already; protoc allows that only with option allow_alias = true", v.name, v.num, prev.name, b.line(prev.number.off))
		}
		seen[v.num] = v
		if err := b.reuse(reserved, "the value "+v.name, v.number.off, v.num, v.name); err != nil {
			return err
		}
	}
	return nil
}
