package kustomize

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// patchEntry is one patches entry: its line, its path or its inline
// patch, and whether it states a target and options, which may let it
// change a name or a kind.
type patchEntry struct {
	line            int
	path, inline    *ref
	target, options bool
}

// madeEntry is one configMapGenerator or secretGenerator entry as it
// bears on which objects the build holds: the id of the object it makes,
// whether its behavior is merge or replace, and whether errata can read
// its name, namespace and behavior.
type madeEntry struct {
	id      id
	line    int
	changes bool
	known   bool
}

// patchRead is what errata reads of a patch: the ids of the strategic
// merge patches it holds and how many it holds, whether it is a JSON
// patch, whether errata can count its documents (read) and read the id
// of each (sure), whether it holds a $patch, which may delete or
// replace the object it matches, and for a JSON patch, whether an
// operation of it may change an id (idOps). changes is whether it may
// change a field of what it patches: a JSON patch with an operation, and
// a strategic merge patch that states more than its object's id.
type patchRead struct {
	ids                                         []id
	docs                                        int
	json, read, sure, directive, idOps, changes bool
}

// unreadPatch is a patch errata cannot read.
var unreadPatch = patchRead{}

// patchAll runs the patchesStrategicMerge and then the patches entries of
// k, the file of l, over ss, as the PatchStrategicMergeTransformer and the
// PatchTransformer do. A strategic merge patch with no target names the
// one object it patches by its id (GetById), and kustomize refuses it
// when no object or two have that id among the ids each has had; a JSON
// patch with no target it refuses. Where errata cannot read the patch,
// or the ids of the objects, it cannot tell, and no value is literal. A
// JSON patch, one with options and one with a $patch may change the ids
// of the objects it patches (renames); a JSON patch only when an
// operation of it may (idOps).
func (w *walk) patchAll(l level, k *kfile, ss []*stream) error {
	if err := w.strategicAll(l, k, ss); err != nil {
		return err
	}
	for _, e := range k.patches {
		p, err := w.patchText(l, e)
		if err == nil {
			err = w.patchOne(l.file, e.line, p, e.target, ss)
		}
		if err != nil {
			return err
		}
		if renames(e, p) {
			unsure(ss)
		}
	}
	return nil
}

// strategicAll runs the patchesStrategicMerge entries of k, the file of
// l, over ss. kustomize runs them as one PatchStrategicMergeTransformer,
// which refuses them when they hold no patch between them.
func (w *walk) strategicAll(l level, k *kfile, ss []*stream) error {
	docs, read := 0, true
	for _, r := range k.psm {
		p, err := w.strategic(l, r)
		if err == nil {
			err = w.patchOne(l.file, r.line, p, false, ss)
		}
		if err != nil {
			return err
		}
		docs, read = docs+p.docs, read && p.read
	}
	if len(k.psm) > 0 && read && docs == 0 {
		return fmt.Errorf("%s:%d: the patchesStrategicMerge entries hold no patch, which kustomize refuses as empty", l.file, k.psm[0].line)
	}
	return nil
}

// renames reports whether p, the patch of the patches entry e, may change
// the id of an object it patches. A strategic merge patch with no options
// does not, with a target or none: kustomize's ApplySmPatch keeps the
// kind, name and namespace of the object unless options allow a change.
// A JSON patch does when one of its operations may (idOps).
func renames(e patchEntry, p patchRead) bool {
	return e.options || p.idOps || !p.sure || p.directive
}

// patchOne matches p, the patch at line of file, with a target when
// targeted, against the objects of ss. kustomize's PatchTransformer
// refuses a target over more than one strategic merge patch, and a patch
// whose kind or name it cannot read, so where errata cannot read a
// targeted patch's documents, no value is literal. Nor is one where p
// changes a field: kustomize refuses a JSON patch operation whose path the
// object does not hold, a failing test, and a strategic merge patch that
// holds a field in another kind than the object does, or than a later
// step reads it as, and errata does not read an object's fields.
func (w *walk) patchOne(file string, line int, p patchRead, targeted bool, ss []*stream) error {
	at := fmt.Sprintf("%s:%d: the patch", file, line)
	w.loose = w.loose || p.changes
	if targeted {
		return w.targetedPatch(at, p)
	}
	switch {
	case p.json:
		return fmt.Errorf("%s is a JSON patch with no target, which kustomize refuses", at)
	case !p.sure:
		w.loose = true
		return nil
	}
	for _, pid := range p.ids {
		if err := w.patchId(at, file, pid, ss); err != nil {
			return err
		}
	}
	return nil
}

