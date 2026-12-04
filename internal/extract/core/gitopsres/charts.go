package gitopsres

import "github.com/f-klement/errata/internal/extract/core"

// ChartRef is one Helm chart a GitOps resource installs: the name it writes,
// where it writes it, and the versions it asks for, a range or one
// version as the file writes it.
type ChartRef struct {
	Name     string
	At       string
	Versions []Hit
	// NameNotLiteral marks a name the file only computes, such as one
	// under a tag errata does not know: the chart may be any, so a reader
	// that picks a chart by its name takes this one too, its versions not
	// literal.
	NameNotLiteral bool
}

// charts read the charts of the kinds that name one, by kind.
var charts = map[string]func(*core.Node) ([]ChartRef, error){
	"Application":    func(obj *core.Node) ([]ChartRef, error) { return argoCharts(obj, application) },
	"ApplicationSet": appSetCharts,
	"HelmRelease":    fluxChart("spec.chart.spec"),
	"HelmChart":      fluxChart("spec"),
}

// Charts are the charts obj names, in the order it writes them: an
// Application's or an ApplicationSet's sources that name a chart, with
// their targetRevision, and a HelmRelease's or a HelmChart's chart, with
// its version. An object of no such kind names none; a chart that does not
// write a version has none, and one whose place holds no scalar is an
// error, as Read gives.
func Charts(obj *core.Node) ([]ChartRef, error) {
	read := charts[KindOf(obj)]
	if read == nil {
		return nil, nil
	}
	return read(obj)
}

// fluxChart reads the chart and version below the dotted path at, where a
// Flux kind writes its chart's spec, the version not literal when Flux
// ignores it (fluxVersion).
func fluxChart(at string) func(*core.Node) ([]ChartRef, error) {
	return func(obj *core.Node) ([]ChartRef, error) {
		cs, err := chartOf(obj, "", at+".chart", at+".version")
		for i := range cs {
			cs[i].Versions = ignored(obj, at, cs[i].Versions)
		}
		return cs, err
	}
}

// chartOf is the chart n names at nameKey, with the version at versionKey,
// none when n names no chart; at is n's place.
func chartOf(n *core.Node, at, nameKey, versionKey string) ([]ChartRef, error) {
	names, err := scalar(nil, n, at, nameKey)
	if len(names) == 0 || err != nil {
		return nil, err
	}
	versions, err := scalar(nil, n, at, versionKey)
	if err != nil {
		return nil, err
	}
	for i := range versions {
		versions[i].Constraint = true
	}
	name := names[0].Node
	return []ChartRef{{Name: name.Text, At: names[0].At, Versions: versions, NameNotLiteral: name.NotLiteral}}, nil
}
