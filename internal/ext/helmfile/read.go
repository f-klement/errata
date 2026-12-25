package helmfile

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/helmfilestate"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// found is a value the kind reads: its node and text, and whether that
// text is what Helmfile takes.
type found struct {
	it      item
	text    string
	literal bool
}

// wire is the value as an extract reply carries it.
func (f found) wire() wire.Value {
	text := f.text
	return wire.Value{Text: &text, File: f.it.src.path, Line: f.it.n.Line, NotLiteral: !f.literal}
}

// read is the values s reads in each file of files, the request's, that
// context does not name, in the files' order.
func (s spec) read(files []wire.File) ([]wire.Value, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, err
	}
	for _, c := range s.context {
		if !x.Has(c) {
			return nil, fmt.Errorf("context names %s, which is none of the entry's files; list it under file or files too", strconv.Quote(c))
		}
	}
	values := []wire.Value{}
	names := x.Names()
	for i, f := range files {
		if slices.Contains(s.context, names[i]) {
			continue
		}
		vs, err := s.readFile(x, f)
		if err != nil {
			return nil, err
		}
		values = append(values, vs...)
	}
	return values, nil
}

// readFile is the values s reads in f, a root file of the request x.
func (s spec) readFile(x *sent.Files, f wire.File) ([]wire.Value, error) {
	st, err := loader{files: x}.load(f)
	if err != nil {
		return nil, err
	}
	fs, err := s.readState(st)
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 && st.open {
		return nil, fmt.Errorf("%s: the file declares %s nowhere the kind can read, and its template may declare it", f.Path, s.subject())
	}
	values := make([]wire.Value, 0, len(fs))
	for _, v := range fs {
		v.literal = v.literal && !st.twice && !st.wide
		values = append(values, v.wire())
	}
	return values, nil
}

// readState is the values s reads in st.
func (s spec) readState(st *state) ([]found, error) {
	rs, err := st.resolve()
	if err != nil {
		return nil, err
	}
	switch s.what {
	case readRelease:
		return s.readReleases(st, rs)
	case readRepository:
		return s.readRepositories(st)
	default:
		return s.readEnvironment(st)
	}
}

// release is a release as Helmfile resolves it: each field the kind reads
// from the release or from the template it inherits it from, and the
// values files of its templates and its own, in order.
type release struct {
	// at is the release as the state writes it, for a message.
	at                                      item
	name, chart, version, namespace, prefix item
	// context is the release's kubeContext, which only tells two releases
	// apart.
	context item
	values  []item
}

// resolve is st's releases with what each inherits, and Helmfile's
// refusal of a release with no chart.
func (st *state) resolve() ([]release, error) {
	var out []release
	for _, r := range st.releases {
		rel, err := st.inherit(r, nil)
		if err != nil {
			return nil, err
		}
		if noChart(rel.chart) {
			return nil, fmt.Errorf("%s:%d: the release %s has no chart, which Helmfile refuses", r.src.path, r.n.Line, strconv.Quote(nameText(rel.name)))
		}
		over(&rel.chart, st.chart)
		over(&rel.namespace, st.namespace)
		rel.at = r
		out = append(out, rel)
	}
	return out, st.checkTwice(out)
}

// contexts are the kube contexts st gives a release besides its own: the
// top kubeContext:, the default environment's and helmDefaults'. An
// environment whose name the file computes may be the default one.
func (st *state) contexts() helmfilestate.Contexts {
	c := helmfilestate.Contexts{Override: fieldOf(st.kubeContext), Defaults: fieldOf(st.helmContext)}
	if e, ok := st.environments["default"]; ok {
		c.Environment = fieldOf(e.context)
	}
	for _, name := range st.envOrder {
		if computedName(name) && st.environments[name].context.set() {
			c.Environment = helmfilestate.Unknown
		}
	}
	return c
}

