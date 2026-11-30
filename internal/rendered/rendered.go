// Package rendered is the rendered-chart extractor: it hands the files of
// a Helm chart or a kustomization to a provider's Render, and reads a path
// in the objects the render returns as the k8s reader reads a manifest, by
// object, container, port and volume. Each value is at the file its object
// came from, line 0, since a rendered line is no line of that file.
package rendered

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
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
// the k8s kind's selectors do.
type Spec struct {
	core.Where
	Provider string              `json:"provider"`
	Dir      string              `json:"dir"`
	Settings map[string]Settings `json:"settings,omitempty"`
	Select
}

// Settings are the values of one setting: one string, or a list.
type Settings []string

// UnmarshalJSON reads a string as a list of one.
func (s *Settings) UnmarshalJSON(raw []byte) error {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		*s = Settings{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return fmt.Errorf("%s: a setting is a string or a list of strings", Key)
	}
	*s = many
	return nil
}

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
	return s
}

// Resolve is s with its max_bytes written out and its files and settings
// copied, for errata list.
func Resolve(s Spec) Spec {
	s.Where = s.Resolved()
	s.Settings = cloned(s.Settings)
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, as the k8s kind's are.
func Describe(Spec) check.Description {
	return check.Description{Label: Key, NotLiteral: true}
}

// Build checks s and returns its extractor, which renders through p, the
// provider s names. A provider that is not installed is one all the same,
// whose Lacks says how to install it (provider.Explained), and the
// extractor fails saying so. A render reads many files, so the entry names
// them with files, never file.
func Build(s Spec, p provider.Provider) (check.Extractor, error) {
	switch {
	case s.Provider == "":
		return nil, fmt.Errorf("%s: provider names no plugin; write the provider that renders, such as kubernetes", Key)
	case p == nil:
		return nil, fmt.Errorf("%s: no provider %s was loaded", Key, s.Provider)
	case s.Dir == "":
		return nil, fmt.Errorf("%s: dir names no directory; write the chart's or the kustomization's directory", Key)
	case s.File != "" || len(s.Files) == 0:
		return nil, fmt.Errorf("%s: write files, the globs of every file the render reads, such as [%s/**]", Key, s.Dir)
	}
	files, err := core.CheckFiles(Key, s.Files, s.MaxBytes)
	if err != nil {
		return nil, err
	}
	reader, err := selector(Key, s.Dir, s.MaxBytes, s.Select)
	if err != nil {
		return nil, err
	}
	return &extractor{s: s, files: files, reader: reader, provider: p, limit: core.MaxBytes(s.MaxBytes)}, nil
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
	x, err := k8s.Build(k8s.Spec{Where: core.Where{File: name, MaxBytes: maxBytes}, Object: sel.Object, Container: sel.Container, Port: sel.Port, Volume: sel.Volume, Path: sel.Path}, extract.Parsers())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	reader, ok := x.(core.FileReader)
	if !ok {
		return nil, fmt.Errorf("%s: the k8s reader reads no bytes it is handed", key)
	}
	return reader, nil
}

// extractor runs one entry of the kind.
type extractor struct {
	s        Spec
	files    core.Files
	reader   core.FileReader
	provider provider.Provider
	limit    int64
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
	files, err := readFiles(ctx, Key, root, x.files, x.limit)
	if err != nil || len(files) == 0 {
		return []check.Value{}, err
	}
	objs, err := render(ctx, Key, x.provider, provider.Source{Dir: x.s.Dir, Files: files, Settings: x.s.settings(), MaxBytes: x.limit})
	if err != nil {
		return nil, err
	}
	return valuesIn(Key, x.reader, objs)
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
// key, each at the file its object came from, line 0.
func valuesIn(key string, reader core.FileReader, objs []provider.Object) ([]check.Value, error) {
	stream, err := documents(key, objs)
	if err != nil {
		return nil, err
	}
	vs, err := reader.FromShared(stream, &core.Spent{})
	if err != nil {
		return nil, err
	}
	return placed(vs, objs), nil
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

// readFiles reads the files globs name under root for an entry of the kind
// key, with every check a reader's files get, at most limit bytes in all.
func readFiles(ctx context.Context, key, root string, globs core.Files, limit int64) ([]provider.File, error) {
	named, err := globs.List(ctx, root)
	if err != nil || len(named) == 0 {
		return nil, err
	}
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
		out = append(out, doc...)
		out = append(out, '\n')
	}
	return out, nil
}

// placed is vs, each at the file of the object whose line it was read on,
// line 0. Every value of the stream documents writes is on an object's
// line.
func placed(vs []check.Value, objs []provider.Object) []check.Value {
	for i := range vs {
		vs[i].At = check.Location{File: objs[vs[i].At.Line/2-1].File}
	}
	return vs
}
