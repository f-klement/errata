package dependency

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// vcpkgVersions are the members of an override that name its version, one
// for each of vcpkg's version schemes; an override holds exactly one.
var vcpkgVersions = []string{"version", "version-semver", "version-date", "version-string"}

// vcpkgFields are the fields vcpkg reads in an entry of dependencies and
// in one of overrides; it refuses any other, but one that starts with a $,
// such as $comment.
var vcpkgFields = map[string][]string{
	"dependency": {"name", "features", "default-features", "host", "platform", "version>="},
	"override":   append([]string{"name", "port-version"}, vcpkgVersions...),
}

// readVcpkg reads the versions a vcpkg.json manifest states for the
// package: the minimum version>= of each entry of dependencies that names
// it, a range, and the version of each entry of overrides that names it,
// which vcpkg installs whatever the constraints say, written ==. A port
// version, the number vcpkg counts a port's own revisions by, follows the
// version after a #, as vcpkg writes it in version>=, and port version 0
// is left out, as vcpkg leaves it out. A dependency's
// platform expression, such as windows & !arm, is the value's condition.
// A dependency written as a bare name, and one with no version>=, states
// no version and gives nothing. vcpkg reads the file as JSON and refuses
// a byte order mark, and so does errata. builtin-baseline names a commit
// of the registry, not a version of the package, so it is read by the
// json kind, as vcpkg-configuration.json's baseline is.
func readVcpkg(rd *reading, data []byte) error {
	t, err := tree(rd, data, core.JSONFormat, rd.x.parsers.JSON, false)
	if err != nil {
		return err
	}
	if err := vcpkgRefuses(t); err != nil {
		return err
	}
	if err := eachItem(rd, t.Member("dependencies"), vcpkgDependency); err != nil {
		return err
	}
	return eachItem(rd, t.Member("overrides"), vcpkgOverride)
}

// vcpkgRoot are the fields vcpkg reads at the top of a manifest
// (ManifestDeserializer); it refuses any other, but one that starts with
// a $.
var vcpkgRoot = append([]string{"name", "port-version", "maintainers", "contacts", "summary", "description", "homepage", "documentation",
	"license", "dependencies", "features", "default-features", "supports", "overrides", "builtin-baseline", "vcpkg-configuration"}, vcpkgVersions...)

