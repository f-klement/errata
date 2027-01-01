package rendered

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/provider"
)

// AppliedKey is the key of the applied kind, which reads the objects a
// provider predicts an apply would store.
const AppliedKey = "applied"

// AppliedSpec is an entry of the applied kind. Files are what it reads: the
// manifests an apply would send, or with Dir, the sources of the chart or
// kustomization there, which the provider renders first, with Settings, as
// the rendered kind does. Predict are the provider's settings for the
// predict, such as field_manager, sent in the order of their keys.
// Provider names the plugin, which renders and predicts; Select says what
// to read in the objects the predict returns. Kept reads instead the fields
// of the objects Select.Object selects that git cannot remove: a field the
// predicted object's managedFields give an owner and the object sent does
// not write.
type AppliedSpec struct {
	core.Where
	Provider string              `json:"provider"`
	Dir      string              `json:"dir,omitempty"`
	Settings map[string]Settings `json:"settings,omitempty"`
	Predict  map[string]string   `json:"predict,omitempty"`
	Kept     bool                `json:"kept,omitempty"`
	Select
}

// predict are s's predict settings in the order of their keys.
func (s AppliedSpec) predict() []provider.Setting {
	var out []provider.Setting
	for _, k := range slices.Sorted(maps.Keys(s.Predict)) {
		out = append(out, provider.Setting{Key: k, Value: s.Predict[k]})
	}
	return out
}

// PlaceApplied is s with only what decides where it reads, its files as
// core.Where.Place writes them.
func PlaceApplied(s AppliedSpec) AppliedSpec {
	s.Where = s.Place()
	return s
}

// ResolveApplied is s with its max_bytes written out and its settings
// copied, for errata list.
func ResolveApplied(s AppliedSpec) AppliedSpec {
	s.Where = s.Resolved()
	s.Settings = cloned(s.Settings)
	s.Predict = maps.Clone(s.Predict)
	return s
}

// DescribeApplied is what the kind's extractor returns: flat values, some
// not literal, as the k8s kind's are.
// It reads what an apply would produce through s's provider, so only a rule
// of scope applied that names that provider may hold it.
// A kept field is a record of its path, errata's own text, and its
// managers, so it is always literal.
func DescribeApplied(s AppliedSpec) check.Description {
	d := check.Description{Label: AppliedKey, NotLiteral: !s.Kept, Scope: check.ScopeApplied, Provider: s.Provider}
	if s.Kept {
		d.Shape, d.Fields = check.ShapeRecord, slices.Clone(keptFields)
	}
	return d
}

// BuildApplied checks s and returns its extractor, which predicts through
// p, the provider s names, and renders through it first when s names a
// dir. Settings are a render's, so they are refused without a dir.
func BuildApplied(s AppliedSpec, p provider.Provider) (check.Extractor, error) {
	if err := appliedRefusal(s, p); err != nil {
		return nil, err
	}
	t, err := checkTree(AppliedKey, s.Dir, s.Where)
	if err != nil {
		return nil, err
	}
	reader, err := appliedReader(s)
	if err != nil {
		return nil, err
	}
	return &applied{tree: t, s: s, reader: reader, provider: p}, nil
}

// appliedReader is the k8s reader of s's selectors, or none for an entry
// that reads the kept fields, which names its objects alone.
func appliedReader(s AppliedSpec) (core.FileReader, error) {
	if !s.Kept {
		return selector(AppliedKey, AppliedKey, s.MaxBytes, s.Select)
	}
	if s.Path != "" || s.Container != "" || s.Port != "" || s.Volume != "" {
		return nil, fmt.Errorf("%s: kept reads every field git cannot remove from the objects object selects, so it takes no path, container, port or volume", AppliedKey)
	}
	return nil, nil
}

// appliedRefusal is why BuildApplied refuses s, with p the provider it
// names, before its files and selector are read, or nil.
func appliedRefusal(s AppliedSpec, p provider.Provider) error {
	switch {
	case s.Provider == "":
		return fmt.Errorf("%s: provider names no plugin; write the provider that predicts, such as kubernetes", AppliedKey)
	case p == nil:
		return fmt.Errorf("%s: no provider %s was loaded", AppliedKey, s.Provider)
	case s.Dir == "" && len(s.Settings) > 0:
		return fmt.Errorf("%s: settings are a render's, and with no dir nothing renders; write dir, or the predict's own settings under predict", AppliedKey)
	case s.File != "" || len(s.Files) == 0:
		return fmt.Errorf("%s: write files, the globs of the manifests an apply sends, or with dir of every file the render reads", AppliedKey)
	}
	return nil
}

