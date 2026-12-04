// Package live is the live extractor: it asks a provider to read the
// objects its selector names from the running system, and reads a path in
// them as the k8s reader reads a manifest, by object, container, port and
// volume. Each value is at the path of the reply's file its object came
// in, line 0, marked as a place where no file of the repository is, since
// the object lives in the system and not in the tree (ADR 0025).
package live

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// Key is the kind's key.
const Key = "live"

// Spec is an entry of the live kind. Provider names the plugin that reads
// the live system; Object selects the objects it reads, and Container,
// Port, Volume and Path what to read in them, as the k8s kind's do.
// MaxBytes bounds the objects the read returns, 0 for the default.
type Spec struct {
	Provider  string     `json:"provider"`
	Object    k8s.Object `json:"object"`
	Container string     `json:"container,omitempty"`
	Port      string     `json:"port,omitempty"`
	Volume    string     `json:"volume,omitempty"`
	Path      string     `json:"path,omitempty"`
	MaxBytes  int64      `json:"max_bytes,omitempty"`
	// Pinned, when set, names the manifests that pin the images of the
	// pods Object selects, and the entry returns each container whose
	// confirmed digest is not its pin's, in place of Path (ADR 0028).
	Pinned *core.Where `json:"pinned,omitempty"`
}

// Place is s with its pinned manifests as core.Where.Place writes them:
// the rest of a live entry names no file of the repository, so all of it
// decides what it reads.
func Place(s Spec) Spec {
	if s.Pinned != nil {
		p := s.Pinned.Place()
		s.Pinned = &p
	}
	return s
}

// Resolve is s with its max_bytes, and its pinned manifests', written out,
// for errata list.
func Resolve(s Spec) Spec {
	s.MaxBytes = core.MaxBytes(s.MaxBytes)
	if s.Pinned != nil {
		p := s.Pinned.Resolved()
		s.Pinned = &p
	}
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, as the k8s kind's are, read from the live system through s's
// provider, so only a live rule that names it may hold the entry.
func Describe(s Spec) check.Description {
	return check.Description{Label: Key, NotLiteral: true, MaxBytes: s.MaxBytes, Scope: check.ScopeLive, Provider: s.Provider}
}

// stream is the name the k8s reader gives the objects it reads, in a
// message about one of them; no file of that name is read.
const stream = "live objects"

// Build checks s and returns its extractor, which reads through p, the
// provider s names. A provider that is not installed is one all the same,
// whose Lacks says how to install it, and the extractor fails saying so.
func Build(s Spec, p provider.Provider) (check.Extractor, error) {
	switch {
	case s.Provider == "":
		return nil, fmt.Errorf("%s: provider names no plugin; write the provider that reads the live system, such as kubernetes", Key)
	case p == nil:
		return nil, fmt.Errorf("%s: no provider %s was loaded", Key, s.Provider)
	case s.MaxBytes < 0:
		return nil, fmt.Errorf("%s: max_bytes must not be negative", Key)
	case s.Pinned != nil:
		x, err := buildPinned(s)
		if err != nil {
			return nil, err
		}
		x.provider = p
		return x, nil
	}
	x, err := k8s.Build(k8s.Spec{Where: core.Where{File: stream, MaxBytes: s.MaxBytes}, Object: s.Object, Container: s.Container, Port: s.Port, Volume: s.Volume, Path: s.Path}, extract.Parsers())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Key, err)
	}
	reader, ok := x.(core.FileReader)
	if !ok {
		return nil, fmt.Errorf("%s: the k8s reader reads no bytes it is handed", Key)
	}
	return &extractor{s: s, reader: reader, provider: p}, nil
}

// extractor runs one entry of the kind.
type extractor struct {
	s        Spec
	reader   core.FileReader
	provider provider.Provider
}

// Extract is ExtractWith: the extractor reads no other extractor's values.
func (x *extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith reads the objects the spec selects from the live system and
// returns the values the path selects in them. A provider that cannot be
// reached at all fails with check.Unreached, which skips the rule. A
// selector that matches no object fails, so the rule is unknown whatever
// allow_empty says: the check names an object the system should hold, and
// the claim was not tested.
func (x *extractor) ExtractWith(ctx context.Context, _ string, _ map[string][]check.Value) ([]check.Value, error) {
	r, why := readerOf(x.provider)
	if why != "" {
		return nil, fmt.Errorf("%s: %s", Key, why)
	}
	rd := reads{r: r, name: x.provider.Name(), namespace: x.s.Object.Namespace, maxBytes: core.MaxBytes(x.s.MaxBytes)}
	objs, err := rd.selected(ctx, x.s.Object)
	if err != nil {
		return nil, err
	}
	text, err := documents(objs)
	if err != nil {
		return nil, err
	}
	vs, err := x.reader.FromShared(text, &core.Spent{})
	if err != nil {
		return nil, err
	}
	return placed(vs, objs), nil
}

// where is the rest of o's selector after its kind, for a message.
func where(o k8s.Object) string {
	var out string
	if o.APIVersion != "" {
		out += fmt.Sprintf(", apiVersion %q", o.APIVersion)
	}
	if o.Namespace != "" {
		out += fmt.Sprintf(", namespace %q", o.Namespace)
	}
	if o.Name != "" {
		out += fmt.Sprintf(", name %q", o.Name)
	}
	return out
}

// readerOf is p as a Reader, or why it cannot read: an Explained
// provider's own word, which names a plugin that is not installed and the
// command that installs it, else that p reads no live system.
func readerOf(p provider.Provider) (provider.Reader, string) {
	if e, ok := p.(provider.Explained); ok {
		if why := e.Lacks("read"); why != "" {
			return nil, why
		}
	}
	r, ok := p.(provider.Reader)
	if !ok || !p.Capabilities().Read {
		return nil, "provider " + p.Name() + " does not read"
	}
	return r, ""
}

// documents are objs as one YAML stream the k8s reader parses: each object
// as JSON on a line of its own, after a --- line, so object i is on line
// 2i+2.
func documents(objs []provider.Object) ([]byte, error) {
	var out []byte
	for _, o := range objs {
		doc, err := json.Marshal(o.Doc)
		if err != nil {
			return nil, fmt.Errorf("%s: the object %s %s from %s: %w", Key, o.Kind, o.Name, o.File, err)
		}
		out = append(out, "---\n"...)
		out = append(out, doc...)
		out = append(out, '\n')
	}
	return out, nil
}

// placed is vs, each at the reply path of the object whose line it was
// read on, line 0, marked Missing: no file of the repository is there.
func placed(vs []check.Value, objs []provider.Object) []check.Value {
	for i := range vs {
		vs[i].At = check.Location{File: objs[vs[i].At.Line/2-1].File, Missing: true}
	}
	return vs
}
