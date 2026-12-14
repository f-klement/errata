package k8s

import (
	"context"
	"fmt"
	"regexp"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
)

// Pin is the image one container of a workload in a manifest names, with
// the object and the container it holds for.
type Pin struct {
	APIVersion string
	Kind       string
	// Namespace is the namespace the object writes, or "" where it writes
	// none or a null: kubectl's context, a kustomization or an Argo destination then
	// decides it, outside the file.
	Namespace string
	Name      string
	// Group is the key the container is written under in the pod spec:
	// containers, initContainers or ephemeralContainers.
	Group     string
	Container string
	// Image is the image as the file writes it, at its line, not literal
	// where a template file computes it.
	Image check.Value
}

// Pins reads the manifests a where names, File or the Files a list or a
// glob names, with the bounds of the k8s kind.
type Pins struct {
	w core.Where
	p core.Parsers
}

// NewPins checks w as the k8s kind checks its own, so a file outside the
// repository or a negative max_bytes is refused when the config loads.
func NewPins(w core.Where, p core.Parsers) (Pins, error) {
	if _, err := buildPins(w, p, &[]Pin{}); err != nil {
		return Pins{}, err
	}
	return Pins{w: w, p: p}, nil
}

// Read returns the image of every container, init container and
// ephemeral container of every workload object of the manifests under
// root, file by file and in each file in the order workload.Of walks them.
// A container with no image, a null one or the empty string gives no pin,
// as Kubernetes leaves it to a controller to fill in; one that is not a
// string is an error, as the API server refuses it.
func (ps Pins) Read(ctx context.Context, root string) ([]Pin, error) {
	var out []Pin
	x, err := buildPins(ps.w, ps.p, &out)
	if err != nil {
		return nil, err
	}
	if _, err := x.Extract(ctx, root); err != nil {
		return nil, err
	}
	return out, nil
}

// PinsOf returns the pins of data, objects a render returned as one YAML
// stream rather than a file of the repository, with the bounds and the
// refusals Read holds a manifest to. Each image is at its line in data, and
// a message names name, which the caller chooses so that no suffix of it
// reads as a template's or a JSON file's: the stream is YAML whatever file
// its objects came from, and a template's marks would hold the rendered
// text to tags it no longer has.
func PinsOf(name string, data []byte, maxBytes int64, p core.Parsers) ([]Pin, error) {
	var out []Pin
	x := pins{extractor: extractor{Source: core.Source{File: name, Limit: core.MaxBytes(maxBytes)}, parsers: p}, sink: &out}
	if _, err := x.FromShared(data, &core.Spent{}); err != nil {
		return nil, err
	}
	return out, nil
}

// buildPins is the extractor of w whose files each add their pins to sink.
func buildPins(w core.Where, p core.Parsers, sink *[]Pin) (check.Extractor, error) {
	return buildScoped(w, p, func(substitutes bool) core.BuildOne {
		return func(src core.Source, inSet bool) (core.FileReader, error) {
			return pins{extractor: extractor{Source: src, parsers: p, inSet: inSet, substitutes: substitutes}, sink: sink}, nil
		}
	})
}

// pins reads one manifest's pins into sink.
type pins struct {
	extractor
	sink *[]Pin
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x pins) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the manifest under root.
func (x pins) Extract(ctx context.Context, root string) ([]check.Value, error) {
	e, err := x.scoped(ctx, root)
	if err != nil {
		return nil, err
	}
	x.extractor = e
	return core.ExtractOne(ctx, root, x.Source, x)
}

