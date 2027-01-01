// Package rendered is the rendered-chart extractor: it hands the files of
// a Helm chart or a kustomization to a provider's Render, and reads a path
// in the objects the render returns as the k8s reader reads a manifest, by
// object, container, port and volume. Each value is at the file its object
// came from, line 0, since a rendered line is no line of that file.
package rendered

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// Key is the kind's key.
const Key = "rendered"

// Spec is an entry of the rendered kind. Files are the sources a render may
// read, the chart or the kustomization and what it reaches; Provider names
// the plugin that renders them; Dir is the directory to render; Settings
// are the provider's, each a value or a list of values, sent in the order
// of their keys and each list in its order. Select says what to read, as
// the k8s kind's selectors do, and As, Fields and ObjectFields hand over
// each node it selects whole, as the k8s kind's do.
type Spec struct {
	core.Where
	Provider string              `json:"provider"`
	Dir      string              `json:"dir"`
	Settings map[string]Settings `json:"settings,omitempty"`
	Select
	As           string            `json:"as,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
	ObjectFields map[string]string `json:"object_fields,omitempty"`
}

// Settings are the values of one setting: one string, or a list.
type Settings = provider.Settings

// settings are s's settings in the order Render takes them.
func (s Spec) settings() []provider.Setting { return ordered(s.Settings) }

// ordered are m's settings in the order a provider takes them: by key, and
// each list in its order.
func ordered(m map[string]Settings) []provider.Setting {
	var out []provider.Setting
	for _, k := range slices.Sorted(maps.Keys(m)) {
		for _, v := range m[k] {
			out = append(out, provider.Setting{Key: k, Value: v})
		}
	}
	return out
}

// cloned is m with each list copied.
func cloned(m map[string]Settings) map[string]Settings {
	m = maps.Clone(m)
	for k, v := range m {
		m[k] = slices.Clone(v)
	}
	return m
}

// Place is s with only what decides where it reads: its files as
// core.Where.Place writes them.
func Place(s Spec) Spec {
	s.Where = s.Place()
	s.Path = k8s.PathOf(s.As, s.Path)
	return s
}

// Resolve is s with its max_bytes and its path written out and its files,
// settings, fields and object_fields copied, for errata list.
func Resolve(s Spec) Spec {
	s.Where = s.Resolved()
	s.Settings = cloned(s.Settings)
	s.Path = k8s.PathOf(s.As, s.Path)
	s.Fields = maps.Clone(s.Fields)
	s.ObjectFields = maps.Clone(s.ObjectFields)
	return s
}

// Describe is what the kind's extractor returns: values, each flat, a
// mapping or a record as its as key says, some not literal, as the k8s
// kind's are.
func Describe(s Spec) check.Description {
	shape, fields := core.TreeShape(s.As, s.Fields, s.ObjectFields)
	return check.Description{Label: Key, NotLiteral: true, Shape: shape, Fields: fields}
}

// Build checks s and returns its extractor, which renders through p, the
// provider s names. A provider that is not installed is one all the same,
// whose Lacks says how to install it (provider.Explained), and the
// extractor fails saying so. A render reads many files, so the entry names
// them with files, never file.
func Build(s Spec, p provider.Provider) (check.Extractor, error) {
	if err := sourceRefusal(Key, Source{Provider: s.Provider, Dir: s.Dir}, s.Where); err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("%s: no provider %s was loaded", Key, s.Provider)
	}
	t, err := checkTree(Key, s.Dir, s.Where)
	if err != nil {
		return nil, err
	}
	reader, err := wholeSelector(Key, s.Dir, s.MaxBytes, s.Select, whole{as: s.As, fields: s.Fields, objectFields: s.ObjectFields})
	if err != nil {
		return nil, err
	}
	return &extractor{tree: t, s: s, reader: reader, provider: p}, nil
}

// Select is what an entry reads in the objects a provider returns, as the
// k8s kind's selectors read a manifest's.
type Select struct {
	Object    k8s.Object `json:"object"`
	Container string     `json:"container,omitempty"`
	Port      string     `json:"port,omitempty"`
	Volume    string     `json:"volume,omitempty"`
	Path      string     `json:"path"`
}

// selector is the k8s reader of sel, for the kind key, whose objects a
// message places at name.
func selector(key, name string, maxBytes int64, sel Select) (core.FileReader, error) {
	return wholeSelector(key, name, maxBytes, sel, whole{})
}

// whole is how a rendered entry hands over each node it selects: its as,
// fields and object_fields; the zero value reads flat values.
type whole struct {
	as                   string
	fields, objectFields map[string]string
}

// wholeSelector is selector with w, checked under the name of the kind key
// first, so a refusal reads as the yaml kind's does with key in place of
// yaml.
func wholeSelector(key, name string, maxBytes int64, sel Select, w whole) (core.FileReader, error) {
	if _, err := core.CheckAs(key, w.as); err != nil {
		return nil, err
	}
	if _, err := core.CheckObjectFields(key, w.as, w.fields, w.objectFields); err != nil {
		return nil, err
	}
	x, err := k8s.Build(k8s.Spec{Where: core.Where{File: name, MaxBytes: maxBytes}, Object: sel.Object, Container: sel.Container, Port: sel.Port, Volume: sel.Volume, Path: sel.Path, As: w.as, Fields: w.fields, ObjectFields: w.objectFields}, extract.Parsers())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	reader, ok := x.(core.FileReader)
	if !ok {
		return nil, fmt.Errorf("%s: the k8s reader reads no bytes it is handed", key)
	}
	return reader, nil
}

// globChars are what a glob reads as other than itself: dir is a path,
// and the glob checkTree makes of it would match other directories.
const globChars = `*?[\`

// tree is what an entry of the kind key reads: the files its globs name,
// at most limit bytes in all, and with a dir to render, every file under
// it, which covers holds them to. The applied kind's entry with no dir
// renders nothing, and its tree has no dir.
type tree struct {
	key   string
	dir   string
	files core.Files
	under core.Files
	limit int64
}

// checkTree is the tree of an entry of the kind key that renders dir and
// reads w's files. A refusal of its files under dir names the check, since
// files does not hold its glob, and a dir with a character a glob reads is
// refused before the glob is made of it.
func checkTree(key, dir string, w core.Where) (tree, error) {
	t := tree{key: key, dir: dir, limit: core.MaxBytes(w.MaxBytes)}
	if strings.ContainsAny(dir, globChars) {
		return t, fmt.Errorf("%s: dir %s holds one of %s, which errata reads as a glob's where it checks that files name every file under dir; rename the directory", key, core.Quote(dir), globChars)
	}
	var err error
	if t.files, err = core.CheckFiles(key, w.Files, w.MaxBytes); err != nil || dir == "" {
		return t, err
	}
	whole := path.Join(dir, "**")
	kind := fmt.Sprintf("%s: errata lists every file under dir %s as a files key of its own, [%s], to check that files names each", key, core.Quote(dir), whole)
	t.under, err = core.CheckFiles(kind, []string{whole}, w.MaxBytes)
	return t, err
}

// extractor runs one entry of the kind.
type extractor struct {
	tree
	s        Spec
	reader   core.FileReader
	provider provider.Provider
}

// Extract is ExtractWith: the extractor reads no other extractor's values.
func (x *extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith reads the entry's files under root, renders them, and returns
// the values the path selects in the objects the spec selects. Globs that
// match no file return no value without a render, as a reader's glob that
// matches no file adds none, and the rule's allow_empty decides. A provider
// that cannot render, a render that fails and objects that name a file the
// render was not given make the rule unknown.
func (x *extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	files, err := x.read(ctx, root)
	if err != nil || len(files) == 0 {
		return []check.Value{}, err
	}
	objs, err := render(ctx, Key, x.provider, provider.Source{Dir: x.s.Dir, Files: files, Settings: x.s.settings(), MaxBytes: x.limit})
	if err != nil {
		return nil, err
	}
	vs, read, err := valuesIn(ctx, root, Key, x.reader, objs, filters(x.s.Path, x.s.Fields, x.s.ObjectFields))
	if err != nil {
		return nil, err
	}
	return vs, emptyRead{key: Key, provider: x.provider.Name(), sel: x.s.Select, as: x.s.As}.unread(objs, read)
}

// filters reports whether path, or a path of fields or objectFields, holds
// a filter, which selects by a value: a value the provider marks by its
// path may then decide what a rule reads (atMarks).
func filters(path string, fields, objectFields map[string]string) bool {
	paths := append(slices.Collect(maps.Values(fields)), slices.Collect(maps.Values(objectFields))...)
	return slices.ContainsFunc(append(paths, path), func(p string) bool { return strings.Contains(p, "[?") })
}

// render renders src through p for an entry of the kind key: the objects
// it returns, held to src. A provider that cannot render, a render that
// fails and objects that name a file the render was not given are errors.
func render(ctx context.Context, key string, p provider.Provider, src provider.Source) ([]provider.Object, error) {
	if why := lacksRender(p); why != "" {
		return nil, fmt.Errorf("%s: %s", key, why)
	}
	objs, err := p.Render(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("%s: %s could not render %s: %w", key, p.Name(), src.Dir, err)
	}
	if err := src.Check(objs); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", key, p.Name(), err)
	}
	return objs, nil
}

// valuesIn are the values reader selects in objs, for an entry of the kind
// key, each at the file its object came from, line 0. In a repository
// under root where Flux substitutes (gitopsres.Substitutes), a value that
// holds a variable Flux replaces is not literal, as the k8s reader marks
// one in a manifest. A value of an object with marks is not literal where
// it holds a marked path (atMarks); filters says the reader selects by a
// value, as a filter does. read says, for each of objs, whether reader
// selected a value of it.
func valuesIn(ctx context.Context, root, key string, reader core.FileReader, objs []provider.Object, filters bool) ([]check.Value, []bool, error) {
	substitutes, err := gitopsres.Substitutes(ctx, root, extract.Parsers().YAML)
	if err != nil {
		return nil, nil, err
	}
	stream, err := documents(key, objs)
	if err != nil {
		return nil, nil, err
	}
	vs, err := reader.FromShared(stream, &core.Spent{})
	if err != nil {
		return nil, nil, err
	}
	read := make([]bool, len(objs))
	for _, v := range vs {
		read[v.At.Line/2-1] = true
	}
	return placed(vs, objs, substitutes, atMarks(key, reader, objs, vs, stream, filters)), read, nil
}

// sentinel is the text atMarks writes at each marked path. A stream that
// already holds it is read at the object's grain.
const sentinel = "errata-not-literal-path-sentinel"

// atMarks reports, for each value of vs, which reader read from stream, the
// objects objs written by documents, whether it holds a path its object
// marks. It writes objs again with each marked node replaced by sentinel
// and reads that stream with the same reader: a value whose text, or a key
// or a scalar of whose data, holds sentinel holds a marked path. It is nil
// where errata cannot tell value by value, and every value of an object
// with marks is then not literal (placed): a reader that selects by a value
// (filters), a stream that holds sentinel already, and a second read that
// fails or that reads other values or lines than the first. A marked node
// is a scalar, and one that is not changes what a path below it selects,
// which the second read's values show.
func atMarks(key string, reader core.FileReader, objs []provider.Object, vs []check.Value, stream []byte, filters bool) []bool {
	out := make([]bool, len(vs))
	if !slices.ContainsFunc(objs, func(o provider.Object) bool { return len(o.Marks) > 0 }) {
		return out
	}
	if filters || bytes.Contains(stream, []byte(sentinel)) {
		return nil
	}
	return readAgain(key, reader, objs, vs)
}

// readAgain is atMarks past its checks: the second read, of objs with
// sentinels, held to vs, the first.
func readAgain(key string, reader core.FileReader, objs []provider.Object, vs []check.Value) []bool {
	marked, ok := sentinelled(objs)
	if !ok {
		return nil
	}
	again, err := documents(key, marked)
	if err != nil {
		return nil
	}
	out := make([]bool, len(vs))
	ws, err := reader.FromShared(again, &core.Spent{})
	if err != nil || len(ws) != len(vs) {
		return nil
	}
	for i := range vs {
		if ws[i].At.Line != vs[i].At.Line {
			return nil
		}
		out[i] = ws[i].AnyText(func(s string) bool { return strings.Contains(s, sentinel) })
	}
	return out
}

// sentinelled are objs, each with marks as a copy whose marked nodes hold
// sentinel, and false when a copy cannot be made or a mark names no node
// of it: a mark left unwritten would read its value as literal.
func sentinelled(objs []provider.Object) ([]provider.Object, bool) {
	out := slices.Clone(objs)
	for i, o := range out {
		if len(o.Marks) == 0 {
			continue
		}
		doc, err := copied(o.Doc)
		if err != nil {
			return nil, false
		}
		for _, m := range o.Marks {
			if !provider.Replace(doc, m, sentinel) {
				return nil, false
			}
		}
		out[i].Doc = doc
	}
	return out, true
}

// copied is doc copied through JSON, with its numbers as they were written.
func copied(doc map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	return out, dec.Decode(&out)
}

// lacksRender is why p cannot render, or "" when it can: an Explained
// provider's own word, which names a plugin that is not installed and the
// command that installs it, else what p's Capabilities hold.
func lacksRender(p provider.Provider) string {
	if e, ok := p.(provider.Explained); ok {
		return e.Lacks("render")
	}
	if !p.Capabilities().Render {
		return "provider " + p.Name() + " does not render"
	}
	return ""
}

// read reads the files the entry's globs name under root, with every check
// a reader's files get, at most max_bytes in all. With a dir, a submodule
// is refused before the globs are listed, since a glob matches none of its
// files and would name none, which returns no value where a clone renders
// the chart; then covers holds the files to the tree git tracks. Every
// check asks one read of git's index (core.Tracked), so no two of them see
// the index as two different writes of git left it. With no dir, nothing
// renders, and the files are read as any reader's are.
func (t tree) read(ctx context.Context, root string) ([]provider.File, error) {
	if t.dir == "" {
		named, err := t.files.List(ctx, root)
		if err != nil || len(named) == 0 {
			return nil, err
		}
		return readNamed(ctx, t.key, root, named, t.limit)
	}
	return t.readWith(ctx, root, core.NewTracked(ctx, root))
}

// readWith is read, with a dir, from tr's read of git's index.
func (t tree) readWith(ctx context.Context, root string, tr *core.Tracked) ([]provider.File, error) {
	if err := t.submodule(tr); err != nil {
		return nil, err
	}
	named, err := tr.List(t.files)
	if err != nil || len(named) == 0 {
		return nil, err
	}
	if err := t.covers(tr, named); err != nil {
		return nil, err
	}
	return readNamed(ctx, t.key, root, named, t.limit)
}

// readNamed reads named under root for an entry of the kind key, at most
// limit bytes in all.
func readNamed(ctx context.Context, key, root string, named []core.Named, limit int64) ([]provider.File, error) {
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var out []provider.File
	left := limit
	for _, n := range named {
		data, err := r.Read(core.Source{File: n.File, Limit: left})
		if errors.Is(err, core.ErrTooLarge) {
			return nil, fmt.Errorf("%s: %w; the files an entry of %s reads hold at most max_bytes, %d, in all", key, err, key, limit)
		}
		if err != nil {
			return nil, err
		}
		left -= int64(len(data))
		out = append(out, provider.File{Path: n.File, Data: data})
	}
	return out, nil
}

// covers refuses named, the files the entry's globs name, when they name
// a file git does not track, or leave out one git tracks under the
// entry's dir. A file only on this disk, a values file or a base outside
// dir as much as a template under it, is one a clone may not hold, so its
// render differs; and Helm renders a chart from its whole directory, so a
// file errata was not sent, a .helmignore, a values.yaml or a file a
// template globs, would change what the render gives. The error names the
// first such file.
func (t tree) covers(tr *core.Tracked, named []core.Named) error {
	if err := untracked(t.key, tr, named); err != nil {
		return err
	}
	under, err := tr.List(t.under)
	if err != nil {
		return err
	}
	sent := make(map[string]bool, len(named))
	for _, n := range named {
		sent[n.File] = true
	}
	for _, n := range under {
		if !sent[n.File] {
			return fmt.Errorf("%s: files leave out %s, under dir %s; a render reads the whole directory, so name every file under it, such as [%s]", t.key, core.Quote(n.File), t.dir, path.Join(t.dir, "**"))
		}
	}
	return nil
}

// untracked refuses a file of named, for an entry of the kind key, whose
// read takes a path git's index does not list, in dir or out of it: the
// file, or a symlink or target on its way (core.Tracked.Untracked). A
// files entry that names a file reads it from the disk whether git tracks
// it or not.
func untracked(key string, tr *core.Tracked, named []core.Named) error {
	files := make([]string, len(named))
	for i, n := range named {
		files[i] = n.File
	}
	s, ok, err := tr.Untracked(files)
	if err != nil || !ok {
		return err
	}
	return fmt.Errorf("%s: %s", key, strayWhy(s))
}

// strayWhy says why the read of s.File takes a path a clone may not hold.
func strayWhy(s core.Stray) string {
	what := "files name " + core.Quote(s.File)
	if s.At != s.File {
		what += ", which leads to " + core.Quote(s.At)
	}
	if s.Left != "" {
		return what + ", below " + core.Quote(s.Left) + ", which a sparse checkout leaves out, so git's index cannot say whether git tracks what the disk holds there; add it to the sparse checkout, or name only files the checkout holds"
	}
	return what + ", which git does not track, so a clone may not hold it; commit it, or name only files git tracks"
}

// submodule refuses a dir that a submodule is at, below or above: git's
// index holds none of a submodule's files, so files cannot name them and
// covers cannot see them, while a clone with its submodules, as Argo CD
// makes, renders them.
func (t tree) submodule(tr *core.Tracked) error {
	sub, ok, err := tr.Submodule(t.dir)
	if err != nil || !ok {
		return err
	}
	return fmt.Errorf("%s: dir %s meets the submodule %s, whose files git's index does not list, so errata cannot send them, while a render on a clone with its submodules reads them; render a directory no submodule is in or below", t.key, core.Quote(t.dir), core.Quote(sub))
}

// documents are objs as one YAML stream the k8s reader parses: each object
// as JSON on a line of its own, after a --- line, so object i is on line
// 2i+2.
func documents(key string, objs []provider.Object) ([]byte, error) {
	var out []byte
	for _, o := range objs {
		doc, err := json.Marshal(o.Doc)
		if err != nil {
			return nil, fmt.Errorf("%s: the object %s %s from %s: %w", key, o.Kind, o.Name, o.File, err)
		}
		out = append(out, "---\n"...)
		out = append(out, escapeBreaks(doc)...)
		out = append(out, '\n')
	}
	return out, nil
}

// escapeBreaks is doc, an object as JSON, with each NEL written as the
// escape \u0085. Go's encoding/json leaves it raw, as JSON allows, and a
// YAML parser reads a raw NEL, as it reads LS and PS, as a line break,
// which it folds into a space in a string; encoding/json escapes LS and PS
// itself. A NEL is only ever inside a JSON string, where the escape is the
// same character.
func escapeBreaks(doc []byte) []byte {
	return bytes.ReplaceAll(doc, []byte("\u0085"), []byte(`\u0085`))
}

// placed is vs, each at the file of the object whose line it was read on,
// line 0, and not literal when that object is not, or when marked says it
// holds a path its object marks; with marked nil, when its object has any
// marks. With substitutes, a value that holds a variable Flux replaces is
// not literal, unless its object turns the substitution off. Every value
// of the stream documents writes is on an object's line. A value handed
// over whole is placed with every node of it, and holds a variable when a
// key or a scalar of it does.
func placed(vs []check.Value, objs []provider.Object, substitutes bool, marked []bool) []check.Value {
	for i := range vs {
		o := objs[vs[i].At.Line/2-1]
		vs[i].At = check.Location{File: o.File}
		vs[i].Data.MoveTo(vs[i].At)
		flux := substitutes && vs[i].AnyText(gitopsres.FluxVariable) && !gitopsres.SubstitutionOffIn(o.Doc)
		atMark := o.Varies()
		if marked != nil {
			atMark = o.NotLiteral || marked[i]
		}
		vs[i].NotLiteral = vs[i].NotLiteral || atMark || flux
	}
	return vs
}
