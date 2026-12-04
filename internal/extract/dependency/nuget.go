package dependency

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// nugetItems are the items of an MSBuild file that give a package a range:
// a reference, a central version, and a reference of every project.
var nugetItems = []string{"PackageReference", "PackageVersion", "GlobalPackageReference"}

// readMSBuild reads the range each package item of a project,
// Directory.Packages.props, Directory.Build.props or Directory.Build.targets
// gives the package: its Version and VersionOverride, as an attribute or
// an element, with the item type as the part of the file. The file is read
// alone, as written, and not evaluated: a range under a Condition, one an
// Update sets on items another file may add, and one that reads a
// property, an item or an escape are not literal. The msbuild plugin
// evaluates a project with its imports.
func readMSBuild(rd *reading, data []byte) error {
	return walkXML(data, func(e *xmlElem) error {
		if e.free {
			return nil
		}
		if err := miscased(e); err != nil {
			return err
		}
		if !strings.EqualFold(e.parent, "ItemGroup") || !slicesContainsFold(nugetItems, e.name) {
			return nil
		}
		return msbuildItem(rd, e)
	})
}

// itemOps are the attributes of an item the reader reads, and the
// Condition every element may have, in the case MSBuild requires them.
var itemOps = []string{"Condition", "Include", "Update", "Remove", "Exclude"}

// miscased refuses an element that writes Condition in another case, or
// an item that so writes one of itemOps: MSBuild refuses the project
// (MSB4066, and MSB4232 for an item), so it has no range. Every name the
// reader then matches in any case is therefore in MSBuild's own case.
func miscased(e *xmlElem) error {
	known := itemOps[:1]
	if e.parent == "ItemGroup" {
		known = itemOps
	}
	for _, a := range e.attrs {
		for _, k := range known {
			if a.name != k && strings.EqualFold(a.name, k) {
				return core.LineError(a.line, "<%s> writes the attribute %s, which MSBuild knows only as %s and refuses in another case", core.Clip(e.name), core.Clip(a.name), k)
			}
		}
	}
	return nil
}

// msbuildItem adds the ranges the item e gives, when it names the package.
func msbuildItem(rd *reading, e *xmlElem) error {
	name, update := e.attr("Include"), false
	if name == nil {
		name, update = e.attr("Update"), true
	}
	if name == nil || !rd.is(strings.TrimSpace(name.value)) {
		return nil
	}
	for _, m := range e.metadata("Version", "VersionOverride") {
		if err := rd.add(msbuildRange(e, m, update)); err != nil {
			return err
		}
	}
	return nil
}

// msbuildRange is the range the metadata m of the item e gives: rewritten
// as errata writes ranges when it is literal, and as written when an
// Update, a condition or more than text leaves it not literal.
func msbuildRange(e *xmlElem, m xmlAttr, update bool) found {
	f := found{text: m.value, section: e.name, role: Range, line: m.line}
	f.notLiteral = e.cond || update || !m.plain
	if !f.notLiteral {
		f.text, f.notLiteral = nugetRange(m.value)
	}
	if f.notLiteral {
		f.text = m.value
	}
	return f
}

// readPackagesConfig reads the version installed of the package in the
// packages.config of a project before PackageReference: each <package>
// under <packages> with its id and version.
func readPackagesConfig(rd *reading, data []byte) error {
	return walkXML(data, func(e *xmlElem) error {
		id, v := e.attr("id"), e.attr("version")
		if e.depth != 1 || e.name != "package" || id == nil || v == nil || !rd.is(id.value) {
			return nil
		}
		return rd.add(found{text: v.value, role: Resolved, line: v.line, notLiteral: !v.plain || !nugetVersion.MatchString(v.value)})
	})
}