// targetedPatch checks p, the patch with a target at at: one target over
// two strategic merge patches is refused, and one whose ids errata cannot
// read leaves no value literal.
func (w *walk) targetedPatch(at string, p patchRead) error {
	if !p.json && p.docs > 1 {
		return fmt.Errorf("%s states a target over %d strategic merge patches, which kustomize refuses", at, p.docs)
	}
	w.loose = w.loose || !p.sure
	return nil
}

// patchId matches pid, an id the patch at names, against the objects of
// ss, as GetById takes one object of that id.
func (w *walk) patchId(at, file string, pid id, ss []*stream) error {
	n, known, err := w.tally(file, ss, pid.equals)
	switch {
	case err != nil:
		return err
	case n > 1:
		return fmt.Errorf("%s names the %s %s, which %d objects of the build have been, which kustomize refuses", at, pid.kind, core.Quote(pid.name), n)
	case n == 0 && known:
		return fmt.Errorf("%s names the %s %s of %s%s, which no object of the build is, which kustomize refuses", at, pid.kind, core.Quote(pid.name), pid.apiVersion(), pid.where())
	}
	w.loose = w.loose || !known
	return nil
}

// strategic is the patchesStrategicMerge entry r of the file of l. One
// that holds a list, a JSON patch to the patches field, is refused:
// kustomize reads the entry as objects, and finds no metadata in a list.
func (w *walk) strategic(l level, r ref) (patchRead, error) {
	p, err := w.strategicText(l, r)
	if err == nil && p.json {
		err = fmt.Errorf("%s:%d: the patchesStrategicMerge entry holds a list, where kustomize reads objects, and refuses it as missing their metadata", l.file, r.line)
	}
	return p, err
}

// strategicText is the patch of the patchesStrategicMerge entry r of the
// file of l, which kustomize's loadFromPaths reads as a patch of its own
// when it parses as objects, and else as the path of one.
func (w *walk) strategicText(l level, r ref) (patchRead, error) {
	if r.notLiteral {
		return unreadPatch, nil
	}
	if w.inline(l.file, r.text) {
		return w.readPatch(l.file, []byte(r.text)), nil
	}
	return w.patchFile(l, "patchesStrategicMerge", r)
}

// patchText is the patch of the patches entry e of the file of l.
func (w *walk) patchText(l level, e patchEntry) (patchRead, error) {
	switch {
	case e.path != nil:
		return w.patchFile(l, "patches", *e.path)
	case e.inline == nil || e.inline.notLiteral:
		return unreadPatch, nil
	}
	return w.readPatch(l.file, []byte(strings.TrimSpace(e.inline.text))), nil
}

// patchFile is the patch of the file r, a path the file of l names under
// key, which kustomize's loader loads. A URL and a file over the limits
// errata does not read.
func (w *walk) patchFile(l level, key string, r ref) (patchRead, error) {
	p, ok, err := w.fileIn(l, key, r)
	if err != nil || !ok {
		return unreadPatch, err
	}
	data, ok, err := w.readObjects(p)
	if err != nil || !ok || core.TemplateNotLiteral(p, nil) != nil {
		return unreadPatch, err
	}
	return w.readPatch(p, data), nil
}

