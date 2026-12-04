package dependency

import (
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
)

// readChart reads the version each of a Chart.yaml's dependencies of the
// package's name asks for, a range as Helm reads one. Helm compares a
// chart's name byte for byte, and names it by name, never by its alias.
func readChart(rd *reading, data []byte) error {
	return chartDependencies(rd, data, Range)
}

// readChartLock reads the version a Chart.lock records for each
// dependency of the package's name.
func readChartLock(rd *reading, data []byte) error {
	return chartDependencies(rd, data, Resolved)
}

// chartDependencies adds the version of each item of the dependencies of
// data, a Chart.yaml or a Chart.lock, whose name is the package's, in the
// role role, as the file writes it, not literal unless it names one
// release (core.ChartRelease). A dependency that gives no version, as
// one of a chart in a directory may, adds none. Helm reads the first
// document alone, so a file whose first document is empty adds none.
func chartDependencies(rd *reading, data []byte, role string) error {
	t, plain, err := chartTree(rd, data)
	if err != nil || t == nil {
		return err
	}
	v1 := role == Range && !core.ChartDependenciesInFile(t)
	for _, d := range chartDependencyList(t) {
		if v := chartVersion(rd, d); v != nil {
			if err := addChartVersion(rd, v, plain[v], role, v1 || d.Member("name").NotLiteral); err != nil {
				return err
			}
		}
	}
	return nil
}

// chartDependencyList is the items of t's dependencies, none when t
// writes none or writes something other than a list there.
func chartDependencyList(t *core.Node) []*core.Node {
	deps := t.Member("dependencies")
	if deps == nil || deps.Shape != core.Sequence {
		return nil
	}
	return deps.Items
}

// addChartVersion adds v, a dependency's version written plain or not, in
// the role role, not literal when it names no one release, when unsure
// holds (a chart of apiVersion v1, or a name the file only computes), or
// when the parse marks it, as under a tag errata does not know.
func addChartVersion(rd *reading, v *core.Node, plain bool, role string, unsure bool) error {
	s, err := chartText(v, plain)
	if err != nil {
		return err
	}
	return rd.add(found{text: s, section: "dependencies", role: role, line: v.Line, notLiteral: v.NotLiteral || unsure || !core.ChartRelease(s)})
}

// chartText is the text of v, a dependency's version. Helm loads it into
// a string field, so a plain number or boolean is the text YAML 1.1 writes
// back, which chartDependencies marks not literal; a quoted or tagged
// scalar that is no string, a date, a mapping and a list are refused.
func chartText(v *core.Node, plain bool) (string, error) {
	if plain && v.Shape == core.Scalar && v.Form != core.FormDateTime {
		return v.Text, nil
	}
	return text(v, "version")
}

// chartTree is the first document of data, a Chart.yaml or a Chart.lock,
// nil when it is empty, and the scalars it writes plain, which Helm reads
// as YAML 1.1 reads them. A file that is no mapping of keys is refused.
func chartTree(rd *reading, data []byte) (*core.Node, map[*core.Node]bool, error) {
	if yaml11.FirstDocumentEmpty(data) {
		return nil, nil, nil
	}
	if rd.x.parsers.Noted == nil {
		return nil, nil, core.LineError(1, "errata was built without the reader for %s", rd.r.name)
	}
	if err := rd.src.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, nil, named{err}
	}
	return firstDocument(rd, data)
}

// firstDocument parses data with the noted parser and returns its first
// document, nil when there is none, and the scalars it writes plain.
func firstDocument(rd *reading, data []byte) (*core.Node, map[*core.Node]bool, error) {
	plain := map[*core.Node]bool{}
	docs, _, err := rd.x.parsers.Noted(data, 0, func(n *core.Node, _ string, p bool) {
		if p {
			plain[n] = true
		}
	})
	switch {
	case err != nil:
		return nil, nil, err
	case len(docs) == 0 || docs[0] == nil:
		return nil, nil, nil
	case docs[0].Shape != core.Mapping:
		return nil, nil, core.LineError(docs[0].Line, "the file is no mapping of keys, as %s is", rd.r.name)
	}
	return docs[0], plain, nil
}

// chartVersion is the version d, an item of a chart's dependencies, gives
// when its name is the package's or one the file only computes, as under
// a tag errata does not know, and nil when it names another or gives no
// version, empty or null, which Helm reads as the empty string.
func chartVersion(rd *reading, d *core.Node) *core.Node {
	name := d.Member("name")
	v := d.Member("version")
	if name == nil || name.Shape != core.Scalar || (!name.NotLiteral && !rd.is(name.Text)) || v == nil {
		return nil
	}
	if v.Shape == core.Scalar && (v.Text == "" || v.Type == core.TypeNull) {
		return nil
	}
	return v
}