// computedName reports whether a name of the state is one its template
// computes.
func computedName(name string) bool {
	return templated(name) || strings.Contains(name, "{{")
}

// fieldOf is it as a field of a release that tells it apart: as the state
// writes it, since helmfilestate trims a name and a namespace and compares
// a kube context as written, and literal when it is one scalar Helmfile
// takes as written.
func fieldOf(it item) helmfilestate.Field {
	if !it.set() {
		return helmfilestate.Field{}
	}
	return helmfilestate.Field{Text: it.n.Text, Set: true, Literal: it.literal()}
}

// noChart reports whether chart, a release's own or its template's, names
// no chart, which Helmfile refuses before it applies the top chart:.
func noChart(chart item) bool {
	return !chart.set() || chart.literal() && strings.TrimSpace(chart.n.Text) == ""
}

// checkTwice refuses two of rs that are one release to Helmfile, of one
// name, namespace and kube context, the context each takes after st's
// (contexts), and marks st when two may be.
func (st *state) checkTwice(rs []release) error {
	ctx := st.contexts()
	ids := make([]helmfilestate.Release, len(rs))
	for i, r := range rs {
		ids[i] = helmfilestate.Release{Name: fieldOf(r.name), Namespace: fieldOf(r.namespace), Context: ctx.Of(fieldOf(r.context))}
	}
	at, maybe := helmfilestate.Twice(ids)
	if at >= 0 {
		r := rs[at]
		return fmt.Errorf("%s:%d: the state declares the release %s twice in one namespace and kube context, which Helmfile refuses", r.at.src.path, r.at.n.Line, strconv.Quote(strings.TrimSpace(ids[at].Name.Text)))
	}
	st.twice = st.twice || maybe
	return nil
}

// nameText is a release's name for a message.
func nameText(n item) string {
	if n.n == nil {
		return ""
	}
	return n.text()
}

// inherit is r, a release or a release template, merged with the templates
// it inherits, as Helmfile 1.9 gives them: each template's fields in order,
// each over the templates' before it, then each field the release sets
// itself over them all; lists appended, the templates' first. path is the
// templates the inheritance passed through, for a cycle.
func (st *state) inherit(r item, path []string) (release, error) {
	var merged release
	for _, in := range st.inherits(r, path == nil) {
		name, except, err := inheritOf(in)
		if err != nil {
			return release{}, err
		}
		if name == "" {
			return own(r), nil
		}
		if slices.Contains(path, name) {
			return release{}, fmt.Errorf("%s:%d: the template %s inherits itself, which Helmfile refuses", in.src.path, in.n.Line, strconv.Quote(name))
		}
		t, ok := st.templates[name]
		if !ok {
			return release{}, fmt.Errorf("%s:%d: the release inherits the template %s, which the state does not declare, and Helmfile refuses it", in.src.path, in.n.Line, strconv.Quote(name))
		}
		src, err := st.inherit(t, append(slices.Clone(path), name))
		if err != nil {
			return release{}, err
		}
		if slices.Contains(except, "values") {
			src.values = nil
		}
		merged.take(src)
	}
	merged.take(own(r))
	return merged, nil
}

// inherits is the inherit entries of r: the state's defaultInherit first
// for a release, top, each name it does not inherit itself, then its own.
func (st *state) inherits(r item, top bool) []item {
	own := ownInherits(r)
	if !top || len(st.defaultInherit) == 0 {
		return own
	}
	named := map[string]bool{}
	var kept []item
	for _, in := range own {
		if t := strings.TrimSpace(text(field(in.n, "template"))); t != "" {
			named[t] = true
			kept = append(kept, in)
		}
	}
	var out []item
	for _, d := range st.defaultInherit {
		if name := strings.TrimSpace(d.n.Text); name != "" && !named[name] {
			named[name] = true
			out = append(out, d)
		}
	}
	return append(out, kept...)
}

