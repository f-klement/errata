package cue

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/build"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/mod/modfile"
	"cuelang.org/go/mod/module"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// newConfig is the one load.Config the plugin loads with. Every load
// comes from here, which TestEveryLoadIsConfiguredByNewConfig holds:
//   - FS is the tree, so the loader reads the files errata sent and
//     nothing else, never the machine's file system;
//   - Registry fails every call, so a module dependency is never fetched,
//     and is unknown;
//   - Env is empty and not nil, so the loader reads no variable of the
//     process to find a registry, a cache or a login;
//   - TagVars is nil, so no @tag(..., var=...) reads the clock, the host
//     or the user, as the cue command injects none without -T;
//   - ParseFile parses every file through g, which records what decides
//     whether errata can evaluate it as the cue command would.
func newConfig(t *tree, dir string, tags []string, g *guard) *load.Config {
	return &load.Config{
		FS:         t,
		FromFSPath: func(p string) string { return strings.TrimPrefix(p, "/") },
		Dir:        "/" + dir,
		Registry:   refusing{},
		Env:        []string{},
		TagVars:    nil,
		Tags:       tags,
		ParseFile:  g.parse,
	}
}

// refusing is the registry of every load: it fetches nothing. A package
// of a module the entry's module depends on is the registry's, which
// errata does not reach, so its value is unknown.
type refusing struct{}

// errRegistry is every answer of refusing.
var errRegistry = errors.New("the package is in a module the cue command fetches from a registry, and errata reads no registry: a value that needs it is unknown")

// ModFile fails.
func (refusing) ModFile(context.Context, module.Version) (*modfile.File, error) {
	return nil, errRegistry
}

// Fetch fails.
func (refusing) Fetch(context.Context, module.Version) (module.SourceLoc, error) {
	return module.SourceLoc{}, errRegistry
}

// ModuleVersions fails.
func (refusing) ModuleVersions(context.Context, string) ([]string, error) {
	return nil, errRegistry
}

// guard records, for each file the loader parses, what decides whether
// errata evaluates it as the cue command would: its package, whether its
// evaluation depends on the tags the command is given, and why it is
// refused, if it is.
type guard struct {
	mu    sync.Mutex
	files map[string]parsed
}

// parsed is what guard recorded of one file.
type parsed struct {
	pkg     string
	tagged  string // the attribute that reads a tag, @if or @tag, or ""
	refused error
}

// parse parses the file name as the loader asks, and records it.
func (g *guard) parse(name string, src any, cfg parser.Config) (*ast.File, error) {
	if src == nil {
		// The parser reads a file it is given no source for from the
		// machine, by name; the loader gives the source of each file it
		// reads through the tree.
		return nil, fmt.Errorf("%s: the loader gave no source, and errata reads no file of the machine", name)
	}
	f, err := parser.ParseFile(name, src, cfg)
	if f == nil {
		return f, err
	}
	p := inspect(f)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files[name] = merged(g.files[name], p)
	return f, err
}

// merged is what two parses of one file saw together: a parse of the
// imports alone sees fewer attributes than the whole file's, and the
// loader parses in an order of its own, so the file reads a tag when
// either parse saw it read one, and is refused when either refused it,
// whichever came first.
func merged(a, b parsed) parsed {
	if a.pkg == "" {
		a.pkg = b.pkg
	}
	if a.tagged == "" {
		a.tagged = b.tagged
	}
	if a.refused == nil {
		a.refused = b.refused
	}
	return a
}

// inspect is what the syntax f shows: its package, the first attribute
// that reads a tag, and an @extern, which is refused, or an @embed.
func inspect(f *ast.File) parsed {
	p := parsed{pkg: f.PackageName()}
	ast.Walk(f, func(n ast.Node) bool {
		a, ok := n.(*ast.Attribute)
		if !ok {
			return true
		}
		key, _ := a.Split()
		switch key {
		case "if", "tag":
			if p.tagged == "" {
				p.tagged = a.Text
			}
		case "extern", "embed":
			if p.refused == nil {
				p.refused = fmt.Errorf("%s: %s: errata reads no file through @extern or @embed, which read files the cue command finds by itself", a.Pos(), a.Text)
			}
		}
		return true
	}, nil)
	return p
}

// file is what g recorded of the file name.
func (g *guard) file(name string) (parsed, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.files[name]
	return p, ok
}

