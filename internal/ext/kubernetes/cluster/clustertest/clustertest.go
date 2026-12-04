// Package clustertest is a fake Kubernetes API server for the tests of the
// plugin's cluster path, on the loopback address in the test's process: it
// serves discovery for the resources it is given, aggregated (apidiscovery
// v2) when the client asks for it as API servers since 1.30 do, or the
// legacy documents, gets and lists their objects, in pages when asked, and
// answers a server-side apply, storing the object only when the apply is no
// dry run. Nothing is downloaded and no cluster is needed, so the tests run
// on the suite's runner as any other test does. It is no part of the plugin.
package clustertest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Resource is one resource the server serves: its group ("" for core),
// version, kind, plural name and whether its objects are namespaced.
type Resource struct {
	Group, Version, Kind, Plural string
	Namespaced                   bool
}

// The built in resources the tests read.
var (
	ConfigMaps  = Resource{Version: "v1", Kind: "ConfigMap", Plural: "configmaps", Namespaced: true}
	Namespaces  = Resource{Version: "v1", Kind: "Namespace", Plural: "namespaces"}
	Deployments = Resource{Group: "apps", Version: "v1", Kind: "Deployment", Plural: "deployments", Namespaced: true}
	// PersistentVolumeClaims are core's claims, whose binding the
	// controller writes into the claim's metadata and spec.
	PersistentVolumeClaims = Resource{Version: "v1", Kind: "PersistentVolumeClaim", Plural: "persistentvolumeclaims", Namespaced: true}
	// HorizontalPodAutoscalers are autoscaling/v1's, whose status the
	// controller writes in autoscaling/v2.
	HorizontalPodAutoscalers = Resource{Group: "autoscaling", Version: "v1", Kind: "HorizontalPodAutoscaler", Plural: "horizontalpodautoscalers", Namespaced: true}
	// APIServices are apiregistration's, which say whether kube-apiserver
	// serves a group and version itself; Register adds them.
	APIServices = Resource{Group: "apiregistration.k8s.io", Version: "v1", Kind: "APIService", Plural: "apiservices"}
)

// Server is the fake API server. Status, when set, is the status every
// request gets instead, such as 403 for a kubeconfig whose user may read
// nothing. Requests records each request's method and path, with its
// query.
type Server struct {
	*httptest.Server
	resources []Resource
	mu        sync.Mutex
	objects   map[Resource][]map[string]any
	status    int
	failed    map[string]int
	legacy    bool
	refusal   map[string]any
	requests  []string
}

