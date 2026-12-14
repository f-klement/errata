// Package live is the live extractor: it asks a provider to read the
// running system. For kubernetes it asks for the objects its selector
// names, and reads a path in them as the k8s reader reads a manifest, by
// object, container, port and volume. Each value is at the path of the
// reply's file its object came in, line 0, marked as a place where no file
// of the repository is, since the object lives in the system and not in
// the tree (ADR 0025). For any other provider it sends the provider its
// own object, and reads the files of the reply with the core reader read
// names, as embedded reads a document a string holds (ADR 0007).
package live

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rendered"
)

// Key is the kind's key.
const Key = "live"

// Kubernetes is the provider whose objects a live entry selects with the
// k8s kind's selectors. Every other provider's object is its own.
const Kubernetes = "kubernetes"

// Spec is an entry of the live kind. Provider names the plugin that reads
// the live system. Object is what it reads, as the config wrote it: for
// kubernetes a k8s.Object that selects the objects, with Container, Port,
// Volume and Path what to read in them, as the k8s kind's do; for any
// other provider a mapping of the provider's own, sent to its read
// unchanged, whose reply's files Read reads. Object is kept as written,
// so a provider's own keys reach it in the config's order and no key of
// it is held to a k8s.Object's. MaxBytes bounds what the read returns, 0
// for the default.
type Spec struct {
	Provider  string          `json:"provider"`
	Object    json.RawMessage `json:"object,omitempty"`
	Read      *extract.Spec   `json:"read,omitempty"`
	Container string          `json:"container,omitempty"`
	Port      string          `json:"port,omitempty"`
	Volume    string          `json:"volume,omitempty"`
	Path      string          `json:"path,omitempty"`
	// As, Fields and ObjectFields hand over each node a kubernetes
	// entry's selectors choose whole, as the k8s kind's do.
	As           string            `json:"as,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
	ObjectFields map[string]string `json:"object_fields,omitempty"`
	MaxBytes     int64             `json:"max_bytes,omitempty"`
	// Pinned, when set, names the manifests that pin the images of the
	// pods Object selects, or the chart whose render does, and the entry
	// returns each container whose confirmed digest is not its pin's, in
	// place of Path (ADR 0028).
	Pinned *Pinned `json:"pinned,omitempty"`
	// Orphans, when set, names a reconciler, and the entry returns each
	// object it tracks that the checked commit no longer holds, in place
	// of Object and Path.
	Orphans *Orphans `json:"orphans,omitempty"`
	// Hosts, when set, names the hosts an entry of a provider other than
	// kubernetes reads its object on, once each, as the object's host
	// (hosts.go).
	Hosts *Hosts `json:"hosts,omitempty"`
}

// Place is s with its pinned manifests as core.Where.Place writes them:
// the rest of a live entry names no file of the repository, so all of it
// decides what it reads.
func Place(s Spec) Spec {
	s.Path = kubernetesPath(s)
	if s.Pinned != nil {
		p := *s.Pinned
		p.Where = p.Place()
		s.Pinned = &p
	}
	return s
}

// Resolve is s with its max_bytes, and its pinned manifests', written out,
// and its pinned render's settings copied, for errata list.
func Resolve(s Spec) Spec {
	s.MaxBytes = core.MaxBytes(s.MaxBytes)
	s.Path = kubernetesPath(s)
	s.Fields = maps.Clone(s.Fields)
	s.ObjectFields = maps.Clone(s.ObjectFields)
	if s.Pinned != nil {
		p := *s.Pinned
		p.Where = p.Resolved()
		if p.Render != nil {
			r := rendered.Cloned(*p.Render)
			p.Render = &r
		}
		s.Pinned = &p
	}
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, as the k8s kind's are, read from the live system through s's
// provider, so only a live rule that names it may hold the entry.
// An entry of another provider's object returns what its reader returns.
func Describe(s Spec) check.Description {
	if s.Provider != Kubernetes && s.Read != nil {
		d := s.Read.Describe()
		d.Label, d.MaxBytes, d.Scope, d.Provider = Key, s.MaxBytes, check.ScopeLive, s.Provider
		if s.Hosts != nil {
			d.Hosts = true
			if s.Hosts.From != "" && !slices.Contains(d.Reads, s.Hosts.From) {
				d.Reads = append(slices.Clone(d.Reads), s.Hosts.From)
			}
		}
		return d
	}
	shape, fields := core.TreeShape(s.As, s.Fields, s.ObjectFields)
	return check.Description{Label: Key, NotLiteral: true, Shape: shape, Fields: fields, MaxBytes: s.MaxBytes, Scope: check.ScopeLive, Provider: s.Provider}
}

// kubernetesPath is the path s reads, k8s.PathOf its as and path, for an
// entry of kubernetes that reads a path: one with no pinned and no orphans,
// which take no path. Any other entry's path is its own.
func kubernetesPath(s Spec) string {
	if s.Provider != Kubernetes || s.Pinned != nil || s.Orphans != nil {
		return s.Path
	}
	return k8s.PathOf(s.As, s.Path)
}

// stream is the name the k8s reader gives the objects it reads, in a
// message about one of them; no file of that name is read.
const stream = "live objects"

// Build checks s and returns its extractor, which reads through p, the
// provider s names. A provider that is not installed is one all the same,
// whose Lacks says how to install it, and the extractor fails saying so.
func Build(s Spec, p provider.Provider) (check.Extractor, error) {
	return BuildWith(s, func(name string) provider.Provider {
		if name == s.Provider {
			return p
		}
		return nil
	})
}

// BuildWith is Build with providerOf, the provider of each name, or nil
// for none: the one s names reads, and the one its pinned render names
// renders.
func BuildWith(s Spec, providerOf func(string) provider.Provider) (check.Extractor, error) {
	p := providerOf(s.Provider)
	switch {
	case s.Provider == "":
		return nil, fmt.Errorf("%s: provider names no plugin; write the provider that reads the live system, such as kubernetes", Key)
	case p == nil:
		return nil, fmt.Errorf("%s: no provider %s was loaded", Key, s.Provider)
	case s.MaxBytes < 0:
		return nil, fmt.Errorf("%s: max_bytes must not be negative", Key)
	case s.Provider != Kubernetes:
		return buildOwn(s, p)
	}
	return buildKubernetes(s, p, providerOf)
}

// buildKubernetes is the extractor of s, an entry of kubernetes, which
// reads through p: the objects its object selects, and a path in them or
// the images pinned names, whose render providerOf finds the provider of.
func buildKubernetes(s Spec, p provider.Provider, providerOf func(string) provider.Provider) (check.Extractor, error) {
	if err := checkKubernetes(s); err != nil {
		return nil, err
	}
	if s.Orphans != nil {
		return buildOrphans(s, p)
	}
	sel, err := selector(s.Object)
	if err != nil {
		return nil, err
	}
	if s.Pinned != nil {
		x, err := buildPinned(s, sel, providerOf)
		if err != nil {
			return nil, err
		}
		x.provider = p
		return x, nil
	}
	x, err := k8s.Build(k8s.Spec{Where: core.Where{File: stream, MaxBytes: s.MaxBytes}, Object: sel, Container: s.Container, Port: s.Port, Volume: s.Volume, Path: s.Path, As: s.As, Fields: s.Fields, ObjectFields: s.ObjectFields}, extract.Parsers())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Key, err)
	}
	reader, ok := x.(core.FileReader)
	if !ok {
		return nil, fmt.Errorf("%s: the k8s reader reads no bytes it is handed", Key)
	}
	return &extractor{s: s, sel: sel, reader: reader, provider: p, settle: reconcile}, nil
}

// checkKubernetes refuses what s, an entry of kubernetes, may not hold:
// hosts, read, and as, fields and object_fields that do not load. It
// checks them under the kind's name, so a refusal reads as the yaml kind's
// does with live in place of yaml. pinned and orphans return values of
// their own, so they take none of them; fields and object_fields need as:
// record, so testing as covers them.
func checkKubernetes(s Spec) error {
	if err := checkHosts(s); err != nil {
		return err
	}
	if s.Read != nil {
		return fmt.Errorf("%s: read reads the files a provider other than kubernetes replies with; kubernetes selects objects with object's kind, apiVersion, namespace and name, and reads path in them as k8s does: leave out read", Key)
	}
	if _, err := core.CheckAs(Key, s.As); err != nil {
		return err
	}
	if _, err := core.CheckObjectFields(Key, s.As, s.Fields, s.ObjectFields); err != nil {
		return err
	}
	if (s.Pinned != nil || s.Orphans != nil) && s.As != "" {
		return fmt.Errorf("%s: pinned and orphans return values of their own; leave out as, fields and object_fields", Key)
	}
	return nil
}

// extractor runs one entry of the kind for kubernetes, whose object
// selects sel.
type extractor struct {
	s        Spec
	sel      k8s.Object
	reader   core.FileReader
	provider provider.Provider
	// settle judges the objects read by their reconciler's state
	// (settling): reconcile, or a test's own.
	settle settling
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
// the claim was not tested. The values come with check.Unsettled when the
// reconciler of the objects, judged against the checked commit of the
// repository at root, has not settled them (reconcile, ADR 0034). On a
// witness the objects are the fixture's recorded reply (onWitness) and the
// provider is not asked; on a record the recorder of ctx gets them.
func (x *extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	r, settle := provider.Reader(nil), x.settle
	if recorded, ok := onWitness(ctx, root, x.provider.Name()); ok {
		// A recorded reply holds no reconciler's state, so the witness
		// judges the objects as they stand and is never pending.
		r, settle = recorded, nil
	} else {
		var why string
		if r, why = readerOf(x.provider); why != "" {
			return nil, fmt.Errorf("%s: %s", Key, why)
		}
	}
	rd := reads{r: r, name: x.provider.Name(), namespace: x.sel.Namespace, maxBytes: core.MaxBytes(x.s.MaxBytes)}
	objs, err := rd.selected(ctx, x.sel)
	if err != nil {
		return nil, err
	}
	if err := recordObjects(ctx, x.provider.Name(), objs); err != nil {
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
	return settled(ctx, root, settle, placed(vs, objs), objs)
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
	return readsAs[provider.Reader](p)
}

// readsAs is p as an R, the interface of a read, or why it cannot read: an
// Explained provider's own word, which names a plugin that is not
// installed and the command that installs it, else that p reads no live
// system.
func readsAs[R any](p provider.Provider) (R, string) {
	var none R
	if e, ok := p.(provider.Explained); ok {
		if why := e.Lacks("read"); why != "" {
			return none, why
		}
	}
	r, ok := p.(R)
	if !ok || !p.Capabilities().Read {
		return none, "provider " + p.Name() + " does not read"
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
// read on, line 0, marked Missing: no file of the repository is there. A
// value handed over whole is placed with every node of it.
func placed(vs []check.Value, objs []provider.Object) []check.Value {
	for i := range vs {
		vs[i].At = check.Location{File: objs[vs[i].At.Line/2-1].File, Missing: true}
		vs[i].Data.MoveTo(vs[i].At)
	}
	return vs
}
