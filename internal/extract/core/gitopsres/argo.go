package gitopsres

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// appFields are the fields of an Argo CD Application whose spec is at the
// dotted path at: spec in an Application, spec.template.spec in an
// ApplicationSet's template. The sources are each item of spec.sources, or
// spec.source when spec.sources holds none (sources), a chart's version
// is the targetRevision of a source that names a chart, and a value file
// is placed in a repository as Argo CD resolves it (valueFiles).
func appFields(at string) map[string]reader {
	return map[string]reader{
		Source:      sourceKey(at, "repoURL"),
		Revision:    sourceKey(at, "targetRevision"),
		Chart:       sourceKey(at, "chart"),
		Version:     chartVersions(at),
		Path:        sourceKey(at, "path"),
		Destination: destination(at + ".destination"),
		Namespace:   scalars(at + ".destination.namespace"),
		SyncOptions: items(at + ".syncPolicy.syncOptions"),
		ValueFiles:  valueFiles(at),
	}
}

// application is where an Application writes its spec.
const application = appSpec

// destination reads the server and the name of the destination at the
// dotted path at. Argo CD refuses a destination that writes both, not
// empty (GetDestinationServer in util/argo/argo.go, v3.6.3), so errata
// refuses it too when each is set for certain (written): named, or text
// that keeps a character outside its tags whatever they render to. A
// placeholder or a template's tag alone may come out empty, and is read.
func destination(at string) reader {
	read := scalars(at+".server", at+".name")
	return func(obj *core.Node) ([]Hit, error) {
		hits, err := read(obj)
		gt := goTemplate(obj)
		if err != nil || len(hits) < 2 || !written(hits[0], gt) || !written(hits[1], gt) {
			return hits, err
		}
		return nil, core.LineError(hits[1].Node.Line, "%s and %s are both set, and Argo CD refuses a destination that names both a server and a name", hits[0].At, hits[1].At)
	}
}

// written reports whether h is set for certain as the object writes it:
// it is named, or its text keeps a character outside its tags in the
// syntax goTemplate chooses (textAround). A scalar the file only computes,
// such as one under a tag errata does not know, may come out empty.
func written(h Hit, goTemplate bool) bool {
	return named(h) || !h.Node.NotLiteral && textAround(h.Node.Text, goTemplate)
}

// named reports whether h names a destination for certain: its text is
// not empty and nothing computes it, neither a template nor the program
// that loads the file.
func named(h Hit) bool { return filled(h.Node) && !strings.Contains(h.Node.Text, "{{") }

// filled reports whether the string v is set for certain once Argo CD has
// it: not empty, and computed neither by Flux, which may substitute an
// empty text for its ${name}, nor by the program that loads the file. A
// {{ in it stays: the controller renders a template once, so a list
// element's string is never rendered again.
func filled(v *core.Node) bool {
	return v.Text != "" && !v.NotLiteral && !FluxVariable(v.Text)
}

// appSetFields are the fields of an ApplicationSet: its template's but
// value_files, each filled from the list generators (generators.expand),
// with a git generator's repoURL a source and its revision a revision
// after them.
// Those are not filled: Argo CD puts one generator's parameters into
// another only inside a matrix (InterpolateGenerator).
func appSetFields() map[string]reader {
	fields := appFields(appSetTemplate)
	// Each list element may fill a template's value file, its source's
	// path and its repoURL apart, which errata does not place yet: the
	// field is refused at load rather than read from the template alone.
	delete(fields, ValueFiles)
	for f, r := range fields {
		fields[f] = expanded(r)
	}
	fields[Destination] = renderedDestination(appSetTemplate + ".destination")
	fields[Source] = withGit(fields[Source], "repoURL")
	fields[Revision] = withGit(fields[Revision], "revision")
	return fields
}

// renderedDestination reads the destination at the dotted path at of an
// ApplicationSet's template, filled from the list elements, and refuses
// it when a list element renders an Application whose server and name are
// both set for certain (set), which Argo CD refuses as it refuses such a
// template (destination). An element that leaves either side possibly
// empty, and the Applications other generators render, are read as
// before.
func renderedDestination(at string) reader {
	read := expanded(destination(at))
	return func(obj *core.Node) ([]Hit, error) {
		hits, err := read(obj)
		if err != nil {
			return nil, err
		}
		g, _ := generatorsOf(obj) // read already refused its error
		server, name := member(obj, at+".server"), member(obj, at+".name")
		for _, e := range g.elements {
			if g.set(server, e) && g.set(name, e) {
				return nil, core.LineError(e.node.Line, "%s fills %s.server and %s.name both, and Argo CD refuses a destination that names both a server and a name", e.at, at, at)
			}
		}
		return hits, nil
	}
}

