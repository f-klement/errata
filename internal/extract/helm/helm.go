// Package helm is the helm extractor: a path in what a Helm chart's files
// state, read as Helm reads them but never rendered. It reads the chart's
// values, its values.yaml with the values files a rule lists merged over it
// in Helm's override order, its Chart.yaml, or its Chart.lock. Each value
// keeps the file and line of the file that sets it. It runs no helm binary,
// fetches no dependency and renders no template: a value a template
// computes is the Kubernetes provider's (#16), and a values entry is
// literal as written. A values file whose name a template engine's suffix
// ends, such as values.yaml.tmpl, is a template, and what its engine
// computes is not literal.
package helm

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec reads Path in what the chart whose Chart.yaml is File states. From
// chooses what: values, the default, for the chart's values.yaml with each
// file of Values merged over it in turn, as helm install -f merges them;
// chart for its Chart.yaml; lock for its Chart.lock. Each of Values is
// a path from the repository's root, as every file of a spec is and as
// the rendered kind's values setting writes it. MaxBytes is the most bytes the files hold in all.
type Spec struct {
	core.OneFile
	From   string   `json:"from,omitempty"`
	Values []string `json:"values,omitempty"`
	Path   string   `json:"path"`
}

// The files From chooses.
const (
	// FromValues is the chart's values, values.yaml and the files of
	// Values merged over it.
	FromValues = "values"
	// FromChart is the chart's Chart.yaml.
	FromChart = "chart"
	// FromLock is the chart's Chart.lock.
	FromLock = "lock"
)

// The names of the files Helm reads in a chart's directory.
const (
	chartFile  = "Chart.yaml"
	valuesFile = "values.yaml"
	lockFile   = "Chart.lock"
)

// kindKey is the kind's key.
const kindKey = "helm"

// Kind is the helm kind, which a rule writes under the key helm.
var Kind = core.Kind[Spec]{Key: kindKey, Place: Place, Resolve: Resolve, Describe: Describe}

// Place is s with only what decides where it reads: the file and each
// values file cleaned, from written out, and no max_bytes. The values
// files keep their order, which decides whose value wins.
func Place(s Spec) Spec {
	p := Spec{OneFile: s.Place(), From: from(s.From), Path: s.Path}
	for _, v := range s.Values {
		p.Values = append(p.Values, path.Clean(filepath.ToSlash(v)))
	}
	return p
}

// Resolve is s with from and max_bytes written out and its values files
// copied, for errata list.
func Resolve(s Spec) Spec {
	s.OneFile = s.Resolved()
	s.From = from(s.From)
	s.Values = slices.Clone(s.Values)
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, since a values file may be a template whose engine computes
// them.
func Describe(Spec) check.Description {
	return check.Description{Label: kindKey, NotLiteral: true}
}

// from is what f chooses, values when it is left out.
func from(f string) string {
	if f == "" {
		return FromValues
	}
	return f
}

// maxValuesFiles is the most values files a spec lists. A release takes a
// handful; the bound keeps the files a rule opens few.
const maxValuesFiles = 64

// Build checks s and returns its extractor, which parses each file with
// p.Noted, noting which scalars are plain.
func Build(s Spec, p core.Parsers) (check.Extractor, error) {
	if p.Noted == nil {
		return nil, errors.New("helm: errata was built without the YAML reader")
	}
	files, err := checkFiles(s)
	if err != nil {
		return nil, err
	}
	pth, err := core.CheckPath(kindKey, s.Path)
	if err != nil {
		return nil, err
	}
	return extractor{files: files, from: from(s.From), path: pth, limit: core.MaxBytes(s.MaxBytes), parse: p.Noted, parent: parentChart(files[0].File)}, nil
}

// chartsDir is the directory of a chart's subcharts, which Helm loads
// along with the chart.
const chartsDir = "charts"

// parentChart is the Chart.yaml of the chart whose subchart chart, a
// Chart.yaml, would be when it stands in a directory of charts/: nil when
// it does not. A parent's values override a subchart's, so the subchart's
// own are not what a release of the parent holds. chart is a checked
// path, so the parent's is inside the repository too.
func parentChart(chart string) *core.Source {
	up := path.Dir(path.Dir(chart))
	if path.Base(up) != chartsDir {
		return nil
	}
	return &core.Source{File: path.Join(path.Dir(up), chartFile)}
}

// checkFiles is the files s reads, in the order their values override:
// Chart.yaml, then values.yaml and each values file; or Chart.lock. It
// refuses what refuseFiles refuses.
func checkFiles(s Spec) ([]core.Source, error) {
	f := from(s.From)
	chart, err := s.Check(kindKey)
	if err != nil {
		return nil, err
	}
	dir, base := path.Split(path.Clean(filepath.ToSlash(chart.File)))
	if err := refuseFiles(s, base); err != nil {
		return nil, err
	}
	switch f {
	case FromValues:
		own, err := sources(dir, s.MaxBytes, []string{chartFile, valuesFile})
		if err != nil {
			return nil, err
		}
		return valuesFiles(own, s)
	case FromLock:
		return sources(dir, s.MaxBytes, []string{lockFile})
	}
	return []core.Source{chart}, nil
}

// refuseFiles refuses s, whose file's base name is base, when that is no
// Chart.yaml, when its from is one errata does not know, when it lists
// values files with a from other than values, and when it lists too many.
func refuseFiles(s Spec, base string) error {
	f := from(s.From)
	switch {
	case base != chartFile:
		return fmt.Errorf("helm: file %s is no %s; write the path of the chart's %s, such as charts/api/%s", core.Quote(s.File), chartFile, chartFile, chartFile)
	case f != FromValues && f != FromChart && f != FromLock:
		return fmt.Errorf("helm: from is %s; write %s for the chart's values, %s for its %s or %s for its %s", core.Quote(f), FromValues, FromChart, chartFile, FromLock, lockFile)
	case f != FromValues && len(s.Values) > 0:
		return fmt.Errorf("helm: values lists files merged into the chart's values, and from: %s reads none; leave values out", f)
	case len(s.Values) > maxValuesFiles:
		return fmt.Errorf("helm: values lists %d files, over the limit of %d", len(s.Values), maxValuesFiles)
	}
	return nil
}

// sources are the Sources of names, each a file of the chart's
// directory dir.
func sources(dir string, maxBytes int64, names []string) ([]core.Source, error) {
	var out []core.Source
	for _, n := range names {
		src, err := core.CheckSource(kindKey, path.Join(dir, n), maxBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, nil
}

// valuesFiles is own, the chart's Chart.yaml and values.yaml, then the
// Sources of the values files s lists, each relative to the repository's
// root as every file of a spec is, and refused as core.CheckSource refuses
// a file. An empty entry is refused by its own name, which the message
// for a file left out would not give.
func valuesFiles(own []core.Source, s Spec) ([]core.Source, error) {
	for _, v := range s.Values {
		if v == "" {
			return nil, errors.New("helm: values lists an empty file; write each values file's path from the repository's root")
		}
		src, err := core.CheckSource(kindKey, v, s.MaxBytes)
		if err != nil {
			return nil, err
		}
		own = append(own, src)
	}
	return own, nil
}
