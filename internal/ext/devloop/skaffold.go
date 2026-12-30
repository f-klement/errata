package devloop

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// skaffoldVersion is the apiVersion of the configurations the plugin
// reads: those of Skaffold 2, skaffold/v4beta1 to v4beta14. Skaffold
// upgrades an older one to its own schema before it applies a profile, and
// moves keys as it does, so a key path read in the file as written would
// read what Skaffold no longer holds there.
var skaffoldVersion = regexp.MustCompile(`^skaffold/v4beta([1-9]|1[0-4])$`)

// profileMeta are the keys of a Skaffold profile that are not part of
// the pipeline it lays over the configuration.
var profileMeta = []string{"name", "activation", "requiresAllActivations", "patches"}

// skaffoldConfigs is the configurations of the skaffold.yaml f, one for
// each of its documents, as Skaffold holds them with profiles applied in
// the order it applies them: those that activate themselves whatever the
// environment, in the file's order, then the rest of profiles in the order
// named. A profile that may activate itself from the environment leaves
// what it would change not literal. With raw set, the documents are
// returned as written, to list their profiles. A document that is no
// configuration Skaffold 2 reads, a profile no document defines and a
// configuration that requires another are errors.
func skaffoldConfigs(f wire.File, profiles []string, raw bool) ([]*core.Node, error) {
	docs, err := skaffoldDocs(f, profiles, raw)
	if err != nil || raw {
		return docs, err
	}
	b := newBudget(f.Path)
	out := make([]*core.Node, len(docs))
	for i, d := range docs {
		if out[i], err = b.applySkaffold(d, profiles); err != nil {
			return nil, err
		}
		if err := checkTypes(f.Path, out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// skaffoldDocs is the configurations of f as the file writes them, each a
// configuration Skaffold 2 reads. Unless raw, each profile of profiles
// must be defined by one of them.
func skaffoldDocs(f wire.File, profiles []string, raw bool) ([]*core.Node, error) {
	docs, _, err := yaml.ParseNoted(f.Data, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	defined, names := map[string]bool{}, map[string]bool{}
	for _, d := range docs {
		if err := checkSkaffold(f.Path, d, defined); err != nil {
			return nil, err
		}
		if err := configName(f.Path, d, names); err != nil {
			return nil, err
		}
	}
	for _, p := range profiles {
		if !defined[p] && !raw {
			return nil, fmt.Errorf("%s: no configuration defines the profile %s, which Skaffold refuses", f.Path, core.Quote(p))
		}
	}
	return docs, nil
}

// checkSkaffold refuses a document of the skaffold.yaml file that is no
// mapping, one whose apiVersion is not one of skaffoldVersion's, one with
// a key the schema of its apiVersion lacks or a value of a shape its Go
// type cannot hold, in a profile too, and one that
// requires another configuration, which the plugin does not follow; and
// notes the names of its profiles in defined. An empty requires list
// requires nothing, as Skaffold reads it. A key a patch adds is not
// checked: Skaffold reads the configuration its patches leave without
// holding it to its keys.
func checkSkaffold(file string, d *core.Node, defined map[string]bool) error {
	if !isMapping(d) {
		return fmt.Errorf("%s:%d: a document that is no mapping, which Skaffold refuses", file, d.Line)
	}
	v, ok := stringAt(d, "apiVersion")
	if !ok || !skaffoldVersion.MatchString(v) {
		return fmt.Errorf("%s:%d: apiVersion is %s; the plugin reads Skaffold 2's skaffold/v4beta1 to v4beta14, as Skaffold upgrades an older file before it reads it", file, d.Line, core.Quote(v))
	}
	if err := checkSchema(file, v, d); err != nil {
		return err
	}
	if r := d.Member("requires"); !absent(r) && (!isSequence(r) || len(r.Items) > 0) {
		return fmt.Errorf("%s:%d: the configuration requires others, whose artifacts and profiles the plugin does not follow, so what Skaffold builds is unknown", file, r.Line)
	}
	names, err := skaffoldProfiles(file, d)
	for _, n := range names {
		defined[n.name] = true
	}
	return err
}

// checkSchema refuses d, a configuration of the apiVersion v, when it
// writes a key the schema of v lacks or a value of a shape its Go type
// cannot hold.
func checkSchema(file, v string, d *core.Node) error {
	if err := checkKeys(file, "Skaffold", v, skaffoldSchemas[v], "SkaffoldConfig", d, ""); err != nil {
		return err
	}
	return checkShapes(file, v, d)
}

// configName refuses the configuration d when another of the file has its
// metadata.name, which Skaffold refuses, and notes the name in names. A
// configuration with no name, or one the file computes, is not compared.
func configName(file string, d *core.Node, names map[string]bool) error {
	meta := d.Member("metadata")
	if !isMapping(meta) {
		return nil
	}
	name, ok := stringAt(meta, "name")
	if !ok || name == "" {
		return nil
	}
	if names[name] {
		return fmt.Errorf("%s:%d: two configurations are named %s, which Skaffold refuses", file, meta.Line, core.Quote(name))
	}
	names[name] = true
	return nil
}

// skaffoldProfiles is the profiles of the configuration d, in order.
func skaffoldProfiles(file string, d *core.Node) ([]profile, error) {
	return readProfiles(file, d, "Skaffold")
}

// applySkaffold is a copy of the configuration d with profiles applied
// (skaffoldConfigs).
func (b *budget) applySkaffold(d *core.Node, named []string) (*core.Node, error) {
	eff, err := b.clone(d)
	if err != nil {
		return nil, err
	}
	all, _ := skaffoldProfiles("", d)
	order, maybe := skaffoldOrder(all, named)
	for _, n := range order {
		i := slices.IndexFunc(all, func(p profile) bool { return p.name == n })
		if i < 0 {
			continue // another configuration of the file defines it
		}
		if eff, err = b.applyProfile(eff, all[i].node); err != nil {
			return nil, err
		}
	}
	for _, p := range maybe {
		if err := b.mayApply(eff, p.node); err != nil {
			return nil, err
		}
	}
	markNulls(eff)
	return eff, nil
}

// skaffoldOrder is the names of the profiles Skaffold applies, those of
// all that always activate in the file's order and then those named, each
// once, and the profiles of all that may activate and are not among them.
func skaffoldOrder(all []profile, named []string) ([]string, []profile) {
	var order []string
	var maybe []profile
	for _, p := range all {
		switch activation(p.node) {
		case activeAlways:
			order = append(order, p.name)
		case activeMaybe:
			maybe = append(maybe, p)
		}
	}
	for _, n := range named {
		if !slices.Contains(order, n) {
			order = append(order, n)
		}
	}
	// A profile named applies already, so it is not one that may apply.
	maybe = slices.DeleteFunc(maybe, func(p profile) bool { return slices.Contains(order, p.name) })
	return order, maybe
}

// How a profile activates itself, as Skaffold's isProfileActivated reads
// its activation.
const (
	activeNever = iota
	activeAlways
	activeMaybe
)

// activation is how profile p activates itself: never, with no
// activation; always, when a condition it needs holds whatever the
// environment, one that sets none of env, kubeContext and command; and
// maybe otherwise, since the environment, the kube context or the command
// Skaffold runs decides.
func activation(p *core.Node) int {
	list := p.Member("activation")
	if !isSequence(list) || len(list.Items) == 0 {
		if absent(list) {
			return activeNever
		}
		return activeMaybe
	}
	trivial := 0
	for _, c := range list.Items {
		if alwaysHolds(c) {
			trivial++
		}
	}
	if holdsAlways(requiresAll(p), trivial, len(list.Items)) {
		return activeAlways
	}
	return activeMaybe
}

// requiresAll reports whether the profile p sets requiresAllActivations
// to true.
func requiresAll(p *core.Node) bool {
	all := p.Member("requiresAllActivations")
	return all != nil && all.Type == core.TypeBool && all.Text == "true"
}

// holdsAlways reports whether a profile of n conditions, trivial of which
// hold whatever the environment, activates whatever the environment: all
// of them hold when it requires all, and one does otherwise.
func holdsAlways(requireAll bool, trivial, n int) bool {
	if requireAll {
		return trivial == n
	}
	return trivial > 0
}

// alwaysHolds reports whether the activation condition c holds whatever
// the environment: a mapping that sets each of env, kubeContext and
// command to nothing or to the empty string, written as it is.
func alwaysHolds(c *core.Node) bool {
	if !isMapping(c) || c.NotLiteral {
		return false
	}
	for i, k := range c.Keys {
		v := c.Vals[i]
		if !slices.Contains([]string{"env", "kubeContext", "command"}, k) {
			return false
		}
		if !isNull(v) && (v.Type != core.TypeString || v.Text != "" || v.NotLiteral) {
			return false
		}
	}
	return true
}

// applyProfile lays the profile p over eff, field by field as Skaffold's
// overlayProfileField does, then applies its patches, and returns the
// result. Of the build it applies the artifacts as Skaffold does: a list
// that is not empty replaces them whole. Every other field it lays over
// what is there and marks not literal, since Skaffold lays each by the
// type its schema gives it, which the plugin does not hold.
func (b *budget) applyProfile(eff, p *core.Node) (*core.Node, error) {
	if err := b.overlayProfile(eff, p); err != nil {
		return nil, err
	}
	patches := p.Member("patches")
	if absent(patches) {
		return eff, nil
	}
	return b.patch(eff, patches)
}

// overlayProfile lays each section the profile p sets over eff.
func (b *budget) overlayProfile(eff, p *core.Node) error {
	for i, k := range p.Keys {
		if slices.Contains(profileMeta, k) || isNull(p.Vals[i]) {
			continue
		}
		if err := b.overlaySection(eff, k, p.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// patch applies a profile's patches to eff as Skaffold does, on the
// configuration with its zero fields left out, and reads the result into
// Skaffold's types again.
func (b *budget) patch(eff, patches *core.Node) (*core.Node, error) {
	if !isSequence(patches) || patches.NotLiteral {
		return nil, fmt.Errorf("%s:%d: patches is no list the file writes, which the plugin cannot apply", b.file, patches.Line)
	}
	dropZero(eff)
	for _, op := range patches.Items {
		if err := b.applyPatch(eff, op); err != nil {
			return nil, err
		}
	}
	if err := b.nullArtifact(eff, patches.Line); err != nil {
		return nil, err
	}
	// Skaffold reads the configuration into its types again after each
	// profile's patches.
	if err := checkTypes(b.file, eff); err != nil {
		return nil, err
	}
	// A patch that drops apiVersion or writes one the plugin does not read
	// leaves no table, and checkShapes then takes any value.
	v, _ := stringAt(eff, "apiVersion")
	if err := checkShapes(b.file, v, eff); err != nil {
		return nil, err
	}
	return eff, nil
}

// dropZero removes each field of n, at any depth, that holds a null, an
// empty string or an empty list. Skaffold writes the configuration out
// before it applies a profile's patches, and its schema leaves such a field
// out, so a patch that names one finds nothing there.
func dropZero(n *core.Node) {
	for _, item := range n.Items {
		dropZero(item)
	}
	if !isMapping(n) {
		return
	}
	for _, k := range slices.Clone(n.Keys) {
		v := n.Field[k]
		switch {
		case isNull(v), v.Shape == core.Scalar && v.Type == core.TypeString && v.Text == "", isSequence(v) && len(v.Items) == 0:
			remove(n, k)
		default:
			dropZero(v)
		}
	}
}

// schema holds the shape Skaffold's types give the fields of an artifact
// list the plugin reads: a field of a mapping type must hold a mapping or
// a null, one of a string type a scalar.
var schema = []struct {
	path  []string
	shape core.Shape
	what  string
}{
	{[]string{"build"}, core.Mapping, "a mapping"},
	{[]string{"build", "local"}, core.Mapping, "a mapping"},
	{[]string{"deploy"}, core.Mapping, "a mapping"},
	{[]string{"build", "artifacts"}, core.Sequence, "a list"},
}

// artifactSchema is schema for each artifact.
var artifactSchema = []struct {
	path  []string
	shape core.Shape
	what  string
}{
	{nil, core.Mapping, "a mapping"},
	{[]string{"image"}, core.Scalar, "a string"},
	{[]string{"context"}, core.Scalar, "a string"},
	{[]string{"docker"}, core.Mapping, "a mapping"},
	{[]string{"docker", "dockerfile"}, core.Scalar, "a string"},
}

// checkTypes refuses an effective configuration with a field of the
// artifact list that Skaffold's types cannot hold, such as a mapping
// where an image goes, which Skaffold refuses as it reads the
// configuration its profiles leave.
func checkTypes(file string, eff *core.Node) error {
	for _, f := range schema {
		if n := eff.Member(f.path...); wrongShape(n, f.shape) {
			return fmt.Errorf("%s:%d: %s is no %s, which Skaffold refuses", file, n.Line, strings.Join(f.path, "."), strings.TrimPrefix(f.what, "a "))
		}
	}
	artifacts := eff.Member("build", "artifacts")
	if !isSequence(artifacts) {
		return nil
	}
	for i, a := range artifacts.Items {
		if err := checkArtifact(file, i, a); err != nil {
			return err
		}
	}
	return nil
}

// checkArtifact refuses the artifact a, the i-th, when it or a field of
// it holds what Skaffold's types cannot.
func checkArtifact(file string, i int, a *core.Node) error {
	for _, f := range artifactSchema {
		n := a
		if f.path != nil {
			if !isMapping(a) {
				break
			}
			n = a.Member(f.path...)
		}
		if wrongShape(n, f.shape) {
			return fmt.Errorf("%s:%d: build.artifacts[%d]%s is no %s, which Skaffold refuses", file, n.Line, i, dotted(f.path), strings.TrimPrefix(f.what, "a "))
		}
	}
	return nil
}

// wrongShape reports whether n is there, not null, and not of shape.
func wrongShape(n *core.Node, shape core.Shape) bool { return !absent(n) && n.Shape != shape }

// dotted is path written after an index: each name led by a dot.
func dotted(path []string) string {
	if len(path) == 0 {
		return ""
	}
	return "." + strings.Join(path, ".")
}

// nullArtifact refuses a configuration whose patches leave a null among
// the artifacts, as a copy or a move past the end of the list does:
// Skaffold 2.26 fails on it when it fills in the artifacts' defaults.
func (b *budget) nullArtifact(eff *core.Node, line int) error {
	artifacts := eff.Member("build", "artifacts")
	if !isSequence(artifacts) {
		return nil
	}
	for _, a := range artifacts.Items {
		if isNull(a) {
			return fmt.Errorf("%s:%d: the patches leave a null among the artifacts, on which Skaffold fails", b.file, line)
		}
	}
	return nil
}

// overlaySection lays v, the value a profile gives the field k, over eff.
func (b *budget) overlaySection(eff *core.Node, k string, v *core.Node) error {
	if k != "build" || !isMapping(v) {
		return b.overlayMarked(eff, k, v)
	}
	build := eff.Member("build")
	if !isMapping(build) {
		build = core.NewMapping(v.Line)
		eff.Set("build", build)
	}
	for i, bk := range v.Keys {
		if err := b.overlayBuild(build, bk, v.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// overlayBuild lays v, the value a profile gives the field k of build,
// over build: a non empty artifact list replaces the list, and any other
// field is overlaid and marked not literal.
func (b *budget) overlayBuild(build *core.Node, k string, v *core.Node) error {
	switch {
	case k != "artifacts":
		return b.overlayMarked(build, k, v)
	case isSequence(v) && len(v.Items) > 0:
		c, err := b.clone(v)
		if err == nil {
			build.Set(k, c)
		}
		return err
	case !isSequence(v) && !isNull(v):
		return fmt.Errorf("%s:%d: a profile's build.artifacts is no list, which Skaffold refuses", b.file, v.Line)
	}
	return nil
}

// overlayMarked lays v over the field k of parent, mapping by mapping,
// and marks the result not literal.
func (b *budget) overlayMarked(parent *core.Node, k string, v *core.Node) error {
	merged, err := b.overlay(parent.Field[k], v)
	if err != nil || merged == nil {
		return err
	}
	markAll(merged)
	parent.Set(k, merged)
	return nil
}

// overlay is v laid over target: a mapping key by key, a null leaving
// what is there, anything else replacing it.
func (b *budget) overlay(target, v *core.Node) (*core.Node, error) {
	switch {
	case isNull(v):
		return target, nil
	case !isMapping(v) || !isMapping(target):
		return b.clone(v)
	}
	for i, k := range v.Keys {
		merged, err := b.overlay(target.Field[k], v.Vals[i])
		if err != nil {
			return nil, err
		}
		if merged != nil { // a null over a key the target lacks adds none
			target.Set(k, merged)
		}
	}
	return target, nil
}

// mayApply marks what the profile p, which may activate itself, changes
// in eff not literal: each field it lays over, and the whole of eff when
// it patches, since a patch may reach any field. A field takes what p
// gives it beside what eff holds, a list p's items after eff's, so each
// value either may hold is read, not literal.
func (b *budget) mayApply(eff, p *core.Node) error {
	if patches := p.Member("patches"); isSequence(patches) && len(patches.Items) > 0 {
		markAll(eff)
		return nil
	}
	for i, k := range p.Keys {
		if slices.Contains(profileMeta, k) {
			continue
		}
		merged, err := b.union(eff.Field[k], p.Vals[i])
		if err != nil {
			return err
		}
		markAll(merged)
		if merged != nil {
			eff.Set(k, merged)
		}
	}
	return nil
}

// union is what target and v may each hold: a mapping key by key, a list
// with v's items after target's, a null leaving target, and v otherwise.
func (b *budget) union(target, v *core.Node) (*core.Node, error) {
	switch {
	case isNull(v):
		return target, nil
	case isSequence(v) && isSequence(target):
		items, err := b.clone(v)
		if err != nil {
			return nil, err
		}
		target.Items = append(target.Items, items.Items...)
		return target, nil
	case !isMapping(v) || !isMapping(target):
		return b.clone(v)
	}
	return target, b.unionKeys(target, v)
}

// unionKeys lays each key of the mapping v over the mapping target as
// union does.
func (b *budget) unionKeys(target, v *core.Node) error {
	for i, k := range v.Keys {
		merged, err := b.union(target.Field[k], v.Vals[i])
		if err != nil {
			return err
		}
		if merged != nil { // a null over a key the target lacks adds none
			target.Set(k, merged)
		}
	}
	return nil
}

// markNulls marks every null in n not literal: Skaffold reads one as the
// zero value of its field, and may then fill in a default.
func markNulls(n *core.Node) {
	if n == nil {
		return
	}
	if isNull(n) {
		n.NotLiteral = true
	}
	for _, item := range n.Items {
		markNulls(item)
	}
	for _, v := range n.Vals {
		markNulls(v)
	}
}
