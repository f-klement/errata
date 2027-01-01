package gradle

import (
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
	"github.com/f-klement/errata/internal/extract/core/propparse"
	"github.com/f-klement/errata/internal/plugin/sent"
)

// build is what a script's references read beyond the script: the
// gradle.properties of each directory from the script's up to the root,
// the root's catalog, and what the scripts above the script's project set
// in it, each parsed when first read. The root is the
// nearest directory, from the script's up, that holds a settings script;
// with none there is no root, and a reference that reads the root reads
// nothing errata can vouch for. err is the first file that failed to
// parse when read.
type build struct {
	files     *sent.Files
	dir, root string
	rooted    bool
	props     map[string]map[string]val
	cat       *catalog
	catRead   bool
	err       error
}

// newBuild is the build of the script in dir, among files. A script in
// the root's buildSrc, or below it, is of buildSrc's own build, whose
// root is buildSrc: Gradle gives it neither the outer root's
// gradle.properties nor its catalog.
func newBuild(files *sent.Files, dir string) *build {
	b := &build{files: files, dir: dir, props: map[string]map[string]val{}}
	for _, d := range sent.Up(dir) {
		if b.hasSettings(d) {
			b.root, b.rooted = d, true
			break
		}
	}
	if bs := path.Join(b.root, "buildSrc"); b.rooted && (dir == bs || strings.HasPrefix(dir, bs+"/")) {
		b.root = bs
	}
	return b
}

// fail records err, the first one.
func (b *build) fail(err error) {
	if b.err == nil {
		b.err = err
	}
}

// propsOf is the keys and values of dir's gradle.properties, the last
// value of a key set twice, as Properties.load keeps it; none when dir
// holds none or it fails to parse.
func (b *build) propsOf(dir string) map[string]val {
	if m, ok := b.props[dir]; ok {
		return m
	}
	m := map[string]val{}
	b.props[dir] = m
	f, ok := b.files.File(path.Join(dir, propertiesFile))
	if !ok {
		return m
	}
	err := propparse.Parse(f.Data, propparse.Options{}, func(p *propparse.Pair) error {
		if p.KeyHigh || p.ValueHigh {
			return &propparse.Error{Line: p.Line, Msg: "a byte that is not ASCII, which Gradle may read as ISO 8859-1 or as UTF-8; write the character as a \\uXXXX escape"}
		}
		m[string(p.Key)] = val{s: string(p.Value), lit: true, file: f.Path, line: p.Line}
		return nil
	})
	if err != nil {
		b.fail(fmt.Errorf("%s: %w", f.Path, err))
	}
	return m
}

// property is the value of the Gradle property name for the script's
// project: its own gradle.properties first, then the root's. A directory
// between them may be a project whose gradle.properties the script's
// project takes, which errata cannot tell without the settings, so a
// value there is not literal. found is false when neither file sets it,
// or when there is no root and the project's does not.
func (b *build) property(name string) (v val, found bool) {
	dirs := sent.Up(b.dir)
	for _, d := range dirs {
		v, found = b.propsOf(d)[name]
		switch {
		case found && (d == b.dir || b.rooted && d == b.root):
			return v, true
		case found:
			v.lit = false
			return v, true
		case b.rooted && d == b.root:
			return val{}, false
		}
	}
	return val{}, false
}

// catalog is the root's catalog libs, nil when there is none, it fails to
// parse, or a settings script may define libs otherwise.
func (b *build) catalog() *catalog {
	if b.catRead {
		return b.cat
	}
	b.catRead = true
	f, ok := b.files.File(path.Join(b.root, catalogFile))
	if !b.rooted || !ok || b.catalogsDefined() {
		return nil
	}
	c, err := parseCatalog(f.Path, f.Data)
	if err != nil {
		b.fail(err)
		return nil
	}
	b.cat = c
	return c
}

// catalogsDefined reports whether a settings script at the root may make
// libs another catalog: it holds a statement off the allowlist, such as
// versionCatalogs { }, defaultLibrariesExtensionName or a settings plugin
// outside the core set (owner, #402), which may add to libs or replace
// it. A catalog errata reads wrongly names a dependency wrongly for
// where, where one it does not read leaves the notation as written.
func (b *build) catalogsDefined() bool {
	for _, name := range []string{settingsGroovy, settingsKotlin} {
		f, ok := b.files.File(path.Join(b.root, name))
		if ok && !allowedData(f.Data, gradlescan.DSLOf(name)) {
			return true
		}
	}
	return false
}