// applied runs one entry of the kind.
type applied struct {
	tree
	s        AppliedSpec
	reader   core.FileReader
	provider provider.Provider
}

// Extract is ExtractWith: the extractor reads no other extractor's values.
func (x *applied) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith reads the entry's files under root, renders them when the
// entry names a dir, and sends the objects to the provider's predict, which
// asks the live system what an apply would store, by a dry run. It returns
// the values the path selects in the objects the spec selects, each at the
// file its object came from, or with kept the fields git cannot remove
// from them (keptValues). The render is told the predict's settings
// and the predict the render's, since both are the provider's own and only
// it knows which of them say where the objects are applied (ADR 0026).
// Globs that match no file return no value
// without a predict. A live system the provider cannot reach at all is
// check.Unreached, which skips the rule; a live system that would refuse
// the apply of an object the entry selects is check.Refused, which makes
// it false (refusal); a provider that does not predict, and a render or a
// predict that fails, make it unknown, as for rendered. With a dir the
// files are read as rendered reads them (tree.read): a submodule that
// meets dir, files that leave out a file git tracks under it, and a file
// git does not track or a sparse checkout leaves out are refused before
// the render, since the clone a reconciler renders holds what git tracks.
// A read that takes no value from an object whose source varies, which
// carryMarks marks whole, is an error wherever the entry selects that
// object (emptyRead.unread), and by its kind alone where its name,
// namespace or apiVersion may be the selector's in another render (#462).
func (x *applied) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	files, err := x.read(ctx, root)
	if err != nil || len(files) == 0 {
		return []check.Value{}, err
	}
	var settings []provider.Setting
	var made []provider.Object
	if x.s.Dir != "" {
		settings = ordered(x.s.Settings)
		if made, err = render(ctx, AppliedKey, x.provider, provider.Source{Dir: x.s.Dir, Files: files, Settings: settings, MaxBytes: x.limit, Applied: true, Predict: x.s.predict()}); err != nil {
			return nil, err
		}
		if files, err = asFiles(AppliedKey, made); err != nil {
			return nil, err
		}
	}
	objs, err := x.predict(ctx, provider.Prediction{Files: files, Settings: x.s.predict(), MaxBytes: x.limit, Render: settings})
	switch {
	case err != nil:
		return nil, err
	case x.s.Kept:
		return keptValues(files, objs, x.s.Object)
	}
	objs, moved := carryMarks(made, objs)
	vs, read, err := valuesIn(ctx, root, AppliedKey, x.reader, objs, false)
	if err != nil {
		return nil, err
	}
	return vs, emptyRead{key: AppliedKey, provider: x.provider.Name(), sel: x.s.Select, moved: moved}.unread(objs, read)
}

// carryMarks is predicted, the objects a predict returned for made, a
// render's objects, each not literal when the rendered object it came from
// holds a value the provider cannot vouch for (provider.Object.Varies): the
// predict is sent made without the marks (asFiles writes Doc alone) and
// returns none, and a value the render could not vouch for is no more
// literal once the live system stores it. The mark is the object's whole,
// since the server may move or default what a marked path names. A
// predicted object is matched to a rendered one of its file by kind and
// name, since the server may write a namespace or an apiVersion the render
// left out. One that matches none, such as an object whose name the server
// chose, is not literal when any object of its file has a mark: dropping
// the mark there would read a varying value as literal. A predicted object
// with marks of its own, which a predict reply of protocol 6 may carry, is
// not literal whole too: an applied entry reads no path's mark.
//
// moved says, for each predicted object, whether its apiVersion, name or
// namespace may differ in another render: the rendered object it matches,
// or the predicted object as the reply wrote it, is marked whole, which
// the plugin does where a marker lands in one of them (ADR 0041), or it
// matches none in a file with a mark. A mark of a path alone leaves them
// literal.
func carryMarks(made, predicted []provider.Object) ([]provider.Object, []bool) {
	r := renderedMarks(made)
	moved := make([]bool, len(predicted))
	for i, o := range predicted {
		id := [3]string{o.File, o.Kind, o.Name}
		unmatched := !r.named[id] && r.marked[[3]string{o.File}]
		moved[i] = o.NotLiteral || r.whole[id] || unmatched
		predicted[i].NotLiteral = o.Varies() || r.marked[id] || unmatched
	}
	return predicted, moved
}

