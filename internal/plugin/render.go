package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/provider"
)

// renderSpec is the spec of the render request Render sends: the
// directory to render and the provider's settings, in their order, and
// for a render whose objects a predict applies next, that predict's spec.
type renderSpec struct {
	Dir      string       `json:"dir"`
	Settings []setting    `json:"settings"`
	Predict  *predictSpec `json:"predict,omitempty"`
}

// setting is one of a render's settings, as the spec writes it.
type setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Render renders src through the plugin. It sends a render request whose
// spec holds src's directory and settings, and for a render a predict
// follows, the predict's settings, and whose files are src's. The
// plugin replies with a file for each source that rendered objects, under
// that source's path, holding them as YAML documents; Render reads each
// document as one object from that file, and holds them to src
// (provider.Source.Check). An object the plugin marks with
// wire.NotLiteralAnnotation is not literal, one it marks with
// wire.NotLiteralPathsAnnotation has those marks (paths), and each mark
// is removed.
func (v *Provider) Render(ctx context.Context, src provider.Source) ([]provider.Object, error) {
	spec := renderSpec{Dir: src.Dir, Settings: settingsOf(src.Settings)}
	if src.Applied {
		spec.Predict = &predictSpec{Settings: settingsOf(src.Predict)}
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	out, err := v.RenderFiles(ctx, raw, wireFiles(src.Files), src.MaxBytes)
	if err != nil {
		return nil, err
	}
	objs, err := v.objectsOf("rendered", out)
	if err != nil {
		return nil, err
	}
	if err := src.Check(objs); err != nil {
		return nil, fmt.Errorf("plugin %s: %w", v.p.exe.label, err)
	}
	return objs, nil
}

// predictSpec is the spec of the predict request Predict sends: the
// provider's settings, in their order, and those of the render the objects
// came from, when they came from one.
type predictSpec struct {
	Settings []setting `json:"settings"`
	Render   []setting `json:"render,omitempty"`
}

// Predict asks the plugin what an apply of p's files would store. It sends
// a predict request whose spec holds p's settings and whose files are p's,
// the objects an apply would send. The plugin replies, as to a render, with
// a file for each file an object came from, holding the objects the live
// system would store as YAML documents, or with a gap, which Predict
// returns, or with a refusal, which it returns as a *provider.Refused; it
// holds the objects, and the refused ones, to p (provider.Prediction.Check
// and CheckRefused).
func (v *Provider) Predict(ctx context.Context, p provider.Prediction) ([]provider.Object, string, error) {
	raw, err := json.Marshal(predictSpec{Settings: settingsOf(p.Settings), Render: settingsOf(p.Render)})
	if err != nil {
		return nil, "", err
	}
	out, gap, err := v.PredictFiles(ctx, raw, wireFiles(p.Files), p.MaxBytes)
	if err != nil || gap != "" {
		return nil, gap, v.heldRefusal(p, err)
	}
	objs, err := v.objectsOf("predicted", out)
	if err != nil {
		return nil, "", err
	}
	if err := p.Check(objs); err != nil {
		return nil, "", fmt.Errorf("plugin %s: %w", v.p.exe.label, err)
	}
	return objs, "", nil
}

// heldRefusal is err, a predict's, but a refusal whose objects break p's
// rules (provider.Prediction.CheckRefused) is an error that says so: a
// refusal makes a rule false, so errata takes one only of the objects it
// sent.
func (v *Provider) heldRefusal(p provider.Prediction, err error) error {
	var r *provider.Refused
	if !errors.As(err, &r) {
		return err
	}
	if bad := p.CheckRefused(r); bad != nil {
		return fmt.Errorf("plugin %s: %w", v.p.exe.label, bad)
	}
	return r
}

// settingsOf is ss as a spec writes them.
func settingsOf(ss []provider.Setting) []setting {
	out := make([]setting, len(ss))
	for i, s := range ss {
		out[i] = setting{Key: s.Key, Value: s.Value}
	}
	return out
}

// wireFiles are fs as a request sends them.
func wireFiles(fs []provider.File) []wire.File {
	out := make([]wire.File, len(fs))
	for i, f := range fs {
		out[i] = wire.File{Path: f.Path, Data: f.Data}
	}
	return out
}

// objectsOf are the objects of the files of a reply, each document one
// object from its file's path; how says how the plugin made them, rendered
// or predicted, for a message.
func (v *Provider) objectsOf(how string, files []wire.File) ([]provider.Object, error) {
	var objs []provider.Object
	for _, f := range files {
		got, err := objects(f, v.p.desc.Protocol)
		if err != nil {
			return nil, fmt.Errorf("plugin %s %s %s: %w", v.p.exe.label, how, f.Path, err)
		}
		objs = append(objs, got...)
	}
	return objs, nil
}

// objects are the YAML documents of f, a reply's file in protocol, each an
// object from f's path, with the marks the plugin wrote (marked). An empty
// document is left out; one that is not a mapping, and marks that break
// the protocol, are refused.
func objects(f wire.File, protocol int) ([]provider.Object, error) {
	dec := yaml.NewDecoder(bytes.NewReader(f.Data))
	var out []provider.Object
	for n := 1; ; n++ {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", n, err)
		}
		if doc == nil {
			continue
		}
		meta, _ := doc["metadata"].(map[string]any)
		whole, marks, err := marked(doc, meta, protocol)
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", n, err)
		}
		out = append(out, provider.Object{
			File:       f.Path,
			APIVersion: text(doc["apiVersion"]),
			Kind:       text(doc["kind"]),
			Namespace:  text(meta["namespace"]),
			Name:       text(meta["name"]),
			Doc:        doc,
			NotLiteral: whole,
			Marks:      marks,
		})
	}
}

