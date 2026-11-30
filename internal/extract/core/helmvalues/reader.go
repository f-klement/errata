package helmvalues

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Key is the name the image kind gives the reader of a values file, which
// a rule writes under readers: and a value's origin starts with.
const Key = "helm-values"

// Choice is how the image kind chooses the reader of a values file: by the
// names Helm and its users give one, after a Dockerfile's reader and
// before every manifest reader, since a values file is YAML too.
var Choice = check.ImageChoice{Order: 20, Chooses: Chooses}

// Chooses reports whether file is named as a chart's values are: values.yaml
// or values.yml, which helm reads from a chart, or a name that starts with
// values- or values. and ends so, such as values-prod.yaml or
// values.staging.yml, the files a helm -f names by convention.
func Chooses(file string) bool {
	base := path.Base(file)
	ext := path.Ext(base)
	if ext != ".yaml" && ext != ".yml" {
		return false
	}
	stem := strings.TrimSuffix(base, ext)
	return stem == "values" || strings.HasPrefix(stem, "values-") || strings.HasPrefix(stem, "values.")
}

// Images builds the extractor of every image the values file file names
// (Walk), reading at most maxBytes and parsing every document of it with
// p.YAML. The image extractor builds it.
func Images(file string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	src, err := core.OneFile{File: file, MaxBytes: maxBytes}.Check(Key)
	if err != nil {
		return nil, err
	}
	return extractor{Source: src, yaml: p.YAML}, nil
}

// extractor is a built reader of a values file.
type extractor struct {
	core.Source
	yaml func(data []byte, expanded int) ([]*core.Node, int, error)
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the values file under root and returns its images.
func (x extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return core.ExtractOne(ctx, root, x.Source, x)
}

// FromShared returns the images in data, the bytes of the values file, in
// the order of its documents. A file that names none says so
// (check.NoValue); one that does not parse is refused.
func (x extractor) FromShared(data []byte, spent *core.Spent) ([]check.Value, error) {
	if err := x.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, err
	}
	docs, expanded, err := x.yaml(data, spent.Expanded)
	spent.Expanded = expanded
	if err != nil {
		return nil, spent.SharedAliases(fmt.Errorf("%s: %w", x.File, err))
	}
	var out []check.Value
	for _, doc := range docs {
		vs, err := Walk(doc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", x.File, err)
		}
		if len(out)+len(vs) > core.MaxValues {
			return nil, fmt.Errorf("%s: the values name more than %d images, the limit", x.File, core.MaxValues)
		}
		for _, v := range vs {
			v.At.File = x.File
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, &check.NoValue{Reason: x.File + ": the values name no image"}
	}
	return out, nil
}
