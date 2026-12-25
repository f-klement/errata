package pythondeps

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// pixiLocations are the keys of a pixi.toml dependency table that name
// where the package comes from rather than its version.
var pixiLocations = []string{"git", "path", "url"}

// readPixi reads the ranges a pixi.toml gives the package: under
// [dependencies] a conda match spec's version, a string or a table's
// version (matchspec.go), with a table's channel as its condition; under
// [pypi-dependencies] a PEP 440 specifier, which pixi hands uv as written.
// A table that names a git, path or url location is not literal, and so
// is a conda table that narrows the package past its version and channel,
// such as by build string.
func readPixi(rd *reading, data []byte) error {
	t, err := rd.tomlTree(data)
	if err != nil {
		return err
	}
	return eachEntry(rd, t, []string{"dependencies", "pypi-dependencies"}, func(v *core.Node, table string) error {
		if table == "dependencies" {
			return pixiConda(rd, v)
		}
		return pixiPyPI(rd, v)
	})
}

// pixiConda adds the range of v, the package's value under [dependencies].
func pixiConda(rd *reading, v *core.Node) error {
	if v.Shape != core.Mapping {
		s, err := str(v, "the package's spec")
		if err != nil {
			return err
		}
		return pixiMatchSpec(rd, s, "", v.Line)
	}
	return pixiCondaTable(rd, v)
}

// withChannel is f under the condition of channel, "" for none.
func withChannel(f found, channel string) found {
	if channel != "" {
		f.condition = "channel " + channel
	}
	return f
}

// pixiChannel is the channel the table v names, "" for none.
func pixiChannel(v *core.Node) (string, error) {
	if c := v.Member("channel"); c != nil {
		return str(c, "channel")
	}
	return "", nil
}

// pixiCondaTable adds the version of a table entry v of [dependencies]: a
// git, path or url entry's location, not literal; under its channel, any
// version for a table with none, the version not literal for a table that
// narrows it with another key, such as build, else the match spec.
func pixiCondaTable(rd *reading, v *core.Node) error {
	if done, err := location(rd, v, pixiLocations); done || err != nil {
		return err
	}
	channel, err := pixiChannel(v)
	if err != nil {
		return err
	}
	version := v.Member("version")
	if version == nil {
		return rd.add(withChannel(found{text: "*", line: v.Line, notLiteral: true}, channel))
	}
	s, err := str(version, "version")
	if err != nil {
		return err
	}
	if slices.ContainsFunc(v.Keys, func(k string) bool { return k != "version" && k != "channel" }) {
		// Another key, such as build, narrows the version.
		return rd.add(withChannel(found{text: cmp.Or(strings.TrimSpace(s), "*"), line: version.Line, notLiteral: true}, channel))
	}
	return pixiMatchSpec(rd, s, channel, version.Line)
}

// pixiMatchSpec adds the version s of a match spec, at line: "*" and an
// empty one are any version and not literal.
func pixiMatchSpec(rd *reading, s, channel string, line int) error {
	f, ok := condaFound(s, channel, line)
	if !ok || f.text == "*" {
		f = found{text: "*", line: line, notLiteral: true, condition: f.condition}
	}
	return rd.add(f)
}

// pixiPyPI adds the range of v, the package's value under
// [pypi-dependencies]: a specifier, a table's version, or a location.
func pixiPyPI(rd *reading, v *core.Node) error {
	if v.Shape == core.Mapping {
		if done, err := location(rd, v, pixiLocations); done || err != nil {
			return err
		}
		version := v.Member("version")
		if version == nil {
			return rd.add(found{text: "*", line: v.Line, notLiteral: true})
		}
		v = version
	}
	s, err := str(v, "the package's version")
	if err != nil {
		return err
	}
	return rd.add(pep440Found(s, v.Line))
}

// pep440Found is the PEP 440 specifier s at line: as written when it
// starts with an operator, not literal when it is "*", empty, an arbitrary
// equality ===, or starts with none, whose reading the kind cannot vouch
// for.
func pep440Found(s string, line int) found {
	t := strings.TrimSpace(s)
	if t == "" {
		t = "*"
	}
	return found{text: t, line: line, notLiteral: !pep440Operator.MatchString(t) || strings.HasPrefix(t, "===")}
}

// pixiLayouts are the versions of pixi.lock whose packages the kind reads:
// pixi writes 6 since 0.39 and 7 since 0.55, which list each package once
// under packages, a conda archive by its URL and a PyPI one by its name
// and version.
var pixiLayouts = []string{"6", "7"}

