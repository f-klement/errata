package devloop

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// A Skaffold profile's patches are RFC 6902 operations applied with
// github.com/krishicks/yaml-patch v0.0.10, Skaffold 2.26's: each path a
// pointer from the root of the configuration, with ~1 and ~0 escapes. The
// plugin applies add, remove, replace, move and copy as that package does,
// what it refuses included, and refuses test, which compares values by
// their decoded types, and the key=value form of a path, which matches the
// items of a list by a member's value.

// patchOp is one operation of a profile's patches: its op, path, from and
// value, each as the file writes it.
type patchOp struct {
	op, path, from string
	value          *core.Node
	line           int
}

// readPatch is the operation the patch item n writes, or an error when it
// is no mapping, or its op, path or from is not a string the file writes.
// An op left out is replace, as Skaffold reads it.
func (b *budget) readPatch(n *core.Node) (patchOp, error) {
	if !isMapping(n) || n.NotLiteral {
		return patchOp{}, fmt.Errorf("%s:%d: a patch that is no mapping the file writes, which the plugin cannot apply", b.file, n.Line)
	}
	p := patchOp{op: "replace", value: n.Member("value"), line: n.Line}
	for _, f := range []struct {
		key string
		to  *string
	}{{"op", &p.op}, {"path", &p.path}, {"from", &p.from}} {
		v := n.Member(f.key)
		if v == nil || isNull(v) {
			continue
		}
		text, ok := stringAt(n, f.key)
		if !ok {
			return patchOp{}, fmt.Errorf("%s:%d: the patch's %s is no string the file writes, which the plugin cannot apply", b.file, v.Line, f.key)
		}
		*f.to = text
	}
	if p.op == "" {
		p.op = "replace"
	}
	return p, nil
}

// applyPatch applies the patch item n to the configuration eff, or says
// why Skaffold refuses it, or why the plugin cannot apply it.
func (b *budget) applyPatch(eff, n *core.Node) error {
	p, err := b.readPatch(n)
	if err != nil {
		return err
	}
	if strings.Contains(p.path, "=") || strings.Contains(p.from, "=") {
		return fmt.Errorf("%s:%d: the patch's path %s matches list items by a value, which the plugin does not follow", b.file, p.line, core.Quote(p.path))
	}
	// Skaffold reads each operation's value apart from the file's
	// nodes, so a patch that changes a node of it changes no other.
	if p.value, err = b.clone(p.value); err != nil {
		return err
	}
	if err := p.apply(eff, b); err != nil {
		return fmt.Errorf("%s:%d: Skaffold refuses the patch %s %s: %w", b.file, p.line, p.op, core.Quote(p.path), err)
	}
	return nil
}

// errTest is the refusal of a test operation.
var errTest = errors.New("the plugin does not apply test, which compares values as Skaffold decodes them")

// apply performs p on root as yaml-patch's Operation.Perform does, each
// copy through b.
func (p patchOp) apply(root *core.Node, b *budget) error {
	value := p.value
	if value == nil {
		value = &core.Node{Shape: core.Scalar, Type: core.TypeNull, Line: p.line}
	}
	switch p.op {
	case "add":
		return withContainer(root, p.path, func(c *core.Node, key string) error { return add(c, key, value) })
	case "remove":
		return withContainer(root, p.path, removeAt)
	case "replace":
		return withContainer(root, p.path, func(c *core.Node, key string) error {
			if _, err := get(c, key, true); err != nil {
				return err
			}
			return set(c, key, value)
		})
	case "move", "copy":
		return p.transfer(root, b)
	case "test":
		return errTest
	}
	return fmt.Errorf("the op %s is none of add, remove, replace, move, copy and test", core.Quote(p.op))
}

