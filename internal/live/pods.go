package live

import (
	"context"
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/imageref"
	"github.com/f-klement/errata/internal/provider"
)

// pod is what a pinned entry reads of a live pod: its name, the object
// that controls it, and its containers that run an image.
type pod struct {
	namespace, name string
	owner           *owner
	running         []container
}

// owner is an object's controller, as its ownerReferences name it.
type owner struct{ apiVersion, kind, name, uid string }

// container is one container of a pod that runs an image: its group,
// containers or initContainers, its name, the image ID and the image its
// status reports, and the image its spec names.
type container struct {
	group, name           string
	imageID, status, spec string
}

// statusGroups are the lists of a pod's status whose containers a pin can
// name, by the key of the pod spec's list they hold the status of. An
// ephemeral container is added to a running pod and no workload's template
// may hold one, so no manifest pins it.
var statusGroups = []struct{ status, spec string }{
	{"containerStatuses", "containers"},
	{"initContainerStatuses", "initContainers"},
}

// podsOf is every pod of objs that runs: a pod that succeeded or failed
// runs no container, so it is left out.
func podsOf(objs []provider.Object) []pod {
	var out []pod
	for _, o := range objs {
		status := object(o.Doc["status"])
		switch str(status["phase"]) {
		case "Succeeded", "Failed":
			continue
		}
		meta := object(o.Doc["metadata"])
		out = append(out, pod{namespace: str(meta["namespace"]), name: str(meta["name"]), owner: controller(meta), running: runningOf(o.Doc)})
	}
	return out
}

// runningOf is every container of the pod doc whose status names the image
// ID it runs. One that has not started names none, and is left out.
func runningOf(doc map[string]any) []container {
	spec, status := object(doc["spec"]), object(doc["status"])
	var out []container
	for _, g := range statusGroups {
		images := map[string]string{}
		for _, c := range list(spec[g.spec]) {
			m := object(c)
			images[str(m["name"])] = str(m["image"])
		}
		for _, s := range list(status[g.status]) {
			m := object(s)
			c := container{group: g.spec, name: str(m["name"]), imageID: str(m["imageID"]), status: str(m["image"])}
			if c.imageID == "" {
				continue
			}
			c.spec = images[c.name]
			out = append(out, c)
		}
	}
	return out
}

// controller is the owner reference of meta that is the object's
// controller, or nil.
func controller(meta map[string]any) *owner {
	for _, r := range list(meta["ownerReferences"]) {
		m := object(r)
		if c, ok := m["controller"].(bool); ok && c {
			return &owner{apiVersion: str(m["apiVersion"]), kind: str(m["kind"]), name: str(m["name"]), uid: str(m["uid"])}
		}
	}
	return nil
}

// runs is the digest of the container's image ID where the ID names a
// repository: the digest of one of the references the runtime holds the
// image under, which may be another manifest of it than the one the pod
// was started from, such as one platform's manifest of an index. An image
// ID that is the image's own ID, sha256:... with no repository, names
// none, and nor does one errata cannot read.
func (c container) runs() string {
	return digestOf(trimScheme(c.imageID))
}

// held names the image the container runs as the runtime holds it: by the
// digest its image ID names, or as an image whose ID names no repository.
func (c container) held() string {
	if d := c.runs(); d != "" {
		return "the image the runtime holds as " + d
	}
	return "an image whose ID " + core.Quote(c.imageID) + " names no repository digest"
}

// started is the digest the container was started from: the digest its
// spec's image names, when the runtime confirms it, by an image ID or a
// status image of that digest. Without that, the spec may have changed
// since the container started, and ok is false.
func (c container) started() (string, bool) {
	d := digestOf(c.spec)
	if d == "" || c.runs() != d && digestOf(c.status) != d {
		return "", false
	}
	return d, true
}

// digestOf is the digest the reference s names, or "" when it names none
// or is no reference.
func digestOf(s string) string {
	ref, err := imageref.Parse(s)
	if err != nil {
		return ""
	}
	return ref.Digest
}

// workloadKey names an object as an owner reference and a manifest both
// can: its API group, kind, namespace and name.
type workloadKey struct{ group, kind, namespace, name string }

// containerKey names a container of a workload by its group and name.
type containerKey struct {
	w           workloadKey
	group, name string
}

// pinIndex is the pins of the manifests by container, the objects that
// pin any, and the objects that write no namespace, by group, kind and
// name, each with the file that writes it; fix says how to give such an
// object a namespace.
type pinIndex struct {
	pins     map[containerKey][]k8s.Pin
	objects  map[workloadKey]bool
	unscoped map[workloadKey]string
	fix      string
}

