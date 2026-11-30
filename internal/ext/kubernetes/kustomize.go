package kubernetes

import (
	"fmt"
	"path"
	"strings"

	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/api/resource"
	"sigs.k8s.io/kustomize/api/types"
	"sigs.k8s.io/kustomize/kyaml/filesys"
	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
	"sigs.k8s.io/yaml"
)

// kustomizationNames are the names Kustomize reads a kustomization from,
// in the order it tries them.
var kustomizationNames = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// kustomizationIn is the path of dir's kustomization file among in, or "".
func kustomizationIn(in files, dir string) string {
	for _, n := range kustomizationNames {
		if in.has(dir + "/" + n) {
			return dir + "/" + n
		}
	}
	return ""
}

// originKey is the annotation in which Kustomize writes where an object
// came from, when a kustomization's buildMetadata asks for it.
const originKey = "config.kubernetes.io/origin"

// renderKustomize builds the kustomization at spec's dir as kustomize build
// does, in memory, from in alone. It takes no setting. Every location a
// kustomization names must be one of in's files or directories
// (checkKustomizations), so nothing is fetched. Each object's source is the
// file Kustomize read it from, which it names in originKey; render asks for
// that annotation and removes it again, unless the kustomization asks for
// it itself.
func renderKustomize(spec Spec, in files) ([]object, error) {
	if len(spec.Settings) > 0 {
		return nil, fmt.Errorf("setting %q: a kustomization takes no setting", spec.Settings[0].Key)
	}
	top := kustomizationIn(in, spec.Dir)
	if err := checkKustomizations(in, spec.Dir); err != nil {
		return nil, err
	}
	withOrigin, kept, err := askOrigin(in[top])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", top, err)
	}
	fs, err := memoryFS(in, top, withOrigin)
	if err != nil {
		return nil, err
	}
	m, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(fs, spec.Dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.Dir, err)
	}
	return kustomizeObjects(m.Resources(), spec.Dir, top, kept, in)
}

// memoryFS holds in's files in memory for Kustomize, with top's content
// replaced by kustomization, the one askOrigin wrote.
func memoryFS(in files, top string, kustomization []byte) (filesys.FileSystem, error) {
	fs := filesys.MakeFsInMemory()
	for p, data := range in {
		if p == top {
			data = kustomization
		}
		if err := fs.WriteFile(p, data); err != nil {
			return nil, err
		}
	}
	return fs, nil
}

// kustomizeObjects are rs, each with its source
// (kustomizeObject).
func kustomizeObjects(rs []*resource.Resource, dir, top string, kept bool, in files) ([]object, error) {
	var objs []object
	for _, r := range rs {
		o, err := kustomizeObject(r, dir, top, kept, in)
		if err != nil {
			return nil, err
		}
		objs = append(objs, o)
	}
	return objs, nil
}

// askOrigin is data, a kustomization, with originAnnotations added to its
// buildMetadata, and whether the kustomization lists it itself.
func askOrigin(data []byte) ([]byte, bool, error) {
	node, err := kyaml.Parse(string(data))
	if err != nil {
		return nil, false, err
	}
	list, err := node.Pipe(kyaml.LookupCreate(kyaml.SequenceNode, "buildMetadata"))
	if err != nil {
		return nil, false, err
	}
	for _, v := range list.YNode().Content {
		if v.Value == types.OriginAnnotations {
			return data, true, nil
		}
	}
	if err := list.PipeE(kyaml.Append(kyaml.NewScalarRNode(types.OriginAnnotations).YNode())); err != nil {
		return nil, false, err
	}
	out, err := node.String()
	return []byte(out), false, err
}

// kustomizeObject is r with its source: the path in its origin annotation,
// which Kustomize writes relative to dir, or for an object a generator
// made, the kustomization that configured it; top when the annotation
// names a file errata did not send. The annotation is removed unless kept.
func kustomizeObject(r *resource.Resource, dir, top string, kept bool, in files) (object, error) {
	src := top
	if o, err := r.GetOrigin(); err == nil && o != nil {
		at := o.Path
		if at == "" {
			at = o.ConfiguredIn
		}
		if p := path.Join(dir, at); at != "" && in.has(p) {
			src = p
		}
	}
	if !kept {
		a := r.GetAnnotations()
		delete(a, originKey)
		if err := r.SetAnnotations(a); err != nil {
			return object{}, err
		}
	}
	m, err := r.Map()
	if err != nil {
		return object{}, err
	}
	doc, err := yaml.Marshal(m)
	return object{source: src, doc: doc}, err
}

