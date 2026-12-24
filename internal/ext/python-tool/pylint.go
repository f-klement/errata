package pythontool

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// badPercent reports whether text, a value of an INI file read with
// configparser's BasicInterpolation, holds a % that is not one of %%,
// which the interpolation reads as a reference or refuses. A reference,
// %(name)s, is refused too, which is wider than configparser.
func badPercent(text string) bool {
	return strings.Contains(strings.ReplaceAll(text, "%%", ""), "%")
}

// pylintCheck refuses an INI file pylint drops for one value: one whose
// interpolation configparser refuses in a section pylint reads, or in
// DEFAULT beside one. _ConfigurationFileParser.parse_config_file
// (config_file_parser.py:118-125) catches the error, reports
// config-parse-error and uses no setting of the file.
func pylintCheck(d *doc) error {
	var tables []named
	for _, p := range d.src.prefixes {
		tables = append(tables, d.below(p)...)
	}
	if def := d.root.field[iniDefault]; len(tables) > 0 && def != nil {
		tables = append(tables, named{node: def})
	}
	for _, t := range tables {
		for _, k := range t.node.keys {
			if n := t.node.field[k]; badPercent(n.text) {
				return fmt.Errorf("line %d: pylint drops the file, and uses none of its settings, for the %% in %s, which configparser's interpolation refuses unless written %%%%", n.line, k)
			}
		}
	}
	return nil
}

// pylintLater is where pylint looks when dir holds no file it takes
// (find_default_config_files.py:84-97 and :126-140): an rc file of a
// parent package, then the closest pyproject.toml.
func pylintLater(l *lookup) (*doc, error) {
	if f, err := pylintPackages(l); f != nil || err != nil {
		return f, err
	}
	return pylintPyproject(l)
}

// pylintPackages is pylint's walk up through packages: while a directory
// holds __init__.py, the rc files of the directory above it, pylintrc,
// pylintrc.toml, .pylintrc and .pylintrc.toml, each taken whatever it
// holds. A walk that leaves the repository, since the root holds
// __init__.py too, is an error: pylint would take an rc file above the
// root, which errata does not see, before any pyproject.toml.
func pylintPackages(l *lookup) (*doc, error) {
	for d := l.s.dir; l.has(join(d, "__init__.py")); d = parentDir(d) {
		if d == "" {
			return nil, errors.New("__init__.py: the root holds __init__.py, so pylint looks for an rc file in the directory above the root, which errata does not see")
		}
		for _, name := range []string{"pylintrc", "pylintrc.toml", ".pylintrc", ".pylintrc.toml"} {
			if f, err := l.read(join(parentDir(d), name), l.s.tool.source(name)); f != nil || err != nil {
				return f, err
			}
		}
	}
	return nil, nil
}

// pylintPyproject is the closest pyproject.toml from dir up to the root,
// which pylint takes when it has [tool.pylint] and otherwise stops at.
func pylintPyproject(l *lookup) (*doc, error) {
	for _, d := range sent.Up(path.Join(".", l.s.dir)) {
		if d == "." {
			d = ""
		}
		f, err := l.read(join(d, "pyproject.toml"), l.s.tool.source("pyproject.toml"))
		if err != nil || f != nil && f.src.counted(f) {
			return f, err
		}
		if f != nil {
			return nil, nil
		}
	}
	return nil, nil
}

// has reports whether the request holds the file at p.
func (l *lookup) has(p string) bool {
	_, ok := l.files.File(p)
	return ok
}

// parentDir is the directory above d, "" for the root, d being below it.
func parentDir(d string) string {
	if p := path.Dir(d); p != "." {
		return p
	}
	return ""
}

// source is the tool's source of the file named name, which it has.
func (t *tool) source(name string) *source {
	return &t.sources[slices.IndexFunc(t.sources, func(s source) bool { return s.name == name })]
}
