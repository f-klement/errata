package kubernetes

import (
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
// the release name, namespace and values files of spec's settings.
func renderHelm(spec Spec, in files) ([]object, error) {
	set, err := spec.settings()
	if err != nil {
		return nil, err
	}
	c, err := loader.LoadFiles(chartFiles(in, spec.Dir))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.Dir, err)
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
	opts := common.ReleaseOptions{Name: set.release, Namespace: set.namespace, Revision: 1, IsInstall: true}
	top, err := util.ToRenderValues(c, vals, opts, common.DefaultCapabilities)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.Dir, err)
	}
	out, err := engine.Engine{CustomTemplateFuncs: offline}.RenderWithContext(context.Background(), c, top)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.Dir, err)
	}
	return helmObjects(out, c.Name(), spec.Dir, in)
}

// chartFiles are the files under dir, each named relative to it, as Helm's
// loader takes a chart's files.
func chartFiles(in files, dir string) []*archive.BufferedFile {
	var out []*archive.BufferedFile
	for _, p := range slices.Sorted(maps.Keys(in)) {
		if rel, ok := strings.CutPrefix(p, dir+"/"); ok {
			out = append(out, &archive.BufferedFile{Name: rel, Data: in[p]})
		}
	}
	return out
}

// checkVendored refuses a chart, or a subchart, whose Chart.yaml names a
// dependency that its charts directory does not hold. helm template refuses
// it too, and errata fetches nothing, so the render cannot learn what it
// would add.
func checkVendored(c *chart.Chart, dir string) error {
	have := map[string]bool{}
	for _, d := range c.Dependencies() {
		have[d.Name()] = true
		if err := checkVendored(d, dir+"/charts/"+d.Name()); err != nil {
			return err
		}
	}
	for _, d := range c.Metadata.Dependencies {
		if !have[d.Name] {
			return fmt.Errorf("%s/Chart.yaml names the dependency %s from %s, which %s/charts does not hold; errata fetches nothing, so vendor it (helm dependency build) and list it in files", dir, d.Name, d.Repository, dir)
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

// helmObjects are the objects of out, the engine's output by template name,
// each with the file it came from: the template's own path under dir when
// errata sent it, as for a template of the chart or of a subchart vendored
// as a directory, and the chart's Chart.yaml for one of a subchart vendored
// as an archive. NOTES.txt is text, not objects, and is left out.
func helmObjects(out map[string]string, name, dir string, in files) ([]object, error) {
	var objs []object
	for _, t := range slices.Sorted(maps.Keys(out)) {
		if path.Base(t) == "NOTES.txt" {
			continue
		}
		src := dir + "/" + strings.TrimPrefix(t, name+"/")
		if !in.has(src) {
			src = dir + "/Chart.yaml"
		}
		docs, err := documents(out[t])
		if err != nil {
			return nil, fmt.Errorf("%s rendered no YAML: %w", t, err)
		}
		for _, d := range docs {
			objs = append(objs, object{source: src, doc: d})
		}
	}
	return objs, nil
}

// documents are the objects of a YAML stream, each as YAML, without the
// empty documents a template renders where a condition held false.
func documents(stream string) ([][]byte, error) {
	var out [][]byte
	for doc := range strings.SplitSeq("\n"+stream, "\n---") {
		var v map[string]any
		if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
			return nil, err
		}
		if len(v) == 0 {
			continue
		}
		y, err := yaml.Marshal(v)
		if err != nil {
			return nil, err
		}
		out = append(out, y)
	}
	return out, nil
}
