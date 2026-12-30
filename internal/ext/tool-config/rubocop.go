package toolconfig

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// resolveRubocop reads the key from the configuration RuboCop finds for
// dir, its inherit_from files merged under it as RuboCop merges them: a
// file's inherited files in their order, each later one over the earlier,
// and the file itself over them all; tables merge key by key and a list
// replaces a list. A value set to null unsets the key, so RuboCop takes its
// default.
func resolveRubocop(l *lookup) (*node, string, error) {
	f, ok := l.rubocopFile()
	if !ok {
		return nil, l.nowhere("the user's ~/.rubocop.yml or its XDG configuration, or its defaults"), nil
	}
	c := &rubocopChain{l: l, open: map[string]bool{}}
	merged, err := c.load(f)
	if err != nil {
		return nil, "", err
	}
	name := path.Clean(f.Path)
	if len(l.s.path) < 2 {
		return nil, "", fmt.Errorf("key %s names a cop or a department, not a parameter; write a cop and its parameter, such as Layout/LineLength.Max", quoted(l.s.key))
	}
	if err := c.refuse(merged); err != nil {
		return nil, "", err
	}
	n := merged.at(l.s.path...)
	switch {
	case n == nil:
		return nil, l.unset(name, "its default, from its own default.yml or a plugin's"), nil
	case n.null:
		return nil, fmt.Sprintf("%s: line %d: %s is null, which unsets it; RuboCop then takes its default", n.file, n.line, l.s.key), nil
	}
	return c.relative(n), "", nil
}

// rubocopFile is the file RuboCop takes for dir: the nearest .rubocop.yml
// from dir up to the project's root, the directory of the topmost Gemfile,
// or of the topmost gems.rb when there is no Gemfile, or up to the
// repository's root when there is neither; then the project root's
// .config/.rubocop.yml and .config/rubocop/config.yml.
func (l *lookup) rubocopFile() (wire.File, bool) {
	dirs := l.s.dirs()
	project := ""
	for _, marker := range []string{"Gemfile", "gems.rb"} {
		for _, d := range dirs {
			if _, ok := l.in(d, marker); ok {
				project = d
			}
		}
		if project != "" {
			break
		}
	}
	for _, d := range dirs {
		if f, ok := l.in(d, ".rubocop.yml"); ok {
			return f, true
		}
		if d == project {
			break
		}
	}
	if project == "" {
		return wire.File{}, false
	}
	return l.in(project, ".config/.rubocop.yml", ".config/rubocop/config.yml")
}

// rubocopChain is one load of a configuration and the files it inherits.
type rubocopChain struct {
	l     *lookup
	open  map[string]bool // the files being loaded, to refuse a cycle
	modes []*node         // each inherit_mode on the way
}

// load is the configuration f gives, its inherit_from files merged under
// it.
func (c *rubocopChain) load(f wire.File) (*node, error) {
	name := path.Clean(f.Path)
	if c.open[name] {
		return nil, fmt.Errorf("%s: the file inherits from itself, through inherit_from", name)
	}
	c.open[name] = true
	defer delete(c.open, name)
	root, err := c.parse(f)
	if err != nil {
		return nil, err
	}
	if m := root.field["inherit_mode"]; m != nil {
		c.modes = append(c.modes, m)
	}
	inherited, err := c.inherited(name, root.field["inherit_from"])
	if err != nil {
		return nil, err
	}
	var base *node
	for _, f := range inherited {
		n, err := c.load(f)
		if err != nil {
			return nil, err
		}
		base = merge(base, n, listsReplace)
	}
	return merge(base, root, listsReplace), nil
}

// parse is f's mapping, refused when RuboCop would run ERB over it, when
// it is no mapping, and when it inherits from a gem.
func (c *rubocopChain) parse(f wire.File) (*node, error) {
	name := path.Clean(f.Path)
	if i := bytes.Index(f.Data, []byte("<%")); i >= 0 {
		return nil, fmt.Errorf("%s: line %d: <%%, which RuboCop runs as ERB before it reads the YAML", name, lines(lineStarts(f.Data)).of(i))
	}
	root, err := c.l.read(f, parseYAML)
	if err != nil {
		return nil, err
	}
	if root.shape != table {
		return nil, fmt.Errorf("%s: line %d: the file is not a mapping, and RuboCop refuses it", name, root.line)
	}
	if g := root.field["inherit_gem"]; g != nil {
		return nil, fmt.Errorf("%s: line %d: inherit_gem reads a file from an installed gem, which errata does not see", name, g.line)
	}
	return root, nil
}

