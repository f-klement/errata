package kubernetes

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"helm.sh/helm/v4/pkg/chart/common"
	"helm.sh/helm/v4/pkg/chart/common/util"
	"helm.sh/helm/v4/pkg/chart/loader/archive"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	"helm.sh/helm/v4/pkg/engine"
	"helm.sh/helm/v4/pkg/ignore"
	"sigs.k8s.io/yaml"
)

// errLookup is what lookup returns in a render: it would read a cluster.
var errLookup = errors.New("lookup reads objects from a cluster, and a render reads no cluster; errata cannot render a chart that calls it")

// offline are the template functions a render replaces: lookup, which
// would read a cluster, fails the render. Helm's getHostByName already
// returns nothing while the engine's EnableDNS is false.
var offline = map[string]any{
	"lookup": func(string, string, string, string) (map[string]any, error) { return nil, errLookup },
}

// renderHelm renders the chart at spec's dir as helm template does with
// the release name, namespace and values files of spec's settings. With
// paths, the objects of a template that varies are marked by the paths its
// varying source writes where they can be (narrow), for a reply that
// carries them.
func renderHelm(spec Spec, in files, maxBytes int64, paths bool) ([]object, error) {
	set, err := spec.settings()
	if err != nil {
		return nil, err
	}
	c, err := loadChart(in, spec.Dir)
	if err != nil {
		return nil, err
	}
	if err := checkVendored(c, spec.Dir); err != nil {
		return nil, err
	}
	vals, err := values(in, set.values)
	if err != nil {
		return nil, err
	}
	if err := chartutil.ProcessDependencies(c, vals); err != nil {
		return nil, fmt.Errorf("%s: %w", spec.Dir, err)
	}
	top, err := renderValues(c, vals, set, spec.Dir)
	if err != nil {
		return nil, err
	}
	out, err := engine.Engine{CustomTemplateFuncs: offline}.RenderWithContext(context.Background(), c, top)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.Dir, err)
	}
	if err := outputBound(out, maxBytes); err != nil {
		return nil, err
	}
	r := newReach(c)
	return helmObjects(out, r, marksFor(paths, c, top, out, r, maxBytes), c.Name(), spec.Dir, in)
}

// marksFor is narrow of the render, for a reply that carries paths, and
// none otherwise.
func marksFor(paths bool, c *chart.Chart, top common.Values, out map[string]string, r *reach, maxBytes int64) map[string][][]string {
	if !paths {
		return nil
	}
	return narrow(c, top, out, r, maxBytes)
}

// loadChart is the chart at dir, loaded from the files sent as Helm's
// LoadDir loads a directory (chartFiles).
func loadChart(in files, dir string) (*chart.Chart, error) {
	sent, err := chartFiles(in, dir)
	if err != nil {
		return nil, err
	}
	c, err := loader.LoadFiles(sent)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	return c, nil
}

