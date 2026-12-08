package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// readOrphans is the read of a spec with orphans: the Application it names,
// as the reply's first file, and each object the Application lists in its
// status.resources with requiresPruning true, an orphan, which the live
// system holds and the revision the Application compared no longer does,
// as a file of its own. The one reconciler entry is the Application's own
// facts, for its file, since errata judges the orphans by them; the orphans
// carry none. The plugin reads the Application and gets each orphan by
// name, and lists nothing, so it reads only what the Application tracks.
//
// Every read it cannot finish is the reply's error, so errata never reads
// a list it could not complete as no orphans: an Application whose spec
// is not the one it last compared, a list of resources or an entry of a
// shape Argo CD does not write, and an orphan the plugin may not read. An
// orphan the cluster no longer holds was pruned since Argo CD listed it,
// and is left out.
func readOrphans(ctx context.Context, protocol int, spec Spec, maxBytes int64) ([]wire.File, []wire.Reconciler, error) {
	if err := checkOrphansSpec(protocol, spec); err != nil {
		return nil, nil, err
	}
	c, err := Connect(ctx, ReadOnly)
	if err != nil {
		return nil, nil, err
	}
	app, err := getApplication(ctx, c, spec)
	if err != nil {
		return nil, nil, err
	}
	entries, err := orphansOf(app.Object)
	if err != nil {
		return nil, nil, fmt.Errorf("the Application %s/%s: %w", spec.Namespace, spec.Name, err)
	}
	out := &files{max: maxBytes}
	if err := out.add(app); err != nil {
		return nil, nil, err
	}
	rc := wire.Reconciler{File: out.files[0].Path, Kind: "Application", Namespace: app.GetNamespace(), Name: app.GetName(), Sync: str(app.Object, "status", "sync", "status")}
	facts(&rc, app.Object)
	for _, e := range entries {
		if err := out.orphan(ctx, c, e); err != nil {
			return nil, nil, fmt.Errorf("the Application %s/%s lists %s as an orphan: %w", spec.Namespace, spec.Name, e, err)
		}
	}
	recs := []wire.Reconciler{rc}
	return out.files, recs, out.fits(recs)
}

// checkOrphansSpec refuses a read of orphans in a protocol before 4, whose
// reply carries no facts, and a spec that names no one Application.
func checkOrphansSpec(protocol int, spec Spec) error {
	switch {
	case protocol < wire.Protocol4:
		return fmt.Errorf("orphans needs protocol 4, whose read reply carries the Application's facts; this read is of protocol %d", protocol)
	case spec.Kind != "Application" || spec.APIVersion != "" && spec.APIVersion != applicationVersion:
		return fmt.Errorf("orphans reads an Argo CD Application, kind Application of %s, not %s %s", applicationVersion, spec.APIVersion, spec.Kind)
	case spec.Namespace == "" || spec.Name == "":
		return errors.New("orphans reads one Application: write its namespace and its name")
	}
	return nil
}

// getApplication is the Application spec names, from c. A cluster that serves
// no Application, or does not hold this one, is an error; one that forbids
// the read is the gap Classify makes of it, as for any read.
func getApplication(ctx context.Context, c *Client, spec Spec) (*unstructured.Unstructured, error) {
	a := newArgo(c)
	if a.none != "" {
		return nil, errors.New(a.none)
	}
	app, err := a.apps.Namespace(spec.Namespace).Get(ctx, spec.Name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return nil, fmt.Errorf("the cluster at %s holds no Application %s/%s", c.Host, spec.Namespace, spec.Name)
	case err != nil:
		return nil, Classify(c.Host, err)
	}
	return app, nil
}

// orphanEntry is one entry of an Application's status.resources that
// requires pruning: the group, version, kind, namespace and name of the
// object, as Argo CD writes them.
type orphanEntry struct {
	group, version, kind, namespace, name string
}

// String names e in a message: its kind, namespace and name.
func (e orphanEntry) String() string {
	if e.namespace == "" {
		return e.kind + " " + e.name
	}
	return e.kind + " " + e.namespace + "/" + e.name
}

// orphansOf is the orphans app lists (orphanEntries), when its list is of
// the spec it holds (comparedSpec).
func orphansOf(app map[string]any) ([]orphanEntry, error) {
	if err := comparedSpec(app); err != nil {
		return nil, err
	}
	return orphanEntries(app)
}

// comparedSpec is nil when app's spec.source, or spec.sources, and its
// spec.destination are those of its last comparison, status.sync.comparedTo,
// of which its status.resources is. Argo CD itself compares again when they
// differ (argo-cd controller/appcontroller.go, needRefreshAppStatus), and
// until it has, the list is of a spec the Application no longer holds,
// which may lack an orphan of the spec it does. Argo CD compares typed
// structs and writes comparedTo without its empty fields, so each side is
// compared without its zero values (nonZero). An Application of a source
// hydrator is refused first: Argo CD compares its syncSource, so its
// comparedTo.source is no spec.source of its own (argo-cd
// pkg/apis/application/v1alpha1/types.go, GetSource).
func comparedSpec(app map[string]any) error {
	if h, ok := valueAt(app, "spec", "sourceHydrator").(map[string]any); ok && h != nil {
		return errors.New("its spec.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read")
	}
	source := "source"
	if l, _ := valueAt(app, "spec", "sources").([]any); len(l) > 0 {
		source = "sources"
	}
	for _, key := range []string{source, "destination"} {
		if !same(nonZero(valueAt(app, "spec", key)), nonZero(valueAt(app, "status", "sync", "comparedTo", key))) {
			return fmt.Errorf("its spec.%s is not the one it last compared, status.sync.comparedTo.%s, so its list of resources is not of the spec it holds", key, key)
		}
	}
	return nil
}