// inherited are the files inherit_from names, each relative to the
// directory of the file that names it, name.
func (c *rubocopChain) inherited(name string, from *node) ([]wire.File, error) {
	if from == nil || from.null {
		return nil, nil
	}
	items := []*node{from}
	if from.shape == list {
		items = from.items
	}
	var out []wire.File
	for _, item := range items {
		f, err := c.inheritedFile(name, item)
		if err != nil {
			return nil, fmt.Errorf("%s: line %d: %w", name, item.line, err)
		}
		out = append(out, f)
	}
	return out, nil
}

// inheritedFile is the file an item of inherit_from names, relative to
// the directory of name.
func (c *rubocopChain) inheritedFile(name string, item *node) (wire.File, error) {
	if item.shape != scalar || item.computed {
		return wire.File{}, errors.New("inherit_from names something other than a file")
	}
	if strings.Contains(item.text, "://") {
		return wire.File{}, fmt.Errorf("inherit_from names %s, a remote file, which errata does not fetch", quoted(item.text))
	}
	f, err := c.l.files.Resolve(path.Dir(name), item.text)
	var missing *sent.NotSent
	if errors.As(err, &missing) {
		return wire.File{}, fmt.Errorf("inherit_from names %s; list it in the entry's files", missing.Name)
	}
	if err != nil {
		return wire.File{}, fmt.Errorf("inherit_from: %w", err)
	}
	return f, nil
}

// refuse refuses a key whose value RuboCop does not read from the cop's
// own setting alone: one an inherit_mode on the way names, since it then
// joins or overrides lists otherwise; and one a department of the cop also
// sets, such as Layout.Enabled for Layout/LineLength.Enabled, which RuboCop
// weighs against the cop's.
func (c *rubocopChain) refuse(merged *node) error {
	param := c.l.s.path[len(c.l.s.path)-1]
	for _, m := range c.modes {
		for _, how := range []string{"merge", "override"} {
			if names := m.at(how); names != nil && names.shape == list &&
				slices.ContainsFunc(names.items, func(n *node) bool { return n.text == param }) {
				return fmt.Errorf("%s: line %d: inherit_mode names %s, and RuboCop then joins or replaces it across the files", m.file, names.line, param)
			}
		}
	}
	cop := c.l.s.path[0]
	for i := strings.LastIndexByte(cop, '/'); i > 0; i = strings.LastIndexByte(cop[:i], '/') {
		dept := cop[:i]
		if n := merged.at(append([]string{dept}, c.l.s.path[1:]...)...); n != nil {
			return fmt.Errorf("%s: line %d: the department %s sets %s too, and RuboCop weighs it against the cop's", n.file, n.line, dept, strings.Join(c.l.s.path[1:], "."))
		}
	}
	return nil
}

// rubocopPathKeys are the parameters whose items are paths RuboCop
// resolves against a directory.
var rubocopPathKeys = []string{"Include", "Exclude"}

// relative is n with each relative path of an Include or Exclude marked
// computed when RuboCop resolves it against another directory than dir:
// against the directory of its file for a file named .rubocop*, and the
// directory RuboCop runs in for any other. An Enabled of pending, which
// AllCops' NewCops decides, is computed too.
func (c *rubocopChain) relative(n *node) *node {
	param := c.l.s.path[len(c.l.s.path)-1]
	if param == "Enabled" && n.shape == scalar && n.text == "pending" {
		return computedCopy(n)
	}
	if !slices.Contains(rubocopPathKeys, param) || n.shape != list {
		return n
	}
	out := *n
	out.items = make([]*node, len(n.items))
	for i, item := range n.items {
		out.items[i] = item
		if c.moved(item) {
			out.items[i] = computedCopy(item)
		}
	}
	return &out
}

// moved reports whether item is a relative path RuboCop resolves against
// another directory than dir.
func (c *rubocopChain) moved(item *node) bool {
	return item.shape == scalar && !strings.HasPrefix(item.text, "/") && !strings.HasPrefix(item.text, "**") && c.base(item.file) != c.l.s.start()
}

// computedCopy is a copy of n marked computed.
func computedCopy(n *node) *node {
	out := *n
	out.computed = true
	return &out
}

// base is the directory RuboCop resolves the paths of file against.
func (c *rubocopChain) base(file string) string {
	if strings.HasPrefix(path.Base(file), ".rubocop") {
		return path.Dir(file)
	}
	return c.l.s.start()
}