// transfer performs a move or a copy: the value at from, taken out for a
// move, set at path. A copy sets a clone, made through b: Skaffold 2.26
// holds the two paths apart, so a later patch of the copy leaves the
// original as it was.
func (p patchOp) transfer(root *core.Node, b *budget) error {
	var v *core.Node
	err := withContainer(root, p.from, func(c *core.Node, key string) error {
		var err error
		if v, err = get(c, key, false); err != nil || p.op == "copy" {
			return err
		}
		return removeAt(c, key)
	})
	if err != nil {
		return err
	}
	if p.op == "copy" {
		if v, err = b.clone(v); err != nil {
			return err
		}
	}
	if v == nil {
		v = &core.Node{Shape: core.Scalar, Type: core.TypeNull, Line: p.line}
	}
	return withContainer(root, p.path, func(c *core.Node, key string) error { return set(c, key, v) })
}

// withContainer calls do with the mapping or list the pointer path ends
// in and the last token, decoded; or returns an error when path does not
// start with /, or a token before the last names nothing, or a node that
// is no mapping or list.
func withContainer(root *core.Node, path string, do func(c *core.Node, key string) error) error {
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("the path %s does not start with /", core.Quote(path))
	}
	parts := strings.Split(path, "/")[1:]
	c := root
	for _, part := range parts[:len(parts)-1] {
		next, err := get(c, decodeToken(part), true)
		if err != nil {
			return err
		}
		c = next
	}
	if !isMapping(c) && !isSequence(c) {
		return errors.New("the path passes through a value that is no mapping or list")
	}
	return do(c, decodeToken(parts[len(parts)-1]))
}

// decodeToken reads the escapes of a pointer's token, ~1 for / and then
// ~0 for ~ (RFC 6901).
func decodeToken(t string) string {
	return strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
}

// get is the node at key of c, a mapping or a list: a list's by its index
// in decimal; nil for a key a mapping lacks, which is an error when
// needed. A node that is no mapping or list holds nothing.
func get(c *core.Node, key string, needed bool) (*core.Node, error) {
	switch {
	case isMapping(c):
		if v := c.Field[key]; v != nil || !needed {
			return v, nil
		}
		return nil, fmt.Errorf("no key %s", core.Quote(key))
	case isSequence(c):
		i, err := index(key)
		if err != nil || i < 0 || i >= len(c.Items) {
			return nil, fmt.Errorf("no item %s", core.Quote(key))
		}
		return c.Items[i], nil
	}
	return nil, errors.New("the path passes through a value that is no mapping or list")
}

// index is key read as yaml-patch reads a list's index, with
// strconv.Atoi.
func index(key string) (int, error) { return strconv.Atoi(key) }

// set sets key of c to v: a mapping's key, or a list's item, the list
// filled with nulls up to it when it is past the end.
func set(c *core.Node, key string, v *core.Node) error {
	if isMapping(c) {
		c.Set(key, v)
		return nil
	}
	i, err := index(key)
	if err != nil || i < 0 {
		return fmt.Errorf("no item %s", core.Quote(key))
	}
	for len(c.Items) <= i {
		c.Items = append(c.Items, &core.Node{Shape: core.Scalar, Type: core.TypeNull, Line: v.Line})
	}
	c.Items[i] = v
	return nil
}

// add adds v at key of c: a mapping's key, set whether it is there or
// not; a list's item inserted before the index, or appended for -.
func add(c *core.Node, key string, v *core.Node) error {
	if isMapping(c) {
		c.Set(key, v)
		return nil
	}
	if key == "-" {
		c.Items = append(c.Items, v)
		return nil
	}
	i, err := index(key)
	if err != nil || i < 0 || i > len(c.Items) {
		return fmt.Errorf("no item %s to add before", core.Quote(key))
	}
	c.Items = append(c.Items[:i], append([]*core.Node{v}, c.Items[i:]...)...)
	return nil
}

// removeAt takes key out of c: a mapping's key, which must be there, or a
// list's item by its index.
func removeAt(c *core.Node, key string) error {
	if isMapping(c) {
		if !remove(c, key) {
			return fmt.Errorf("no key %s to remove", core.Quote(key))
		}
		return nil
	}
	i, err := index(key)
	if err != nil || i < 0 || i >= len(c.Items) {
		return fmt.Errorf("no item %s to remove", core.Quote(key))
	}
	c.Items = append(c.Items[:i], c.Items[i+1:]...)
	return nil
}
