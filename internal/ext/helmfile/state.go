package helmfile

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/helmfilestate"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// source is a state file the kind reads: its path as the request names it,
// the directory Helmfile resolves its relative paths from, which for a base
// is its including file's, and whether it is a base in another directory,
// whose relative paths Helmfile resolves from its own directory only when
// a file is there.
type source struct {
	path   string
	dir    string
	moved  bool
	gotmpl bool
}

// item is a node of a state, with the file and the .gotmpl part it is in.
type item struct {
	n   *core.Node
	src *source
	sk  *skeleton
}

// set reports whether it holds a node other than null or the empty string.
func (it item) set() bool {
	return it.n != nil && !null(it.n) && (it.n.Shape != core.Scalar || it.n.Text != "")
}

// literal reports whether the node's text is what Helmfile takes: written
// (plain), and in no part that may hold more than its skeleton shows.
func (it item) literal() bool {
	return it.plain() && (it.sk == nil || !it.sk.wide)
}

// plain reports whether the node's text is the file's own: no Go
// template expression, which Helmfile renders, no action's mark and no
// line inside a block of a .gotmpl part. A name the kind looks up, of a
// template or a base, needs only this: what else a wide part may write
// makes every value of its file not literal already (readFile).
func (it item) plain() bool {
	n := it.n
	if n.NotLiteral || strings.Contains(n.Text, "{{") || templated(n.Text) {
		return false
	}
	return it.sk == nil || !it.sk.inBlock(n.Line) && !it.sk.inBlock(n.LineOfKey())
}

// text is the node's text as the file writes it, each action of a .gotmpl
// part as its template writes it.
func (it item) text() string {
	if it.sk == nil {
		return it.n.Text
	}
	return it.sk.written(it.n.Text)
}

// env is an environment as the state's layers merge it.
type env struct {
	name     item
	values   []item
	context  item
	strategy string
}

// state is what the kind reads of a Helmfile state, after Helmfile merges
// its documents, parts and bases.
type state struct {
	releases       []item
	repositories   []item
	defaultInherit []item
	bases          []item
	environments   map[string]*env
	envOrder       []string
	templates      map[string]item
	chart          item
	namespace      item
	// kubeContext is the top kubeContext:, which overrides every
	// release's, and helmContext helmDefaults' kubeContext, which fills
	// one a release does not set.
	kubeContext item
	helmContext item
	// open is whether a .gotmpl part of it may declare what its skeleton
	// does not show.
	open bool
	// wide is whether a .gotmpl part of it may write YAML its skeleton
	// does not show, which may make Helmfile refuse the whole file.
	wide bool
	// twice is whether two releases may be one to Helmfile, which then
	// refuses the state, as far as the kind can tell.
	twice bool
}

// newState is an empty state.
func newState() *state {
	return &state{environments: map[string]*env{}, templates: map[string]item{}}
}

// loader reads the files of one request.
type loader struct{ files *sent.Files }

// load reads root, a state file Helmfile is given with --file.
func (l loader) load(root wire.File) (*state, error) {
	src := &source{path: root.Path, dir: dirOf(path.Clean(root.Path)), gotmpl: path.Ext(root.Path) == ".gotmpl"}
	return l.read(root, src, true)
}

// read reads f as Helmfile's load does: its checks, then each part, each
// with its bases layered under it when bases holds, merged in order.
func (l loader) read(f wire.File, src *source, bases bool) (*state, error) {
	if !utf8.Valid(f.Data) {
		return nil, fmt.Errorf("%s is not UTF-8", f.Path)
	}
	text := strings.ReplaceAll(string(f.Data), "\r\n", "\n")
	if err := helmfilestate.CheckPolicy(text); err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	var whole *state
	first := 1
	for _, part := range strings.Split(text, "\n---\n") {
		st, err := l.part(src, first, part, bases)
		if err != nil {
			return nil, err
		}
		if whole == nil {
			whole = st
		} else {
			whole.mergePart(st)
		}
		first += strings.Count(part, "\n") + 2
	}
	return whole, nil
}

// part reads one part, which starts at line first of src's file.
func (l loader) part(src *source, first int, text string, bases bool) (*state, error) {
	sk, docs, err := parsePart(src, first, text)
	if err != nil {
		return nil, err
	}
	st, err := partState(src, sk, docs, text)
	switch {
	case err != nil:
		return nil, err
	case len(st.bases) == 0:
		return st, nil
	case !bases:
		return nil, fmt.Errorf("%s:%d: a base declares bases of its own, which Helmfile refuses", src.path, st.bases[0].n.Line)
	}
	return l.layer(src, st)
}