// renderValues are the values the templates of c read, as helm template
// makes them for the release set names, held to the chart's schemas by
// validateSchemas in place of Helm's own check, whose loaders fetch.
func renderValues(c *chart.Chart, vals map[string]any, set helmSettings, dir string) (common.Values, error) {
	opts := common.ReleaseOptions{Name: set.release, Namespace: set.namespace, Revision: 1, IsInstall: true}
	top, err := util.ToRenderValuesWithSchemaValidation(c, vals, opts, common.DefaultCapabilities, true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	if err := checkValues(c, top); err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	return top, nil
}

// checkValues holds the coalesced values of top, the render's values, to
// the schemas of c (validateSchemas). Values of another type than Helm
// v4.3.2 makes are refused, so a Helm that changes it cannot skip the
// check without a word.
func checkValues(c *chart.Chart, top common.Values) error {
	coalesced, ok := top["Values"].(common.Values)
	if !ok {
		return fmt.Errorf("the chart's values are a %T, not the common.Values errata holds to the chart's schemas; this Helm is not the one errata was built with", top["Values"])
	}
	if err := validateSchemas(c, coalesced); err != nil {
		return fmt.Errorf("values don't meet the specifications of the schema(s) in the following chart(s):\n%w", err)
	}
	return nil
}

// outputBound refuses out, the engine's output by template name, when it
// holds more than maxBytes in all, before documents parses it.
func outputBound(out map[string]string, maxBytes int64) error {
	var total int64
	for _, text := range out {
		if total += int64(len(text)); total > maxBytes {
			return errTooLarge(maxBytes)
		}
	}
	return nil
}

// chartFiles are the files under dir, each named relative to it, as Helm's
// loader takes a chart's files, without those Helm's LoadDir leaves out:
// each the chart's .helmignore matches and each hidden file under
// templates, Helm's default rule. Each file's data is without a leading
// UTF-8 byte order mark, as LoadDir trims it.
func chartFiles(in files, dir string) ([]*archive.BufferedFile, error) {
	rules, err := ignoreRules(in, dir)
	if err != nil {
		return nil, err
	}
	var out []*archive.BufferedFile
	for _, p := range slices.Sorted(maps.Keys(in)) {
		if rel, ok := within(dir, p); ok && !ignored(rules, rel) {
			out = append(out, &archive.BufferedFile{Name: rel, Data: bytes.TrimPrefix(in[p], utf8BOM)})
		}
	}
	return out, nil
}

// utf8BOM is the byte order mark LoadDir trims from the start of every
// file it reads.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ignoreRules are the rules of the .helmignore sent at dir, if one was,
// with Helm's defaults, as LoadDir reads them.
func ignoreRules(in files, dir string) (*ignore.Rules, error) {
	rules := ignore.Empty()
	if data, ok := in[path.Join(dir, ignore.HelmIgnore)]; ok {
		r, err := ignore.Parse(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", dir, ignore.HelmIgnore, err)
		}
		rules = r
	}
	rules.AddDefaults()
	return rules, nil
}

// ignored reports whether rules leave out the file rel as LoadDir's walk
// does: a directory above it that a rule matches leaves out all it holds.
// The rules read of a file only whether it is a directory, which a tar
// header's FileInfo says without a file on disk.
func ignored(rules *ignore.Rules, rel string) bool {
	dir := (&tar.Header{Typeflag: tar.TypeDir}).FileInfo()
	for i := range len(rel) {
		if rel[i] == '/' && rules.Ignore(rel[:i], dir) {
			return true
		}
	}
	return rules.Ignore(rel, (&tar.Header{Typeflag: tar.TypeReg}).FileInfo())
}

// checkVendored refuses a chart, or a subchart, whose Chart.yaml names a
// dependency that its charts directory does not hold. helm template refuses
// it too, and errata fetches nothing, so the render cannot learn what it
// would add.
func checkVendored(c *chart.Chart, dir string) error {
	have := map[string]bool{}
	for _, d := range c.Dependencies() {
		have[d.Name()] = true
		if err := checkVendored(d, path.Join(dir, "charts", d.Name())); err != nil {
			return err
		}
	}
	for _, d := range c.Metadata.Dependencies {
		if !have[d.Name] {
			charts := path.Join(dir, "charts")
			return fmt.Errorf("%s names the dependency %s from %s, which %s does not hold; errata fetches nothing and reads only files git tracks, so commit the archive helm dependency build writes to %s, with git add -f where .gitignore leaves it out, and list it in files", path.Join(dir, "Chart.yaml"), d.Name, d.Repository, charts, charts)
		}
	}
	return nil
}

// values are the values files named, read from in and merged in order, a
// later file's value overriding an earlier one's as helm's -f does.
func values(in files, names []string) (map[string]any, error) {
	out := map[string]any{}
	for _, n := range names {
		data, ok := in[n]
		if !ok {
			return nil, fmt.Errorf("the values file %s is not among the files errata sent; list it in files", n)
		}
		var v map[string]any
		if err := yaml.Unmarshal(data, &v); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		out = merge(out, v)
	}
	return out, nil
}

// merge is over with every key of top set, a mapping under a key that both
// hold as mappings merged in turn.
func merge(over, top map[string]any) map[string]any {
	for k, v := range top {
		a, aok := over[k].(map[string]any)
		b, bok := v.(map[string]any)
		if aok && bok {
			over[k] = merge(a, b)
			continue
		}
		over[k] = v
	}
	return over
}

// helmObjects are the objects of out, the engine's output by template
// name, each with the file it came from: the template's own path under dir
// when errata sent it, as for a template of the chart or of a subchart
// vendored as a directory, and the chart's Chart.yaml for one of a
// subchart vendored as an archive. Every object of a template that r finds
// reaching a value errata cannot vouch for is not literal, unless marked
// holds the template, which marks each of its documents by its paths
// (narrow). NOTES.txt is text, not objects, and is left out.
func helmObjects(out map[string]string, r *reach, marked map[string][][]string, name, dir string, in files) ([]object, error) {
	var objs []object
	for _, t := range slices.Sorted(maps.Keys(out)) {
		if path.Base(t) == "NOTES.txt" {
			continue
		}
		src := path.Join(dir, strings.TrimPrefix(t, name+"/"))
		if !in.has(src) {
			src = path.Join(dir, "Chart.yaml")
		}
		docs, err := documents(out[t])
		if err != nil {
			return nil, fmt.Errorf("%s rendered no YAML: %w", t, err)
		}
		varies := r.varies(t)
		paths, narrowed := marked[t]
		for i, d := range docs {
			o := object{source: src, doc: d, notLiteral: varies && !narrowed}
			if narrowed {
				o.paths = paths[i]
			}
			objs = append(objs, o)
		}
	}
	return objs, nil
}

// documents are the objects of a YAML stream, as YAML decodes them,
// without the empty documents a template renders where a condition held
// false.
func documents(stream string) ([]map[string]any, error) {
	var out []map[string]any
	for doc := range strings.SplitSeq("\n"+stream, "\n---") {
		var v map[string]any
		if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
			return nil, err
		}
		if len(v) == 0 {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}