// FromShared adds the pins of data, the bytes of the manifest, to the
// sink, and returns their images, so a set holds them to its bounds. An
// object with a pin is refused when it writes no name, when a template
// file or an unknown tag computes its namespace or its name, and in any
// file when either is no name the API server accepts: the pin would be
// indexed under a name no pod's owner carries, and the pods below the
// object would be passed over. A document under an unknown tag is refused
// (workload.Hidden), as it may hold such objects, and so is a workload whose
// pod spec the file only computes (workload.HiddenSpec), since it may pin
// containers errata cannot read.
func (x pins) FromShared(data []byte, spent *core.Spent) ([]check.Value, error) {
	docs, err := workload.Parse(x.Source, x.parsers, data, spent)
	if err != nil {
		return nil, err
	}
	if err := workload.Hidden(docs); err != nil {
		return nil, fmt.Errorf("%s: %w", x.File, err)
	}
	var found []Pin
	vs, names := []check.Value{}, []check.Value{}
	objs := workload.Objects(docs)
	x.markSubstituted(objs)
	for _, obj := range objs {
		if err := workload.HiddenSpec(obj, workload.Containers); err != nil {
			return nil, fmt.Errorf("%s: %w", x.File, err)
		}
		ps, is, ns, err := x.objectPins(obj)
		if err != nil {
			return nil, err
		}
		found, vs, names = append(found, ps...), append(vs, is...), append(names, ns...)
	}
	if err := x.refuseComputed(data, names); err != nil {
		return nil, err
	}
	vs, err = workload.MarkTemplated(x.File, data, vs)
	if err != nil {
		return nil, err
	}
	for i := range found {
		found[i].Image = vs[i]
	}
	*x.sink = append(*x.sink, found...)
	return vs, nil
}

// objectPins is a pin for each container of obj that names an image, the
// images, in the same order, and the namespace and the name obj writes
// when it gives a pin (written). An image is not literal when the file
// only computes obj's kind or apiVersion, or the container's name, under a
// tag errata does not know: the pin may then be another container's.
func (x pins) objectPins(obj *core.Node) ([]Pin, []check.Value, []check.Value, error) {
	meta := field(obj, "metadata")
	var found []Pin
	var vs []check.Value
	kind := notLiteral(obj) || notLiteral(field(obj, "kind")) || notLiteral(field(obj, "apiVersion"))
	for _, c := range workload.Of(obj) {
		v, ok, err := x.image(c)
		if err != nil {
			return nil, nil, nil, err
		}
		if ok {
			v.NotLiteral = v.NotLiteral || kind || notLiteral(field(c.Node, "name"))
			found = append(found, Pin{APIVersion: scalar(obj, "apiVersion"), Kind: scalar(obj, "kind"), Namespace: scalar(meta, "namespace"),
				Name: scalar(meta, "name"), Group: c.Group.Key(), Container: c.Name})
			vs = append(vs, v)
		}
	}
	if len(found) == 0 {
		return nil, nil, nil, nil
	}
	names, err := x.written(obj)
	return found, vs, names, err
}