// readPatch is what errata reads of data, a patch in file: a JSON patch,
// when its first document is a list that holds an item, as
// jsonPatchFromBytes reads it, and else strategic merge patches, one for
// each document that is not empty, sure where each is a mapping that
// states its kind and name. kustomize's SliceFromBytes reads an empty list
// as no object, and its PatchTransformer then takes the patch as a
// strategic merge one of no document, which does nothing, with a target or
// none; so does errata. A patch that
// writes one of kustomize's internal annotations may rename what it
// patches as kustomize alone knows, so errata does not read it, and nor
// one that starts with [ and is no JSON patch, which kustomize reads as
// JSON alone (jsonPatchFromBytes) and so cannot parse.
func (w *walk) readPatch(file string, data []byte) patchRead {
	docs, r := w.docs(file, data)
	if r == nil || keyed(docs, internal) || !jsonForm(data) {
		return unreadPatch
	}
	p := patchRead{read: true, sure: true, directive: keyed(docs, func(key string) bool { return key == "$patch" })}
	if len(docs) > 0 && docs[0].Shape == core.Sequence && len(docs[0].Items) > 0 {
		p.json, p.idOps, p.changes = true, slices.ContainsFunc(docs[0].Items, opMayRename), true
		return p
	}
	r.strategicDocs(&p, docs)
	return p
}

// strategicDocs counts in p the strategic merge patches of docs, one for
// each document that is not empty, and notes the id of each, sure where
// each is a mapping that states its kind and name, and whether one states
// more than its id.
func (r *reading) strategicDocs(p *patchRead, docs []*core.Node) {
	for _, d := range docs {
		o, held, readable := r.objectOf(d)
		if !held {
			continue
		}
		p.docs++
		p.sure = p.sure && readable
		p.changes = p.changes || !names(d)
		if readable {
			p.ids = append(p.ids, o.cur)
		}
	}
}

// names reports whether d, a strategic merge patch, states nothing but
// the id it names its object by: its apiVersion, its kind, and its
// metadata's name and namespace. Such a patch changes no field.
func names(d *core.Node) bool {
	return onlyKeys(d, "apiVersion", "kind", "metadata") && onlyKeys(d.Field["metadata"], "name", "namespace")
}

// onlyKeys reports whether n holds no key but keys. None is no key.
func onlyKeys(n *core.Node, keys ...string) bool {
	return n == nil || !slices.ContainsFunc(n.Keys, func(k string) bool { return !slices.Contains(keys, k) })
}

// jsonForm reports whether data, a patch, is in a form kustomize's
// jsonPatchFromBytes reads, where it starts with [: a JSON list of
// objects, as jsonpatch.DecodePatch decodes it. A patch that starts with
// anything else kustomize reads as YAML.
func jsonForm(data []byte) bool {
	var ops []map[string]json.RawMessage
	return len(data) == 0 || data[0] != '[' || json.Unmarshal(data, &ops) == nil
}

// opMayRename reports whether op, an operation of a JSON patch, may
// change the id of the object it patches: one of an op other than test,
// add, remove, replace, copy and move, or none errata can read, and one
// whose path, or for a move its from, is a place idPath names. A path
// errata cannot read it takes as "", the whole object.
func opMayRename(op *core.Node) bool {
	name, _ := scalarText(op.Field["op"], true)
	places := []*core.Node{op.Field["path"]}
	switch name {
	case "test":
		return false
	case "add", "remove", "replace", "copy":
	case "move":
		places = append(places, op.Field["from"])
	default:
		return true
	}
	return slices.ContainsFunc(places, func(n *core.Node) bool {
		ptr, _ := scalarText(n, true)
		return idPath(ptr)
	})
}

// idPath reports whether the JSON pointer ptr names the whole object, its
// kind, its apiVersion, its metadata, or the name, namespace or
// annotations of it, the last of which kustomize's internal annotations
// rename an object by. The empty pointer is the whole object, and one
// that does not start with a slash names no place errata can tell, so
// both count.
func idPath(ptr string) bool {
	rest, ok := strings.CutPrefix(ptr, "/")
	if !ok {
		return true
	}
	first, second, _ := strings.Cut(rest, "/")
	second, _, _ = strings.Cut(second, "/")
	switch first {
	case "kind", "apiVersion":
		return true
	case "metadata":
		return second == "" || second == "name" || second == "namespace" || second == "annotations"
	}
	return false
}

