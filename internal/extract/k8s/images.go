package k8s

import (
	"context"
	"fmt"
	"path"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
)

// imageChoice is how the image kind chooses the k8s reader: by a manifest
// extension kubectl reads, .yaml, .yml or .json, a template suffix taken
// off, after every reader whose name test is narrower. A file of that name
// that is no manifest holds no workload and gives no value.
var imageChoice = check.ImageChoice{Order: 90, Chooses: manifest}

// manifest reports whether file has an extension kubectl reads a manifest
// under, once a template suffix comes off (core.Untemplated).
func manifest(file string) bool {
	switch path.Ext(core.Untemplated(file)) {
	case ".yaml", ".yml", ".json":
		return true
	}
	return false
}

// imageRead is the image kind's reader of file: Images'.
func imageRead(file string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	return Images(file, maxBytes, p)
}

// Images builds the extractor of every container image the workloads of
// the manifest file name: the image of each container, init container and
// ephemeral container of each object's pod spec (workload.Of), with the
// object and the container as its origin (workload.Origin): object by
// object in the file's order, and in each in the order workload.Of walks
// the containers. A container with no image, a null one or the empty
// string gives no value, as Kubernetes leaves it to a controller to fill in; one that is not a
// string is refused, as the API server refuses it. A value a template file
// computes is not literal. The image extractor builds it.
func Images(file string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	src, err := core.OneFile{File: file, MaxBytes: maxBytes}.Check(kindKey)
	if err != nil {
		return nil, err
	}
	return images{extractor{Source: src, parsers: p}}, nil
}

// images is a built reader of a manifest's container images.
type images struct{ extractor }

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x images) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the manifest under root and returns its images.
func (x images) Extract(ctx context.Context, root string) ([]check.Value, error) {
	e, err := x.scoped(ctx, root)
	if err != nil {
		return nil, err
	}
	x.extractor = e
	return core.ExtractOne(ctx, root, x.Source, x)
}

// FromShared returns the images in data, the bytes of the manifest. A file
// whose workloads name none says so (check.NoValue). A workload whose pod
// spec the file only computes is refused (workload.HiddenSpec), since it
// may name images errata cannot read.
func (x images) FromShared(data []byte, spent *core.Spent) ([]check.Value, error) {
	docs, err := workload.Parse(x.Source, x.parsers, data, spent)
	if err != nil {
		return nil, err
	}
	out := []check.Value{}
	objs := workload.Objects(docs)
	x.markSubstituted(objs)
	for _, obj := range objs {
		if err := workload.HiddenSpec(obj, workload.Containers); err != nil {
			return nil, fmt.Errorf("%s: %w", x.File, err)
		}
		for _, c := range workload.Of(obj) {
			v, ok, err := x.image(c)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if len(out) == core.MaxValues {
				return nil, fmt.Errorf("%s: the file names more than %d images, the limit", x.File, core.MaxValues)
			}
			v.Origin = workload.Origin(obj, c)
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, &check.NoValue{Reason: x.File + ": no container of its workloads names an image"}
	}
	return workload.MarkTemplated(x.File, data, out)
}

// image is the image c names, ok false for none, a null or the empty
// string, and an error for a mapping, a sequence, a number or a boolean.
// Images and Pins both read it. An image under a tag errata does not know
// is not literal, as the parse marks it; workload.MarkTemplated marks a template's.
func (x extractor) image(c workload.Container) (check.Value, bool, error) {
	n := c.Node.Field["image"]
	if n == nil || n.Shape == core.Scalar && (n.Type == core.TypeNull || n.Text == "") {
		return check.Value{}, false, nil
	}
	if what := notString(n); what != "" {
		return check.Value{}, false, fmt.Errorf("%s: line %d: the image of container %s is %s, and the API server refuses the object: an image is a string, so quote it", x.File, n.Line, core.Quote(c.Name), what)
	}
	return check.Value{Text: n.Text, At: check.Location{File: x.File, Line: n.Line}, NotLiteral: n.NotLiteral}, true, nil
}

// notString names what n is when it is no string: a mapping, a sequence, a
// number or a boolean. It is "" for a string.
func notString(n *core.Node) string {
	switch {
	case n.Shape == core.Mapping:
		return "a mapping"
	case n.Shape == core.Sequence:
		return "a sequence"
	case n.Type == core.TypeNumber:
		return "a number"
	case n.Type == core.TypeBool:
		return "a boolean"
	}
	return ""
}