// check refuses the instance inst, and each it imports, when a file of it
// was refused, and, unless the entry gives tags, when a file of its
// package reads a tag: that file's inclusion or its values depend on the
// -t arguments the pipeline passes, which errata does not know.
func (g *guard) check(inst *build.Instance, tagsSet bool) error {
	seen := map[*build.Instance]bool{}
	var walk func(i *build.Instance) error
	walk = func(i *build.Instance) error {
		if seen[i] {
			return nil
		}
		seen[i] = true
		if err := g.checkFiles(i, tagsSet); err != nil {
			return err
		}
		for _, d := range i.Imports {
			if err := walk(d); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(inst)
}

// checkFiles is check for the files of the one instance i that `cue
// export` reads: those it builds, and those an @if left out, which a tag
// would build. A file it leaves out for its name or its package, a
// _test.cue or a _tool.cue file among them, it reads with no tag.
func (g *guard) checkFiles(i *build.Instance, tagsSet bool) error {
	for _, bf := range slices.Concat(i.BuildFiles, i.IgnoredFiles) {
		p, ok := g.file(bf.Filename)
		if !ok || !slices.Contains(i.BuildFiles, bf) && !exported(path.Base(bf.Filename), p.pkg, i.PkgName) {
			continue
		}
		if p.refused != nil {
			return p.refused
		}
		if !tagsSet && p.tagged != "" {
			return fmt.Errorf("%s uses %s, so what it evaluates to depends on the -t arguments the cue command is given: give them in tags, or tags: [] for none", bf.Filename, p.tagged)
		}
	}
	return nil
}

// exported reports whether `cue export` of the package pkg reads the
// file base of package filePkg once a tag builds it: a file of the
// package whose name neither starts with . or _ nor ends with _test.cue
// or _tool.cue.
func exported(base, filePkg, pkg string) bool {
	return filePkg == pkg && !strings.HasPrefix(base, ".") && !strings.HasPrefix(base, "_") &&
		!strings.HasSuffix(base, "_test.cue") && !strings.HasSuffix(base, "_tool.cue")
}

// loadEntry is the instance of the entry's file and the guard of its
// load: the package its package clause names, every file of it in its
// directory and in each above it up to the module's root, as `cue export
// .:<package>` in that directory loads it, or the file alone when it names
// no package, as `cue export <file>` does.
func (s spec) loadEntry(x *sent.Files, entry string) (*build.Instance, *guard, error) {
	f, _ := x.File(entry)
	head, err := parser.ParseFile(entry, f.Data, parser.PackageClauseOnly)
	if err != nil {
		return nil, nil, err
	}
	dir := path.Dir(entry)
	arg := "./" + path.Base(entry)
	pkg := head.PackageName()
	if pkg != "" && pkg != "_" {
		arg = ".:" + pkg
	} else {
		pkg = ""
	}
	g := &guard{files: map[string]parsed{}}
	t := newTree(x, s, dir)
	insts := load.Instances([]string{arg}, newConfig(t, dir, s.tags, g))
	if len(insts) != 1 {
		return nil, nil, fmt.Errorf("the cue loader made %d instances of %s", len(insts), entry)
	}
	inst := insts[0]
	if err := g.check(inst, s.tagsSet); err != nil {
		return nil, nil, err
	}
	if err := checkReplacements(x, inst.Root); err != nil {
		return nil, nil, err
	}
	if err := s.checkRoot(x, t, dir, pkg, inst.Root); err != nil {
		return nil, nil, err
	}
	if inst.Err != nil {
		return nil, nil, inst.Err
	}
	return inst, g, nil
}

// checkRoot refuses a read whose module root the cue command may find
// elsewhere: the loader, in the entry's directory dir, took root for it,
// and pkg is the entry's package, or "" for a file read alone. The command
// takes the nearest directory at or above dir that holds a cue.mod of any
// kind for the root, and errata's searches can show a cue.mod that is a
// file (not_dirs) or that holds a file they sent, but never one with no
// module.cue: the walk only stops there. So a cue.mod with no module.cue
// is assumed to be none, and the read is refused where that assumption
// could change it:
//   - with imports, the root has a module.cue, and not_dirs does not name
//     it through throughModule: the entry's own walk stopped below it, at
//     such a cue.mod, and the module.cue came from a walk of imports;
//   - with imports and a root that has no module.cue, or with no root, a
//     file of the package stands in a directory above dir, up to the root
//     or to the top when there is none: the command reads it when such a
//     cue.mod stands at or above it.
//
// Without imports every file came from the entry's own walk, so a root it
// found is the command's: the walk reached it, and stops at any cue.mod.
func (s spec) checkRoot(x *sent.Files, t *tree, dir, pkg, root string) error {
	root = path.Clean(strings.TrimPrefix(root, "/"))
	if root == "" {
		root = "."
	}
	if _, err := t.Stat(path.Join(root, modDir)); err != nil {
		root = ""
	}
	switch {
	case root != "" && len(s.imports) == 0:
		// Every file came from the entry's own walk, which reached root.
		return nil
	case root != "":
		if _, ok := x.File(path.Join(root, moduleFile)); ok {
			if x.NotDir(path.Join(root, moduleFile)) {
				return nil
			}
			return fmt.Errorf("errata's search from %s stopped below the module's root %s, whose %s it did not reach, at a cue.mod with no module.cue, which the cue command takes for the root instead, and errata cannot see which directory holds it: the value is unknown", dir, root, moduleFile)
		}
	}
	if pkg == "" {
		return nil
	}
	return packageAbove(x, dir, pkg, root)
}

// packageAbove is the error of a CUE file errata sent from a directory
// above dir, up to root, or to the top when root is "", that names the
// package pkg or does not parse.
func packageAbove(x *sent.Files, dir, pkg, root string) error {
	for _, name := range x.Names() {
		d := path.Dir(name)
		if path.Ext(name) != ".cue" || !strictlyAbove(d, dir) || root != "" && !within(d, root) {
			continue
		}
		f, _ := x.File(name)
		head, err := parser.ParseFile(name, f.Data, parser.PackageClauseOnly)
		if err == nil && head.PackageName() != pkg {
			continue
		}
		return fmt.Errorf("the cue command reads %s, above %s, into package %s when a cue.mod with no module.cue stands at or above it, and errata's searches cannot see such a directory: the value is unknown", name, dir, pkg)
	}
	return nil
}

// strictlyAbove reports whether the directory d is above the directory dir.
func strictlyAbove(d, dir string) bool {
	return d != dir && within(dir, d)
}

// within reports whether the directory d is root or below it.
func within(d, root string) bool {
	return root == "." || d == root || strings.HasPrefix(d, root+"/")
}

// checkReplacements refuses a module whose cue.mod/local-module.cue, at
// the module's root as the loader found it, replaces a dependency with a
// directory that is absolute or climbs above the top of the repository.
// The cue command reads that directory of the machine; the loader, which
// reads the tree from its top, would clean the path into one of the
// repository's own directories and read that instead. A module file that
// does not parse fails the read, as it fails the command's load.
func checkReplacements(x *sent.Files, root string) error {
	root = path.Clean(strings.TrimPrefix(root, "/"))
	mf, local, err := localModule(x, root)
	if mf == nil {
		return err
	}
	var mods []string
	for m := range mf.Deps {
		mods = append(mods, m)
	}
	slices.Sort(mods)
	for _, m := range mods {
		if dir := mf.Deps[m].ReplaceWith; outside(root, dir) {
			return fmt.Errorf("%s replaces %s with the directory %s, outside the repository, which the cue command reads from the machine and errata cannot: the value is unknown", local, m, strconv.Quote(dir))
		}
	}
	return nil
}

// localModule is the module file of the module at root as its
// cue.mod/local-module.cue gives it, and that file's path; nil when the
// module has no such file.
func localModule(x *sent.Files, root string) (*modfile.File, string, error) {
	mod, ok := x.File(path.Join(root, moduleFile))
	if !ok {
		return nil, "", nil
	}
	local, ok := x.File(path.Join(root, localFile))
	if !ok {
		return nil, "", nil
	}
	base, err := modfile.ParseNonStrict(mod.Data, mod.Path)
	if err != nil {
		return nil, "", err
	}
	mf, err := modfile.ParseLocal(local.Data, local.Path, base)
	return mf, path.Clean(local.Path), err
}

// outside reports whether dir, a replacement of the module at root, is a
// directory, as the loader tells one by its leading . or /, that is
// absolute or climbs above the repository's top. A Windows volume, a
// drive (C:) or a UNC share (\\host\share), is a directory to the loader
// too, and an absolute one when the command runs on Windows, which errata
// cannot rule out. cue takes any two leading separators, \ or /, as a
// share, \/host too.
func outside(root, dir string) bool {
	if len(dir) >= 2 && (dir[1] == ':' || isSlash(dir[0]) && isSlash(dir[1])) {
		return true
	}
	if !strings.HasPrefix(dir, ".") && !strings.HasPrefix(dir, "/") {
		return false
	}
	to := path.Join(root, dir)
	return strings.HasPrefix(dir, "/") || to == ".." || strings.HasPrefix(to, "../")
}

// isSlash reports whether c separates a Windows path, as cue's isSlash.
func isSlash(c byte) bool {
	return c == '/' || c == '\\'
}