// internal reports whether key is one of kustomize's internal
// annotations, such as internal.config.kubernetes.io/previousNames or
// allowNameChange, by which kustomize renames an object or matches it by
// an id errata does not follow.
func internal(key string) bool {
	return strings.HasPrefix(key, "internal.config.kubernetes.io/")
}

// keyed reports whether a mapping of docs, or one under its keys at any
// depth, holds a key match takes, as the key reads once YAML has decoded
// its escapes, its quotes and its folds, which kustomize matches it as. A
// key inside a list it does not look at: no list holds the object's id or
// its annotations, and kustomize reads a JSON patch's operations, a list,
// by their paths (opMayRename).
func keyed(docs []*core.Node, match func(string) bool) bool {
	return slices.ContainsFunc(docs, func(n *core.Node) bool {
		return slices.ContainsFunc(n.Keys, match) || keyed(n.Vals, match)
	})
}

// replicaKinds are the kinds kustomize's builtin replicas configuration
// sets spec/replicas of, of any group and version.
var replicaKinds = map[string]bool{"Deployment": true, "ReplicationController": true, "ReplicaSet": true, "StatefulSet": true}

// replicas runs the replicas entries of k, the file file, over ss, as the
// ReplicaCountTransformer matches them: by the name of any id an object
// of one of replicaKinds has had. kustomize refuses an entry that matches
// none. One whose name errata cannot read, or whose objects it cannot
// tell, leaves no value literal.
func (w *walk) replicas(file string, k *kfile, ss []*stream) error {
	for _, r := range k.replicas {
		if r.notLiteral {
			w.loose = true
			continue
		}
		n, known, err := w.tally(file, ss, func(i id) bool { return i.name == r.text && replicaKinds[i.kind] })
		switch {
		case err != nil:
			return err
		case n == 0 && known:
			return fmt.Errorf("%s:%d: replicas names %s, which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses", file, r.line, core.Quote(r.text))
		case n == 0:
			w.loose = true
		}
	}
	return nil
}

// paths refuses a path the file of l names that kustomize refuses, as it
// refuses a resource: the file of a generator's files and env files, and
// the generators, transformers and validators entries that are no
// objects of their own. The patches' paths patchAll checks.
func (w *walk) paths(l level, k *kfile) error {
	for _, r := range k.sources {
		if _, _, err := w.fileIn(l, "a generator", r); err != nil {
			return err
		}
	}
	for _, p := range k.plugins {
		if err := w.plugin(l, p.key, p.ref); err != nil {
			return err
		}
	}
	return nil
}

// pluginRef is an entry of generators, transformers or validators, by
// its key.
type pluginRef struct {
	key string
	ref ref
}

// matched notes in k, for every read, what top states that bears on which
// objects the build holds and the entries kustomize matches against them:
// its patches, its generators' entries and the paths they read, its
// replicas entries and its plugins.
func (r *reading) matched(k *kfile, top *core.Node) error {
	var err error
	k.psm, err = r.refs(nil, top.Field["patchesStrategicMerge"], "patchesStrategicMerge")
	for _, step := range []func() error{
		func() error { return r.patchEntries(k, top.Field["patches"]) },
		func() error { return r.madeEntries(k, top.Field[readConfigMap], "ConfigMap") },
		func() error { return r.madeEntries(k, top.Field["secretGenerator"], "Secret") },
		func() error { return r.replicaNames(k, top.Field["replicas"]) },
		func() error { return r.pluginEntries(k, top) },
	} {
		if err != nil {
			return err
		}
		err = step()
	}
	return err
}

// pluginEntries notes the generators, transformers and validators entries
// of top, each by its key.
func (r *reading) pluginEntries(k *kfile, top *core.Node) error {
	for _, key := range []string{"generators", "transformers", "validators"} {
		refs, err := r.refs(nil, top.Field[key], key)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			k.plugins = append(k.plugins, pluginRef{key, ref})
		}
	}
	return nil
}

