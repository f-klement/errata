package live

import (
	"context"
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/imageref"
	"github.com/f-klement/errata/internal/provider"
)

// buildPinned is the extractor of a spec with pinned: the pods its object
// selects, each container's running image compared with the image the
// manifests pinned names pin for it (ADR 0028).
func buildPinned(s Spec, sel k8s.Object) (*pinnedExtractor, error) {
	switch {
	case s.Path != "" || s.Container != "" || s.Port != "" || s.Volume != "":
		return nil, fmt.Errorf("%s: pinned compares each container's image itself; leave out path, container, port and volume", Key)
	case sel.Kind != "Pod" || sel.APIVersion != "" && sel.APIVersion != "v1":
		return nil, fmt.Errorf("%s: pinned reads pods; write object.kind: Pod, and apiVersion v1 or none", Key)
	}
	pins, err := k8s.NewPins(*s.Pinned, extract.Parsers())
	if err != nil {
		return nil, fmt.Errorf("%s: pinned: %w", Key, err)
	}
	return &pinnedExtractor{s: s, sel: sel, pins: pins}, nil
}

// pinnedExtractor runs one entry with pinned, whose object selects sel.
// provider is set by Build.
type pinnedExtractor struct {
	s        Spec
	sel      k8s.Object
	pins     k8s.Pins
	provider provider.Provider
}

// Extract is ExtractWith: the extractor reads no other extractor's values.
func (x *pinnedExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith reads the pods and the manifests and returns a value for each
// container of a pod whose spec names, as the runtime confirms, another
// digest than its manifest pins: at the pin, its text the pin's, its
// origin the pod, the container and both digests. A pin that names no
// digest is a value too, unpinned, and one errata cannot read as a
// reference is a value not literal. A pod that runs an image errata cannot
// tell from the pinned one fails the extractor, and so do a selector that
// no pinned pod matches and a pod above which a manifest writes an object
// with no namespace.
func (x *pinnedExtractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	if err := unwitnessed(ctx, "pinned"); err != nil {
		return nil, err
	}
	r, why := readerOf(x.provider)
	if why != "" {
		return nil, fmt.Errorf("%s: %s", Key, why)
	}
	rd := reads{r: r, name: x.provider.Name(), namespace: x.sel.Namespace, maxBytes: core.MaxBytes(x.s.MaxBytes)}
	objs, err := rd.selected(ctx, x.sel)
	if err != nil {
		return nil, err
	}
	pins, err := x.pins.Read(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("%s: pinned: %w", Key, err)
	}
	return compareAll(ctx, &rd, podsOf(objs), indexPins(pins))
}

// reads asks the provider for objects, each read bounded by maxBytes and in
// namespace, the pods' own, or every namespace for "".
type reads struct {
	r         provider.Reader
	name      string
	namespace string
	maxBytes  int64
}

// read returns the objects q selects. A gap is check.Unreached, which
// skips the rule.
func (rd reads) read(ctx context.Context, q provider.Query) ([]provider.Object, error) {
	q.MaxBytes = rd.maxBytes
	objs, gap, err := rd.r.ReadObjects(ctx, q)
	switch {
	case gap != "":
		return nil, &check.Unreached{Gap: gap}
	case err != nil:
		return nil, fmt.Errorf("%s: %s could not read the live objects: %w", Key, rd.name, err)
	}
	return objs, nil
}

// selected is the objects o selects, read as read reads them. None is an
// error whatever allow_empty says: a live check names objects the system
// should hold.
func (rd reads) selected(ctx context.Context, o k8s.Object) ([]provider.Object, error) {
	objs, err := rd.read(ctx, provider.Query{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name})
	if err == nil && len(objs) == 0 {
		err = fmt.Errorf("%s: %s holds no object of kind %q%s; a live check names objects the system should hold, so allow_empty does not apply", Key, rd.name, o.Kind, where(o))
	}
	return objs, err
}

// compareAll compares every running container of pods with its pin, and
// fails when none of pods is pinned at all, so a files glob that names no
// manifest of theirs is not a pass.
func compareAll(ctx context.Context, rd *reads, pods []pod, idx pinIndex) ([]check.Value, error) {
	owners := ownerIndex{}
	out := []check.Value{}
	pinned := 0
	for _, p := range pods {
		w, err := owners.pinnedOwner(ctx, rd, p, idx)
		if err != nil {
			return nil, err
		}
		if w == nil {
			continue
		}
		pinned++
		vs, err := p.compare(w, idx)
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	if pinned == 0 {
		return nil, fmt.Errorf("%s: none of the %d pods read is pinned by the files pinned names; name the manifests of their workloads, each writing the pods' namespace", Key, len(pods))
	}
	return out, nil
}

// compare is a value for each running container of p whose pin in w
// disagrees with what it runs, or is unpinned or not literal.
func (p pod) compare(w *workloadKey, idx pinIndex) ([]check.Value, error) {
	var out []check.Value
	for _, c := range p.running {
		pins := idx.pins[containerKey{w: *w, group: c.group, name: c.name}]
		switch {
		case len(pins) == 0:
			continue
		case len(pins) > 1:
			return nil, fmt.Errorf("%s: %s container %s is pinned twice, at %s and at %s; name one manifest of it in pinned", Key, p, core.Quote(c.name), at(pins[0].Image.At), at(pins[1].Image.At))
		}
		v, ok, err := p.against(c, pins[0].Image)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, v)
		}
	}
	return out, nil
}