// nonZero is v without its zero values, nil when nothing is left: false,
// "", 0, and a mapping or list that holds nothing else, at every depth.
func nonZero(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return nonZeroMapping(v)
	case []any:
		return nonZeroList(v)
	}
	if v == nil || v == false || v == "" || v == int64(0) || v == float64(0) {
		return nil
	}
	return v
}

// nonZeroMapping is m without its zero values (nonZero), nil when nothing
// is left.
func nonZeroMapping(m map[string]any) any {
	out := map[string]any{}
	for k, item := range m {
		if item = nonZero(item); item != nil {
			out[k] = item
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nonZeroList is l with each item without its zero values (nonZero), nil
// when no item is left.
func nonZeroList(l []any) any {
	out := make([]any, len(l))
	for i, item := range l {
		out[i] = nonZero(item)
	}
	if !slices.ContainsFunc(out, func(item any) bool { return item != nil }) {
		return nil
	}
	return out
}

// same reports whether a and b, values decoded from JSON, encode alike.
// encoding/json writes a mapping's keys in order, so equal values encode
// to equal bytes; a value it cannot encode is unlike any other.
func same(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// orphanEntries are the entries of app's status.resources whose
// requiresPruning is true, and that are no hook. Argo CD writes each entry
// as a ResourceStatus (argo-cd pkg/apis/application/v1alpha1/types.go):
// group, version, kind, namespace and name, each left out when empty, and
// hook and requiresPruning left out when false. It marks a live hook
// requiresPruning too, but a sync never prunes a hook, which Argo CD
// deletes by its own delete policy, so a hook is no orphan. It leaves the
// list out when it is empty, so no list is no entries; a value of another
// shape is an error, since read as no orphans it would pass a rule that
// found none.
func orphanEntries(app map[string]any) ([]orphanEntry, error) {
	v := valueAt(app, "status", "resources")
	list, ok := v.([]any)
	if v != nil && !ok {
		return nil, errors.New("status.resources is no list, so the plugin cannot tell which objects it tracks that git no longer holds")
	}
	var out []orphanEntry
	for i, item := range list {
		e, orphan, err := orphanOf(item)
		if err != nil {
			return nil, fmt.Errorf("entry %d of status.resources%w", i+1, err)
		}
		if orphan {
			out = append(out, e)
		}
	}
	return out, nil
}

// orphanOf is the object item, an entry of status.resources, names, and
// whether it is an orphan: no hook, and requiresPruning true. Its error
// follows the words "entry n of status.resources".
func orphanOf(item any) (orphanEntry, bool, error) {
	m, ok := item.(map[string]any)
	if !ok {
		return orphanEntry{}, false, errors.New(" is no mapping")
	}
	hook, err := flag(m, "hook")
	if err != nil {
		return orphanEntry{}, false, err
	}
	prune, err := flag(m, "requiresPruning")
	if err != nil {
		return orphanEntry{}, false, err
	}
	if hook || !prune {
		return orphanEntry{}, false, nil
	}
	e, err := entryFields(m)
	if err != nil {
		return orphanEntry{}, false, fmt.Errorf(": %w", err)
	}
	return e, true, nil
}

// flag is the bool at key in m, false when m leaves it out, as Argo CD
// leaves out a false one, and an error when it is no bool.
func flag(m map[string]any, key string) (bool, error) {
	v, set := m[key]
	b, ok := v.(bool)
	if set && !ok {
		return false, fmt.Errorf(" has a %s that is neither true nor false", key)
	}
	return b, nil
}

// entryFields reads the object an entry of status.resources names: kind,
// version and name it must write, group and namespace it may leave out,
// and each that it writes is a string.
func entryFields(m map[string]any) (orphanEntry, error) {
	var e orphanEntry
	for _, f := range []struct {
		key      string
		to       *string
		required bool
	}{{"group", &e.group, false}, {"version", &e.version, true}, {"kind", &e.kind, true}, {"namespace", &e.namespace, false}, {"name", &e.name, true}} {
		v, set := m[f.key]
		s, ok := v.(string)
		switch {
		case set && !ok:
			return orphanEntry{}, fmt.Errorf("its %s is no string", f.key)
		case f.required && s == "":
			return orphanEntry{}, fmt.Errorf("it names no %s", f.key)
		}
		*f.to = s
	}
	return e, nil
}

// orphan adds the object e names, got by its name, or nothing when the
// cluster no longer holds it. A get the cluster forbids is an error of its
// own, never the gap Classify makes of it: the plugin read the Application,
// so the cluster was reached, and an orphan it may not read is one it
// cannot tell is there.
func (f *files) orphan(ctx context.Context, c *Client, e orphanEntry) error {
	gv := e.version
	if e.group != "" {
		gv = e.group + "/" + e.version
	}
	m, err := c.Mapping(gv, e.kind)
	if err != nil {
		return err
	}
	var ri dynamic.ResourceInterface = c.Dynamic.Resource(m.Resource)
	if m.Scope.Name() == meta.RESTScopeNameNamespace {
		if e.namespace == "" {
			return fmt.Errorf("the kind %s is namespaced, and the entry names no namespace", e.kind)
		}
		ri = c.Dynamic.Resource(m.Resource).Namespace(e.namespace)
	}
	obj, err := ri.Get(ctx, e.name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case apierrors.IsForbidden(err):
		return errors.New("no permission to read it: " + err.Error())
	case err != nil:
		return Classify(c.Host, err)
	}
	return f.add(obj)
}