// set reports whether the template's scalar n is set for certain in the
// Application the element e renders, as Argo CD v3.6.3 renders it
// (applicationset/utils/utils.go): not empty, and computed by nothing but
// the controller. A scalar with no {{ is set when it is named. One with
// {{ is set when it keeps text outside its tags (textAround); when e is
// null or empty, since RenderTemplateParams then returns the template
// unrendered; and when its tags are placeholders alone and one of them
// renders set (renders). It is not set when n is not there or null, when
// the file only computes n or e, and when errata cannot say.
func (g generators) set(n *core.Node, e element) bool {
	switch {
	case !present(n) || n.NotLiteral:
		return false
	case !strings.Contains(n.Text, "{{"):
		return named(Hit{Node: n})
	case textAround(n.Text, g.goTemplate):
		return true
	case e.node.NotLiteral:
		return false
	case len(e.node.Keys) == 0:
		return true
	}
	return g.renders(n.Text, e.node)
}

// renders reports whether text, placeholders and blanks between them,
// renders set for certain from the element e: each tag is a placeholder
// (param), and one of them e does not fill with a string, since
// fasttemplate writes the tag back for a key the element lacks and
// text/template prints <no value>, a number or a boolean, or fails; or e
// fills one with a string that is set (filled). A {{ with no }} after it
// fails the render, and is not set.
func (g generators) renders(text string, e *core.Node) bool {
	if strings.Contains(anyTag.ReplaceAllString(text, ""), "{{") {
		return false
	}
	set := false
	for _, t := range anyTag.FindAllString(text, -1) {
		v, ok := g.param(t, e)
		if !ok {
			return false
		}
		set = set || v == nil || filled(v)
	}
	return set
}

// param is the string the list element e gives the tag t, nil when it
// gives none, and whether t is one placeholder whole in g's syntax. Without
// goTemplate a placeholder {{values.k}} is the key k of the element's
// values (ListGenerator.GenerateParams, which writes the parameter
// values.k); errata cannot say when the element writes values.k as a key
// of its own too, since the generator then gives one of the two at random.
func (g generators) param(t string, e *core.Node) (*core.Node, bool) {
	if key, ok := placeholder(t, g.goTemplate); ok {
		return elementValue(e, key), true
	}
	m := fastValues.FindStringSubmatch(t)
	if g.goTemplate || m == nil || e.Field["values."+m[1]] != nil {
		return nil, false
	}
	values := e.Field["values"]
	if values == nil {
		return nil, true
	}
	return elementValue(values, m[1]), true
}

// anyTag is a template's tag, from a {{ to the first }} after it, as
// fasttemplate cuts a text into tags.
var anyTag = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

// textAround reports whether text holds a tag and keeps a character
// outside its tags, whatever the tags render to. fasttemplate keeps every
// character outside its tags, a blank too, which Argo CD's != "" counts.
// text/template does too around a field of the parameters (goTag) and a
// comment (goComment), whose marks trim only blanks, but its other
// actions, such as {{ if }}, may drop the text between them, so under
// goTemplate every tag must be one of those two, and a blank does not
// count. Neither does one beside a tag that writes a mark, as Helm, which
// is text/template, trims it in a chart's template. A {{ with no }} after
// it fails either engine's parse, and is not text kept.
func textAround(text string, goTemplate bool) bool {
	tags := anyTag.FindAllString(text, -1)
	outside := anyTag.ReplaceAllString(text, "")
	if len(tags) == 0 || strings.Contains(outside, "{{") {
		return false
	}
	for _, t := range tags {
		if goTemplate && !goField(t) {
			return false
		}
	}
	if goTemplate || slices.ContainsFunc(tags, trimMarked) {
		outside = strings.Trim(outside, " \t\r\n")
	}
	return outside != ""
}

// goField reports whether the tag t keeps the text around it under
// goTemplate: a field of the parameters (goTag) or a comment (goComment).
func goField(t string) bool { return goTag.MatchString(t) || goComment.MatchString(t) }

// trimMarked reports whether the tag t writes a mark that trims the blanks
// beside it in text/template: {{- or -}}.
func trimMarked(t string) bool { return strings.HasPrefix(t, "{{-") || strings.HasSuffix(t, "-}}") }

// source is one source of an Application: its mapping and its place.
type source struct {
	node *core.Node
	at   string
}

