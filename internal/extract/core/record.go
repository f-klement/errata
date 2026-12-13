package core

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
)

// fieldNameRule is how a refusal of a field name words the form, which
// check.IdentifierForm holds: what agree names after the extractor's name,
// and what CEL reads after a dot, r.name.
const fieldNameRule = "a field name is a letter or _, then letters, digits and _, so assert reads it as r.name"

// checkFieldName refuses a name that is no field name, saying why, after
// what, which names where it was found.
func checkFieldName(what, name string) error {
	if !check.IdentifierForm(name) {
		return fmt.Errorf("%s %s is no field name; %s", what, Quote(name), fieldNameRule)
	}
	if check.Reserved(name) {
		return fmt.Errorf("%s %s is a word CEL reserves, which its language definition keeps out of field names, so assert may not read it as r.%s; name the field otherwise", what, Quote(name), name)
	}
	return nil
}

// Field is one field of the records a yaml, json or toml extractor reads
// with as: record: its name, and the path read from each element the
// extractor's path selects.
type Field struct {
	Name string
	path Path
	// text is the path as the config writes it, which yaml's refusal of
	// two fields over one path compares (checkPathsOnce, checkPicks).
	text string
	// object is whether the field is one of object_fields, read from the
	// object that holds the element (Reading.Objects), not the element.
	object bool
}

// CheckFields checks the fields key of a kind's extractor against its as
// key: as: record takes fields, a name for each path read from the element,
// no two of them over the same path, and no other as takes the key. It returns the fields sorted by name,
// which is the order of a record's keys.
func CheckFields(kind, as string, fields map[string]string) ([]Field, error) {
	if as != "record" {
		if fields != nil {
			return nil, fmt.Errorf("%s: fields takes as: record, which reads each field from the element the path selects into one record", kind)
		}
		return nil, nil
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("%s: as: record takes fields, a name for each path read from the element the path selects, such as fields: {name: name, url: url}", kind)
	}
	return checkedFields(kind, "fields", fields, false)
}

// CheckObjectFields is CheckFields for a kind whose element may be part of
// an object, as k8s's container is: beside fields, object_fields names
// each path read from the object that holds the element (Reading.Objects).
// object_fields takes as: record, is checked as fields is, and names no
// field fields names; a record of object_fields alone needs no fields
// (checkRecordKeys). It returns the fields of both sorted by name.
func CheckObjectFields(kind, as string, fields, objectFields map[string]string) ([]Field, error) {
	if err := checkRecordKeys(kind, as, fields, objectFields); err != nil {
		return nil, err
	}
	if objectFields == nil {
		return CheckFields(kind, as, fields)
	}
	var own []Field
	if fields != nil {
		var err error
		if own, err = CheckFields(kind, as, fields); err != nil {
			return nil, err
		}
	}
	objs, err := checkedFields(kind, "object_fields", objectFields, true)
	if err != nil {
		return nil, err
	}
	for _, f := range objs {
		if _, ok := fields[f.Name]; ok {
			return nil, fmt.Errorf("%s: %s is in both fields and object_fields; a record holds each field once, so name one of them otherwise", kind, Quote(f.Name))
		}
	}
	return sortedFields(append(own, objs...)), nil
}

// checkRecordKeys refuses what CheckFields would refuse in words that do
// not know object_fields: as: record with neither key, which takes either,
// object_fields without as: record, and fields or object_fields with no
// field in it beside the other.
func checkRecordKeys(kind, as string, fields, objectFields map[string]string) error {
	switch {
	case objectFields == nil:
		if as == "record" && len(fields) == 0 {
			return fmt.Errorf("%s: as: record takes fields, a name for each path read from the element the path selects, such as fields: {name: name, url: url}, or object_fields, a name for each path read from the object that holds it, such as object_fields: {name: metadata.name}", kind)
		}
	case as != "record":
		return fmt.Errorf("%s: object_fields takes as: record, which reads each field from the object that holds the element the path selects into one record", kind)
	case len(objectFields) == 0:
		return fmt.Errorf("%s: object_fields names no field; name a path read from the object that holds the element, such as object_fields: {name: metadata.name}, or leave it out", kind)
	case fields != nil && len(fields) == 0:
		return fmt.Errorf("%s: fields names no field; name a path read from the element the path selects, such as fields: {name: name}, or leave it out beside object_fields", kind)
	}
	return nil
}