// marked is what the plugin's marks say of doc, an object whose metadata
// is meta, once both are removed: whether it is not literal whole, and
// else the paths it marks (pathMarks). A mark whose path is the whole
// object, or ends at a key a selector reads (provider.Selects), makes it
// whole: a rule's selector would read the value.
func marked(doc, meta map[string]any, protocol int) (bool, []string, error) {
	whole := notLiteral(meta)
	marks, err := pathMarks(meta, protocol)
	if err != nil {
		return false, nil, err
	}
	for _, m := range marks {
		if _, err := provider.Find(doc, m); err != nil {
			return false, nil, fmt.Errorf("the annotation %s: %w", wire.NotLiteralPathsAnnotation, err)
		}
		whole = whole || m == "" || provider.Selects(m)
	}
	if whole {
		return true, nil, nil
	}
	return false, marks, nil
}

// pathMarks are the paths meta, an object's metadata, marks with
// wire.NotLiteralPathsAnnotation in a reply of protocol, with the
// annotation removed as notLiteral removes its own. A reply below protocol
// 6 that holds it, and a value that is no JSON array of strings, are
// refused: errata does not read a mark it cannot place as no mark.
func pathMarks(meta map[string]any, protocol int) ([]string, error) {
	notes, _ := meta["annotations"].(map[string]any)
	raw, ok := notes[wire.NotLiteralPathsAnnotation]
	if !ok {
		return nil, nil
	}
	if protocol < wire.Protocol6 {
		return nil, fmt.Errorf("the annotation %s is protocol 6's, and the reply is in protocol %d", wire.NotLiteralPathsAnnotation, protocol)
	}
	delete(notes, wire.NotLiteralPathsAnnotation)
	if len(notes) == 0 {
		delete(meta, "annotations")
	}
	var marks []string
	s, _ := raw.(string)
	if err := json.Unmarshal([]byte(s), &marks); err != nil || marks == nil {
		return nil, fmt.Errorf("the annotation %s is %v, no JSON array of RFC 6901 pointers", wire.NotLiteralPathsAnnotation, raw)
	}
	return marks, nil
}

// notLiteral reports whether meta, an object's metadata, marks it not
// literal with wire.NotLiteralAnnotation, and removes the annotation, and
// the annotations when it was their only one, so a rule reads the object
// as the render wrote it.
func notLiteral(meta map[string]any) bool {
	notes, _ := meta["annotations"].(map[string]any)
	mark, ok := notes[wire.NotLiteralAnnotation]
	if !ok {
		return false
	}
	delete(notes, wire.NotLiteralAnnotation)
	if len(notes) == 0 {
		delete(meta, "annotations")
	}
	return mark == "true"
}

// text is v when it is a string, and empty otherwise.
func text(v any) string {
	s, _ := v.(string)
	return s
}