// renderIndex is what carryMarks knows of a render's objects, each keyed by
// its file, kind and name, and each file by itself: which were rendered,
// which vary (marked, a file where any object of it does), and which are
// marked whole.
type renderIndex struct {
	named, marked, whole map[[3]string]bool
}

// renderedMarks is the renderIndex of made, a render's objects.
func renderedMarks(made []provider.Object) renderIndex {
	r := renderIndex{named: map[[3]string]bool{}, marked: map[[3]string]bool{}, whole: map[[3]string]bool{}}
	for _, o := range made {
		id := [3]string{o.File, o.Kind, o.Name}
		r.named[id] = true
		r.whole[id] = r.whole[id] || o.NotLiteral
		r.marked[id] = r.marked[id] || o.Varies()
		r.marked[[3]string{o.File}] = r.marked[[3]string{o.File}] || o.Varies()
	}
	return r
}

// predict sends p to the provider's predict and holds what it returns to
// p (provider.Prediction.Check).
func (x *applied) predict(ctx context.Context, p provider.Prediction) ([]provider.Object, error) {
	pr, ok := x.provider.(provider.Predictor)
	why := lacksPredict(x.provider)
	if why == "" && !ok {
		why = "provider " + x.provider.Name() + " does not predict"
	}
	if why != "" {
		return nil, fmt.Errorf("%s: no installed plugin provides predict: %s", AppliedKey, why)
	}
	objs, gap, err := pr.Predict(ctx, p)
	var refused *provider.Refused
	switch {
	case errors.As(err, &refused):
		return nil, x.refusal(refused)
	case err != nil:
		return nil, fmt.Errorf("%s: %s could not predict: %w", AppliedKey, x.provider.Name(), err)
	case gap != "":
		return nil, &check.Unreached{Gap: gap}
	}
	if err := p.Check(objs); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", AppliedKey, x.provider.Name(), err)
	}
	return objs, nil
}

// refusal is what r, the live system's refusal to apply some of the
// entry's objects, makes of the rule. When the entry selects one of them,
// it is a check.Refused naming those it selects, which makes the rule
// false: the system will not hold what the rule reads there. When it
// selects none, it is an error, which makes the rule unknown: whether the
// objects it selects are applied beside a refused one is the reconciler's
// to decide. Flux applies none of a set it cannot apply whole, and Argo CD
// applies the rest of a sync wave.
func (x *applied) refusal(r *provider.Refused) error {
	selected := &provider.Refused{Source: r.Source}
	for _, o := range r.Objects {
		if x.s.Object.Selects(o.APIVersion, o.Kind, o.Namespace, o.Name) {
			selected.Objects = append(selected.Objects, o)
		}
	}
	if len(selected.Objects) == 0 {
		return fmt.Errorf("%s: %s\nThe entry selects none of these objects, and whether the apply of those it selects goes through beside a refused one is the reconciler's: Flux applies none of a set it cannot apply whole, and Argo CD applies the rest of a sync wave", AppliedKey, r.Error())
	}
	return &check.Refused{Why: selected.Error()}
}

// lacksPredict is why p cannot predict, or "" when it can: an Explained
// provider's own word, else what p's Capabilities hold.
func lacksPredict(p provider.Provider) string {
	if e, ok := p.(provider.Explained); ok {
		return e.Lacks("predict")
	}
	if !p.Capabilities().Predict {
		return "provider " + p.Name() + " does not predict"
	}
	return ""
}

// asFiles are objs, a render's for an entry of the kind key, as the files
// a predict or a plugin's extract is sent: one for each file an object
// came from, in the order they first appear, holding its objects as YAML
// documents in order, each as JSON after a --- line.
func asFiles(key string, objs []provider.Object) ([]provider.File, error) {
	var out []provider.File
	at := map[string]int{}
	for _, o := range objs {
		doc, err := documents(key, []provider.Object{o})
		if err != nil {
			return nil, err
		}
		i, ok := at[o.File]
		if !ok {
			i = len(out)
			at[o.File] = i
			out = append(out, provider.File{Path: o.File})
		}
		out[i].Data = append(out[i].Data, doc...)
	}
	return out, nil
}
