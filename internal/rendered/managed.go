package rendered

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// owner is one entry of an object's metadata.managedFields: the field
// manager, the operation it wrote with, Apply or Update, and the
// subresource it wrote through, "" for the object itself.
type owner struct {
	manager, operation, subresource string
}

// fieldSet is the union of the field sets of an object's managers, as a
// tree: at each node, the managers whose set holds the node itself, and
// the nodes below it by their path element as fieldsV1 writes it.
type fieldSet struct {
	owners   []owner
	children map[string]*fieldSet
}

// managed is the union of the field sets doc's metadata.managedFields
// holds, but for those written through the status subresource: an apply
// writes the object, never its status, so git neither sets nor removes
// what they hold. Such an entry may own metadata, as the deployment
// controller's owns the revision annotation, and that is left out with
// the rest. An entry with no fieldsV1 holds no field. Every other
// entry must be of doc's apiVersion (entryIn).
func managed(doc map[string]any) (*fieldSet, error) {
	meta, _ := doc["metadata"].(map[string]any)
	root := &fieldSet{}
	raw, ok := meta["managedFields"]
	if !ok {
		return root, nil
	}
	entries, ok := raw.([]any)
	if !ok {
		return nil, errors.New("metadata.managedFields is no list")
	}
	version := str(doc["apiVersion"])
	for i, e := range entries {
		if err := root.addEntry(e, version); err != nil {
			return nil, fmt.Errorf("metadata.managedFields[%d]: %w", i, err)
		}
	}
	return root, nil
}

// addEntry adds the fields of e, an entry of managedFields of an object of
// version, to s, unless it wrote through the status subresource.
func (s *fieldSet) addEntry(e any, version string) error {
	ow, fields, err := entryOf(e)
	if err != nil || ow.subresource == "status" || fields == nil {
		return err
	}
	if err := entryIn(e, version); err != nil {
		return err
	}
	return s.add(fields, ow)
}

// entryIn is nil when e, an entry entryOf read, is of version, the
// object's apiVersion. The API server keeps each manager's fields in the
// version it wrote them in and never converts them (structured-merge-diff's
// Updater keeps the set's APIVersion), so an entry of another version may
// name fields the object's version spells otherwise or does not have: an
// autoscaling/v2 entry's spec.metrics is no field of an autoscaling/v1
// HorizontalPodAutoscaler. errata refuses it rather than guess, and an
// entry that names no version too.
func entryIn(e any, version string) error {
	got := str(e.(map[string]any)["apiVersion"])
	switch got {
	case "":
		return errors.New("the entry names no apiVersion, so errata cannot tell which version its fields are in")
	case version:
		return nil
	}
	return fmt.Errorf("the entry's fields are of %s and the object is %s; the API server keeps a manager's fields in the version it wrote them in, which may name other fields, so errata cannot tell which fields of the object it keeps", plain(got), plain(version))
}

// entryOf is the owner of e, an entry of managedFields, and its fieldsV1,
// nil when it has none. errata reads only FieldsV1, the one fieldsType the
// API server writes.
func entryOf(e any) (owner, map[string]any, error) {
	m, ok := e.(map[string]any)
	if !ok {
		return owner{}, nil, errors.New("the entry is no mapping")
	}
	ow := owner{manager: str(m["manager"]), operation: str(m["operation"]), subresource: str(m["subresource"])}
	raw, ok := m["fieldsV1"]
	if !ok {
		return ow, nil, nil
	}
	if t := str(m["fieldsType"]); t != "FieldsV1" {
		return owner{}, nil, fmt.Errorf("fieldsType is %q, and errata reads only FieldsV1", t)
	}
	fields, ok := raw.(map[string]any)
	if !ok {
		return owner{}, nil, errors.New("fieldsV1 is no mapping")
	}
	return ow, fields, nil
}

// add adds set, a node of ow's fieldsV1, below s. It reads fieldsV1 as
// structured-merge-diff v6.4.2 does (fieldpath/serialize.go, readIterV1;
// serialize-pe.go, DeserializePathElement): each key is "." or a path
// element, f: a field's name, k: a list item's key fields as a JSON
// object, v: a set's item as a JSON value, i: an index; each value is a
// mapping, the set below that element. An element is a member of the set
// when its mapping holds "." or nothing else. structured-merge-diff drops
// a key of a type it does not know; errata refuses it, since a field left
// out of the set would be a field left out of the report.
func (s *fieldSet) add(set map[string]any, ow owner) error {
	for _, key := range slices.Sorted(maps.Keys(set)) {
		if key == "." {
			continue
		}
		below, err := element(key, set[key])
		if err != nil {
			return err
		}
		c := s.child(key)
		if _, self := below["."]; self || len(below) == 0 {
			c.owners = append(c.owners, ow)
		}
		if err := c.add(below, ow); err != nil {
			return err
		}
	}
	return nil
}

// element is v, the set below key in fieldsV1, when key is a path element
// structured-merge-diff writes and v a mapping.
func element(key string, v any) (map[string]any, error) {
	if len(key) < 2 || key[1] != ':' || !strings.ContainsRune("fkvi", rune(key[0])) {
		return nil, fmt.Errorf("fieldsV1 holds the key %q, which is no path element structured-merge-diff writes", key)
	}
	below, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("fieldsV1 holds %q, whose value is no mapping", key)
	}
	return below, nil
}

// child is the node of s at key, added when s has none.
func (s *fieldSet) child(key string) *fieldSet {
	if s.children == nil {
		s.children = map[string]*fieldSet{}
	}
	c, ok := s.children[key]
	if !ok {
		c = &fieldSet{}
		s.children[key] = c
	}
	return c
}

// all are the owners of s and of every node below it, each once, in the
// order of their managers' names.
func (s *fieldSet) all() []owner {
	var out []owner
	var walk func(*fieldSet)
	walk = func(n *fieldSet) {
		out = append(out, n.owners...)
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(s)
	slices.SortFunc(out, func(a, b owner) int {
		return strings.Compare(a.manager+"\x00"+a.operation+"\x00"+a.subresource, b.manager+"\x00"+b.operation+"\x00"+b.subresource)
	})
	return slices.Compact(out)
}

// decodeJSON is the one JSON value s holds, numbers kept as json.Number,
// and an error for any text after it, as structured-merge-diff refuses
// trailing data in an element.
func decodeJSON(s string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("text after the JSON value")
	}
	return v, nil
}

// str is v when it is a string, and "" otherwise.
func str(v any) string {
	s, _ := v.(string)
	return s
}