// against compares c, a running container of p, with pin. ok is false when
// they agree. A pin errata cannot read is a value not literal; a pin that
// names no digest, unpinned, is a value; so is a container whose spec
// names another digest the runtime confirms, which may be another image
// or one platform's manifest of the pinned index. Where the cluster does
// not say which digest the container was started from, it is an error.
func (p pod) against(c container, pin check.Value) (check.Value, bool, error) {
	v := check.Value{Text: pin.Text, At: pin.At}
	who := fmt.Sprintf("%s container %s", p, core.Quote(c.name))
	if pin.NotLiteral {
		v.NotLiteral, v.Origin = true, who+"; the pin is not literal, so errata compares nothing"
		return v, true, nil
	}
	ref, err := imageref.Parse(pin.Text)
	if err != nil {
		v.NotLiteral, v.Origin = true, who+"; the pin is no image reference errata reads, so it compares nothing: "+core.ClipError(err).Error()
		return v, true, nil
	}
	if ref.Digest == "" {
		v.Origin = who + ", which runs " + c.held() + "; the pin names a tag and no digest: unpinned, so errata compares nothing"
		return v, true, nil
	}
	started, known := c.started()
	switch {
	case c.runs() == ref.Digest || known && started == ref.Digest:
		return check.Value{}, false, nil
	case known:
		v.Origin = who + ", whose spec names " + started + " where git pins " + ref.Digest + ", as the runtime confirms; " + started + " may be another image, or one platform's manifest of the index " + ref.Digest
		return v, true, nil
	}
	return check.Value{}, false, unconfirmed(who, c, pin.At, ref.Digest)
}

// unconfirmed is the error for c, the container who names, whose runtime
// does not say it was started from g, the digest pinned at pin: errata
// cannot tell from the cluster whether what it runs is g's. When the spec
// names g already, the runtime does not confirm it; otherwise the spec
// can name g so the runtime confirms it.
func unconfirmed(who string, c container, pin check.Location, g string) error {
	fix := "name the pinned digest in the pod's image"
	if digestOf(c.spec) == g {
		fix = "the runtime does not confirm the spec's digest: its status image " + core.Quote(c.status) + " does not name " + g
	}
	return fmt.Errorf("%s: %s, whose spec names %s, runs %s, and %s pins %s: errata cannot tell from the cluster whether that is the image %s names, such as one platform's manifest of an index, without asking the registry; %s", Key, who, core.Quote(c.spec), c.held(), at(pin), g, g, fix)
}

// at is l as a message names a place in the repository: file:line.
func at(l check.Location) string { return fmt.Sprintf("%s:%d", l.File, l.Line) }

// String names the pod for a message: pod "prod/api-7d9f8c-x2v".
func (p pod) String() string { return "pod " + core.Quote(p.namespace+"/"+p.name) }

// trimScheme is the image ID id without the scheme the docker shim writes
// before it: docker-pullable:// before a repository digest, docker://
// before an image's own ID.
func trimScheme(id string) string {
	for _, s := range []string{"docker-pullable://", "docker://"} {
		if rest, ok := strings.CutPrefix(id, s); ok {
			return rest
		}
	}
	return id
}