// New starts a server for resources, stopped at the end of the test.
func New(tb testing.TB, resources ...Resource) *Server {
	tb.Helper()
	s := &Server{resources: resources, objects: map[Resource][]map[string]any{}, failed: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	tb.Cleanup(s.Close)
	return s
}

// Add adds obj, a resource's object as JSON decodes it, with
// metadata.name and, for a namespaced one, metadata.namespace.
func (s *Server) Add(r Resource, obj map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[r] = append(s.objects[r], obj)
}

// Register adds the APIService of each of rs's groups and versions, as
// kube-apiserver registers one for every group it serves: with no service
// for "", one of kube-apiserver's own groups, labelled
// kube-aggregator.kubernetes.io/automanaged: onstart, and naming the
// service "<namespace>/<name>" otherwise, one an aggregated API server
// serves. The server must serve APIServices.
func (s *Server) Register(service string, rs ...Resource) {
	for _, r := range rs {
		spec := map[string]any{"group": r.Group, "version": r.Version}
		labels := map[string]any{"kube-aggregator.kubernetes.io/automanaged": "onstart"}
		if ns, name, ok := strings.Cut(service, "/"); ok {
			spec["service"] = map[string]any{"namespace": ns, "name": name}
			labels = nil
		}
		s.registerAs(labels, spec, r)
	}
}

// RegisterCustom adds the APIService of each of rs's groups and versions
// as kube-apiserver registers one for a CustomResourceDefinition's group:
// with no service, labelled kube-aggregator.kubernetes.io/automanaged:
// "true". The server must serve APIServices.
func (s *Server) RegisterCustom(rs ...Resource) {
	for _, r := range rs {
		s.registerAs(map[string]any{"kube-aggregator.kubernetes.io/automanaged": "true"}, map[string]any{"group": r.Group, "version": r.Version}, r)
	}
}

// registerAs adds the APIService of r's group and version with labels, none
// for nil, and spec.
func (s *Server) registerAs(labels, spec map[string]any, r Resource) {
	m := map[string]any{"name": r.Version + "." + r.Group}
	if labels != nil {
		m["labels"] = labels
	}
	s.Add(APIServices, map[string]any{"metadata": m, "spec": spec})
}

// Fail makes every request from now on answer status, with a Status
// object as the API server writes one.
func (s *Server) Fail(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

// FailPath makes path, such as /apis/<group>/<version>, answer status from
// now on, as the discovery of an aggregated API that is down answers
// 503. Aggregated discovery marks that group version stale, as a real
// server marks it.
func (s *Server) FailPath(path string, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed[path] = status
}

// LegacyDiscovery makes the server answer discovery with the legacy
// documents alone, whatever the client asks for, as servers before 1.30
// answer it.
func (s *Server) LegacyDiscovery() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.legacy = true
}

// RefuseApplies makes every apply from now on answer st, a Status as JSON
// decodes it, with the status code its code holds, as the API server
// refuses an apply its validation or admission refuses, dry run or not.
// Every other request is answered as before.
func (s *Server) RefuseApplies(st map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusal = st
}

// Requests are the requests the server got, each "<method> <path>?<query>".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Writes are the requests the server got that were no GET, as Requests
// writes them: each a request that would change the cluster unless it is
// a dry run.
func (s *Server) Writes() []string {
	return slices.DeleteFunc(s.Requests(), func(r string) bool { return strings.HasPrefix(r, http.MethodGet+" ") })
}

// Objects are res's objects the server stores.
func (s *Server) Objects(res Resource) []map[string]any {
	return s.matching(res, "")
}

// apply answers a server-side apply of name in ns, the body the object as
// JSON: the object the server stores is the one it holds, if any, with the
// body's fields over it, metadata.namespace set for a namespaced resource,
// a resourceVersion and, in managedFields, the query's fieldManager's
// Apply entry in place of any it held, owning the body's fields
// (fieldsOf), of the resource's apiVersion and at a time, as a real
// server writes every entry. It keeps every field it held, where a real server removes
// one the manager owned alone and no longer applies. It stores the object
// unless the query asks dryRun=All.
func (s *Server) apply(w http.ResponseWriter, r *http.Request, res Resource, ns, name string) {
	var body map[string]any
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(data, &body)
	}
	if err != nil || meta(body, "name") != name {
		reply(w, http.StatusBadRequest, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": 400, "reason": "BadRequest", "message": "fake: the body is no object named " + name})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refusal != nil {
		code, _ := s.refusal["code"].(int)
		reply(w, code, s.refusal)
		return
	}
	at := slices.IndexFunc(s.objects[res], func(o map[string]any) bool { return meta(o, "name") == name && meta(o, "namespace") == ns })
	out := map[string]any{}
	if at >= 0 {
		out = merged(map[string]any{}, s.objects[res][at])
	}
	out = merged(out, body)
	m := out["metadata"].(map[string]any)
	if res.Namespaced {
		m["namespace"] = ns
	}
	m["resourceVersion"] = "2"
	manager := r.URL.Query().Get("fieldManager")
	fields, _ := m["managedFields"].([]any)
	fields = slices.DeleteFunc(slices.Clone(fields), func(e any) bool {
		entry, _ := e.(map[string]any)
		return entry["manager"] == manager && entry["operation"] == "Apply"
	})
	m["managedFields"] = append(fields, map[string]any{"manager": manager, "operation": "Apply", "apiVersion": gvOf(res.Group, res.Version), "time": AppliedAt, "fieldsType": "FieldsV1", "fieldsV1": fieldsOf(body)})
	if r.URL.Query().Get("dryRun") != "All" {
		if at >= 0 {
			s.objects[res][at] = out
		} else {
			s.objects[res] = append(s.objects[res], out)
		}
	}
	reply(w, http.StatusOK, withKind(res, out))
}

// AppliedAt is the time of every managedFields entry the server writes for
// an apply.
const AppliedAt = "2026-11-29T12:00:00Z"

// fieldsOf is the fieldsV1 the API server writes for an apply of body, for
// a fake whose every list is atomic: f:<name> for each field of a mapping,
// holding the set of the fields below it, {} for a value that is no
// mapping. apiVersion, kind and metadata's name and namespace are in no
// set, as the server strips them.
func fieldsOf(body map[string]any) map[string]any {
	out := setOf(body)
	delete(out, "f:apiVersion")
	delete(out, "f:kind")
	if m, ok := out["f:metadata"].(map[string]any); ok {
		delete(m, "f:name")
		delete(m, "f:namespace")
		if len(m) == 0 {
			delete(out, "f:metadata")
		}
	}
	return out
}

// setOf is the field set of m, as fieldsOf writes it.
func setOf(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		sub, _ := v.(map[string]any)
		out["f:"+k] = setOf(sub)
	}
	return out
}