// readPackagesLock reads a NuGet packages.lock.json: under dependencies,
// each target framework's packages and the version resolved for each,
// with the framework as the value's condition, since a project resolves
// a package once for each framework it builds for.
func readPackagesLock(rd *reading, data []byte) error {
	t, err := tree(rd, data, core.JSONFormat, rd.x.parsers.JSON, true)
	if err != nil {
		return err
	}
	deps := t.Member("dependencies")
	if deps == nil || deps.Shape != core.Mapping {
		return nil
	}
	for i, framework := range deps.Keys {
		if err := lockFramework(rd, framework, deps.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// lockFramework adds the version resolved for the package in n, the
// packages of one target framework.
func lockFramework(rd *reading, framework string, n *core.Node) error {
	if n.Shape != core.Mapping {
		return nil
	}
	for i, key := range n.Keys {
		v := n.Vals[i].Member("resolved")
		if !rd.is(key) || v == nil {
			continue
		}
		s, err := text(v, "resolved")
		if err != nil {
			return err
		}
		if err := rd.add(found{text: s, role: Resolved, line: v.Line, condition: framework, notLiteral: !nugetVersion.MatchString(s)}); err != nil {
			return err
		}
	}
	return nil
}

// nugetVersion is a version as NuGet writes one: up to four numbers, a
// pre-release after - and build metadata after +.
var nugetVersion = regexp.MustCompile(`^\d+(\.\d+){0,3}(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// nugetRange is the range NuGet reads in r, written as errata's ranges
// are, and whether it is not literal. A bare version is that version or
// any above it, >=1.2.3; [1.2.3] is exactly it, ==1.2.3; and an interval
// such as [1.0,2.0) is its bounds, >=1.0 <2.0. A floating version, such as
// 1.* or 1.0.0-*, is whichever matching version a feed holds when NuGet
// restores, and anything NuGet does not read as a range is left as
// written; both are not literal.
func nugetRange(r string) (string, bool) {
	t := strings.TrimSpace(r)
	if nugetVersion.MatchString(t) {
		return ">=" + t, false
	}
	if !bracketed(t) {
		return r, true
	}
	lo, hi, interval := strings.Cut(t[1:len(t)-1], ",")
	lo, hi = strings.TrimSpace(lo), strings.TrimSpace(hi)
	switch {
	case interval:
		return nugetInterval(t[0], lo, hi, t[len(t)-1])
	case t[0] == '[' && t[len(t)-1] == ']' && nugetVersion.MatchString(lo):
		return "==" + lo, false
	}
	return r, true
}

// bracketed reports whether t is written between brackets, as a NuGet
// range is: [ or ( first, and ] or ) last.
func bracketed(t string) bool {
	return len(t) > 1 && strings.IndexByte("[(", t[0]) >= 0 && strings.IndexByte("])", t[len(t)-1]) >= 0
}

// nugetInterval is the interval with the bounds lo and hi, either of
// which may be left out, between the brackets open and end.
func nugetInterval(open byte, lo, hi string, end byte) (string, bool) {
	var parts []string
	for _, b := range []struct {
		v, inclusive, exclusive string
		closed                  bool
	}{{lo, ">=", ">", open == '['}, {hi, "<=", "<", end == ']'}} {
		switch {
		case b.v == "":
		case !nugetVersion.MatchString(b.v):
			return "", true
		case b.closed:
			parts = append(parts, b.inclusive+b.v)
		default:
			parts = append(parts, b.exclusive+b.v)
		}
	}
	return strings.Join(parts, " "), len(parts) == 0
}

// slicesContainsFold reports whether list holds name in any ASCII case, as
// MSBuild compares item types.
func slicesContainsFold(list []string, name string) bool {
	for _, s := range list {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

// xmlElem is an element of an MSBuild file or a packages.config: its name,
// its parent's, its line, its depth below the root, 0 for the root, its
// attributes, whether it or an element around it has a Condition or is a
// When, an Otherwise or a Target, whether it is free XML MSBuild does not
// parse, whether it is an item and whether it is an item's metadata, and
// the elements and text inside it, which walkXML fills in before it hands
// the element over.
type xmlElem struct {
	name   string
	parent string
	line   int
	depth  int
	attrs  []xmlAttr
	cond   bool
	free   bool
	item   bool
	meta   bool
	kids   []xmlAttr // each child element as its name, text and line
	text   *xmlAttr
	parts  int
}

// xmlAttr is a named text at a line: an attribute's value or a child
// element's text, plain when it is one run of text without a tab or a line
// end, as MSBuild reads a value literally.
type xmlAttr struct {
	name, value string
	line        int
	plain       bool
}

// attr is e's attribute name, in any case, nil when it has none.
func (e *xmlElem) attr(name string) *xmlAttr {
	for i := range e.attrs {
		if strings.EqualFold(e.attrs[i].name, name) {
			return &e.attrs[i]
		}
	}
	return nil
}

// metadata are e's attributes and child elements of the names, in order,
// as MSBuild reads an item's metadata.
func (e *xmlElem) metadata(names ...string) []xmlAttr {
	var out []xmlAttr
	for _, list := range [][]xmlAttr{e.attrs, e.kids} {
		for _, a := range list {
			if slicesContainsFold(names, a.name) {
				out = append(out, a)
			}
		}
	}
	return out
}

// walkXML reads data as XML in UTF-8 and calls visit with each element
// once it ends, its child elements and its text read. It refuses a DOCTYPE,
// which may declare entities, and an encoding other than UTF-8.
func walkXML(data []byte, visit func(*xmlElem) error) error {
	data = core.DropBOM(data)
	w := &xmlWalk{data: data, visit: visit}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(label string, _ io.Reader) (io.Reader, error) {
		return nil, fmt.Errorf("the file declares the encoding %s, and errata reads MSBuild files in UTF-8 only", core.Clip(label))
	}
	for {
		off := int(d.InputOffset())
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return w.finish()
		}
		if err != nil {
			return core.LineError(core.LineOf(data, int(d.InputOffset())), "%s", core.ClipError(err))
		}
		if err := w.token(tok, off, int(d.InputOffset())); err != nil {
			return err
		}
	}
}

// xmlWalk is walkXML's state: the elements open.
type xmlWalk struct {
	data   []byte
	visit  func(*xmlElem) error
	open   []*xmlElem
	rooted bool
}

// token reads one token, which the file holds from off to end.
func (w *xmlWalk) token(tok xml.Token, off, end int) error {
	switch t := tok.(type) {
	case xml.StartElement:
		w.start(t, off, end)
	case xml.EndElement:
		return w.end()
	case xml.CharData:
		w.chars(t, off)
	case xml.Directive:
		return core.LineError(core.LineOf(w.data, off), "a <!%s>, whose DTD errata does not read", core.Clip(string(t)))
	default:
		w.other()
	}
	return nil
}

// start opens an element.
func (w *xmlWalk) start(t xml.StartElement, off, end int) {
	w.other()
	e := &xmlElem{name: t.Name.Local, line: core.LineOf(w.data, off), depth: len(w.open)}
	tag := w.data[off:end]
	for _, a := range t.Attr {
		if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
			continue
		}
		e.cond = e.cond || strings.EqualFold(a.Name.Local, "Condition")
		e.attrs = append(e.attrs, xmlAttr{name: a.Name.Local, value: a.Value, line: w.attrLine(tag, off, a.Name.Local), plain: !strings.ContainsAny(a.Value, "\t\r\n")})
	}
	if n := len(w.open); n > 0 {
		e.inherit(w.open[n-1])
	}
	w.rooted = true
	w.open = append(w.open, e)
}

// inherit takes into e what its parent p decides for it: p's name, a
// condition around it, whether e is an item or metadata, and whether it is
// free XML, which MSBuild does not parse.
func (e *xmlElem) inherit(p *xmlElem) {
	e.parent = p.name
	e.cond = e.cond || p.cond || slicesContainsFold(branches, p.name)
	e.item = slicesContainsFold(itemGroups, p.name)
	e.meta = p.item
	e.free = p.free || freeInside(p)
}

// itemGroups are the elements whose children are items or item
// definitions, whose own children are metadata.
var itemGroups = []string{"ItemGroup", "ItemDefinitionGroup"}

// freeInside reports whether what the element p holds is XML MSBuild does
// not parse: ProjectExtensions' children, in any case, since MSBuild refuses
// the project for the name in another case (MSB4067); a UsingTask's Task
// body; and the XML of a property's or metadata's value, which MSBuild
// reads as the value's text (MSBuild 18.9.15 gives the metadata
// "<ItemGroup><PackageReference ... /></ItemGroup>" and no such item).
func freeInside(p *xmlElem) bool {
	switch {
	case strings.EqualFold(p.name, "ProjectExtensions"), p.name == "Task" && p.parent == "UsingTask":
		return true
	}
	return p.meta || strings.EqualFold(p.parent, "PropertyGroup")
}

// branches are the elements whose contents MSBuild may or may not read:
// a Choose's branches and a Target, which runs when it is built.
var branches = []string{"When", "Otherwise", "Target"}

// attrLine is the line the value of the attribute name starts on, in tag,
// the start tag at off: the line of the byte after its opening quote. The
// scan passes over quoted values, so a name inside one is not read.
func (w *xmlWalk) attrLine(tag []byte, off int, name string) int {
	for i := 0; i < len(tag); i++ {
		if c := tag[i]; c == '"' || c == '\'' {
			if attrBefore(tag[:i], name) {
				return core.LineOf(w.data, off+i+1)
			}
			i += max(bytes.IndexByte(tag[i+1:], c)+1, 0)
		}
	}
	return core.LineOf(w.data, off)
}

// attrBefore reports whether head, a start tag up to a value's opening
// quote, ends in the attribute name and its =.
func attrBefore(head []byte, name string) bool {
	head, eq := bytes.CutSuffix(bytes.TrimRight(head, " \t\r\n"), []byte("="))
	head = bytes.TrimRight(head, " \t\r\n")
	return eq && bytes.HasSuffix(head, []byte(name)) && len(head) > len(name) && isSpace(head[len(head)-len(name)-1])
}

// isSpace reports whether c is white space as XML has it.
func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// chars adds text inside the open element.
func (w *xmlWalk) chars(t xml.CharData, off int) {
	if len(w.open) == 0 {
		return
	}
	e := w.open[len(w.open)-1]
	if e.parts++; e.parts == 1 {
		e.text = &xmlAttr{value: string(t), line: core.LineOf(w.data, off)}
	}
}

// other counts an element, a comment or an instruction inside the open
// element, which makes its text no value MSBuild reads literally.
func (w *xmlWalk) other() {
	if len(w.open) > 0 {
		w.open[len(w.open)-1].parts += 2
	}
}

// end closes the open element, hands it to visit, and adds it to its
// parent's children with its text.
func (w *xmlWalk) end() error {
	e := w.open[len(w.open)-1]
	w.open = w.open[:len(w.open)-1]
	if err := w.visit(e); err != nil {
		return err
	}
	if len(w.open) == 0 {
		return nil
	}
	kid := xmlAttr{name: e.name, line: e.line, plain: e.parts == 1 && !e.cond}
	if e.text != nil {
		kid.value, kid.line = e.text.value, e.text.line
		kid.plain = kid.plain && !strings.ContainsAny(kid.value, "\t\r\n")
	}
	parent := w.open[len(w.open)-1]
	parent.kids = append(parent.kids, kid)
	return nil
}

// finish refuses a file with no root element.
func (w *xmlWalk) finish() error {
	if !w.rooted {
		return core.LineError(1, "the file holds no root element")
	}
	return nil
}
