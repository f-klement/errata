package pythondeps

import (
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// pipenvLocations are the keys of a Pipfile entry that name where the
// package comes from rather than its version, in the order pipenv looks for
// them: a VCS checkout (VCS_LIST in pipenv/utils/constants.py), then a file
// or a directory.
var pipenvLocations = []string{"git", "svn", "hg", "bzr", "file", "path"}

// readPipfile reads the ranges a Pipfile gives the package under
// [packages] and [dev-packages], as pipenv's dependency_as_pip_install_line
// turns each entry into a pip requirement: a string, or a table's version.
// An entry of a VCS, a file or a path names no version, and its location is
// not literal.
func readPipfile(rd *reading, data []byte) error {
	t, err := rd.tomlTree(data)
	if err != nil {
		return err
	}
	if err := pipfileShapes(t); err != nil {
		return err
	}
	return eachEntry(rd, t, []string{"packages", "dev-packages"}, func(v *core.Node, table string) error {
		return pipfileEntry(rd, v, table)
	})
}

// pipfileKeys are the keys a Pipfile entry's table may hold, plette's
// KNOWN_PACKAGE_KEYS (pipenv/vendor/plette/models/packages.py).
var pipfileKeys = []string{
	"git", "svn", "hg", "bzr", "ref", "subdirectory", "name", "version", "extras", "editable", "markers",
	"os_markers", "hashes", "index", "no_binary", "pip_args", "skip_resolver", "path", "file", "os_name",
	"sys_platform", "platform_machine", "platform_python_implementation", "platform_release",
	"platform_system", "platform_version", "python_version", "python_full_version", "implementation_name",
	"implementation_version",
}

// pipfileShapes refuses a Pipfile whose package tables hold an entry plette
// refuses before pipenv reads any: one that is neither a string, a number
// nor a table, a table with a key plette does not know, and a version that
// is no string, extras or pip_args no list, or editable no boolean. A bare
// dotted key, zope.interface = "*", is a table zope in TOML, with the key
// interface, which plette refuses so.
func pipfileShapes(t *core.Node) error {
	for _, name := range []string{"packages", "dev-packages"} {
		sect, err := section(t, name)
		if err != nil {
			return err
		}
		if sect == nil {
			continue
		}
		for i, v := range sect.Vals {
			if err := pipfileShape(sect.Keys[i], name, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// pipfileShape refuses the entry v of key in the table name as
// pipfileShapes says.
func pipfileShape(key, name string, v *core.Node) error {
	switch {
	case isString(v) || v.Shape == core.Scalar && v.Type == core.TypeNumber:
		return nil
	case v.Shape != core.Mapping:
		return core.LineError(v.Line, "the entry %s in [%s] is %s, which pipenv refuses", core.Quote(key), name, shapeOf(v))
	}
	for i, k := range v.Keys {
		if !slices.Contains(pipfileKeys, k) {
			return core.LineError(v.Vals[i].Line, "the entry %s in [%s] holds %s, which pipenv refuses; a name with a dot is quoted, as \"zope.interface\"", core.Quote(key), name, core.Quote(k))
		}
		if f := v.Vals[i]; !pipfileTyped(k, f) {
			return core.LineError(f.Line, "%s of the entry %s in [%s] is %s, which pipenv refuses", k, core.Quote(key), name, shapeOf(f))
		}
	}
	return nil
}

// pipfileTyped reports whether f has the type plette's PackageSpecfiers
// takes for the key k: a string for version, a list for extras and
// pip_args, a boolean for editable, anything for the other keys.
func pipfileTyped(k string, f *core.Node) bool {
	switch k {
	case "version":
		return isString(f)
	case "extras", "pip_args":
		return f.Shape == core.Sequence
	case "editable":
		return f.Shape == core.Scalar && f.Type == core.TypeBool
	}
	return true
}

// pipfileEntry adds the range of the package's entry v in the table name.
func pipfileEntry(rd *reading, v *core.Node, name string) error {
	if v.Shape != core.Mapping {
		s, err := str(v, "the package's entry in ["+name+"]")
		if err != nil {
			return err
		}
		if s == "" {
			return core.LineError(v.Line, "the package's version is empty, which pipenv turns into a requirement pip refuses")
		}
		return rd.add(pipenvVersion(s, v.Line))
	}
	if done, err := location(rd, v, pipenvLocations); done || err != nil {
		return err
	}
	version := v.Member("version")
	if version == nil {
		return rd.add(found{text: "*", line: v.Line, notLiteral: true})
	}
	s, err := str(version, "version")
	if err != nil {
		return err
	}
	if s == "" {
		// pipenv reads an empty version as none: any version.
		s = "*"
	}
	return rd.add(pipenvVersion(s, version.Line))
}

// pipenvVersion is the range pipenv reads the version s, at line, as: "*",
// any version, not literal; s as written when it starts with an operator,
// and ==s when it does not, as pipenv writes it for pip. An arbitrary
// equality, ===, which errata's PEP 440 reading does not compare, is not
// literal.
func pipenvVersion(s string, line int) found {
	switch {
	case s == "*":
		return found{text: s, line: line, notLiteral: true}
	case !pep440Operator.MatchString(s):
		s = "==" + s
	}
	return found{text: s, line: line, notLiteral: strings.HasPrefix(s, "===")}
}

// pipfileSpecs are the layouts of Pipfile.lock the kind reads, by
// _meta.pipfile-spec: 6, which pipenv has written since 2018.
var pipfileSpecs = []string{"6"}

// readPipfileLock reads the version a Pipfile.lock resolved for the package
// under default and develop: each entry's version, ==1.26.4, as 1.26.4. An
// entry of a VCS, a file or a path holds no version, and its location is not
// literal. A lock of another pipfile-spec, or a version in another form, is
// a layout the kind does not know.
func readPipfileLock(rd *reading, data []byte) error {
	t, err := rd.jsonTree(data)
	if err != nil {
		return err
	}
	n := t.Member("_meta", "pipfile-spec")
	switch {
	case n == nil:
		return core.LineError(1, "the lock has no _meta.pipfile-spec, so its layout is none the plugin knows; it reads pipfile-spec %s", strings.Join(pipfileSpecs, ", "))
	case n.Shape != core.Scalar || n.Type != core.TypeNumber || !slices.Contains(pipfileSpecs, n.Text):
		return core.LineError(n.Line, "_meta.pipfile-spec is %s, a layout the plugin does not know; it reads pipfile-spec %s", core.Quote(n.Text), strings.Join(pipfileSpecs, ", "))
	}
	return eachEntry(rd, t, []string{"default", "develop"}, func(v *core.Node, table string) error {
		return lockEntry(rd, v, table)
	})
}

// lockEntry adds the version a Pipfile.lock entry v of the section name
// resolved.
func lockEntry(rd *reading, v *core.Node, name string) error {
	if v.Shape != core.Mapping {
		return core.LineError(v.Line, "the package's entry in %s is %s, not an object, a layout the plugin does not know", name, shapeOf(v))
	}
	version := v.Member("version")
	if version == nil {
		if done, err := location(rd, v, pipenvLocations); done || err != nil {
			return err
		}
		return core.LineError(v.Line, "the package's entry in %s names no version, VCS, file or path, a layout the plugin does not know", name)
	}
	s, err := str(version, "version")
	if err != nil {
		return err
	}
	pinned, ok := strings.CutPrefix(s, "==")
	pinned = strings.TrimSpace(pinned)
	if !ok || pinned == "" || strings.HasPrefix(pinned, "=") {
		return core.LineError(version.Line, "the version %s is no ==X, the layout the plugin knows", core.Quote(s))
	}
	return rd.add(found{text: pinned, line: version.Line})
}
