package toolconfig

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// phpstanPaths are the parameters whose items PHPStan resolves against the
// directory of the file that sets them.
var phpstanPaths = []string{"paths", "excludePaths", "bootstrapFiles", "scanFiles", "scanDirectories", "stubFiles", "tmpDir", "bootstrap"}

// resolvePHPStan reads the parameter key from the configuration PHPStan
// takes in dir, its includes merged under it as Nette merges them: the
// included files in their order, then the file itself; tables merge key by
// key, a list joins a list, the included items first, and any other value
// of the nearer file wins. PHPStan 2.4.1 joined paths: [lib] of an
// included file and paths: [src] of the file into [lib, src]. A value that
// holds %, which Nette expands as a parameter such as %rootDir%, is not
// literal.
func resolvePHPStan(l *lookup) (*node, string, error) {
	f, ok := l.nearest()
	if !ok {
		return nil, l.nowhere("no configuration and runs on the command line's paths and level"), nil
	}
	c := &neonChain{l: l, open: map[string]bool{}}
	merged, err := c.load(f)
	if err != nil {
		return nil, "", err
	}
	name := path.Clean(f.Path)
	if d := phpstanDefault(l.s.path); d != "" {
		return nil, "", fmt.Errorf("%s: PHPStan joins its own items of %s before the file's, which errata does not know", name, d)
	}
	key := append([]string{"parameters"}, l.s.path...)
	if err := c.replaced(key); err != nil {
		return nil, "", err
	}
	n := merged.at(key...)
	if n == nil || n.null {
		return nil, l.unset(name, "its default, or an extension's"), nil
	}
	return phpstanMarks(l, n), "", nil
}

// phpstanDefaults are the list parameters PHPStan 2.4.1 gives items of its
// own, at level 1 and with no extension: dump-parameters showed fileExtensions:
// [zzz] in a file as [php, zzz], and each of these the same way. Its
// default items come first, so the file's are not the whole list. The last
// four PHPStan fills itself, parametersNotInvalidatingCache with defaults
// and the others with the files it loaded and the project's paths; at
// level 0 dump-parameters gave each a list the file did not write.
var phpstanDefaults = [][]string{
	{"bootstrapFiles"}, {"stubFiles"}, {"fileExtensions"}, {"universalObjectCratesClasses"}, {"dynamicConstantNames"},
	{"exceptions", "uncheckedExceptionClasses"}, {"featureToggles", "skipCheckGenericClasses"}, {"pro", "dnsServers"},
	{"parametersNotInvalidatingCache"}, {"additionalConfigFiles"}, {"allConfigFiles"}, {"composerAutoloaderProjectPaths"},
}

// phpstanDefault is the parameter of phpstanDefaults that key is or holds,
// "" for none.
func phpstanDefault(key []string) string {
	for _, d := range phpstanDefaults {
		if len(key) <= len(d) && slices.Equal(key, d[:len(key)]) {
			return strings.Join(d, ".")
		}
	}
	return ""
}

// neonChain is one load of a NEON configuration and the files it includes.
type neonChain struct {
	l     *lookup
	open  map[string]bool
	files []*node // each file loaded, for replaced
}

// load is the configuration f gives, its includes merged under it.
func (c *neonChain) load(f wire.File) (*node, error) {
	name := path.Clean(f.Path)
	if c.open[name] {
		return nil, fmt.Errorf("%s: the file includes itself", name)
	}
	c.open[name] = true
	defer delete(c.open, name)
	root, err := c.l.read(f, parseNEON)
	if err != nil {
		return nil, err
	}
	if root.shape != table {
		return nil, fmt.Errorf("%s: line %d: the file is not a mapping", name, root.line)
	}
	c.files = append(c.files, root)
	base, err := c.includes(name, root.field["includes"])
	if err != nil {
		return nil, err
	}
	return merge(base, root, listsJoin), nil
}

// includes is the configuration the files of a file's includes give,
// merged in their order; nil when it includes none.
func (c *neonChain) includes(name string, inc *node) (*node, error) {
	if inc == nil || inc.null {
		return nil, nil
	}
	if inc.shape != list {
		return nil, fmt.Errorf("%s: line %d: includes is not a list", name, inc.line)
	}
	var base *node
	for _, item := range inc.items {
		g, err := c.include(name, item)
		if err != nil {
			return nil, err
		}
		n, err := c.load(g)
		if err != nil {
			return nil, err
		}
		base = merge(base, n, listsJoin)
	}
	return base, nil
}

// include is the file an item of includes names, relative to the
// directory of name.
func (c *neonChain) include(name string, item *node) (wire.File, error) {
	if item.shape != scalar || item.computed || strings.Contains(item.text, "%") {
		return wire.File{}, fmt.Errorf("%s: line %d: includes names something other than a file in the repository, such as a parameter, which errata does not expand", name, item.line)
	}
	f, err := c.l.files.Resolve(path.Dir(name), item.text)
	var missing *sent.NotSent
	if errors.As(err, &missing) {
		return wire.File{}, fmt.Errorf("%s: line %d: includes names %s; list it in the entry's files", name, item.line, missing.Name)
	}
	if err != nil {
		return wire.File{}, fmt.Errorf("%s: line %d: includes: %w", name, item.line, err)
	}
	return f, nil
}

// replaced refuses a key that a file writes with a ! after one of its
// parts, which tells Nette to replace the value rather than merge it.
func (c *neonChain) replaced(key []string) error {
	for _, root := range c.files {
		t := root
		for _, part := range key {
			if t == nil || t.shape != table {
				break
			}
			if n := t.field[part+"!"]; n != nil {
				return fmt.Errorf("%s: line %d: %s!, which replaces what the included files set, and errata does not read", root.file, n.line, part)
			}
			t = t.field[part]
		}
	}
	return nil
}

// phpstanMarks is n with each scalar that holds % marked computed, and for
// a path parameter each relative path of a file in another directory than
// dir, which PHPStan resolves against that file's directory.
func phpstanMarks(l *lookup, n *node) *node {
	isPath := slices.Contains(phpstanPaths, l.s.path[0])
	mark := func(s *node) *node {
		if s.shape != scalar {
			return s
		}
		moved := isPath && !strings.HasPrefix(s.text, "/") && path.Dir(s.file) != l.s.start()
		if !strings.Contains(s.text, "%") && !moved {
			return s
		}
		out := *s
		out.computed = true
		return &out
	}
	if n.shape != list {
		return mark(n)
	}
	out := *n
	out.items = make([]*node, len(n.items))
	for i, item := range n.items {
		out.items[i] = mark(item)
	}
	return &out
}