// readPixiLock reads the version a pixi.lock resolved for the package:
// each entry of packages that names it. A conda entry's name and version
// are its own keys, or else its archive's file name's, name-version-build,
// as rattler_lock derives them; a conda version is literal when it is a
// release of digits and dots, which conda and PEP 440 order alike. A PyPI
// entry's version is PEP 440's.
func readPixiLock(rd *reading, data []byte) error {
	t, err := rd.yamlTree(data)
	if err != nil {
		return err
	}
	if err := pixiLockVersion(t); err != nil {
		return err
	}
	pkgs, err := listOf(t, "packages")
	if err != nil {
		return err
	}
	for _, p := range pkgs {
		if err := pixiLocked(rd, p); err != nil {
			return err
		}
	}
	return nil
}

// pixiLockVersion refuses a lock whose version is not one the kind reads.
func pixiLockVersion(t *core.Node) error {
	v := t.Member("version")
	if v != nil && v.Shape == core.Scalar && v.Type == core.TypeNumber && slices.Contains(pixiLayouts, v.Text) {
		return nil
	}
	line, text := 1, "absent"
	if v != nil {
		line, text = v.Line, core.Quote(v.Text)
	}
	return core.LineError(line, "the lock's version is %s, a layout the plugin does not know; it reads versions %s", text, strings.Join(pixiLayouts, " and "))
}

// pixiLocked adds the version of the lock's entry p when it names the
// package.
func pixiLocked(rd *reading, p *core.Node) error {
	if p.Shape != core.Mapping {
		return core.LineError(p.Line, "an entry of packages is %s, not a mapping, a layout the plugin does not know", shapeOf(p))
	}
	if conda := p.Member("conda"); conda != nil {
		return pixiLockedConda(rd, p, conda)
	}
	if p.Member("pypi") != nil {
		return pixiLockedPyPI(rd, p)
	}
	return core.LineError(p.Line, "an entry of packages is neither conda nor pypi, a layout the plugin does not know")
}

// pixiLockedConda adds the version of the conda entry p, whose archive is
// at conda, when it names the package: its name and version keys, else
// its archive's.
func pixiLockedConda(rd *reading, p, conda *core.Node) error {
	loc, err := str(conda, "conda")
	if err != nil {
		return err
	}
	name, version, ok := archiveParts(loc)
	if n := p.Member("name"); n != nil {
		if name, err = str(n, "name"); err != nil {
			return err
		}
	}
	if !rd.s.is(name) {
		return nil
	}
	at := conda.Line
	if n := p.Member("version"); n != nil {
		if version, err = str(n, "version"); err != nil {
			return err
		}
		at, ok = n.Line, true
	}
	if !ok {
		return core.LineError(conda.Line, "the conda entry %s names no version, in its keys or its file name, a layout the plugin does not know", core.Quote(loc))
	}
	return rd.add(found{text: version, line: at, notLiteral: !condaRelease.MatchString(version)})
}

// pixiLockedPyPI adds the version of the PyPI entry p when it names the
// package, refusing a version that is no PEP 440 version, as rattler
// refuses the lock ("expected version to start with a number"): yes, 1:20,
// 1,2 and 1 2.
func pixiLockedPyPI(rd *reading, p *core.Node) error {
	n, v := p.Member("name"), p.Member("version")
	if n == nil || v == nil {
		return core.LineError(p.Line, "the PyPI entry names no name or no version, a layout the plugin does not know")
	}
	name, err := str(n, "name")
	if err != nil || !rd.s.is(name) {
		return err
	}
	version, err := str(v, "version")
	if err != nil {
		return err
	}
	if !pep440Version.MatchString(asciiLower(version)) {
		return core.LineError(v.Line, "the version %s is no PEP 440 version, which rattler refuses in a PyPI entry", core.Quote(version))
	}
	return rd.add(found{text: version, line: v.Line})
}

// archiveParts are the name and version of a conda archive's location,
// such as .../linux-64/numpy-1.26.4-py312h8753938_0.conda, read as
// rattler_lock reads them: its file name without .conda or .tar.bz2, cut at
// its last two dashes. ok is false for a location that names no archive.
func archiveParts(loc string) (name, version string, ok bool) {
	base := path.Base(loc)
	stem, conda := strings.CutSuffix(base, ".conda")
	if !conda {
		if stem, ok = strings.CutSuffix(base, ".tar.bz2"); !ok {
			return "", "", false
		}
	}
	build := strings.LastIndexByte(stem, '-')
	if build <= 0 {
		return "", "", false
	}
	at := strings.LastIndexByte(stem[:build], '-')
	if at <= 0 || at+1 == build {
		return "", "", false
	}
	return stem[:at], stem[at+1 : build], true
}
