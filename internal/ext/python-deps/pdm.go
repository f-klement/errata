package pythondeps

import (
	"regexp"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core"
)

// pdmLayout is the lock_version a pdm.lock is written in, major.minor or
// major.minor.micro.
var pdmLayout = regexp.MustCompile(`^([0-9]+)\.([0-9]+)(?:\.[0-9]+)?$`)

// The layouts of pdm.lock the kind reads: lock_version 4.0 to 4.6, which
// PDM 2.30's PDMLock.compatibility reads, since it refuses another major
// version and a minor one past its own, 4.6.0.
const (
	pdmMajor    = 4
	pdmMaxMinor = 6
)

// readPDMLock reads the version a pdm.lock resolved for the package: each
// [[package]] table whose name names it, in a lock_version the kind knows.
func readPDMLock(rd *reading, data []byte) error {
	t, err := rd.tomlTree(data)
	if err != nil {
		return err
	}
	if err := pdmLockVersion(t); err != nil {
		return err
	}
	pkgs, err := listOf(t, "package")
	if err != nil {
		return err
	}
	for _, p := range pkgs {
		if err := pdmPackage(rd, p); err != nil {
			return err
		}
	}
	return nil
}

// pdmPackage adds the version of the [[package]] table p when its name
// names the package.
func pdmPackage(rd *reading, p *core.Node) error {
	if p.Shape != core.Mapping {
		return core.LineError(p.Line, "an item of package is %s, not a table, a layout the plugin does not know", shapeOf(p))
	}
	n := p.Member("name")
	if n == nil {
		return core.LineError(p.Line, "a package table names no name, a layout the plugin does not know")
	}
	name, err := str(n, "name")
	if err != nil || !rd.s.is(name) {
		return err
	}
	v := p.Member("version")
	if v == nil {
		return core.LineError(p.Line, "the package's table names no version, a layout the plugin does not know")
	}
	version, err := str(v, "version")
	if err != nil {
		return err
	}
	return rd.add(found{text: version, line: v.Line})
}

// pdmLockVersion refuses a lock whose metadata.lock_version is not one the
// kind reads.
func pdmLockVersion(t *core.Node) error {
	n := t.Member("metadata", "lock_version")
	if n == nil {
		return core.LineError(1, "the lock has no metadata.lock_version, so its layout is none the plugin knows; it reads %d.0 to %d.%d", pdmMajor, pdmMajor, pdmMaxMinor)
	}
	m := pdmLayout.FindStringSubmatch(n.Text)
	if n.Type == core.TypeString && m != nil {
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		if major == pdmMajor && minor <= pdmMaxMinor {
			return nil
		}
	}
	return core.LineError(n.Line, "metadata.lock_version is %s, a layout the plugin does not know; it reads %d.0 to %d.%d", core.Quote(n.Text), pdmMajor, pdmMajor, pdmMaxMinor)
}