// ownInherits is the inherit entries r writes itself: a list of them, or
// one. A null inherit inherits nothing, and checkShape refused any other
// scalar before the read.
func ownInherits(r item) []item {
	n := field(r.n, "inherit")
	if n != nil && n.Shape == core.Mapping {
		return []item{{n: n, src: r.src, sk: r.sk}}
	}
	return docOf{src: r.src, sk: r.sk}.items(n)
}

// inheritOf is the template an inherit entry names, and the fields it
// excepts; a default inherit is a name alone. A template name the file
// computes, and an except Helmfile refuses, are refused.
func inheritOf(in item) (string, []string, error) {
	at := fmt.Sprintf("%s:%d", in.src.path, in.n.Line)
	if in.n.Shape == core.Scalar {
		if !in.plain() {
			return "", nil, fmt.Errorf("%s: the default template it inherits is computed, which the kind does not read", at)
		}
		return strings.TrimSpace(in.n.Text), nil, nil
	}
	t := field(in.n, "template")
	if t != nil && !(item{n: t, src: in.src, sk: in.sk}).plain() {
		return "", nil, fmt.Errorf("%s: the template it inherits is computed, which the kind does not read", at)
	}
	var except []string
	if e := field(in.n, "except"); e != nil {
		for _, x := range e.Items {
			if !slices.Contains([]string{"labels", "values", "valuesTemplate", "setTemplate", "set", "setString", "secrets"}, x.Text) {
				return "", nil, fmt.Errorf("%s: the inherit excepts %s, which Helmfile refuses", at, strconv.Quote(x.Text))
			}
			except = append(except, x.Text)
		}
	}
	return text(t), except, nil
}

// own is what r declares itself.
func own(r item) release {
	get := func(key string) item {
		if n := field(r.n, key); n != nil {
			return item{n: n, src: r.src, sk: r.sk}
		}
		return item{}
	}
	rel := release{name: get("name"), chart: get("chart"), version: get("version"), namespace: get("namespace"), prefix: get("valuesPathPrefix"), context: get("kubeContext")}
	if v := field(r.n, "values"); v != nil {
		for _, it := range v.Items {
			rel.values = append(rel.values, item{n: it, src: r.src, sk: r.sk})
		}
	}
	return rel
}

// take sets each field of r that src sets to src's, and appends src's
// values, as a merge with override does.
func (r *release) take(src release) {
	for _, f := range []struct{ dst, src *item }{{&r.name, &src.name}, {&r.chart, &src.chart}, {&r.version, &src.version}, {&r.namespace, &src.namespace}, {&r.prefix, &src.prefix}, {&r.context, &src.context}} {
		if f.src.set() {
			*f.dst = *f.src
		}
	}
	r.values = append(r.values, src.values...)
}

// field is the value of key in the mapping n, nil when n is no mapping or
// does not write key.
func field(n *core.Node, key string) *core.Node {
	if n == nil || n.Shape != core.Mapping {
		return nil
	}
	return n.Field[key]
}

// text is a scalar's text, "" for none.
func text(n *core.Node) string {
	if n == nil || n.Shape != core.Scalar || null(n) {
		return ""
	}
	return n.Text
}

// matches reports whether name, a release's or a repository's, may be
// want: it is, or the file computes it. trim is whether Helmfile trims the
// name's white space, as it trims a release's after rendering it.
func matches(name item, want string, trim bool) (match, sure bool) {
	if !name.set() {
		return false, true
	}
	if !name.literal() {
		return true, false
	}
	t := name.n.Text
	if trim {
		t = strings.TrimSpace(t)
	}
	return t == want, true
}

// readReleases reads s's field of each release named s.name.
func (s spec) readReleases(st *state, rs []release) ([]found, error) {
	var out []found
	for _, r := range rs {
		match, sure := matches(r.name, s.name, true)
		if !match {
			continue
		}
		fs, err := s.releaseField(r)
		if err != nil {
			return nil, err
		}
		for i := range fs {
			fs[i].literal = fs[i].literal && sure
		}
		if len(fs) == 0 && st.open {
			return nil, fmt.Errorf("%s:%d: the release declares no %s the kind can read, and a template of the state may declare it", r.name.src.path, r.name.n.Line, s.field)
		}
		out = append(out, fs...)
	}
	return out, nil
}