// patchEntries notes each entry of the patches list n. One with neither a
// path nor a patch, or with both, is refused, as kustomize refuses it.
func (r *reading) patchEntries(k *kfile, n *core.Node) error {
	return r.entries(n, func(item *core.Node) error {
		e := patchEntry{line: item.Line, target: stated(item.Field["target"]), options: holdsAny(item, []string{"options"})}
		var err error
		if e.path, err = r.refOf(item.Field["path"], r.computed); err != nil {
			return err
		}
		if e.inline, err = r.refOf(item.Field["patch"], r.notLiteral); err != nil {
			return err
		}
		if (e.path == nil) == (e.inline == nil) {
			return core.LineError(item.Line, "an item of patches states both a path and a patch, or neither, which kustomize refuses")
		}
		k.patches = append(k.patches, e)
		return nil
	})
}

// refOf is the ref of the scalar n, nil when n states none, not literal
// where computed says.
func (r *reading) refOf(n *core.Node, computed func(*core.Node) (bool, error)) (*ref, error) {
	if !stated(n) || strings.TrimSpace(n.Text) == "" {
		return nil, nil
	}
	nl, err := computed(n)
	return &ref{text: n.Text, line: n.Line, notLiteral: nl}, err
}

// madeEntries notes each entry of the generator list n, which makes
// objects of kind: the id of the object it makes, its behavior, and the
// paths of its files and env files.
func (r *reading) madeEntries(k *kfile, n *core.Node, kind string) error {
	return r.entries(n, func(item *core.Node) error {
		g, err := r.madeEntry(item, kind)
		if err != nil {
			return err
		}
		k.made = append(k.made, g)
		return r.sourcesOf(k, item)
	})
}

// madeEntry is the generator entry item, which makes an object of kind.
// One whose name is none or empty is refused, as kustomize's
// makeBaseNode refuses it for a ConfigMap and a Secret alike.
func (r *reading) madeEntry(item *core.Node, kind string) (madeEntry, error) {
	g := madeEntry{line: item.Line, known: true, id: id{version: "v1", kind: kind}}
	var behavior string
	for _, f := range []struct {
		key string
		to  *string
	}{{"name", &g.id.name}, {"namespace", &g.id.namespace}, {"behavior", &behavior}} {
		v, err := r.value(item.Field[f.key])
		switch {
		case err != nil:
			return g, err
		case v != nil:
			*f.to, g.known = v.Text, g.known && !v.NotLiteral
		}
	}
	if g.id.name == "" {
		return g, core.LineError(item.Line, "the %s generator entry states no name, which kustomize refuses", kind)
	}
	g.changes = behavior == "merge" || behavior == "replace"
	return g, nil
}

// sourcesOf notes the paths the generator entry item reads: the path of
// each files item, after a KEY= when it has one, and its env files.
func (r *reading) sourcesOf(k *kfile, item *core.Node) error {
	for _, f := range list(item.Field["files"]) {
		p := f.Text
		if key, after, ok := strings.Cut(p, "="); ok {
			if key == "" || after == "" {
				return core.LineError(f.Line, "the files item %s names no key or no path, which kustomize refuses", core.Quote(p))
			}
			p = after
		}
		nl, err := r.computed(f)
		if err != nil {
			return err
		}
		k.sources = append(k.sources, ref{text: p, line: f.Line, notLiteral: nl})
	}
	envs, err := r.refs(nil, item.Field["envs"], "envs")
	if err != nil {
		return err
	}
	env, err := r.refOf(item.Field["env"], r.computed)
	if env != nil {
		envs = append(envs, *env)
	}
	k.sources = append(k.sources, envs...)
	return err
}

// replicaNames notes the name of each replicas entry, which replicasNamed
// has refused to be none.
func (r *reading) replicaNames(k *kfile, n *core.Node) error {
	return r.entries(n, func(item *core.Node) error {
		v, err := r.value(item.Field["name"])
		if err != nil || v == nil {
			return err
		}
		k.replicas = append(k.replicas, ref{text: v.Text, line: v.At.Line, notLiteral: v.NotLiteral})
		return nil
	})
}