// indexPins indexes ps, where fix gives an object that writes no namespace
// one. A pin of such an object pins no pod: kubectl's context, a
// kustomization or an Argo destination puts the object in a namespace the
// file does not name.
func indexPins(ps []k8s.Pin, fix string) pinIndex {
	idx := pinIndex{pins: map[containerKey][]k8s.Pin{}, objects: map[workloadKey]bool{}, unscoped: map[workloadKey]string{}, fix: fix}
	for _, p := range ps {
		w := workloadKey{group: apiGroup(p.APIVersion), kind: p.Kind, namespace: p.Namespace, name: p.Name}
		if p.Namespace == "" {
			if _, ok := idx.unscoped[w]; !ok {
				idx.unscoped[w] = p.Image.At.File
			}
			continue
		}
		idx.objects[w] = true
		k := containerKey{w: w, group: p.Group, name: p.Container}
		idx.pins[k] = append(idx.pins[k], p)
	}
	return idx
}

// holds is w when a manifest pins it, for p, which w is or is above, and
// nil when none does. An object of w's group, kind and name that a
// manifest writes with no namespace is an error in any namespace, default
// too, since errata cannot tell whether that object is w.
func (idx pinIndex) holds(w workloadKey, p pod) (*workloadKey, error) {
	u := w
	u.namespace = ""
	if file, ok := idx.unscoped[u]; ok {
		return nil, fmt.Errorf("%s: %s comes from %s %s, which %s writes with no namespace: kubectl's context, a kustomization's namespace or an Argo destination decides its namespace outside the file, so errata cannot tell whether it is this pod's; %s", Key, p, w.kind, core.Quote(w.name), file, idx.fix)
	}
	if idx.objects[w] {
		return &w, nil
	}
	return nil, nil
}

// apiGroup is the group of an apiVersion: "" for v1, apps for apps/v1.
func apiGroup(apiVersion string) string {
	group, _, ok := strings.Cut(apiVersion, "/")
	if !ok {
		return ""
	}
	return group
}

// readOwners are the owner kinds a pinned entry reads to find the object
// above them: a Deployment's ReplicaSet and a CronJob's Job stand between a
// pod and the object a manifest writes, and so do those of a custom
// resource built the same way, such as an Argo Rollout's ReplicaSet.
var readOwners = map[[2]string]bool{{"apps", "ReplicaSet"}: true, {"batch", "Job"}: true}

// ownerIndex is the controllers of the owners read so far, by the
// apiVersion and kind read, and in each by namespace, name and uid.
type ownerIndex map[[2]string]map[[3]string]*owner

// pinnedOwner is the object that pins p's containers: the nearest of p,
// its controller, and the controller of that, when it is one readOwners
// names, that the manifests hold. nil when they hold none of them.
func (oi ownerIndex) pinnedOwner(ctx context.Context, rd *reads, p pod, idx pinIndex) (*workloadKey, error) {
	w := workloadKey{kind: "Pod", namespace: p.namespace, name: p.name}
	var o *owner
	for level := 0; ; level++ {
		k, err := idx.holds(w, p)
		if k != nil || err != nil {
			return k, err
		}
		if o, err = oi.above(ctx, rd, p, o, level); o == nil || err != nil {
			return nil, err
		}
		w = workloadKey{group: apiGroup(o.apiVersion), kind: o.kind, namespace: p.namespace, name: o.name}
	}
}

// above is the object above o, the object level steps above p: p's
// controller above p itself, at level 0, and at level 1 the controller of
// o when o is of a kind readOwners names. nil above that, or when there is
// none.
func (oi ownerIndex) above(ctx context.Context, rd *reads, p pod, o *owner, level int) (*owner, error) {
	switch {
	case level == 0:
		return p.owner, nil
	case level > 1 || !readOwners[[2]string{apiGroup(o.apiVersion), o.kind}]:
		return nil, nil
	}
	return oi.controllerOf(ctx, rd, p.namespace, *o)
}

// controllerOf is the controller of o, in namespace, reading the objects of
// o's kind the first time one is asked for. nil when o is not there, or
// has none.
func (oi ownerIndex) controllerOf(ctx context.Context, rd *reads, namespace string, o owner) (*owner, error) {
	kind := [2]string{o.apiVersion, o.kind}
	byName, ok := oi[kind]
	if !ok {
		objs, err := rd.read(ctx, provider.Query{APIVersion: o.apiVersion, Kind: o.kind, Namespace: rd.namespace})
		if err != nil {
			return nil, err
		}
		byName = map[[3]string]*owner{}
		for _, obj := range objs {
			meta := object(obj.Doc["metadata"])
			byName[[3]string{str(meta["namespace"]), str(meta["name"]), str(meta["uid"])}] = controller(meta)
		}
		oi[kind] = byName
	}
	return byName[[3]string{namespace, o.name, o.uid}], nil
}

// object is v as a JSON object, or nil.
func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// list is v as a JSON array, or nil.
func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// str is v as a JSON string, or "".
func str(v any) string {
	s, _ := v.(string)
	return s
}