// merged is over with each field of top set over it, a mapping's fields
// merged into the mapping over holds, and a copy of neither shared.
func merged(over, top map[string]any) map[string]any {
	out := make(map[string]any, len(over)+len(top))
	for k, v := range over {
		out[k] = v
	}
	for k, v := range top {
		a, aok := out[k].(map[string]any)
		b, bok := v.(map[string]any)
		switch {
		case aok && bok:
			out[k] = merged(a, b)
		case bok:
			out[k] = merged(map[string]any{}, b)
		default:
			out[k] = v
		}
	}
	return out
}

// Kubeconfig writes a kubeconfig whose one context reaches the server
// with a token, and returns its path.
func (s *Server) Kubeconfig(tb testing.TB) string {
	tb.Helper()
	return WriteKubeconfig(tb, s.URL)
}

// WriteKubeconfig writes a kubeconfig whose one context reaches server
// with a token, and returns its path.
func WriteKubeconfig(tb testing.TB, server string) string {
	tb.Helper()
	text := "apiVersion: v1\nkind: Config\ncurrent-context: fake\n" +
		"clusters: [{name: fake, cluster: {server: " + strconv.Quote(server) + "}}]\n" +
		"users: [{name: fake, user: {token: fake-token}}]\n" +
		"contexts: [{name: fake, context: {cluster: fake, user: fake}}]\n"
	p := filepath.Join(tb.TempDir(), "kubeconfig")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		tb.Fatal(err)
	}
	return p
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	status := s.status
	if f, ok := s.failed[r.URL.Path]; ok && status == 0 {
		status = f
	}
	aggregated := !s.legacy && strings.Contains(r.Header.Get("Accept"), "g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList")
	s.mu.Unlock()
	if status != 0 {
		reply(w, status, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": status, "reason": http.StatusText(status), "message": "fake: " + http.StatusText(status)})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case aggregated && (r.URL.Path == "/api" || r.URL.Path == "/apis"):
		w.Header().Set("Content-Type", aggregatedType)
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(s.aggregated(r.URL.Path == "/api"))
	case r.URL.Path == "/api":
		reply(w, http.StatusOK, map[string]any{"kind": "APIVersions", "versions": []string{"v1"}})
	case r.URL.Path == "/apis":
		reply(w, http.StatusOK, s.groups())
	case len(parts) == 2 && parts[0] == "api":
		reply(w, http.StatusOK, s.resourceList("", parts[1]))
	case len(parts) == 3 && parts[0] == "apis":
		reply(w, http.StatusOK, s.resourceList(parts[1], parts[2]))
	default:
		s.objectsAt(w, r, parts)
	}
}

// aggregatedType is the content type of an aggregated discovery document,
// which tells client-go to read it as one.
const aggregatedType = "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList"

// aggregated is the APIGroupDiscoveryList of the core group, for core, or
// of every other group, each in the order its first resource was given.
func (s *Server) aggregated(core bool) map[string]any {
	var names []string
	versions := map[string][]string{}
	for _, r := range s.resources {
		if (r.Group == "") != core || slices.Contains(versions[r.Group], r.Version) {
			continue
		}
		if versions[r.Group] == nil {
			names = append(names, r.Group)
		}
		versions[r.Group] = append(versions[r.Group], r.Version)
	}
	items := []any{}
	for _, g := range names {
		var vs []any
		for _, v := range versions[g] {
			vs = append(vs, s.aggregatedVersion(g, v))
		}
		items = append(items, map[string]any{"metadata": map[string]any{"name": g}, "versions": vs})
	}
	return map[string]any{"kind": "APIGroupDiscoveryList", "apiVersion": "apidiscovery.k8s.io/v2", "metadata": map[string]any{}, "items": items}
}

// aggregatedVersion is group's version as aggregated discovery lists it:
// with its resources, or stale with none when FailPath failed its path.
func (s *Server) aggregatedVersion(group, version string) map[string]any {
	s.mu.Lock()
	_, stale := s.failed[pathOf(group, version)]
	s.mu.Unlock()
	if stale {
		return map[string]any{"version": version, "freshness": "Stale"}
	}
	rs := []any{}
	for _, r := range s.resources {
		if r.Group == group && r.Version == version {
			scope := "Cluster"
			if r.Namespaced {
				scope = "Namespaced"
			}
			kind := map[string]any{"group": group, "version": version, "kind": r.Kind}
			rs = append(rs, map[string]any{"resource": r.Plural, "singularResource": strings.ToLower(r.Kind), "scope": scope, "responseKind": kind, "verbs": []string{"get", "list", "patch"}})
		}
	}
	return map[string]any{"version": version, "resources": rs, "freshness": "Current"}
}

