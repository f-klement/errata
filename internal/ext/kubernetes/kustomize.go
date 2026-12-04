package kubernetes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/kustomize/api/builtins" //nolint:staticcheck // deprecated for API v1; v0.21.1 exports the builtin plugins' configs only here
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
		if p := path.Join(dir, n); in.has(p) {
			return p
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
	return object{source: src, doc: m}, err
}

// checkKustomizations refuses a kustomization at dir, or one it reaches,
// that names a location which is not one of in's files or directories: a
// URL, a git address, a file errata was not sent or a path out of the
// root. Kustomize would fetch a URL over HTTP and clone a git address with
// git, and krusty offers no loader to stop either, so the render checks
// every location before Kustomize sees it: those the kustomization names,
// and those the configs of its generators, transformers and validators
// name, written inline or in a file (configLocations).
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
	for _, entry := range slices.Concat(k.Generators, k.Transformers, k.Validators) {
		if err := w.plugin(file, dir, entry); err != nil {
			return err
		}
	}
	return nil
}

// location checks loc, which the kustomization file at dir names: one of
// the files sent, or a directory sent that holds a kustomization, which is
// walked in turn. A URL and a git address are refused as such before loc
// is joined to dir, since the join would fold the // of a URL.
func (w kustomizationWalk) location(file, dir, loc string) error {
	switch {
	case remote(loc):
		return fmt.Errorf("%s names %q, a URL, which Kustomize would fetch; errata fetches nothing, so send the file and name it by its path", file, loc)
	case gitAddress(loc):
		return fmt.Errorf("%s names %q, which Kustomize reads as a git address and would clone, even when a directory of that name was sent; errata fetches nothing, so name a vendored base by a path that starts with ./", file, loc)
	}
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

// plugin checks the configs of entry, one of the generators, transformers
// or validators of the kustomization file at dir: a file sent, each file
// of a directory sent, or the entry itself, which Kustomize reads as a
// config written inline when it parses as YAML. Each location a config
// names is relative to dir, as Kustomize loads it.
func (w kustomizationWalk) plugin(file, dir, entry string) error {
	cs, err := w.entryConfigs(file, dir, entry)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if err := w.configLocations(file, dir, c); err != nil {
			return err
		}
	}
	return nil
}

// entryConfigs are the configs entry holds, once the entry itself is
// checked: a URL or a git address is refused, a directory is walked as a
// location, and an entry that is no file sent and holds no config inline
// is checked as a location, which refuses it.
func (w kustomizationWalk) entryConfigs(file, dir, entry string) ([]map[string]any, error) {
	if remote(entry) || gitAddress(entry) {
		return nil, w.location(file, dir, entry)
	}
	p := path.Join(dir, entry)
	if w.in.isDir(p) {
		if err := w.location(file, dir, entry); err != nil {
			return nil, err
		}
	}
	var cs []map[string]any
	for _, stream := range w.streams(p, entry) {
		cs = append(cs, configs(stream)...)
	}
	if len(cs) == 0 && !w.in.has(p) && !w.in.isDir(p) {
		return nil, w.location(file, dir, entry)
	}
	return cs, nil
}

// streams are the texts the entry at p may hold configs in: the file
// sent, each file under the directory sent, or else the entry itself.
func (w kustomizationWalk) streams(p, entry string) [][]byte {
	if w.in.has(p) {
		return [][]byte{w.in[p]}
	}
	if !w.in.isDir(p) {
		return [][]byte{[]byte(entry)}
	}
	var out [][]byte
	for _, f := range slices.Sorted(maps.Keys(w.in)) {
		if _, ok := within(p, f); ok {
			out = append(out, w.in[f])
		}
	}
	return out
}

// configLocations checks each location the plugin config c names, as
// the kustomization file at dir names it.
func (w kustomizationWalk) configLocations(file, dir string, c map[string]any) error {
	locs, err := configLocations(c)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	for _, loc := range locs {
		if loc == "" {
			continue
		}
		if err := w.location(file, dir, loc); err != nil {
			return err
		}
	}
	return nil
}

// configs are the YAML documents of stream that are mappings, each as
// YAML decodes it. A stream that does not parse holds none: Kustomize
// then fails to read it too.
func configs(stream []byte) []map[string]any {
	var out []map[string]any
	dec := kyaml.NewDecoder(bytes.NewReader(stream))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			return out
		}
		if doc != nil {
			out = append(out, doc)
		}
	}
}