// parsePart is the documents of one part, which starts at line first of
// src's file, with its skeleton for a .gotmpl file.
func parsePart(src *source, first int, text string) (*skeleton, []*core.Node, error) {
	if src.gotmpl {
		sk, err := readTemplate(src.path, first, text)
		if err != nil {
			return nil, nil, err
		}
		return sk, sk.docs, nil
	}
	docs, err := yaml.Parse([]byte(strings.Repeat("\n", first-1) + text))
	if err != nil {
		return nil, nil, fmt.Errorf("%s:%d: Helmfile cannot parse the part: %w", src.path, first, err)
	}
	return nil, docs, nil
}

// partState is what the documents of one part, text, declare, merged,
// each held to Helmfile's types first. Helmfile renders a plain .yaml file
// as a template too when HELMFILE_RENDER_YAML is set, and an action
// outside every scalar, as in a comment, may then write any YAML, so such
// a part is wide open.
func partState(src *source, sk *skeleton, docs []*core.Node, text string) (*state, error) {
	st := newState()
	if sk != nil {
		st.open, st.wide = sk.open, sk.wide
	} else {
		st.wide = hiddenAction(text, docs)
	}
	for _, d := range docs {
		if null(d) {
			continue
		}
		if err := helmfilestate.CheckDocument(d, templated); err != nil {
			return nil, fmt.Errorf("%s:%w", src.path, err)
		}
		st.mergeDoc(stateOf(d, src, sk))
	}
	return st, nil
}

// layer is st with its bases layered under it, each read from the request
// as a base of src: the first base, each next one merged over it, and st
// over them all.
func (l loader) layer(src *source, st *state) (*state, error) {
	var layered *state
	for _, b := range st.bases {
		f, err := l.base(src, b)
		if err != nil {
			return nil, err
		}
		dir := dirOf(path.Clean(f.Path))
		bs, err := l.read(f, &source{path: f.Path, dir: src.dir, moved: dir != src.dir, gotmpl: path.Ext(f.Path) == ".gotmpl"}, false)
		if err != nil {
			return nil, err
		}
		if layered == nil {
			layered = bs
		} else {
			layered.mergeBase(bs)
		}
	}
	layered.mergeBase(st)
	return layered, nil
}

// base is the file a base b of src names, relative to src's directory: an
// error for a base the file computes, one outside the repository, and one
// the request does not hold.
func (l loader) base(src *source, b item) (wire.File, error) {
	at := fmt.Sprintf("%s:%d", src.path, b.n.Line)
	if b.n.Shape != core.Scalar || !b.plain() {
		return wire.File{}, fmt.Errorf("%s: the base %s is computed, which the kind does not read", at, strconv.Quote(b.text()))
	}
	if strings.Contains(b.n.Text, "::") || strings.Contains(b.n.Text, "://") {
		return wire.File{}, fmt.Errorf("%s: the base %s is remote, which errata never reads", at, strconv.Quote(b.n.Text))
	}
	f, err := l.files.Resolve(src.dir, b.n.Text)
	var ns *sent.NotSent
	switch {
	case errors.As(err, &ns):
		return wire.File{}, fmt.Errorf("%s: it reads the base %w; list it under files and context", at, ns)
	case err != nil:
		return wire.File{}, fmt.Errorf("%s: %w", at, err)
	}
	return f, nil
}

// stateOf is what one document d of src declares.
func stateOf(d *core.Node, src *source, sk *skeleton) *state {
	o := docOf{src: src, sk: sk}
	st := newState()
	st.releases, st.repositories, st.bases = o.items(d.Field["releases"]), o.items(d.Field["repositories"]), o.items(d.Field["bases"])
	st.defaultInherit = o.items(d.Field["defaultInherit"])
	if n := d.Field["defaultInherit"]; n != nil && n.Shape == core.Scalar {
		st.defaultInherit = []item{o.wrap(n)}
	}
	st.chart, st.namespace = o.field(d, "chart"), o.field(d, "namespace")
	st.kubeContext = o.field(d, "kubeContext")
	if hd := d.Field["helmDefaults"]; hd != nil {
		st.helmContext = o.field(hd, "kubeContext")
	}
	eachEntry(d.Field["templates"], func(k string, n *core.Node) { st.templates[k] = o.wrap(n) })
	eachEntry(d.Field["environments"], func(k string, n *core.Node) {
		e := &env{name: o.wrap(n), values: o.items(n.Field["values"]), context: o.field(n, "kubeContext")}
		if ms := n.Field["mergeStrategy"]; ms != nil {
			e.strategy = ms.Text
		}
		st.setEnv(k, e)
	})
	return st
}

// docOf reads the nodes of one document of src into items.
type docOf struct {
	src *source
	sk  *skeleton
}

