package dependency

import (
	"bytes"
	"errors"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/pep508"
)

// reader is one row of the table: the file names it reads, how it compares
// a package's name, and how it reads a file.
type reader struct {
	// name is the reader's name, which each value's origin starts with.
	name string
	// pattern is the names it reads, as path.Match reads a pattern: a base
	// name, or, with a /, the last directory and the base name.
	pattern string
	// fold is a name as the ecosystem compares names: two names that fold
	// to one text name one package.
	fold func(string) string
	read func(rd *reading, data []byte) error
}

// readers is the table of every file the extractor reads, by its base
// name. docs/reference.md#dependency is the same table, in prose.
var readers = []*reader{
	{name: "go.mod", pattern: "go.mod", fold: exact, read: readGoMod},
	{name: "go.work", pattern: "go.work", fold: exact, read: readGoWork},
	{name: "package.json", pattern: "package.json", fold: exact, read: readPackageJSON},
	{name: "package-lock.json", pattern: "package-lock.json", fold: exact, read: readPackageLock},
	{name: "npm-shrinkwrap.json", pattern: "npm-shrinkwrap.json", fold: exact, read: readPackageLock},
	{name: "pnpm-lock.yaml", pattern: "pnpm-lock.yaml", fold: exact, read: readPnpmLock},
	{name: "yarn.lock", pattern: "yarn.lock", fold: exact, read: readYarnLock},
	{name: "pyproject.toml", pattern: "pyproject.toml", fold: pep508.Normalize, read: readPyproject},
	{name: "requirements", pattern: "requirements*.txt", fold: pep508.Normalize, read: readRequirements},
	{name: "requirements", pattern: "requirements*.in", fold: pep508.Normalize, read: readRequirements},
	{name: "requirements", pattern: "requirements/*.txt", fold: pep508.Normalize, read: readRequirements},
	{name: "requirements", pattern: "requirements/*.in", fold: pep508.Normalize, read: readRequirements},
	{name: "requirements", pattern: "constraints.txt", fold: pep508.Normalize, read: readRequirements},
	{name: "poetry.lock", pattern: "poetry.lock", fold: pep508.Normalize, read: readPythonLock},
	{name: "uv.lock", pattern: "uv.lock", fold: pep508.Normalize, read: readPythonLock},
	{name: "Cargo.toml", pattern: "Cargo.toml", fold: exact, read: readCargo},
	{name: "Cargo.lock", pattern: "Cargo.lock", fold: exact, read: readCargoLock},
	{name: "Gemfile", pattern: "Gemfile", fold: exact, read: readGemfile},
	{name: "Gemfile.lock", pattern: "Gemfile.lock", fold: exact, read: readGemfileLock},
	{name: "vcpkg.json", pattern: "vcpkg.json", fold: exact, read: readVcpkg},
	{name: "conanfile.txt", pattern: "conanfile.txt", fold: exact, read: readConanfileTxt},
	{name: "conanfile.py", pattern: "conanfile.py", fold: exact, read: readConanfilePy},
	{name: "MSBuild", pattern: "*.*proj", fold: strings.ToLower, read: readMSBuild}, {name: "MSBuild", pattern: "Directory.Packages.props", fold: strings.ToLower, read: readMSBuild}, {name: "MSBuild", pattern: "Directory.Build.props", fold: strings.ToLower, read: readMSBuild}, {name: "MSBuild", pattern: "Directory.Build.targets", fold: strings.ToLower, read: readMSBuild}, {name: "packages.lock.json", pattern: "packages.lock.json", fold: strings.ToLower, read: readPackagesLock}, {name: "packages.config", pattern: "packages.config", fold: strings.ToLower, read: readPackagesConfig},
	{name: "composer.json", pattern: "composer.json", fold: strings.ToLower, read: readComposer},
	{name: "composer.lock", pattern: "composer.lock", fold: strings.ToLower, read: readComposerLock},
	{name: "pom.xml", pattern: "pom.xml", fold: exact, read: readPom},
	{name: "Chart.yaml", pattern: "Chart.yaml", fold: exact, read: readChart},
	{name: "Chart.lock", pattern: "Chart.lock", fold: exact, read: readChartLock},
	{name: "helmfile", pattern: "helmfile.yaml", fold: exact, read: readHelmfile},
	{name: "helmfile", pattern: "helmfile.d/*.yaml", fold: exact, read: readHelmfile},
	{name: "helmfile", pattern: "helmfile.d/*.yml", fold: exact, read: readHelmfile},
	// gitops reads any other YAML file that holds an Argo CD or Flux
	// object, and leaves any other to a row after it (errUnclaimed).
	{name: "gitops", pattern: "*.yaml", fold: exact, read: readGitOps},
	{name: "gitops", pattern: "*.yml", fold: exact, read: readGitOps},
}