// remote reports whether loc is a URL Kustomize would fetch: one holding
// ://, or one whose scheme is http or https, which Kustomize's loader
// fetches even with a single slash.
func remote(loc string) bool {
	if strings.Contains(loc, "://") {
		return true
	}
	u, err := url.Parse(loc)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

// gitUser is the user Kustomize's git address may lead with, as in
// git@github.com:org/repo.
var gitUser = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]*@`)

// gitAddress reports whether Kustomize reads loc as a git address before
// it looks for a directory of that name: after a git:: it strips, one with
// a user, or one on github.com, which it reads with no scheme. A scheme of
// its own holds ://, which remote reports.
func gitAddress(loc string) bool {
	if len(loc) >= 5 && strings.EqualFold(loc[:5], "git::") {
		loc = loc[5:]
	}
	lower := strings.ToLower(loc)
	return gitUser.MatchString(loc) || strings.HasPrefix(lower, "github.com/") || strings.HasPrefix(lower, "github.com:")
}

// locations are the places k names that Kustomize opens: resources and
// components, which may be directories, bases among the resources once
// FixKustomization has moved them there; and the files of patches, of
// the older patchesJson6902 and patchesStrategicMerge, of replacements,
// of generators' file and env sources, of CRDs and configurations, and
// the OpenAPI schema. A patch written inline, which holds a newline, is no
// location. The plugins' configs are walk's, through plugin.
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
	add(k.OpenAPI["path"])
	//nolint:staticcheck // deprecated, but FixKustomization leaves patchesJson6902 where it is, and Kustomize loads its paths
	for _, p := range slices.Concat(k.Patches, k.PatchesJson6902) {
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

// configLocations are the locations config, the config of one of
// Kustomize's builtin plugins, names: what the plugin loads with the
// kustomization's loader, by its kind (pluginLocations). A config of
// HelmChartInflationGenerator is refused, as helmCharts is; one of any
// other kind names none, since Kustomize runs no plugin but its builtins.
func configLocations(config map[string]any) ([]string, error) {
	kind, _ := config["kind"].(string)
	if kind == "HelmChartInflationGenerator" {
		return nil, fmt.Errorf("a %s config inflates a Helm chart, which Kustomize does with the helm program; render the chart as a chart instead", kind)
	}
	read, ok := pluginLocations[kind]
	if !ok {
		return nil, nil
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	return read(raw)
}

// pluginLocations reads, for each builtin plugin kind that loads a file,
// the locations its config names: the fields its Config or Transform
// passes to the loader in Kustomize v0.21.1's api/internal/builtins.
// TestEveryFieldKustomizeFetchesIsRefused holds it to them.
var pluginLocations = map[string]func([]byte) ([]string, error){
	"ConfigMapGenerator": func(raw []byte) ([]string, error) {
		var c builtins.ConfigMapGeneratorPlugin
		err := yaml.Unmarshal(raw, &c)
		return sources(c.GeneratorArgs), err
	},
	"SecretGenerator": func(raw []byte) ([]string, error) {
		var c builtins.SecretGeneratorPlugin
		err := yaml.Unmarshal(raw, &c)
		return sources(c.GeneratorArgs), err
	},
	"PatchTransformer": func(raw []byte) ([]string, error) {
		var c builtins.PatchTransformerPlugin
		err := yaml.Unmarshal(raw, &c)
		return []string{c.Path}, err
	},
	"PatchJson6902Transformer": func(raw []byte) ([]string, error) {
		var c builtins.PatchJson6902TransformerPlugin
		err := yaml.Unmarshal(raw, &c)
		return []string{c.Path}, err
	},
	"PatchStrategicMergeTransformer": func(raw []byte) ([]string, error) {
		var c builtins.PatchStrategicMergeTransformerPlugin
		err := yaml.Unmarshal(raw, &c)
		var out []string
		for _, p := range c.Paths {
			out = append(out, string(p))
		}
		return out, err
	},
	"ReplacementTransformer": func(raw []byte) ([]string, error) {
		var c builtins.ReplacementTransformerPlugin
		err := yaml.Unmarshal(raw, &c)
		var out []string
		for _, r := range c.ReplacementList {
			out = append(out, r.Path)
		}
		return out, err
	},
	"ValueAddTransformer": func(raw []byte) ([]string, error) {
		var c builtins.ValueAddTransformerPlugin
		err := yaml.Unmarshal(raw, &c)
		return []string{c.TargetFilePath}, err
	},
}