// pathOf is the discovery path of group's version.
func pathOf(group, version string) string {
	if group == "" {
		return "/api/" + version
	}
	return "/apis/" + group + "/" + version
}

// groups is the APIGroupList of every group but core.
func (s *Server) groups() map[string]any {
	var groups []any
	seen := map[string]bool{}
	for _, r := range s.resources {
		if r.Group == "" || seen[r.Group] {
			continue
		}
		seen[r.Group] = true
		gv := map[string]any{"groupVersion": r.Group + "/" + r.Version, "version": r.Version}
		groups = append(groups, map[string]any{"name": r.Group, "versions": []any{gv}, "preferredVersion": gv})
	}
	return map[string]any{"kind": "APIGroupList", "apiVersion": "v1", "groups": groups}
}

// resourceList is the APIResourceList of group's version.
func (s *Server) resourceList(group, version string) map[string]any {
	var rs []any
	for _, r := range s.resources {
		if r.Group == group && r.Version == version {
			rs = append(rs, map[string]any{"name": r.Plural, "singularName": strings.ToLower(r.Kind), "namespaced": r.Namespaced, "kind": r.Kind, "verbs": []string{"get", "list", "patch"}})
		}
	}
	return map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": gvOf(group, version), "resources": rs}
}

func gvOf(group, version string) string {
	if group == "" {
		return version
	}
	return group + "/" + version
}

// objectsAt serves a get or a list: /api/v1[/namespaces/<ns>]/<plural>[/<name>]
// or the same under /apis/<group>/<version>.
func (s *Server) objectsAt(w http.ResponseWriter, r *http.Request, parts []string) {
	group, rest := "", parts
	switch {
	case len(parts) > 2 && parts[0] == "api":
		rest = parts[2:]
	case len(parts) > 3 && parts[0] == "apis":
		group, rest = parts[1], parts[3:]
	default:
		notFound(w)
		return
	}
	ns := ""
	if len(rest) > 2 && rest[0] == "namespaces" {
		ns, rest = rest[1], rest[2:]
	}
	for _, res := range s.resources {
		if res.Group != group || len(rest) == 0 || rest[0] != res.Plural {
			continue
		}
		switch {
		case len(rest) == 2 && r.Method == http.MethodPatch:
			s.apply(w, r, res, ns, rest[1])
		case len(rest) == 2:
			s.get(w, res, ns, rest[1])
		default:
			s.list(w, r, res, ns)
		}
		return
	}
	notFound(w)
}

func (s *Server) get(w http.ResponseWriter, res Resource, ns, name string) {
	for _, o := range s.matching(res, ns) {
		if meta(o, "name") == name {
			reply(w, http.StatusOK, withKind(res, o))
			return
		}
	}
	notFound(w)
}

// list replies with the objects of res in ns, every namespace for "",
// those of one name with the field selector metadata.name=<name>, limit
// of them from the index continue gives when limit is set.
func (s *Server) list(w http.ResponseWriter, r *http.Request, res Resource, ns string) {
	all := s.matching(res, ns)
	if name, ok := strings.CutPrefix(r.URL.Query().Get("fieldSelector"), "metadata.name="); ok {
		all = slices.DeleteFunc(all, func(o map[string]any) bool { return meta(o, "name") != name })
	}
	from, _ := strconv.Atoi(r.URL.Query().Get("continue"))
	to := len(all)
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && from+n < to {
		to = from + n
	}
	listMeta := map[string]any{"resourceVersion": "1"}
	if to < len(all) {
		listMeta["continue"] = strconv.Itoa(to)
	}
	// A real server writes no kind or apiVersion on a list's items.
	items := all[from:to]
	if items == nil {
		items = []map[string]any{}
	}
	reply(w, http.StatusOK, map[string]any{"kind": res.Kind + "List", "apiVersion": gvOf(res.Group, res.Version), "metadata": listMeta, "items": items})
}

// matching are res's objects in ns, or in every namespace for "".
func (s *Server) matching(res Resource, ns string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, o := range s.objects[res] {
		if ns == "" || meta(o, "namespace") == ns {
			out = append(out, o)
		}
	}
	return out
}

func withKind(res Resource, o map[string]any) map[string]any {
	out := map[string]any{"apiVersion": gvOf(res.Group, res.Version), "kind": res.Kind}
	for k, v := range o {
		out[k] = v
	}
	return out
}

func meta(o map[string]any, key string) string {
	m, _ := o["metadata"].(map[string]any)
	v, _ := m[key].(string)
	return v
}

func notFound(w http.ResponseWriter) {
	reply(w, http.StatusNotFound, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": 404, "reason": "NotFound", "message": "fake: not found"})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