// readerFor is the first row that reads a file in the directories dirs
// with the base name base, nil when none does.
func readerFor(dirs []string, base string) *reader {
	rs := readersFor(dirs, base)
	if len(rs) == 0 {
		return nil
	}
	return rs[0]
}

// readersFor are the rows whose pattern matches a file in the directories
// dirs with the base name base, in the table's order.
func readersFor(dirs []string, base string) []*reader {
	// FileParts gives at least one directory, . for a file at the root.
	name := dirs[len(dirs)-1] + "/" + base
	var out []*reader
	for _, r := range readers {
		subject := base
		if strings.Contains(r.pattern, "/") {
			subject = name
		}
		if ok, _ := path.Match(r.pattern, subject); ok {
			out = append(out, r)
		}
	}
	return out
}

// exact compares names byte for byte, as Go, npm, Cargo and RubyGems do.
func exact(name string) string { return name }

// tree reads data with parse, after the node limit of format, and refuses
// a tree that is not a mapping at its top.
func tree(rd *reading, data []byte, format *core.Format, parse func([]byte) (*core.Node, error), skipBOM bool) (*core.Node, error) {
	t, err := rd.src.ParseManifest(data, rd.r.name, format, parse, skipBOM)
	if err != nil {
		if errors.Is(err, core.ErrTooDense) {
			return nil, named{err}
		}
		return nil, err
	}
	if t == nil || t.Shape != core.Mapping {
		return nil, core.LineError(1, "the file is no mapping of keys, as %s is", rd.r.name)
	}
	return t, nil
}

// text is n's text when n is a string, or the refusal of a node that is
// not, which the file's tool refuses too. A TOML date or time, such as
// version = 1979-05-27, is no string: Cargo refuses it, and tomllib reads
// it as a date, which no Python tool takes for a requirement or a version.
// what names n for the message.
func text(n *core.Node, what string) (string, error) {
	if n.Shape != core.Scalar || n.Type != core.TypeString || n.Form == core.FormDateTime {
		return "", core.LineError(n.Line, "%s is %s, not a string, which the tool that reads the file refuses", what, describe(n))
	}
	return n.Text, nil
}

// describe names what n is, for a message.
func describe(n *core.Node) string {
	switch {
	case n.Shape == core.Mapping:
		return "a mapping"
	case n.Shape == core.Sequence:
		return "a list"
	case n.Type == core.TypeNumber:
		return "a number"
	case n.Type == core.TypeBool:
		return "a boolean"
	case n.Form == core.FormDateTime:
		return "a date or a time"
	case n.Type == core.TypeString:
		return "a string"
	default:
		return "null"
	}
}

// eachLine calls line with each line of data, without its line end, and its
// number from 1, the lines core's line functions end. line stops the walk
// with an error.
func eachLine(data []byte, line func(text []byte, n int) error) error {
	for n, off := 1, 0; off < len(data); n++ {
		next := core.NextLine(data, off)
		text := bytes.TrimSuffix(bytes.TrimSuffix(data[off:next], []byte("\n")), []byte("\r"))
		if err := line(text, n); err != nil {
			return err
		}
		off = next
	}
	return nil
}