// wrap is n as an item of the document.
func (o docOf) wrap(n *core.Node) item { return item{n: n, src: o.src, sk: o.sk} }

// field is the value of key in d, an item of no node when d does not
// write it.
func (o docOf) field(d *core.Node, key string) item {
	if n := d.Field[key]; n != nil {
		return o.wrap(n)
	}
	return item{}
}

// items is each item of the list n, none when n is no list.
func (o docOf) items(n *core.Node) []item {
	if n == nil || n.Shape != core.Sequence {
		return nil
	}
	out := make([]item, 0, len(n.Items))
	for _, it := range n.Items {
		out = append(out, o.wrap(it))
	}
	return out
}

// eachEntry calls f with each key of the mapping n and its value, in
// order, and never when n is no mapping.
func eachEntry(n *core.Node, f func(k string, v *core.Node)) {
	if n == nil || n.Shape != core.Mapping {
		return
	}
	for i, k := range n.Keys {
		f(k, n.Vals[i])
	}
}

// setEnv sets the environment name to e.
func (st *state) setEnv(name string, e *env) {
	if _, ok := st.environments[name]; !ok {
		st.envOrder = append(st.envOrder, name)
	}
	st.environments[name] = e
}

// over sets *dst to src when src is set, as a merge with override does.
func over(dst *item, src item) {
	if src.set() {
		*dst = src
	}
}

// mergeDoc merges o, the next document of one part, into st, as Helmfile
// merges documents: lists appended, a template or an environment of a name
// replaced, a scalar replaced when o sets it.
func (st *state) mergeDoc(o *state) {
	st.releases = append(st.releases, o.releases...)
	st.repositories = append(st.repositories, o.repositories...)
	st.bases = append(st.bases, o.bases...)
	st.defaultInherit = append(st.defaultInherit, o.defaultInherit...)
	st.mergeMaps(o)
}

// mergePart merges o, the next part of a file, into st, as Helmfile
// merges parts: a list o sets replaces st's, and the rest as mergeDoc.
func (st *state) mergePart(o *state) {
	for _, l := range []struct{ dst, src *[]item }{{&st.releases, &o.releases}, {&st.repositories, &o.repositories}, {&st.bases, &o.bases}, {&st.defaultInherit, &o.defaultInherit}} {
		if len(*l.src) > 0 {
			*l.dst = *l.src
		}
	}
	st.mergeMaps(o)
}

// mergeBase merges o, the next layer of a file's bases or the file itself,
// into st, as Helmfile layers bases: an environment's values appended in
// the order its merge strategy says and the rest of it replaced where o
// sets it, and every other field as mergeDoc.
func (st *state) mergeBase(o *state) {
	envs := o.environments
	order := o.envOrder
	o.environments, o.envOrder = map[string]*env{}, nil
	st.mergeDoc(o)
	o.environments, o.envOrder = envs, order
	for _, name := range order {
		src := envs[name]
		dst, ok := st.environments[name]
		if !ok {
			st.setEnv(name, src)
			continue
		}
		merged := &env{name: src.name, strategy: dst.strategy, context: dst.context}
		if src.strategy != "" {
			merged.strategy = src.strategy
		}
		over(&merged.context, src.context)
		if merged.strategy == "fallback" {
			merged.values = append(append([]item{}, src.values...), dst.values...)
		} else {
			merged.values = append(append([]item{}, dst.values...), src.values...)
		}
		st.environments[name] = merged
	}
}

// mergeMaps merges o's templates, environments, chart, namespace, kube
// contexts and openness into st.
func (st *state) mergeMaps(o *state) {
	for k, t := range o.templates {
		st.templates[k] = t
	}
	for _, name := range o.envOrder {
		st.setEnv(name, o.environments[name])
	}
	over(&st.chart, o.chart)
	over(&st.namespace, o.namespace)
	over(&st.kubeContext, o.kubeContext)
	over(&st.helmContext, o.helmContext)
	st.open = st.open || o.open
	st.wide = st.wide || o.wide
}

// dirOf is the directory of a clean path, "." for one at the root.
func dirOf(name string) string { return path.Dir(name) }

// null reports whether n is a null scalar, which every type takes as its
// zero.
func null(n *core.Node) bool { return n.Shape == core.Scalar && n.Type == core.TypeNull }

// hiddenAction reports whether text, a part of a plain .yaml file, holds a
// {{ that no scalar or key of its documents holds, as in a comment.
func hiddenAction(text string, docs []*core.Node) bool {
	held := 0
	for _, d := range docs {
		eachScalar(d, func(s string) { held += strings.Count(s, "{{") })
	}
	return strings.Count(text, "{{") > held
}