// sources are the sources Argo CD syncs the Application whose spec is at
// at in obj from, as ApplicationSpec.GetSources gives them: each item of
// spec.sources when it holds one (HasMultipleSources), and spec.source
// otherwise, which Argo CD then passes over. A source that is not a
// mapping is an error. hydrator is a spec.sourceHydrator, whose sync
// source Argo CD takes in place of both; errata does not read it, and
// gives no source with it.
func sources(obj *core.Node, at string) (srcs []source, hydrator *core.Node, err error) {
	spec := member(obj, at)
	if h := member(spec, "sourceHydrator"); h != nil && !null(h) {
		return nil, h, nil
	}
	l, where, err := sequence(spec, at, "sources")
	if err != nil {
		return nil, nil, err
	}
	if l != nil && len(l.Items) > 0 {
		for i, s := range l.Items {
			srcs = append(srcs, source{s, fmt.Sprintf("%s[%d]", where, i)})
		}
	} else if s := member(spec, "source"); s != nil && !null(s) {
		srcs = append(srcs, source{s, at + ".source"})
	}
	return srcs, nil, mappings(srcs)
}

// mappings refuses a source that is not a mapping.
func mappings(srcs []source) error {
	for _, s := range srcs {
		if s.node.Shape != core.Mapping {
			return core.LineError(s.node.Line, "%s is not a mapping", s.at)
		}
	}
	return nil
}

// sourceKey reads the scalar at key of each source. An Application synced
// from a source hydrator is an error: the source, its revision and its
// path are its syncSource's, which errata does not read.
func sourceKey(at, key string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		srcs, hydrator, err := sources(obj, at)
		switch {
		case err != nil:
			return nil, err
		case hydrator != nil:
			return nil, core.LineError(hydrator.Line, "%s.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read", at)
		}
		var out []Hit
		for _, s := range srcs {
			if out, err = s.key(out, key); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
}

// key adds to out the scalar at key of s, a targetRevision marked by how
// Argo CD resolves it (s.revision).
func (s source) key(out []Hit, key string) ([]Hit, error) {
	n := len(out)
	out, err := scalar(out, s.node, s.at, key)
	if err == nil && len(out) > n && key == "targetRevision" {
		out[n] = s.revision(out[n])
	}
	return out, err
}

// revision is h, the targetRevision of s, marked by how Argo CD resolves
// it. Of a source that names a chart it is the chart's version, a
// constraint; of any other it is a git or OCI revision (Hit.Tagged). A
// tagPrefix that is not empty, which Argo CD puts before the version it
// resolves (versions.MaxVersion), makes it not literal.
func (s source) revision(h Hit) Hit {
	h.Constraint = text(s.node, "chart") != ""
	h.Tagged = !h.Constraint
	h.NotLiteral = tagPrefixed(s.node)
	return h
}

// tagPrefixed reports whether the source src writes a tagPrefix other
// than "".
func tagPrefixed(src *core.Node) bool {
	p := member(src, "tagPrefix")
	return p != nil && !null(p) && (p.Shape != core.Scalar || p.Text != "")
}

// chartVersions reads the targetRevision of each source that names a
// chart, the version of a chart from a Helm repository.
func chartVersions(at string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		cs, err := argoCharts(obj, at)
		if err != nil {
			return nil, err
		}
		var out []Hit
		for _, c := range cs {
			out = append(out, c.Versions...)
		}
		return out, nil
	}
}

// withGit is r with the scalar at key of each git generator of an
// ApplicationSet after its values.
func withGit(r reader, key string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		out, err := r(obj)
		if err != nil {
			return nil, err
		}
		l, where, err := sequence(obj, "", "spec.generators")
		if l == nil || err != nil {
			return out, err
		}
		for i, gen := range l.Items {
			n := len(out)
			if out, err = scalar(out, gen, fmt.Sprintf("%s[%d]", where, i), "git."+key); err != nil {
				return nil, err
			}
			for j := n; j < len(out); j++ {
				out[j].Tagged = key == "revision"
			}
		}
		return out, nil
	}
}

// expanded is r with each value filled from the ApplicationSet's list
// generators.
func expanded(r reader) reader {
	return func(obj *core.Node) ([]Hit, error) {
		hits, err := r(obj)
		if err != nil {
			return nil, err
		}
		g, err := generatorsOf(obj)
		if err != nil {
			return nil, err
		}
		return g.expand(hits), nil
	}
}

// generators is what an ApplicationSet's generators give its template:
// the elements of its list generators, whether it fills the template with
// Go's text/template (goTemplate) or fasttemplate, whether any other
// generator gives parameters too, and whether a templatePatch or a
// generator's own template may override what the template writes.
type generators struct {
	goTemplate bool
	elements   []element
	other      bool
	patched    bool
}

