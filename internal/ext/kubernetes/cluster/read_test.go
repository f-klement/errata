package cluster

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// obj is an object of name in ns, "" for none, with fields beside its
// metadata.
func obj(ns, name string, fields map[string]any) map[string]any {
	meta := map[string]any{"name": name, "managedFields": []any{map[string]any{"manager": "kubectl"}}}
	if ns != "" {
		meta["namespace"] = ns
	}
	out := map[string]any{"metadata": meta}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

// fleet is a server with deployments in two namespaces, a namespace and a
// widget, reached through KUBECONFIG.
func fleet(t *testing.T) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Namespaces, clustertest.Deployments, widgets)
	s.Add(clustertest.Deployments, obj("prod", "api", map[string]any{"spec": map[string]any{"replicas": 3}}))
	s.Add(clustertest.Deployments, obj("prod", "web", nil))
	s.Add(clustertest.Deployments, obj("dev", "api", map[string]any{"spec": map[string]any{"replicas": 1}}))
	s.Add(clustertest.Namespaces, obj("", "prod", nil))
	s.Add(widgets, obj("prod", "w", map[string]any{"spec": map[string]any{"size": "large"}}))
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	return s
}

// readOf is the reply to a read of spec with max_bytes maxBytes, in
// protocol 4, which names the reconciler of each object.
func readOf(t *testing.T, spec string, maxBytes int64) wire.ProviderReply {
	t.Helper()
	return Read(t.Context(), wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(spec), Files: []wire.File{}, MaxBytes: maxBytes})
}

// paths are the reply's files' paths, or its error, gap or refusal.
func paths(r wire.ProviderReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.Gap != nil:
		return []string{"gap: " + *r.Gap}
	case r.Refused != nil:
		return []string{"refused: " + (&Refused{Objects: r.Refused}).Error()}
	}
	var out []string
	for _, f := range r.Files {
		out = append(out, f.Path)
	}
	return out
}

// A read selects objects as the k8s reader's object does, a custom
// resource's as a built in kind's, and replies with one file for each, at
// <apiVersion>/<kind>/<namespace>/<name>.json. Planted breaks: the
// namespace dropped from the request; pathOf leaving the namespace out;
// a name with no namespace sent as a get.
func TestAReadSelectsObjects(t *testing.T) {
	fleet(t)
	for spec, want := range map[string][]string{
		`{"kind":"Deployment","namespace":"prod","name":"api"}`: {"apps/v1/Deployment/prod/api.json"},
		`{"kind":"Deployment","namespace":"prod"}`:              {"apps/v1/Deployment/prod/api.json", "apps/v1/Deployment/prod/web.json"},
		`{"kind":"Deployment","name":"api"}`:                    {"apps/v1/Deployment/prod/api.json", "apps/v1/Deployment/dev/api.json"},
		`{"apiVersion":"apps/v1","kind":"Deployment"}`:          {"apps/v1/Deployment/prod/api.json", "apps/v1/Deployment/prod/web.json", "apps/v1/Deployment/dev/api.json"},
		`{"kind":"Widget"}`:                                     {"example.com/v1/Widget/prod/w.json"},
		`{"kind":"Namespace","name":"prod"}`:                    {"v1/Namespace/prod.json"},
	} {
		if got := paths(readOf(t, spec, 1<<20)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", spec, got, want)
		}
	}
}

// Each file is the object as the server holds it, with the apiVersion and
// kind the server writes on no list item, and without metadata.managedFields.
// Planted break: managedFields kept.
func TestAFileIsTheObject(t *testing.T) {
	fleet(t)
	r := readOf(t, `{"kind":"Deployment","namespace":"prod"}`, 1<<20)
	if len(r.Files) != 2 {
		t.Fatalf("reply %v", paths(r))
	}
	var got map[string]any
	if err := json.Unmarshal(r.Files[0].Data, &got); err != nil {
		t.Fatal(err)
	}
	meta, _ := got["metadata"].(map[string]any)
	spec, _ := got["spec"].(map[string]any)
	if got["apiVersion"] != "apps/v1" || got["kind"] != "Deployment" || meta["name"] != "api" || spec["replicas"] != 3.0 {
		t.Errorf("object %s", r.Files[0].Data)
	}
	if _, ok := meta["managedFields"]; ok {
		t.Errorf("object %s keeps managedFields", r.Files[0].Data)
	}
}