// checkedFields reads the fields of the key key (readFields) and refuses
// two of them over one path (checkPathsOnce).
func checkedFields(kind, key string, fields map[string]string, object bool) ([]Field, error) {
	out, err := readFields(kind, key, fields, object)
	if err != nil {
		return nil, err
	}
	if err := checkPathsOnce(kind, key, out, fields); err != nil {
		return nil, err
	}
	return out, nil
}

// readFields checks each field's name and parses its path, and returns the
// fields sorted by name. key names them in a refusal, and object says they
// read from the element's object.
func readFields(kind, key string, fields map[string]string, object bool) ([]Field, error) {
	out := make([]Field, 0, len(fields))
	for name, p := range fields {
		if err := checkFieldName(kind+": "+key+":", name); err != nil {
			return nil, err
		}
		path, err := CheckPath(kind+": "+key+": "+name, p)
		if err != nil {
			return nil, err
		}
		out = append(out, Field{Name: name, path: path, text: p, object: object})
	}
	return sortedFields(out), nil
}

// sortedFields is out sorted by name, the order of a record's keys. No
// two of its names are equal: each is a map's key, and CheckObjectFields
// refuses a name in both of its maps.
func sortedFields(out []Field) []Field {
	slices.SortFunc(out, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// checkPathsOnce refuses two fields of the key key over one path, taken in
// the order of out. Two fields over one path hold the same node in every
// record, so an agree over both would compare each node with itself and
// hold.
func checkPathsOnce(kind, key string, out []Field, fields map[string]string) error {
	byPath := make(map[string]string, len(out))
	for _, f := range out {
		if first, ok := byPath[fields[f.Name]]; ok {
			return fmt.Errorf("%s: %s: %s and %s both read the path %s; two fields of one path hold the same node, so agree over them would compare it with itself; name the path once", kind, key, Quote(first), Quote(f.Name), Quote(fields[f.Name]))
		}
		byPath[fields[f.Name]] = f.Name
	}
	return nil
}

// records turns each node a reading selected into a record: a mapping of
// the reading's fields, each the node its path selects from the element,
// whole, at the line of the file its lineMap gives. A field whose path
// selects nothing is left out of its record, so has() tests it; one whose
// path selects more than one node is an error, since a field holds one
// value, and so is a scalar or a sequence that holds none of the fields,
// such as the string a ConfigMap's key holds before an embedded step reads
// it. A mapping that holds none is an empty record: a path that misses in
// some elements is what has() tests, and one that misses in every element
// is the rule's to refuse. The records count against MaxValues and
// max_bytes as mappings handed over whole do, each record and each field's
// name included.
func (r *reading) records(nodes []*Node, at []lineMap) ([]check.Value, error) {
	w := wholeWalk{r: r}
	out := make([]check.Value, 0, len(nodes))
	for i, n := range nodes {
		owner := n
		if r.owners != nil {
			owner = r.owners[i]
		}
		v, err := r.record(&w, n, owner, at[i])
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// record is the record of the element n, whose lines at maps, counted
// through w. owner is the node a field of object_fields reads from: the
// object n is part of (Reading.Objects), or n itself. The record is at n's
// line, or at its object's when n stands before it: a node an alias shares
// from an earlier object, whose record belongs to the object that reads it.
func (r *reading) record(w *wholeWalk, n, owner *Node, at lineMap) (check.Value, error) {
	w.computed = false
	line := n.Line
	if line < owner.Line {
		line = owner.Line
	}
	d := &check.Data{Kind: check.DataMap, At: check.Location{File: r.File, Line: r.line(at, line)}}
	if err := w.count(1, 0); err != nil {
		return check.Value{}, err
	}
	picks := make([]pick, len(r.Fields))
	for i, f := range r.Fields {
		from := n
		if f.object {
			from = owner
		}
		sel, err := r.addField(w, d, f, from, at)
		if err != nil {
			return check.Value{}, err
		}
		picks[i] = pick{f, sel}
	}
	if err := r.checkPicks(n, owner, picks, at); err != nil {
		return check.Value{}, err
	}
	return check.Value{Text: d.Show(check.ShownBytes), At: d.At, Data: d, NotLiteral: w.computed}, nil
}

// pick is a field of a record and the node it selected, nil for none.
type pick struct {
	f Field
	n *Node
}

// checkPicks refuses the record of the element n, whose object is owner
// and whose fields selected picks, when n is the object and a field of
// fields and one of object_fields over one path selected a node, since
// agree over them would compare it with itself, as yaml refuses two fields
// over one path; and when n is a scalar or a sequence that holds none of
// fields, as yaml refuses it. Two different paths that reach one node, as
// an alias or an index can, are compared, as on yaml. A field of
// object_fields reads the object, so it does not count toward what n
// holds, unless the record has object_fields alone.
func (r *reading) checkPicks(n, owner *Node, picks []pick, at lineMap) error {
	var own []string
	held := false
	for _, p := range picks {
		if !p.f.object {
			own = append(own, p.f.Name)
			held = held || p.n != nil
		} else if q := samePath(p, picks); q != nil && owner == n {
			return fmt.Errorf("%s: %s: field %s of fields and %s of object_fields both read the path %s of the object, at line %d; two fields of one path hold the same node, so agree over them would compare it with itself; name the path once",
				r.File, r.chain, Quote(q.f.Name), Quote(p.f.Name), Quote(p.f.text), r.line(at, p.n.Line))
		}
	}
	if own == nil {
		own, held = r.fieldNames(), slices.ContainsFunc(picks, func(p pick) bool { return p.n != nil })
	}
	if held || n.Shape == Mapping {
		return nil
	}
	return r.noFieldsError(n, r.line(at, n.Line), own)
}

// samePath is the field of fields among picks whose path is the text of
// p's, a field of object_fields that selected a node, or nil for none.
func samePath(p pick, picks []pick) *pick {
	if p.n == nil {
		return nil
	}
	for i, q := range picks {
		if !q.f.object && q.f.text == p.f.text {
			return &picks[i]
		}
	}
	return nil
}

// addField adds to the record d the field f, the node its path selects
// from n, the element or its object, if it selects one, counted through w,
// and returns that node, or nil when it selects none.
func (r *reading) addField(w *wholeWalk, d *check.Data, f Field, n *Node, at lineMap) (*Node, error) {
	sel, err := f.path.eval(&r.m, []*Node{n})
	if err != nil {
		return nil, fmt.Errorf("%s: %s, field %s: %w", r.File, r.chain, Quote(f.Name), clipTooMany(err))
	}
	if len(sel) == 0 {
		return nil, nil
	}
	if len(sel) > 1 {
		where := "the element"
		if f.object {
			where = "its object"
		}
		return nil, fmt.Errorf("%s: %s: field %s selects %d nodes in %s at line %d; a field holds one value, so select one, such as [0]",
			r.File, r.chain, Quote(f.Name), len(sel), where, r.line(at, n.Line))
	}
	if err := w.count(0, int64(len(f.Name))); err != nil {
		return nil, err
	}
	v, err := w.data(sel[0], at)
	if err != nil {
		return nil, err
	}
	d.Keys = append(d.Keys, f.Name)
	d.Items = append(d.Items, v)
	return sel[0], nil
}

// noFieldsError refuses the element n at line, a scalar or a sequence that
// holds none of the fields names.
func (r *reading) noFieldsError(n *Node, line int, names []string) error {
	what := "a scalar"
	if n.Shape == Sequence {
		what = n.Shape.String()
	}
	return fmt.Errorf("%s: %s selects %s at line %d, which holds none of the fields %s; as: record reads each field's path from the element, so check the paths, or select the elements that hold them",
		r.File, r.chain, what, line, strings.Join(names, ", "))
}

// fieldNames are the names of the reading's fields, in a record's order.
func (r *reading) fieldNames() []string {
	names := make([]string, len(r.Fields))
	for i, f := range r.Fields {
		names[i] = f.Name
	}
	return names
}

// clipTooMany is err, or the reason of TooManyValues when err is a path's
// refusal of too many values, which says only "too many values". The
// caller names the file once, before it.
func clipTooMany(err error) error {
	if errors.Is(err, ErrTooManyValues) {
		return errTooMany
	}
	return err
}

// Records returns e as the search of a regex extractor with as: record: one
// record for each match, whose fields are the pattern's named groups, in the
// order the pattern opens them, each at the line where its group starts. A
// group that took no part in a match is left out of its record. kind starts
// every refusal: a pattern with no named group, a name that is no field
// name or one CEL reserves, and a name given to two groups.
func (e Search) Records(kind string) (Search, error) {
	names := e.re.SubexpNames()
	seen := map[string]bool{}
	for _, name := range names[1:] {
		if name == "" {
			continue
		}
		if err := checkFieldName(kind+": as: record: the group name", name); err != nil {
			return Search{}, err
		}
		if seen[name] {
			return Search{}, fmt.Errorf("%s: as: record: the pattern names two groups %s; a record holds each field once", kind, Quote(name))
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		return Search{}, fmt.Errorf("%s: as: record reads the pattern's named groups, such as (?P<name>...), as the fields of each match's record, and the pattern names none", kind)
	}
	e.fields = names
	return e, nil
}

// RegexFields returns the field names of the records a regex pattern's
// matches give with as: record: its named groups, in the order the pattern
// opens them. It is nil for a pattern that does not compile.
func RegexFields(pattern string) []string {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	var out []string
	for _, name := range re.SubexpNames()[1:] {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// records returns one record for each match in data with the context
// e.around asks for, as Records says. The records count against MaxValues
// and max_bytes as mappings handed over whole do: each record and each
// field is a node, and each field's name and text are bytes.
func (e Search) records(data []byte) ([]check.Value, error) {
	l := NewLineCursor(data)
	out := []check.Value{}
	var b recordBudget
	clock := e.clock()
	in := e.around.of(data, clock.deadline, e.File, e.TimeLimit, e.whoseLimit())
	err := e.each(data, clock, func(m []int) error {
		// Each match counts, its fields with it, before the context drops
		// any, as the matches of a search for group 1 do (ADR 0012).
		if err := b.add(e, m); err != nil {
			return err
		}
		if ok, err := in.holds(m[0], m[1]); err != nil || !ok {
			return err
		}
		out = append(out, e.record(data, l, m))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// recordBudget is what the records of a search have counted so far: each
// record and each field a node, and each field's name and text in bytes.
type recordBudget struct {
	nodes int
	size  int64
}

// add counts the record of the match m and its fields, and refuses records
// that pass MaxValues nodes or e's max_bytes.
func (b *recordBudget) add(e Search, m []int) error {
	b.nodes++
	for g := 1; g < len(e.fields); g++ {
		if start, end := m[2*g], m[2*g+1]; e.fields[g] != "" && start >= 0 {
			b.nodes++
			b.size += int64(len(e.fields[g]) + end - start)
		}
	}
	if b.nodes > MaxValues {
		return fmt.Errorf("%s: the records the pattern matches hold more than %d nodes in all, each record and each field one, the limit on an extractor's values; narrow the pattern", e.File, MaxValues)
	}
	if b.size > e.Limit {
		return fmt.Errorf("%s: the records the pattern matches hold more than %d bytes of field names and text in all, the extractor's max_bytes; narrow the pattern, or set max_bytes: higher", e.File, e.Limit)
	}
	return nil
}

// record is the record of the match m: a field for each named group that
// took part in it, at the line where the group starts.
func (e Search) record(data []byte, l *LineCursor, m []int) check.Value {
	d := &check.Data{Kind: check.DataMap, At: check.Location{File: e.File, Line: l.At(m[0])}}
	for g := 1; g < len(e.fields); g++ {
		start, end := m[2*g], m[2*g+1]
		if e.fields[g] == "" || start < 0 {
			continue
		}
		d.Keys = append(d.Keys, e.fields[g])
		d.Items = append(d.Items, &check.Data{Kind: check.DataScalar, Text: string(data[start:end]),
			At: check.Location{File: e.File, Line: l.At(start)}})
	}
	return check.Value{Text: d.Show(check.ShownBytes), At: d.At, Data: d}
}