// written is the namespace and the name obj writes, each as a value at
// its line, so refuseComputed can test them; Origin names the field. A
// namespace left out, null or empty is none, which the match refuses
// later. A name left out, null or empty is an error: the API server names
// such an object, as it does one written with generateName, and no pod's
// owner carries the name "". A number or a boolean is an error too
// (writtenName).
func (x pins) written(obj *core.Node) ([]check.Value, error) {
	meta := field(obj, "metadata")
	name := field(meta, "name")
	if !set(name) {
		return nil, fmt.Errorf("%s: line %d: an object with a pin writes no name, as one written with generateName does, so errata cannot tell which pods it pins; write metadata.name, or leave the file out of pinned", x.File, lineOf(meta, obj))
	}
	tagged := notLiteral(obj) || notLiteral(meta)
	var out []check.Value
	if ns := field(meta, "namespace"); set(ns) {
		v, err := x.writtenName(ns, "namespace", tagged)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	v, err := x.writtenName(name, "name", tagged)
	return append(out, v), err
}

// writtenName is n, a namespace or a name set to a scalar, as a value at its
// line, and an error for a number or a boolean: kubectl sends it as one,
// and the API server refuses the object, so the pin would name an object
// the file cannot make. `!!str 123` is a string and passes. It is an error
// too when the file only computes n, or tagged, its holder, under a tag
// errata does not know, as for a template file's (refuseComputed).
func (x pins) writtenName(n *core.Node, origin string, tagged bool) (check.Value, error) {
	if tagged || n.NotLiteral {
		return check.Value{}, fmt.Errorf("%s: line %d: the file only computes the %s of an object with a pin, under a tag errata does not know, so errata cannot tell which pods it pins; write the %s literally, or leave the file out of pinned", x.File, n.Line, origin, origin)
	}
	if what := notString(n); what != "" {
		return check.Value{}, fmt.Errorf("%s: line %d: the %s of an object with a pin is %s, and the API server refuses the object: a %s is a string, so quote it, or leave the file out of pinned", x.File, n.Line, origin, what, origin)
	}
	return x.at(n, origin), nil
}

// set is whether n is a scalar that is neither null nor empty.
func set(n *core.Node) bool {
	return n != nil && n.Shape == core.Scalar && n.Type != core.TypeNull && n.Text != ""
}

// lineOf is the line meta starts on, or obj's where it writes no metadata.
func lineOf(meta, obj *core.Node) int {
	if meta != nil {
		return meta.Line
	}
	return obj.Line
}

// at is n as a value of the file at its line, with origin.
func (x pins) at(n *core.Node, origin string) check.Value {
	return check.Value{Text: n.Text, At: check.Location{File: x.File, Line: n.Line}, Origin: origin}
}

// refuseComputed is an error for the first of names, an object's namespace
// or name, that a template file computes or that is no name the API server
// accepts, and nil when there is none.
func (x pins) refuseComputed(data []byte, names []check.Value) error {
	names, err := workload.MarkTemplated(x.File, data, names)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := x.refuseName(n); err != nil {
			return err
		}
	}
	return nil
}

// refuseName is an error for n when a template computes it or holds it in
// a block, or when it is no name the API server takes: a namespace is a
// DNS-1123 label and the name of a workload a DNS-1123 subdomain. No such
// name holds the {, <, $ or ~ of a template's text, so a plain .yaml of a
// Helm chart is refused too, while every name a cluster holds passes.
func (x pins) refuseName(n check.Value) error {
	if n.NotLiteral {
		return fmt.Errorf("%s: line %d: %s of an object with a pin, so errata cannot tell which pods it pins; write the %s literally, or leave the file out of pinned", x.File, n.At.Line, x.how(n), n.Origin)
	}
	if !validName(n) {
		return fmt.Errorf("%s: line %d: the %s %s of an object with a pin is no name the API server takes, as a template's text is not, so errata cannot tell which pods it pins; write the %s literally, or leave the file out of pinned", x.File, n.At.Line, n.Origin, core.Quote(n.Text), n.Origin)
	}
	return nil
}

// how says why the template file leaves n not literal: its text holds the
// engine's tags, or it sits inside one of the engine's blocks, such as
// {% if %}, which the rendered file may not hold.
func (x pins) how(n check.Value) string {
	if core.TemplateNotLiteral(x.File, nil)(&core.Entry{Value: []byte(n.Text)}) {
		return fmt.Sprintf("the template computes the %s %s", n.Origin, core.Quote(n.Text))
	}
	return fmt.Sprintf("the %s %s sits inside a template block, which the rendered file may not hold", n.Origin, core.Quote(n.Text))
}

// dnsLabel is a DNS-1123 label, the form of a namespace; a DNS-1123
// subdomain, the name of every workload kind, is such labels joined by
// dots.
var (
	dnsLabel     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	dnsSubdomain = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// validName is whether n, a namespace or a name, is one the API server
// takes: a label of 63 bytes at most, or a subdomain of 253.
func validName(n check.Value) bool {
	if n.Origin == "namespace" {
		return len(n.Text) <= 63 && dnsLabel.MatchString(n.Text)
	}
	return len(n.Text) <= 253 && dnsSubdomain.MatchString(n.Text)
}