// A list goes page by page, so a kind with more objects than a page is
// read whole. Planted break: list returning after the first page.
func TestAListReadsEveryPage(t *testing.T) {
	s := fleet(t)
	old := pageSize
	pageSize = 1
	t.Cleanup(func() { pageSize = old })
	if got := paths(readOf(t, `{"kind":"Deployment"}`, 1<<20)); len(got) != 3 {
		t.Fatalf("read %v, want the 3 deployments", got)
	}
	n := 0
	for _, r := range s.Requests() {
		if strings.Contains(r, "/deployments?") {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d list requests, want one for each page of 1: %v", n, s.Requests())
	}
}

// An object that does not exist, and a list with no item, reply with no
// file, which errata reads as a selector that matched nothing; they are
// not an error or a gap. Planted break: get returning the NotFound error.
func TestNoObjectIsAReplyWithNoFile(t *testing.T) {
	fleet(t)
	for _, spec := range []string{`{"kind":"Deployment","namespace":"prod","name":"absent"}`, `{"kind":"Deployment","namespace":"staging"}`} {
		r := readOf(t, spec, 1<<20)
		if r.Files == nil || len(r.Files) != 0 {
			t.Errorf("%s: %v, want files and none", spec, paths(r))
		}
		if b, _ := json.Marshal(r); string(b) != `{"files":[]}` {
			t.Errorf("%s: reply %s", spec, b)
		}
	}
}

// No cluster and no permission to read reply with a gap; a cluster that
// fails otherwise, a kind it does not serve and a spec the plugin does not
// read reply with an error. Planted breaks: replyOf making an error of
// Unreached; Classify not applied to a list's error.
func TestAGapOrAnError(t *testing.T) {
	noKubeconfig(t)
	if got := paths(readOf(t, `{"kind":"Deployment"}`, 1<<20)); len(got) != 1 || !strings.HasPrefix(got[0], "gap: no cluster") {
		t.Errorf("no kubeconfig: %v", got)
	}
	s := fleet(t)
	for spec, want := range map[string]string{
		`{"kind":"Gadget"}`:                     "error: the cluster at " + s.URL + " serves no kind Gadget",
		`{"kind":"Namespace","namespace":"x"}`:  "error: the kind Namespace is cluster scoped",
		`{"namespace":"prod"}`:                  "error: kind is required",
		`{"kind":"Deployment","colour":"red"}`:  "error: ",
		`{"kind":"Deployment","Namespace":"x"}`: "error: ",
	} {
		if got := paths(readOf(t, spec, 1<<20)); len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("%s: %v, want %s", spec, got, want)
		}
	}
	forbidden := clustertest.New(t, clustertest.Deployments)
	t.Setenv("KUBECONFIG", forbidden.Kubeconfig(t))
	forbidden.Fail(http.StatusForbidden)
	if got := paths(readOf(t, `{"kind":"Deployment"}`, 1<<20)); len(got) != 1 || !strings.HasPrefix(got[0], "gap: no permission to read") {
		t.Errorf("403: %v", got)
	}
}

// A 403 on the list alone, after discovery answered, is the gap too: a
// kubeconfig whose user may discover but not read the kind. Planted break:
// read returning the list's error without Classify.
func TestNoPermissionForTheKindIsAGap(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments)
	inner := s.Config.Handler
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/deployments") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":403,"reason":"Forbidden","message":"deployments.apps is forbidden"}`))
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, front.URL))
	if got := paths(readOf(t, `{"kind":"Deployment"}`, 1<<20)); len(got) != 1 || !strings.HasPrefix(got[0], "gap: no permission to read") || !strings.Contains(got[0], "forbidden") {
		t.Errorf("a 403 on the list: %v", got)
	}
}

// The reply holds at most max_bytes in paths and bytes together, and the
// plugin replies with an error past it rather than a reply errata would
// refuse. Planted break: the bound compared with >= the whole reply only
// at the end.
func TestAReadIsBoundedByMaxBytes(t *testing.T) {
	fleet(t)
	whole := readOf(t, `{"kind":"Deployment","namespace":"prod"}`, 1<<20)
	var size int64
	for _, f := range whole.Files {
		size += int64(len(f.Path) + len(f.Data))
	}
	if got := paths(readOf(t, `{"kind":"Deployment","namespace":"prod"}`, size)); len(got) != 2 {
		t.Errorf("max_bytes of exactly the reply: %v", got)
	}
	if got := paths(readOf(t, `{"kind":"Deployment","namespace":"prod"}`, size-1)); len(got) != 1 || !strings.Contains(got[0], "more than max_bytes") {
		t.Errorf("max_bytes one short: %v", got)
	}
}

// A name a path cannot hold as one name is refused, since no API server
// allows it. Planted break: pathOf checking the name alone.
func TestANameNoPathHoldsIsRefused(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments)
	s.Add(clustertest.Deployments, obj("../x", "api", nil))
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	if got := paths(readOf(t, `{"kind":"Deployment"}`, 1<<20)); len(got) != 1 || !strings.Contains(got[0], "no path can hold") {
		t.Errorf("namespace ../x: %v", got)
	}
}

// The whole read is bounded by Deadline, and a cluster that does not
// answer in time is an error, not a gap. Planted break: Read not setting
// the deadline.
func TestAReadIsBoundedByTheDeadline(t *testing.T) {
	hang := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(hang) })
	old := Deadline
	Deadline = 200 * time.Millisecond
	t.Cleanup(func() { Deadline = old })
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, s.URL))
	start := time.Now()
	got := paths(readOf(t, `{"kind":"Deployment"}`, 1<<20))
	if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") {
		t.Errorf("a server that never answers: %v, want an error", got)
	}
	if d := time.Since(start); d > RequestTimeout/2 {
		t.Errorf("the read took %v, past the deadline of %v", d, Deadline)
	}
}

// A reply holds at most wire.MaxFiles files, and the plugin replies with an
// error naming the bound past it rather than a reply errata would refuse.
// Planted break: the bound compared with MaxFiles+1.
func TestAReadIsBoundedByMaxFiles(t *testing.T) {
	f := &files{files: make([]wire.File, wire.MaxFiles-1), max: 1 << 40}
	o := func(name string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": "prod"}}}
	}
	if err := f.add(o("last")); err != nil || len(f.files) != wire.MaxFiles {
		t.Fatalf("the file that makes wire.MaxFiles: %v, %d files", err, len(f.files))
	}
	if err := f.add(o("one-more")); err == nil || !strings.Contains(err.Error(), "more than "+strconv.Itoa(wire.MaxFiles)) {
		t.Errorf("one file past wire.MaxFiles: %v", err)
	}
	if len(f.files) != wire.MaxFiles {
		t.Errorf("%d files after the refusal, want %d", len(f.files), wire.MaxFiles)
	}
}