// checkKustomizations refuses a kustomization at dir, or one it reaches,
// that names a location which is not one of in's files or directories: a
// URL, a git address, a file errata was not sent or a path out of the
// root. Kustomize would fetch a URL over HTTP and clone a git address with
// git, and krusty offers no loader to stop either, so the render checks
// every location before Kustomize sees it.
func checkKustomizations(in files, dir string) error {
	w := kustomizationWalk{in: in, seen: map[string]bool{}}
	return w.walk(dir)
}

// kustomizationWalk visits each kustomization reachable from the first
// once, through the directories each names.
type kustomizationWalk struct {
	in   files
	seen map[string]bool
}

// walk checks the kustomization at dir and those it reaches.
func (w kustomizationWalk) walk(dir string) error {
	if w.seen[dir] {
		return nil
	}
	w.seen[dir] = true
	file := kustomizationIn(w.in, dir)
	var k types.Kustomization
	if err := k.Unmarshal(w.in[file]); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	// FixKustomization also moves helmChartInflationGenerator into
	// helmCharts and helmGlobals.
	k.FixKustomization()
	if len(k.HelmCharts) > 0 || k.HelmGlobals != nil {
		return fmt.Errorf("%s inflates a Helm chart, which Kustomize does with the helm program; render the chart as a chart instead", file)
	}
	for _, loc := range locations(&k) {
		if err := w.location(file, dir, loc); err != nil {
			return err
		}
	}
	return nil
}

// location checks loc, which the kustomization file at dir names: one of
// the files sent, or a directory sent that holds a kustomization, which is
// walked in turn.
func (w kustomizationWalk) location(file, dir, loc string) error {
	p := path.Join(dir, loc)
	switch {
	case w.in.has(p):
		return nil
	case w.in.isDir(p) && kustomizationIn(w.in, p) != "":
		return w.walk(p)
	default:
		return fmt.Errorf("%s names %q, which is none of the files and directories errata sent; errata fetches nothing, so a URL or a git address is not rendered", file, loc)
	}
}

// locations are the places k names that Kustomize opens: resources and
// components, which may be directories, bases among the resources once
// FixKustomization has moved them there; and the files of patches,
// replacements, generators' file and env sources, CRDs, configurations,
// the plugins' configs and the OpenAPI schema. A patch or a plugin config
// written inline, which holds a newline, is no location.
func locations(k *types.Kustomization) []string {
	var out []string
	add := func(locs ...string) {
		for _, l := range locs {
			if l != "" && !strings.Contains(l, "\n") {
				out = append(out, l)
			}
		}
	}
	add(k.Resources...)
	add(k.Components...)
	add(k.Crds...)
	add(k.Configurations...)
	add(k.Generators...)
	add(k.Transformers...)
	add(k.Validators...)
	add(k.OpenAPI["path"])
	for _, p := range k.Patches {
		add(p.Path)
	}
	//nolint:staticcheck // deprecated, but Kustomize still applies patchesStrategicMerge, and FixKustomization leaves it, so its paths are locations too
	for _, p := range k.PatchesStrategicMerge {
		add(string(p))
	}
	for _, r := range k.Replacements {
		add(r.Path)
	}
	for _, g := range k.ConfigMapGenerator {
		add(sources(g.GeneratorArgs)...)
	}
	for _, g := range k.SecretGenerator {
		add(sources(g.GeneratorArgs)...)
	}
	return out
}

// sources are the files a generator reads: each file source, after the key
// and = that may lead it, each env file, and the env file of the older
// form.
func sources(g types.GeneratorArgs) []string {
	var out []string
	for _, f := range g.FileSources {
		_, file, ok := strings.Cut(f, "=")
		if !ok {
			file = f
		}
		out = append(out, file)
	}
	out = append(out, g.EnvSources...)
	return append(out, g.EnvSource)
}