// releaseField is the value of s's field in r: the chart, version or
// namespace, which Helmfile trims of white space after rendering it, none
// for an empty one, or each values file.
func (s spec) releaseField(r release) ([]found, error) {
	var it item
	switch s.field {
	case "values":
		return valueFiles(r.values, r.prefix.set())
	case "chart":
		it = r.chart
	case "version":
		it = r.version
	default:
		it = r.namespace
	}
	if !it.set() {
		return nil, nil
	}
	if !it.literal() {
		return []found{{it: it, text: it.text()}}, nil
	}
	if t := strings.TrimSpace(it.n.Text); t != "" {
		return []found{{it: it, text: t, literal: it.n.Shape == core.Scalar}}, nil
	}
	return nil, nil
}

// valueFiles is each values file items name, as a path from the root, in
// order; an inline mapping of values names none. A path Helmfile expands,
// such as a glob, joins to a prefix, is remote or resolves from a base's
// directory when a file is there is not literal; one outside the
// repository is refused.
func valueFiles(items []item, prefixed bool) ([]found, error) {
	var out []found
	for _, it := range items {
		f, ok, err := valueFile(it, prefixed)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, f)
		}
	}
	return out, nil
}

// valueFile is the values file it names, if it names one, as valueFiles
// reads it.
func valueFile(it item, prefixed bool) (found, bool, error) {
	n := it.n
	switch {
	case n.Shape != core.Scalar || n.Type != core.TypeString:
		return found{}, false, nil
	case !it.literal():
		return found{it: it, text: it.text()}, true, nil
	case remote(n.Text):
		return found{it: it, text: n.Text}, true, nil
	}
	name, err := sent.Name(it.src.dir, n.Text)
	var o *sent.Outside
	if errors.As(err, &o) {
		return found{}, false, fmt.Errorf("%s:%d: %w", it.src.path, n.Line, err)
	}
	lit := !prefixed && !it.src.moved && !strings.ContainsAny(n.Text, "*?[")
	return found{it: it, text: name, literal: lit}, true, nil
}

// remote reports whether path names a file Helmfile fetches, through
// go-getter or a URL, which errata never reads.
func remote(path string) bool {
	return strings.Contains(path, "://") || strings.Contains(path, "::")
}

// readRepositories reads the url of each repository named s.name.
func (s spec) readRepositories(st *state) ([]found, error) {
	var out []found
	for _, r := range st.repositories {
		name := item{n: field(r.n, "name"), src: r.src, sk: r.sk}
		match, sure := matches(name, s.name, false)
		if !match {
			continue
		}
		u := item{n: field(r.n, "url"), src: r.src, sk: r.sk}
		if !u.set() {
			if st.open {
				return nil, fmt.Errorf("%s:%d: the repository declares no url the kind can read, and a template of the state may declare it", r.src.path, r.n.Line)
			}
			continue
		}
		out = append(out, found{it: u, text: u.text(), literal: sure && u.literal()})
	}
	return out, nil
}

// readEnvironment reads the values files of the environment s.name, after
// Helmfile merges it across documents, parts and bases, and of an
// environment whose name the file computes.
func (s spec) readEnvironment(st *state) ([]found, error) {
	var out []found
	for _, name := range st.envOrder {
		sure := !computedName(name)
		if sure && name != s.name {
			continue
		}
		fs, err := valueFiles(st.environments[name].values, false)
		if err != nil {
			return nil, err
		}
		for i := range fs {
			fs[i].literal = fs[i].literal && sure
		}
		out = append(out, fs...)
	}
	return out, nil
}