// vcpkgRefuses is why vcpkg refuses the manifest t, as measured with
// vcpkg format-manifest: a field at the top vcpkg does not read, as
// dependecies; an entry of dependencies or overrides with a field vcpkg
// does not read, a name that is not lower case letters, digits and
// hyphens, a platform expression vcpkg cannot parse, a default-features
// that is not a boolean; an override with no version or with two, a
// version-date that is no date and a version-semver that is no semantic
// version; and two overrides of one port.
func vcpkgRefuses(t *core.Node) error {
	if err := vcpkgRootRefused(t); err != nil {
		return err
	}
	for kind, list := range map[string]*core.Node{"dependency": t.Member("dependencies"), "override": t.Member("overrides")} {
		if list == nil || list.Shape != core.Sequence {
			continue
		}
		seen := map[string]bool{}
		for _, e := range list.Items {
			if err := vcpkgEntry(kind, e, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// vcpkgRootRefused is why vcpkg refuses the top of the manifest t: a
// field it does not read.
func vcpkgRootRefused(t *core.Node) error {
	if t.Shape != core.Mapping {
		return nil
	}
	for _, k := range t.Keys {
		if !strings.HasPrefix(k, "$") && !slices.Contains(vcpkgRoot, k) {
			return core.LineError(t.Field[k].LineOfKey(), "the manifest holds the field %s, which vcpkg refuses", strconv.Quote(k))
		}
	}
	return nil
}

// vcpkgEntry is why vcpkg refuses e, an entry of the kind dependency or
// override; seen holds the names of the overrides before it.
func vcpkgEntry(kind string, e *core.Node, seen map[string]bool) error {
	if e.Shape != core.Mapping {
		return nil
	}
	versions := 0
	for _, k := range e.Keys {
		switch {
		case strings.HasPrefix(k, "$"):
		case !slices.Contains(vcpkgFields[kind], k):
			return core.LineError(e.Field[k].LineOfKey(), "the %s holds the field %s, which vcpkg refuses", kind, strconv.Quote(k))
		case slices.Contains(vcpkgVersions, k):
			versions++
		}
	}
	if err := vcpkgValues(kind, e); err != nil {
		return err
	}
	if kind == "dependency" {
		return nil
	}
	return vcpkgOverrideRefused(e, versions, seen)
}

// vcpkgFormats are the forms vcpkg demands of the string fields of an
// entry it checks: a port name, a date version with its disambiguators, a
// semantic version (semver.org's own expression).
var vcpkgFormats = map[string]*regexp.Regexp{
	"name":           regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`),
	"version-date":   regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(\.(0|[1-9][0-9]*))*$`),
	"version-semver": regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-((0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)(\.(0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*))*))?(\+([0-9a-zA-Z-]+(\.[0-9a-zA-Z-]+)*))?$`),
}

// vcpkgValues is why vcpkg refuses a value of e, an entry of the kind
// dependency or override: a string of vcpkgFormats in another form, a
// platform expression it cannot parse, a default-features that is not a
// boolean. A field of another type is left to the readers, which refuse
// it as they read it.
func vcpkgValues(kind string, e *core.Node) error {
	for k, form := range vcpkgFormats {
		if v := e.Member(k); isString(v) && !form.MatchString(v.Text) {
			return core.LineError(v.Line, "the %s's %s is %s, which vcpkg refuses", kind, k, strconv.Quote(v.Text))
		}
	}
	if v := e.Member("default-features"); v != nil && (v.Shape != core.Scalar || v.Type != core.TypeBool) {
		return core.LineError(v.Line, "the dependency's default-features is %s, not a boolean, which vcpkg refuses", describe(v))
	}
	if v := e.Member("platform"); isString(v) && !vcpkgPlatform(v.Text) {
		return core.LineError(v.Line, "the dependency's platform %s is no platform expression errata reads as vcpkg does", strconv.Quote(v.Text))
	}
	return nil
}

// isString reports whether v is a string scalar.
func isString(v *core.Node) bool {
	return v != nil && v.Shape == core.Scalar && v.Type == core.TypeString
}

// vcpkgPlatform reports whether expr is a platform expression of the
// grammar vcpkg documents: identifiers of lower case letters and digits,
// ! before one, & or | between them, never both at one level, and
// parentheses. vcpkg refuses an empty one. The keywords and, or and not,
// and any other form, are left out, so a platform errata cannot read as
// vcpkg does refuses the manifest rather than give a condition.
func vcpkgPlatform(expr string) bool {
	p := platformParser{s: expr}
	return p.expr() && p.skip() == len(p.s)
}

// platformParser reads a platform expression from s at i.
type platformParser struct {
	s string
	i int
}

// skip moves past blanks and returns where p stands.
func (p *platformParser) skip() int {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
	return p.i
}

// expr reads operands joined by one operator, & or |.
func (p *platformParser) expr() bool {
	if !p.operand() {
		return false
	}
	var op byte
	for p.skip() < len(p.s) && (p.s[p.i] == '&' || p.s[p.i] == '|') {
		if op != 0 && p.s[p.i] != op {
			return false
		}
		op = p.s[p.i]
		p.i++
		if !p.operand() {
			return false
		}
	}
	return true
}

// operand reads an identifier or a parenthesised expression, after a ! or
// none.
func (p *platformParser) operand() bool {
	if p.skip() < len(p.s) && p.s[p.i] == '!' {
		p.i++
		p.skip()
	}
	if p.i < len(p.s) && p.s[p.i] == '(' {
		return p.group()
	}
	return p.identifier()
}

// group reads a parenthesised expression, p standing at its (.
func (p *platformParser) group() bool {
	p.i++
	if !p.expr() || p.skip() == len(p.s) || p.s[p.i] != ')' {
		return false
	}
	p.i++
	return true
}

// identifier reads a run of lower case letters and digits that is none
// of the keywords and, or and not.
func (p *platformParser) identifier() bool {
	start := p.i
	for p.i < len(p.s) && (p.s[p.i] >= 'a' && p.s[p.i] <= 'z' || p.s[p.i] >= '0' && p.s[p.i] <= '9') {
		p.i++
	}
	word := p.s[start:p.i]
	return word != "" && word != "and" && word != "or" && word != "not"
}

// vcpkgOverrideRefused is why vcpkg refuses e, an override that holds
// versions of its version fields; seen holds the names of the overrides
// before it.
func vcpkgOverrideRefused(e *core.Node, versions int, seen map[string]bool) error {
	if versions != 1 {
		return core.LineError(e.Line, "the override holds %d of version, version-semver, version-date and version-string, and vcpkg refuses any but one", versions)
	}
	if name := e.Member("name"); name != nil && name.Shape == core.Scalar {
		if seen[name.Text] {
			return core.LineError(name.Line, "a second override of %s, which vcpkg refuses", name.Text)
		}
		seen[name.Text] = true
	}
	return nil
}

// eachItem reads each item of n, when n is a list, with read.
func eachItem(rd *reading, n *core.Node, read func(*reading, *core.Node) error) error {
	if n == nil || n.Shape != core.Sequence {
		return nil
	}
	for _, it := range n.Items {
		if err := read(rd, it); err != nil {
			return err
		}
	}
	return nil
}

// vcpkgDependency adds the minimum version d, an entry of dependencies,
// states for the package, under its platform as the condition.
func vcpkgDependency(rd *reading, d *core.Node) error {
	if !vcpkgNames(rd, d) {
		return nil
	}
	v := d.Member("version>=")
	if v == nil {
		return nil
	}
	s, err := text(v, "version>= of the package")
	if err != nil {
		return err
	}
	f := found{text: ">=" + strings.TrimSuffix(s, "#0"), section: "dependencies", role: Range, line: v.Line}
	if p := d.Member("platform"); p != nil {
		if f.condition, err = text(p, "platform of the package"); err != nil {
			return err
		}
	}
	return rd.add(f)
}

// vcpkgOverride adds the version o, an entry of overrides, pins the
// package to, with its port-version after a # when it gives one.
func vcpkgOverride(rd *reading, o *core.Node) error {
	if !vcpkgNames(rd, o) {
		return nil
	}
	for _, key := range vcpkgVersions {
		v := o.Member(key)
		if v == nil {
			continue
		}
		s, err := text(v, key+" of the override")
		if err != nil {
			return err
		}
		if p := o.Member("port-version"); p != nil {
			n, err := vcpkgPortVersion(p)
			if err != nil {
				return err
			}
			if n != "0" {
				s += "#" + n
			}
		}
		return rd.add(found{text: "==" + s, section: "overrides", role: Range, line: v.Line})
	}
	return nil
}

// vcpkgNames reports whether d, an entry of dependencies or overrides, is
// a mapping whose name is the package.
func vcpkgNames(rd *reading, d *core.Node) bool {
	if d.Shape != core.Mapping {
		return false
	}
	name := d.Member("name")
	return name != nil && name.Shape == core.Scalar && name.Type == core.TypeString && rd.is(name.Text)
}

// vcpkgPortVersion is the text of p, an override's port-version, which
// vcpkg takes only as a whole number, 0 or more.
func vcpkgPortVersion(p *core.Node) (string, error) {
	if p.Shape == core.Scalar && p.Type == core.TypeNumber {
		if n, err := strconv.ParseUint(p.Text, 10, 31); err == nil {
			return strconv.FormatUint(n, 10), nil
		}
	}
	return "", core.LineError(p.Line, "port-version of the override is %s, not a whole number, which vcpkg refuses", describe(p))
}