// element is one element of a list generator: its mapping and its place.
type element struct {
	node *core.Node
	at   string
}

// generatorsOf reads the generators of the ApplicationSet obj. A list
// generator's elements are read; its elementsYaml, a selector, a matrix,
// a merge or any other generator gives parameters errata does not know.
// A spec.templatePatch, which the controller applies to each Application
// it renders (renderTemplatePatch), and a template in a generator, which
// it merges the ApplicationSet's template into (mergeGeneratorTemplate),
// both override the template, and errata reads neither.
func generatorsOf(obj *core.Node) (generators, error) {
	g := generators{goTemplate: goTemplate(obj), patched: present(member(obj, "spec.templatePatch"))}
	l, where, err := sequence(obj, "", "spec.generators")
	if l == nil || err != nil {
		return g, err
	}
	g.patched = g.patched || holdsTemplate(l)
	for i, gen := range l.Items {
		elems := listElements(gen)
		if elems == nil {
			g.other = true
			continue
		}
		if err := g.add(elems, fmt.Sprintf("%s[%d].list.elements", where, i)); err != nil {
			return g, err
		}
	}
	return g, nil
}

// present reports whether n is there and not null.
func present(n *core.Node) bool { return n != nil && !null(n) }

// holdsTemplate reports whether n, or a node below it, is a mapping that
// writes a template. Below a list's elements that may be a parameter of
// that name, which errs toward not literal.
func holdsTemplate(n *core.Node) bool {
	if n.Shape == core.Mapping && present(n.Field["template"]) {
		return true
	}
	for _, c := range n.Items {
		if holdsTemplate(c) {
			return true
		}
	}
	for _, c := range n.Field {
		if holdsTemplate(c) {
			return true
		}
	}
	return false
}

// goTemplate reports whether the ApplicationSet obj fills its template
// with Go's text/template: spec.goTemplate is the boolean true.
func goTemplate(obj *core.Node) bool {
	gt := member(obj, "spec.goTemplate")
	return gt != nil && gt.Shape == core.Scalar && gt.Type == core.TypeBool && gt.Text == "true"
}

// add appends each element of the list elems to g's elements, the place
// of the list being at, refusing an empty one the file only computes
// (computedEmpty). ListGenerator.GenerateParams reads an element as
// a JSON object, so one that is a scalar or a list fails the generator,
// and a null is an element with no parameters. Without goTemplate it
// fails on a parameter that is not a string as well (fastParams).
func (g *generators) add(elems *core.Node, at string) error {
	if err := computedEmpty(elems, at); err != nil {
		return err
	}
	for j, e := range elems.Items {
		where := fmt.Sprintf("%s[%d]", at, j)
		if e.Shape != core.Mapping && !null(e) {
			return core.LineError(e.Line, "%s is no mapping, which Argo CD's list generator refuses", where)
		}
		if !g.goTemplate {
			if err := fastParams(e, where); err != nil {
				return err
			}
		}
		g.elements = append(g.elements, element{e, where})
	}
	return nil
}

// fastParams refuses an element e, at at, of a list generator without
// goTemplate that ListGenerator.GenerateParams fails on: a parameter that
// is not a string, or, under the key values, one that is not a mapping of
// strings. A YAML 1.20 is a number there, which the generator refuses.
func fastParams(e *core.Node, at string) error {
	for _, k := range e.Keys {
		v := e.Field[k]
		var err error
		switch {
		case k != "values":
			err = stringParam(v, at+"."+k)
		case v.Shape == core.Mapping:
			err = stringParams(v, at+".values")
		default:
			err = core.LineError(v.Line, "%s.values is no mapping, which Argo CD's list generator refuses without goTemplate", at)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// stringParams refuses a value of the mapping m, at at, that is not a
// string.
func stringParams(m *core.Node, at string) error {
	for _, k := range m.Keys {
		if err := stringParam(m.Field[k], at+"."+k); err != nil {
			return err
		}
	}
	return nil
}

// stringParam refuses v, at at, unless it is a string.
func stringParam(v *core.Node, at string) error {
	if v.Shape == core.Scalar && v.Type == core.TypeString {
		return nil
	}
	return core.LineError(v.Line, "%s is not a string, which Argo CD's list generator refuses without goTemplate", at)
}

// listElements is the list of elements of gen when gen is a list generator
// and nothing else: no selector beside it and no elementsYaml in it, which
// a template computes. Any other generator has none.
func listElements(gen *core.Node) *core.Node {
	elems := member(gen, "list.elements")
	if len(gen.Keys) != 1 || elems == nil || elems.Shape != core.Sequence || member(gen, "list.elementsYaml") != nil {
		return nil
	}
	return elems
}

// expand is hits with each filled from the list elements (fill), each
// not literal when a templatePatch or a generator's template may override
// it.
func (g generators) expand(hits []Hit) []Hit {
	var out []Hit
	for _, h := range hits {
		out = append(out, g.fill(h)...)
	}
	for i := range out {
		out[i].NotLiteral = out[i].NotLiteral || g.patched
	}
	return out
}

// fill is the values h makes in the Applications the generators give. A
// value with no {{ is itself. A value that is one placeholder whole, such
// as {{version}}, or {{ .version }} under goTemplate, is the scalar each
// list element writes under that key, at the element's line. The value
// itself, not literal, is kept as well when an element lacks the key, when
// another generator fills it too, or when no element is there to fill it;
// and it alone, not literal, is the value when it holds anything else
// between braces, which errata does not compute.
func (g generators) fill(h Hit) []Hit {
	if !strings.Contains(h.Node.Text, "{{") {
		return []Hit{h}
	}
	key, ok := placeholder(h.Node.Text, g.goTemplate)
	if !ok {
		h.NotLiteral = true
		return []Hit{h}
	}
	open := g.other || len(g.elements) == 0
	var out []Hit
	for _, e := range g.elements {
		v := elementValue(e.node, key)
		if v == nil {
			open = true
			continue
		}
		filled := h
		filled.Node, filled.At = v, e.at+"."+key
		out = append(out, filled)
	}
	if open {
		h.NotLiteral = true
		out = append(out, h)
	}
	return out
}

// elementValue is the string a list element writes under key, nil when it
// writes none or anything else. Under goTemplate the controller passes the
// element's JSON whole to text/template, which prints a number as Go
// prints a float64, 1.2 for a YAML 1.20, and a mapping, a list or a null
// as no field is written; without it, fastParams refused them already.
func elementValue(e *core.Node, key string) *core.Node {
	v := e.Field[key]
	if v == nil || v.Shape != core.Scalar || v.Type != core.TypeString {
		return nil
	}
	return v
}

// fastTag is a fasttemplate placeholder whole, which Argo CD trims of
// blanks before it looks the key up, and fastValues one of a key of the
// element's values; goTag is a text/template field of the parameters
// whole, with or without the marks that trim blanks, and goComment a
// comment, which renders nothing.
var (
	fastTag    = regexp.MustCompile(`^\{\{\s*([A-Za-z0-9_-]+)\s*\}\}$`)
	fastValues = regexp.MustCompile(`^\{\{\s*values\.([A-Za-z0-9_-]+)\s*\}\}$`)
	goTag      = regexp.MustCompile(`^\{\{(?:-\s+|\s*)\.([A-Za-z_][A-Za-z0-9_]*)(?:\s+-|\s*)\}\}$`)
	goComment  = regexp.MustCompile(`^\{\{(?:-\s+)?/\*(?:[^*]|\*+[^*/])*\*+/(?:\s+-)?\}\}$`)
)

// placeholder is the key text names when it is one placeholder whole, in
// the syntax goTemplate chooses.
func placeholder(text string, goTemplate bool) (string, bool) {
	tag := fastTag
	if goTemplate {
		tag = goTag
	}
	m := tag.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// argoCharts are the charts the sources of the Application whose spec is
// at at in obj name, each with its targetRevision. A source hydrator's
// sync source names none (SourceHydrator.GetSyncSource).
func argoCharts(obj *core.Node, at string) ([]ChartRef, error) {
	srcs, _, err := sources(obj, at)
	if err != nil {
		return nil, err
	}
	var out []ChartRef
	for _, s := range srcs {
		c, err := chartOf(s.node, s.at, "chart", "targetRevision")
		if err != nil {
			return nil, err
		}
		out = append(out, c...)
	}
	return out, nil
}

// appSetCharts are the charts of an ApplicationSet's template, each
// version filled from the list generators.
func appSetCharts(obj *core.Node) ([]ChartRef, error) {
	cs, err := argoCharts(obj, appSetTemplate)
	if err != nil {
		return nil, err
	}
	g, err := generatorsOf(obj)
	if err != nil {
		return nil, err
	}
	for i := range cs {
		cs[i].Versions = g.expand(cs[i].Versions)
	}
	return cs, nil
}
