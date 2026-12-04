package cluster

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// running is a server with a Deployment api in prod, whose replicas and
// paused field another manager set, and room for ConfigMaps and
// Namespaces, each served by kube-apiserver itself, reached through
// KUBECONFIG.
func running(t *testing.T) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.ConfigMaps, clustertest.Namespaces, clustertest.Deployments, clustertest.APIServices)
	s.Register("", clustertest.ConfigMaps, clustertest.Namespaces, clustertest.Deployments)
	s.Add(clustertest.Deployments, obj("prod", "api", map[string]any{"spec": map[string]any{"replicas": 3, "paused": true}}))
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	return s
}

// predictOf is the reply to a predict of files, with spec and max_bytes
// maxBytes.
func predictOf(t *testing.T, spec string, maxBytes int64, files map[string]string) wire.ProviderReply {
	t.Helper()
	var fs []wire.File
	for _, p := range []string{"m/a.yaml", "m/b.yaml", "m/c.json"} {
		if d, ok := files[p]; ok {
			fs = append(fs, wire.File{Path: p, Data: []byte(d)})
		}
	}
	return Predict(t.Context(), wire.ProviderRequest{Protocol: 2, Op: wire.OpPredict, Spec: json.RawMessage(spec), Files: fs, MaxBytes: maxBytes})
}

// docs are the objects of a reply file, each a JSON document after a ---
// line.
func docs(t *testing.T, f wire.File) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, d := range strings.Split(strings.TrimPrefix(string(f.Data), "---\n"), "\n---\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(d), &m); err != nil {
			t.Fatalf("%s: %q: %v", f.Path, d, err)
		}
		out = append(out, m)
	}
	return out
}

const (
	// argo is the spec of a predict that applies as Argo CD does, and
	// inProd of one that applies so in prod.
	argo      = `{"settings":[{"key":"field_manager","value":"argocd-controller"}]}`
	inProd    = `{"settings":[{"key":"field_manager","value":"argocd-controller"},{"key":"namespace","value":"prod"}]}`
	deploy    = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: prod}\nspec: {replicas: 5}\n"
	configMap = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {a: b}\n"
)

// A predict replies with what the server would store for each object, the
// fields another manager keeps among them, under the file the object came
// from, and in the settings' namespace for one that names none; the
// cluster keeps what it held. The field manager's entry is the fake's,
// as a real server writes it: of the object's apiVersion, at a time,
// owning the fields sent but the object's name and namespace. Planted
// breaks: the object sent returned in place of the server's; the namespace
// setting not applied; one file's objects under another's path; the fake
// leaving metadata.name in the applier's set.
func TestAPredictRepliesWithWhatTheServerWouldStore(t *testing.T) {
	s := running(t)
	r := predictOf(t, `{"settings":[{"key":"field_manager","value":"flux"},{"key":"namespace","value":"prod"}]}`, 1<<20, map[string]string{
		"m/a.yaml": deploy + "---\n---\n" + configMap,
		"m/c.json": `{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "prod"}}`,
	})
	if r.Error != nil || r.Gap != nil || len(r.Files) != 2 || r.Files[0].Path != "m/a.yaml" || r.Files[1].Path != "m/c.json" {
		t.Fatalf("reply = %+v", paths(r))
	}
	a := docs(t, r.Files[0])
	if len(a) != 2 {
		t.Fatalf("m/a.yaml holds %d objects", len(a))
	}
	spec := a[0]["spec"].(map[string]any)
	if spec["replicas"] != 5.0 || spec["paused"] != true {
		t.Errorf("the Deployment would be stored with spec %v", spec)
	}
	fields, _ := json.Marshal(a[0]["metadata"].(map[string]any)["managedFields"])
	flux := `{"apiVersion":"apps/v1","fieldsType":"FieldsV1","fieldsV1":{"f:spec":{"f:replicas":{}}},"manager":"flux","operation":"Apply","time":"` + clustertest.AppliedAt + `"}`
	if !strings.Contains(string(fields), `"manager":"kubectl"`) || !strings.Contains(string(fields), flux) {
		t.Errorf("managedFields = %s", fields)
	}
	if m := a[1]["metadata"].(map[string]any); m["namespace"] != "prod" || a[1]["kind"] != "ConfigMap" {
		t.Errorf("the ConfigMap would be stored with metadata %v", m)
	}
	if n := docs(t, r.Files[1]); len(n) != 1 || n[0]["metadata"].(map[string]any)["namespace"] != nil {
		t.Errorf("the Namespace would be stored as %v", n)
	}
	held := s.Objects(clustertest.Deployments)
	if len(held) != 1 || held[0]["spec"].(map[string]any)["replicas"] != 3 || len(s.Objects(clustertest.ConfigMaps)) != 0 {
		t.Errorf("the cluster changed: %v", held)
	}
}

// errata never applies anything: every request a predict sends that is no
// GET carries dryRun=All, under the field manager the settings name,
// forcing conflicts as a reconciler's apply does. The fake server stores
// an apply that is no dry run, so this test fails on any request that
// would change a real cluster. Planted breaks: dryRun building no DryRun;
// Force left out; the field manager not sent. A fixed argocd-controller
// sent in place of the settings' manager passes here, since inProd names
// that one: TestAPredictRepliesWithWhatTheServerWouldStore, which sends
// flux, catches it.
func TestEveryRequestOfAPredictIsADryRun(t *testing.T) {
	s := running(t)
	r := predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": deploy + "---\n" + configMap, "m/b.yaml": configMap})
	if r.Error != nil || r.Gap != nil {
		t.Fatalf("reply = %v", paths(r))
	}
	writes := s.Writes()
	if len(writes) != 3 {
		t.Fatalf("the server got %d writes, want 3: %v", len(writes), writes)
	}
	for _, w := range writes {
		if !strings.HasPrefix(w, "PATCH ") || !strings.Contains(w, "dryRun=All") || !strings.Contains(w, "fieldManager=argocd-controller") || !strings.Contains(w, "force=true") {
			t.Errorf("a request of the predict is no dry run apply under argocd-controller: %s", w)
		}
	}
	if len(s.Objects(clustertest.ConfigMaps)) != 0 {
		t.Errorf("the predict stored a ConfigMap")
	}
}

// DryRunOnly lets a GET through, and a PATCH whose query asks dryRun=All
// alone; every other request is refused, and so is a GET or a dry run
// PATCH that refuseStreams refuses, which read's test holds entry by
// entry. Planted breaks: DryRunOnly letting a PATCH through on its method
// alone; letting a POST with dryRun=All through; calling refuseStreams in
// the GET branch alone.
func TestDryRunOnlyLetsAGetAndADryRunPatch(t *testing.T) {
	const (
		object   = "/api/v1/namespaces/a/configmaps/b"
		applies  = "predicts and never applies"
		streams  = "reads objects alone"
		patchDry = "?dryRun=All&fieldManager=x"
	)
	for _, tc := range []struct {
		method, path, header, want string
	}{
		{http.MethodGet, object, "", ""},
		{http.MethodPatch, object + patchDry, "", ""},
		{http.MethodPatch, object, "", applies},
		{http.MethodPatch, object + "?dryRun=all", "", applies},
		{http.MethodPatch, object + "?dryRun=All&dryRun=None", "", applies},
		{http.MethodPost, object + "?dryRun=All", "", applies},
		{http.MethodPut, object + "?dryRun=All", "", applies},
		{http.MethodDelete, object + "?dryRun=All", "", applies},
		{http.MethodHead, object, "", applies},
		{http.MethodGet, "/api/v1/namespaces/a/configmaps?watch=true", "", streams},
		{http.MethodGet, "/api/v1/namespaces/a/pods/b/log", "", streams},
		{http.MethodPatch, object + patchDry, "upgrade", streams},
		{http.MethodPatch, object + patchDry + "&watch=true", "", streams},
	} {
		r, err := http.NewRequestWithContext(t.Context(), tc.method, "http://127.0.0.1"+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.header != "" {
			r.Header[tc.header] = []string{"websocket"}
		}
		err = DryRunOnly(r)
		if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("DryRunOnly(%s %s, header %q) = %v, want %q", tc.method, tc.path, tc.header, err, tc.want)
		}
	}
}

// A client that DryRunOnly guards refuses a patch that is no dry run
// before it leaves the process, and the server never sees it. Planted
// break: guarded sending the request before asking the guard.
func TestADryRunOnlyClientRefusesAnApply(t *testing.T) {
	s := running(t)
	c, err := Connect(t.Context(), DryRunOnly)
	if err != nil {
		t.Fatal(err)
	}
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	cm := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "x"}}}
	_, err = c.Dynamic.Resource(gvr).Namespace("prod").Apply(t.Context(), "x", cm, metav1.ApplyOptions{FieldManager: "errata"})
	if err == nil || !strings.Contains(err.Error(), "predicts and never applies") || !strings.Contains(err.Error(), "PATCH") {
		t.Fatalf("err %v, want the guard's refusal of the PATCH", err)
	}
	if w := s.Writes(); len(w) != 0 {
		t.Errorf("the server got %v", w)
	}
}

// writers are the methods and functions that send a request that can
// change a cluster: those of client-go's dynamic.ResourceInterface, and
// net/http's and a REST client's, which send one past the dynamic client.
// None of them is called in the package, and Patch only with the options
// dryRun builds.
var writers = map[string]bool{
	"Create": true, "Update": true, "UpdateStatus": true, "Delete": true, "DeleteCollection": true, "Apply": true, "ApplyStatus": true,
	"Post": true, "PostForm": true, "Put": true, "Verb": true, "Do": true, "DoRaw": true,
}

// clients are the functions that build a client from a rest.Config: only
// connect calls them, on the config whose transport it wraps in the guard,
// so no client of the package sends a request the guard does not see.
var clients = map[string]bool{
	"RESTClientFor": true, "UnversionedRESTClientFor": true, "HTTPClientFor": true, "TransportFor": true,
	"NewForConfig": true, "NewForConfigAndClient": true, "NewForConfigOrDie": true,
	"NewDiscoveryClientForConfig": true, "NewDiscoveryClientForConfigAndClient": true, "NewDiscoveryClientForConfigOrDie": true,
}

// No code path of the package builds a request that would change the
// cluster: it calls no method that writes but Patch, every Patch takes
// dryRun(...) as its options, the one composite literal of an options
// type of metav1 is dryRun's, which sets DryRun to DryRunAll, every
// Connect is guarded by ReadOnly or DryRunOnly, Connect hands connect its
// own guard, only connect builds a client, and only guarded's RoundTrip
// calls a transport's or names one. Planted breaks: a Patch with metav1.PatchOptions{}
// in place of dryRun's; a Create of the object;
// dryRun setting DryRun to nil; predict connecting with a guard that lets
// everything through; an http.Post beside the guarded client; Connect
// handing connect a guard that lets everything through; a REST client
// built in predict; a REST client's Verb; a POST sent by
// http.DefaultTransport.RoundTrip in predict (S1); the same RoundTrip
// taken as a method value and called later.
func TestNoCodePathBuildsAnApplyThatIsNoDryRun(t *testing.T) {
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	patches := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, _ := d.(*ast.FuncDecl)
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					patches += checkCall(t, fset, fn, n)
				case *ast.CompositeLit:
					checkOptions(t, fset, fn, n)
				case *ast.SelectorExpr:
					checkRoundTrip(t, fset, fn, n)
				}
				return true
			})
		}
	}
	if patches == 0 {
		t.Error("the package sends no Patch: the test reads no predict")
	}
}

// checkCall fails the test on a call, in fn, of a writer, of a client's
// constructor outside connect, and on a Patch whose options are not
// dryRun's; it returns 1 for a Patch.
func checkCall(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl, call *ast.CallExpr) int {
	t.Helper()
	if id, ok := call.Fun.(*ast.Ident); ok {
		checkGuards(t, fset, fn, id.Name, call)
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0
	}
	if writers[sel.Sel.Name] {
		t.Errorf("%s: a call of %s, which writes to the cluster", fset.Position(call.Pos()), sel.Sel.Name)
	}
	if clients[sel.Sel.Name] && (fn == nil || fn.Name.Name != "connect") {
		t.Errorf("%s: a call of %s outside connect, which builds a client the guard does not hold", fset.Position(call.Pos()), sel.Sel.Name)
	}
	if sel.Sel.Name != "Patch" {
		return 0
	}
	if len(call.Args) < 5 {
		t.Errorf("%s: a Patch whose options are not dryRun's", fset.Position(call.Pos()))
		return 1
	}
	opts, ok := call.Args[4].(*ast.CallExpr)
	if id, isID := callee(opts); !ok || !isID || id != "dryRun" {
		t.Errorf("%s: a Patch whose options are not dryRun's", fset.Position(call.Pos()))
	}
	return 1
}

// checkRoundTrip fails the test on a selector RoundTrip in fn outside
// guarded.RoundTrip, called there or taken as a method value to be called
// later: either sends a request past the guard.
func checkRoundTrip(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl, sel *ast.SelectorExpr) {
	t.Helper()
	if sel.Sel.Name == "RoundTrip" && !guardedRoundTrip(fn) {
		t.Errorf("%s: RoundTrip outside guarded.RoundTrip, which sends a request past the guard", fset.Position(sel.Pos()))
	}
}

// guardedRoundTrip reports whether fn is guarded's RoundTrip, the one
// function that hands a request to a transport, after the guard let it
// through: a RoundTrip called anywhere else sends a request no guard holds.
func guardedRoundTrip(fn *ast.FuncDecl) bool {
	if fn == nil || fn.Name.Name != "RoundTrip" || fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	id, ok := fn.Recv.List[0].Type.(*ast.Ident)
	return ok && id.Name == "guarded"
}

// checkGuards fails the test, for a call in fn of the function name, on a
// Connect whose guard is not one of the package's, ReadOnly or DryRunOnly,
// by name, and on a connect that is not Connect's, handing on the guard it
// was given: a client with any other guard could send what they refuse.
func checkGuards(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl, name string, call *ast.CallExpr) {
	t.Helper()
	switch name {
	case "Connect":
		if guardIs(call, 1, "ReadOnly", "DryRunOnly") {
			return
		}
		t.Errorf("%s: a Connect whose guard is neither ReadOnly nor DryRunOnly", fset.Position(call.Pos()))
	case "connect":
		if fn != nil && fn.Name.Name == "Connect" && guardIs(call, 2, "guard") {
			return
		}
		t.Errorf("%s: a connect that is not Connect's handing on its guard", fset.Position(call.Pos()))
	}
}

// guardIs reports whether call's last argument is its at'th, counted from
// 0, and an identifier of one of names.
func guardIs(call *ast.CallExpr, at int, names ...string) bool {
	if len(call.Args) != at+1 {
		return false
	}
	id, ok := call.Args[at].(*ast.Ident)
	return ok && slices.Contains(names, id.Name)
}

// callee is the name of the function call calls, and whether it calls a
// function by name.
func callee(call *ast.CallExpr) (string, bool) {
	if call == nil {
		return "", false
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

// checkOptions fails the test on a composite literal of a metav1 options
// type outside dryRun, and on dryRun's when it does not set DryRun to
// []string{metav1.DryRunAll}.
func checkOptions(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl, lit *ast.CompositeLit) {
	t.Helper()
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || !strings.HasSuffix(sel.Sel.Name, "Options") || sel.Sel.Name == "ListOptions" || sel.Sel.Name == "GetOptions" {
		return
	}
	if fn == nil || fn.Name.Name != "dryRun" {
		t.Errorf("%s: %s built outside dryRun", fset.Position(lit.Pos()), sel.Sel.Name)
		return
	}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if k, _ := kv.Key.(*ast.Ident); !ok || k == nil || k.Name != "DryRun" {
			continue
		}
		if v, ok := kv.Value.(*ast.CompositeLit); ok && len(v.Elts) == 1 {
			if s, ok := v.Elts[0].(*ast.SelectorExpr); ok && s.Sel.Name == "DryRunAll" {
				return
			}
		}
	}
	t.Errorf("%s: dryRun's %s does not set DryRun to []string{metav1.DryRunAll}", fset.Position(lit.Pos()), sel.Sel.Name)
}

// A predict reads its settings strictly: a setting it does not read, one
// given twice or empty, another member, and no field_manager are refused,
// before the cluster is asked. field_manager has no default, since a
// manager the reconciler does not apply as gives a wrong prediction, and
// the refusal names the reconcilers' managers. One that names no
// namespace takes the namespace of the render the objects came from,
// which reads release and values beside it. force is true or false,
// written so. Planted breaks: the field_manager case not taking the value;
// a repeated setting let through; the render's namespace not taken; no
// field_manager let through; force not taken, or taken in another
// spelling.
func TestAPredictReadsItsSettings(t *testing.T) {
	for spec, want := range map[string]predictSettings{
		argo: {fieldManager: "argocd-controller"},
		`{"settings":[{"key":"field_manager","value":"kustomize-controller"},{"key":"namespace","value":"prod"}]}`:                                         {fieldManager: "kustomize-controller", namespace: "prod"},
		`{"settings":[{"key":"field_manager","value":"helm-controller"}],"render":[{"key":"release","value":"api"},{"key":"namespace","value":"prod"}]}`:   {fieldManager: "helm-controller", namespace: "prod"},
		`{"settings":[{"key":"namespace","value":"prod"},{"key":"field_manager","value":"argocd-controller"}],"render":[{"key":"release","value":"api"}]}`: {fieldManager: "argocd-controller", namespace: "prod"},
		`{"settings":[{"key":"field_manager","value":"argocd-controller"},{"key":"force","value":"true"}]}`:                                                {fieldManager: "argocd-controller", force: true},
		`{"settings":[{"key":"field_manager","value":"argocd-controller"},{"key":"force","value":"false"}]}`:                                               {fieldManager: "argocd-controller"},
	} {
		if got, err := parsePredictSpec(json.RawMessage(spec)); err != nil || got != want {
			t.Errorf("parsePredictSpec(%s) = %+v, %v, want %+v", spec, got, err, want)
		}
	}
	s := running(t)
	for spec, want := range map[string]string{
		`{"settings":[{"key":"release","value":"x"}]}`:                                           "none of field_manager, namespace and force",
		`{"settings":[{"key":"force","value":"yes"}]}`:                                           `setting force is "yes"; write true or false`,
		`{"settings":[{"key":"force","value":"True"}]}`:                                          `setting force is "True"`,
		`{"settings":[{"key":"field_manager","value":"a"},{"key":"field_manager","value":"b"}]}`: "given twice or empty",
		`{"settings":[{"key":"namespace","value":""}]}`:                                          "given twice or empty",
		`{"dir":"c"}`:     "dir",
		`{}`:              noFieldManager,
		`{"settings":[]}`: noFieldManager,
		`{"settings":[{"key":"namespace","value":"prod"}],"render":[{"key":"release","value":"api"}]}`: noFieldManager,
	} {
		if got := paths(predictOf(t, spec, 1<<20, map[string]string{"m/a.yaml": configMap})); len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], want) {
			t.Errorf("spec %s: %v, want an error containing %q", spec, got, want)
		}
	}
	for _, manager := range []string{"argocd-controller", "kustomize-controller", "helm-controller"} {
		if !strings.Contains(noFieldManager, manager) {
			t.Errorf("the refusal of no field_manager does not name %s: %s", manager, noFieldManager)
		}
	}
	if r := s.Requests(); len(r) != 0 {
		t.Errorf("the server was asked %v", r)
	}
}

// An object an apply could not send is refused before the cluster is
// asked, and a predict of no object asks nothing. Planted breaks: named
// not checking metadata.name; an empty document counted as one.
func TestAPredictRefusesWhatItCannotApply(t *testing.T) {
	s := running(t)
	for data, want := range map[string]string{
		"kind: ConfigMap\nmetadata: {name: a}\n":                               "m/a.yaml: document 1 names no apiVersion, kind or metadata.name",
		"apiVersion: v1\nmetadata: {name: a}\n":                                "document 1 names no apiVersion",
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {}\n":                      "document 1 names no apiVersion",
		configMap + "---\n# a comment alone\n---\napiVersion: v1\nkind: [a]\n": "document 2 names no apiVersion",
		"- a\n": "m/a.yaml: document 1 is no object an apply sends",
	} {
		if got := paths(predictOf(t, argo, 1<<20, map[string]string{"m/a.yaml": data})); len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], want) {
			t.Errorf("%q: %v, want an error containing %q", data, got, want)
		}
	}
	if r := predictOf(t, argo, 1<<20, map[string]string{"m/a.yaml": "---\n"}); r.Error != nil || r.Files == nil || len(r.Files) != 0 {
		t.Errorf("no object: %v", paths(r))
	}
	if r := s.Requests(); len(r) != 0 {
		t.Errorf("the server was asked %v", r)
	}
}

// What the server refuses names the object, and a cluster scoped object
// that names a namespace, or a kind the cluster does not serve, is an
// error. Planted break: the cluster scoped case dropped.
func TestAnObjectTheServerRefusesIsAnError(t *testing.T) {
	running(t)
	for data, want := range map[string]string{
		"apiVersion: v1\nkind: Namespace\nmetadata: {name: a, namespace: prod}\n":     "m/a.yaml: object 1, Namespace a: the kind Namespace is cluster scoped",
		"apiVersion: v1\nkind: Secret\nmetadata: {name: a}\n":                         "m/a.yaml: object 1, Secret a: ",
		configMap + "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: other}\n": "",
	} {
		got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": data}))
		if want == "" {
			if len(got) != 1 || got[0] != "m/a.yaml" {
				t.Errorf("two ConfigMaps: %v", got)
			}
			continue
		}
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: "+want) {
			t.Errorf("%q: %v, want an error starting %q", data, got, want)
		}
	}
}

// No cluster, a server that refuses the credentials, and one that does not
// answer are the gap; a server that fails otherwise is an error. Planted
// break: the gap of Connect wrapped as the reply's error.
func TestAPredictsGapsAndErrors(t *testing.T) {
	files := map[string]string{"m/a.yaml": configMap}
	noKubeconfig(t)
	if got := paths(predictOf(t, inProd, 1<<20, files)); len(got) != 1 || !strings.HasPrefix(got[0], "gap: no cluster") {
		t.Errorf("no kubeconfig: %v", got)
	}
	for status, want := range map[int]string{http.StatusUnauthorized: "gap: the cluster at ", http.StatusInternalServerError: "error: "} {
		s := running(t)
		s.Fail(status)
		if got := paths(predictOf(t, inProd, 1<<20, files)); len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("status %d: %v, want %q", status, got, want)
		}
	}
}

// fronted points KUBECONFIG at a server in front of running's, which also
// holds a live ConfigMap settings in prod for a refusal to be read against
// (standing), that answers each request answer matches as front does, and
// returns running's.
func fronted(t *testing.T, answer func(*http.Request) bool, status int, body string) *clustertest.Server {
	t.Helper()
	s := running(t)
	s.Add(clustertest.ConfigMaps, obj("prod", "settings", map[string]any{"data": map[string]any{"a": "b"}}))
	front(t, s, answer, status, body)
	return s
}

// front points KUBECONFIG at a server in front of s that answers each
// request answer matches with status and body, a Status as JSON, or text
// that is no JSON object, sent as text/plain, as a proxy in front of the
// API server may answer, and hands every other to s.
func front(t *testing.T, s *clustertest.Server, answer func(*http.Request) bool, status int, body string) {
	t.Helper()
	inner := s.Config.Handler
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer(r) {
			w.Header().Set("Content-Type", "text/plain")
			if strings.HasPrefix(body, "{") {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, front.URL))
}

func isPatch(r *http.Request) bool { return r.Method == http.MethodPatch }

// forbidden is a 403 Status of reason, details (JSON, or "" for none) and
// message.
func forbidden(reason, details, message string) string {
	out := `{"kind":"Status","apiVersion":"v1","status":"Failure","code":403,"reason":"` + reason + `","message":` + jsonString(message)
	if details != "" {
		out += `,"details":` + details
	}
	return out + "}"
}

// jsonString is s as a JSON string.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Only the authorizer's refusal to patch or create the object is the gap.
// Every other 403, an admission webhook's denial (one that quotes the
// authorizer's words among them), Pod Security's, a
// ValidatingAdmissionPolicy's denial, an exceeded quota and a namespace
// being terminated among them, is an error that keeps the server's
// message. The Status decides, not its message
// alone, and the message is read from its start. Planted breaks: classifyApply making
// every 403 the gap; rbacRefusal not reading the details' resource, or
// their group; not reading the causes, the message or the reason; the
// verb not read; the create verb not taken; the message matched anywhere
// (E); the object's name not read.
func TestOnlyTheAuthorizersRefusalOfTheApplyIsAGap(t *testing.T) {
	const cm = `{"kind":"configmaps","name":"settings"}`
	rbac := `configmaps "settings" is forbidden: User "u" cannot patch resource "configmaps" in API group "" in the namespace "prod"`
	for _, tc := range []struct{ name, body, want string }{
		{"rbac", forbidden("Forbidden", cm, rbac), "gap: no permission to apply m/a.yaml: object 1, ConfigMap settings, even as a dry run: " + rbac},
		{"webhook", forbidden("", "", `admission webhook "deny.example.com" denied the request: no`), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: admission webhook"},
		{"rbac, create", forbidden("Forbidden", cm, strings.Replace(rbac, "patch", "create", 1)), "gap: no permission to apply m/a.yaml: object 1, ConfigMap settings, even as a dry run: configmaps \"settings\" is forbidden: User \"u\" cannot create"},
		{"rbac, another verb", forbidden("Forbidden", cm, strings.Replace(rbac, "patch", "delete", 1)), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: "},
		{"admission with rbac's details", forbidden("Forbidden", cm, `admission webhook "x" denied the request: "configmaps" are frozen`), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: admission webhook"},
		{"rbac's details of another reason", forbidden("Invalid", cm, rbac), "error: m/a.yaml: object 1, ConfigMap settings: configmaps"},
		{"webhook in rbac's words", forbidden("Forbidden", "", rbac), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: configmaps"},
		{"webhook quoting rbac, with its details", forbidden("Forbidden", cm, `admission webhook "x" denied the request: `+rbac), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: admission webhook"},
		{"rbac of another object", forbidden("Forbidden", cm, strings.Replace(rbac, `"settings"`, `"other"`, 1)), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: "},
		{"rbac of another group", forbidden("Forbidden", cm, strings.Replace(rbac, `in API group ""`, `in API group "apps"`, 1)), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: "},
		{"rbac, a service account", forbidden("Forbidden", cm, strings.Replace(rbac, `User "u"`, `User "system:serviceaccount:argocd:argocd-application-controller"`, 1)), "gap: no permission to apply "},
		{"policy", forbidden("Forbidden", "", `configmaps "settings" is forbidden: ValidatingAdmissionPolicy 'p' with binding 'b' denied request: no`), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: configmaps \"settings\" is forbidden: ValidatingAdmissionPolicy"},
		{"pod security", forbidden("Forbidden", cm, `configmaps "settings" is forbidden: violates PodSecurity "restricted:latest": privileged`), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: configmaps \"settings\" is forbidden: violates PodSecurity"},
		{"quota", forbidden("Forbidden", cm, `configmaps "settings" is forbidden: exceeded quota: q, requested: count/configmaps=1`), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: configmaps \"settings\" is forbidden: exceeded quota"},
		{"terminating", forbidden("Forbidden", `{"kind":"configmaps","name":"settings","causes":[{"reason":"NamespaceTerminating","message":"namespace prod is being terminated"}]}`,
			rbac+`: unable to create new content in namespace prod because it is being terminated`), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: "},
		{"another resource", forbidden("Forbidden", `{"kind":"secrets","name":"settings"}`, rbac), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: configmaps"},
		{"another group", forbidden("Forbidden", `{"group":"apps","kind":"configmaps","name":"settings"}`, rbac), "error: m/a.yaml: object 1, ConfigMap settings: the server refused the apply: configmaps"},
	} {
		fronted(t, isPatch, http.StatusForbidden, tc.body)
		if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap})); len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, got, tc.want)
		}
	}
}

// status is a Status of code, reason, details (JSON, or "" for none) and
// message, as the API server writes one.
func status(code int, reason, details, message string) string {
	return strings.Replace(forbidden(reason, details, message), `"code":403`, `"code":`+strconv.Itoa(code), 1)
}

// kube-apiserver's own refusal of a change to an immutable field of a
// built-in kind is the reply's refusal, naming the object and quoting the
// server: reason Invalid, causes naming the object that are each an
// immutable field's, a field.Invalid whose detail ends the message or a
// field.Forbidden whose detail starts it, and the message NewInvalid
// writes for its kind and name. Every other refusal says nothing errata
// can hold the apply to and is an error, which makes the rule unknown: a
// check of a value, beside an immutable field's or alone; a value that
// quotes the words; the words under another cause type; a Forbidden in
// other words, as kube-apiserver v1.36 and older refuse a StatefulSet's
// spec (v1.37 refuses each of its fields as immutable, which is the
// refusal); an admission webhook's denial at any code, one that passes
// Invalid and field causes through among them; Pod Security's; a
// ValidatingAdmissionPolicy's denial; validation's own failure; a Status
// with no cause, of another reason, of another object or of another kind;
// one client-go made up for a reply that held none; a port or IP another
// Service holds, whose one cause carries the allocator's words; a webhook
// that does not support dry run or could not be called; an exceeded
// quota, a quota whose usage is not known, an admission plugin not ready,
// a timeout, too many requests, a conflict and a namespace not found.
// Planted breaks: the reason not read; the causes not read; a cause of
// validation's own failure taken as the object's; the details' name not
// read; the message not read, or read anywhere rather than from its
// start; the kind's group left out of the message; classifyApply not
// asking validationRefusal; the cause's message not read; an Invalid's or
// a Forbidden's words read anywhere; the cause's type not read; one
// immutable cause taken for all; an allocator's words taken as an
// immutable field's.
func TestOnlyBuiltInValidationIsTheReplysRefusal(t *testing.T) {
	const (
		immutable = `{"name":"settings","kind":"ConfigMap","causes":[{"reason":"FieldValueForbidden","message":"Forbidden: field is immutable when ` + "`immutable`" + ` is set","field":"data"}]}`
		cmInvalid = `ConfigMap "settings" is invalid: data: Forbidden: field is immutable when ` + "`immutable`" + ` is set`
		cmForbid  = `configmaps "settings" is forbidden: `
		webhook   = `admission webhook "deny.example.com" denied the request: no`
	)
	invalid := func(details string) string { return status(422, "Invalid", details, cmInvalid) }
	cause := func(reasonAndMessage string) string {
		return `{"name":"settings","kind":"ConfigMap","causes":[{"reason":` + reasonAndMessage + `,"field":"data"}]}`
	}
	const valueCheck = `"FieldValueInvalid","message":"Invalid value: 9: must be at most 3"`
	allocated := func(field, value, msg string) string {
		return status(422, "Invalid", `{"name":"settings","kind":"ConfigMap","causes":[{"reason":"FieldValueInvalid","message":"Invalid value: `+strings.ReplaceAll(value, `"`, `\"`)+`: `+msg+`","field":"`+field+`"}]}`, `ConfigMap "settings" is invalid: `+field+`: Invalid value: `+value+`: `+msg)
	}
	refused := "refused: m/a.yaml: object 1, ConfigMap settings: the server refuses the apply: "
	unknown := "error: m/a.yaml: object 1, ConfigMap settings: "
	for _, tc := range []struct {
		name string
		code int
		body string
		want string
	}{
		{"immutable", 422, invalid(immutable), refused + cmInvalid},
		{"immutable, Invalid", 422, invalid(cause(`"FieldValueInvalid","message":"Invalid value: \"b\": field is immutable"`)), refused + cmInvalid},
		{"Forbidden's words as Invalid", 422, invalid(strings.Replace(immutable, "FieldValueForbidden", "FieldValueInvalid", 1)), unknown},
		{"a value's check", 422, invalid(cause(valueCheck)), unknown},
		{"immutable and a value's check", 422, invalid(strings.Replace(immutable, `]}`, `,{"reason":`+valueCheck+`}]}`, 1)), unknown},
		{"a value quoting the words", 422, invalid(cause(`"FieldValueInvalid","message":"Invalid value: \"x: field is immutable\": must be lowercase"`)), unknown},
		{"Forbidden in other words, a StatefulSet's spec up to v1.36", 422, invalid(cause(`"FieldValueForbidden","message":"Forbidden: updates to statefulset spec for fields other than 'replicas' are forbidden"`)), unknown},
		{"another reason", 422, status(422, "BadRequest", immutable, cmInvalid), unknown},
		{"webhook, 400", 400, status(400, "BadRequest", "", webhook), unknown},
		{"webhook, 403", 403, forbidden("", "", webhook), unknown},
		{"webhook, 422", 422, status(422, "Invalid", "", webhook), unknown},
		{"webhook passing Invalid and field causes through", 422, status(422, "Invalid", immutable, webhook), unknown},
		{"webhook quoting validation's words", 422, status(422, "Invalid", immutable, `admission webhook "x" denied the request: `+cmInvalid), unknown},
		{"webhook, 500", 500, status(500, "InternalError", "", webhook), unknown},
		{"message of another kind", 422, status(422, "Invalid", immutable, strings.Replace(cmInvalid, "ConfigMap", "Secret", 1)), unknown},
		{"message of another object", 422, status(422, "Invalid", immutable, strings.Replace(cmInvalid, `"settings"`, `"other"`, 1)), unknown},
		{"port allocated", 422, allocated("spec.ports[0].nodePort", "30080", "provided port is already allocated"), unknown},
		{"IP not allocated", 422, allocated("spec.clusterIPs", `"10.43.0.10"`, "failed to allocate IP 10.43.0.10: range is full"), unknown},
		{"policy, Invalid", 422, status(422, "Invalid", `{"name":"settings","kind":"configmaps","causes":[{"message":"no"}]}`, cmForbid+`ValidatingAdmissionPolicy 'p' with binding 'b' denied request: replicas over 3`), unknown},
		{"policy, Forbidden", 403, forbidden("Forbidden", "", cmForbid+`ValidatingAdmissionPolicy 'p' denied request: no`), unknown},
		{"quota", 403, forbidden("Forbidden", "", cmForbid+`exceeded quota: q, requested: count/configmaps=1, used: count/configmaps=5, limited: count/configmaps=5`), unknown},
		{"pod security", 403, forbidden("Forbidden", "", cmForbid+`violates PodSecurity "restricted:latest": privileged`), unknown},
		{"validation's own failure", 422, invalid(strings.Replace(immutable, "FieldValueForbidden", "InternalError", 1)), unknown},
		{"one field cause and validation's own failure", 422, invalid(strings.Replace(immutable, `]}`, `,{"reason":"InternalError","message":"x"}]}`, 1)), unknown},
		{"no cause", 422, invalid(`{"name":"settings","kind":"ConfigMap"}`), unknown},
		{"another object", 422, invalid(strings.Replace(immutable, `"name":"settings"`, `"name":"other"`, 1)), unknown},
		{"no Status", 422, cmInvalid, unknown},
		{"no Status, 403", 403, webhook, unknown + "the server refused the apply: "},
		{"webhook without dry run", 400, status(400, "BadRequest", "", `admission webhook "x" does not support dry run`), unknown},
		{"webhook not called", 500, status(500, "InternalError", "", `Internal error occurred: failed calling webhook "x": context deadline exceeded`), unknown},
		{"quota, usage unknown", 403, forbidden("Forbidden", "", cmForbid+`status unknown for quota: q, resources: count/configmaps`), unknown},
		{"not ready", 403, forbidden("Forbidden", "", cmForbid+`not yet ready to handle request`), unknown},
		{"timeout", 504, status(504, "Timeout", "", "the request timed out"), unknown},
		{"too many requests", 429, status(429, "TooManyRequests", "", "too many requests"), unknown},
		{"conflict", 409, status(409, "Conflict", "", "the object has been modified"), unknown},
		{"namespace not found", 404, status(404, "NotFound", `{"name":"prod","kind":"namespaces"}`, `namespaces "prod" not found`), unknown},
	} {
		fronted(t, isPatch, tc.code, tc.body)
		if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap})); len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, got, tc.want)
		}
	}
	const deployInvalid = `Deployment.apps "api" is invalid: spec.selector: Invalid value: {}: field is immutable`
	selector := `{"group":"apps","kind":"Deployment","name":"api","causes":[{"reason":"FieldValueInvalid","message":"Invalid value: {}: field is immutable","field":"spec.selector"}]}`
	for msg, want := range map[string]string{
		deployInvalid: "refused: m/a.yaml: object 1, Deployment api: the server refuses the apply: " + deployInvalid,
		strings.Replace(deployInvalid, "Deployment.apps", "Deployment", 1): "error: m/a.yaml: object 1, Deployment api: ",
	} {
		fronted(t, isPatch, 422, status(422, "Invalid", selector, msg))
		if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": deploy})); len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("%s: %v, want %q", msg, got, want)
		}
	}
}

// A refusal in validation's words of a kind kube-apiserver does not serve
// as one of its own is an error: a custom resource's, whose APIService is
// labelled as a CustomResourceDefinition's, since another apply may change
// its schema, and a kind whose APIService names no service and carries no
// label. The same refusal of a built-in kind is the reply's refusal. A
// second object of the custom group and version, which reads what the
// first one's APIService said, is an error too. Planted breaks:
// classifyApply not reading builtIn; aggregated not reading the label, or
// taking any label; servedBy keeping every group and version as built in.
func TestACustomResourcesValidationIsAnError(t *testing.T) {
	const (
		widget  = "apiVersion: example.com/v1\nkind: Widget\nmetadata: {name: w}\n"
		invalid = `Widget.example.com "w" is invalid: spec.size: Invalid value: 9: field is immutable`
	)
	refuses := status(422, "Invalid", `{"group":"example.com","kind":"Widget","name":"w","causes":[{"reason":"FieldValueInvalid","message":"Invalid value: 9: field is immutable","field":"spec.size"}]}`, invalid)
	for name, register := range map[string]func(*clustertest.Server){
		"custom": func(s *clustertest.Server) { s.RegisterCustom(widgets) },
		"no label": func(s *clustertest.Server) {
			s.Add(clustertest.APIServices, map[string]any{"metadata": map[string]any{"name": "v1.example.com"}, "spec": map[string]any{}})
		},
		"built in": func(s *clustertest.Server) { s.Register("", widgets) },
	} {
		s := clustertest.New(t, widgets, clustertest.APIServices)
		register(s)
		s.Add(widgets, obj("prod", "w", nil))
		front(t, s, isPatch, 422, refuses)
		want := "error: m/a.yaml: object 1, Widget w: "
		if name == "built in" {
			want = "refused: m/a.yaml: object 1, Widget w: the server refuses the apply: " + invalid
		}
		if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": widget})); len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("%s: %v, want %q", name, got, want)
		}
	}
	s := clustertest.New(t, widgets, clustertest.APIServices)
	s.RegisterCustom(widgets)
	s.Add(widgets, obj("prod", "w", nil))
	front(t, s, func(r *http.Request) bool { return isPatch(r) && strings.HasSuffix(r.URL.Path, "/widgets/w") }, 422, refuses)
	const two = "apiVersion: example.com/v1\nkind: Widget\nmetadata: {name: v}\n---\n" + widget
	if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": two})); len(got) != 1 || !strings.HasPrefix(got[0], "error: m/a.yaml: object 2, Widget w: ") {
		t.Errorf("a second Widget of the group: %v", got)
	}
}

// A refusal carries each object the server refuses as the reply's
// structured entry, its file, place, apiVersion, kind, namespace (the
// settings' for one that names none) and name beside the server's message,
// one a line, and stands beside a later failure, since the apply cannot
// succeed whatever errata could not tell of the rest. Planted breaks: the
// first refusal returned alone; a later failure returned in place of the
// refusal; the namespace the object is applied in left out.
func TestARefusalNamesEveryRefusedObject(t *testing.T) {
	const msg = `ConfigMap "settings" is invalid: data.a: Invalid value: "b": field is immutable`
	s := fronted(t, isPatch, 422, status(422, "Invalid", `{"name":"settings","kind":"ConfigMap","causes":[{"reason":"FieldValueInvalid","message":"Invalid value: \"b\": field is immutable"}]}`, msg))
	s.Add(clustertest.ConfigMaps, obj("staging", "settings", nil))
	second := strings.Replace(configMap, "{name: settings}", "{name: settings, namespace: staging}", 1)
	r := predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap + "---\n" + second + "---\napiVersion: v1\nkind: Secret\nmetadata: {name: a}\n"})
	want := []wire.Refusal{
		{File: "m/a.yaml", Index: 1, APIVersion: "v1", Kind: "ConfigMap", Namespace: "prod", Name: "settings", Message: msg},
		{File: "m/a.yaml", Index: 2, APIVersion: "v1", Kind: "ConfigMap", Namespace: "staging", Name: "settings", Message: msg},
	}
	if !slices.Equal(r.Refused, want) {
		t.Errorf("got %+v, want %+v", r, want)
	}
	lines := "refused: m/a.yaml: object 1, ConfigMap settings: the server refuses the apply: " + msg + "\n" +
		"m/a.yaml: object 2, ConfigMap settings: the server refuses the apply: " + msg
	if got := paths(r); len(got) != 1 || got[0] != lines {
		t.Errorf("got %q, want %q", got, lines)
	}
}

// A refusal of an object the reconciler recreates rather than applies is
// an error: one the predict's force setting covers, or that carries Flux's
// force annotation or Argo CD's Replace=true or Force=true sync option, in
// any case and with blanks around the value, or that is a Helm or an Argo
// CD hook, which each runs by deleting the last run's object and creating
// it again; a false force, another sync option and a blank hook leave the
// refusal. Planted breaks: recreated not asked, or not reading force,
// Flux's annotation, either of Argo CD's options or either hook
// annotation; either annotation read without trimming its blanks.
func TestARefusalOfARecreatedObjectIsAnError(t *testing.T) {
	refusesConfigMaps := func(r *http.Request) bool {
		return isPatch(r) && strings.Contains(r.URL.Path, "/configmaps/")
	}
	fronted(t, refusesConfigMaps, 422, status(422, "Invalid", `{"name":"settings","kind":"ConfigMap","causes":[{"reason":"FieldValueInvalid","message":"Invalid value: \"b\": field is immutable"}]}`, `ConfigMap "settings" is invalid: data.a: Invalid value: "b": field is immutable`))
	const recreated = "error: m/a.yaml: object 1, ConfigMap settings: the server refuses the apply, and "
	annotated := func(k, v string) string {
		return strings.Replace(configMap, "{name: settings}", "{name: settings, annotations: {"+k+": "+strconv.Quote(v)+"}}", 1)
	}
	for _, tc := range []struct{ name, spec, obj, want string }{
		{"force", `{"settings":[{"key":"field_manager","value":"argocd-controller"},{"key":"namespace","value":"prod"},{"key":"force","value":"true"}]}`, configMap, recreated + "the entry's predict sets force"},
		{"force false", `{"settings":[{"key":"field_manager","value":"argocd-controller"},{"key":"namespace","value":"prod"},{"key":"force","value":"false"}]}`, configMap, "refused: "},
		{"flux", inProd, annotated(fluxForce, "Enabled"), recreated + "it carries " + fluxForce},
		{"flux, blanks", inProd, annotated(fluxForce, " enabled "), recreated + "it carries " + fluxForce},
		{"flux disabled", inProd, annotated(fluxForce, "disabled"), "refused: "},
		{"argo replace", inProd, annotated(argoOptions, "Prune=false, replace=true"), recreated + "its " + argoOptions + " hold replace=true"},
		{"argo force", inProd, annotated(argoOptions, "Force=true,Replace=true"), recreated + "its " + argoOptions + " hold Force=true"},
		{"argo, another option", inProd, annotated(argoOptions, "ServerSideApply=true"), "refused: "},
		{"helm hook", inProd, annotated(helmHook, "pre-upgrade"), recreated + "it is a Helm hook, by " + helmHook},
		{"argo hook", inProd, annotated(argoHook, "PreSync"), recreated + "it is an Argo CD hook, by " + argoHook},
		{"hook, blank", inProd, annotated(helmHook, " "), "refused: "},
	} {
		if got := paths(predictOf(t, tc.spec, 1<<20, map[string]string{"m/a.yaml": tc.obj})); len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, got, tc.want)
		}
	}
}

// A namespaced object that names no namespace, sent with no namespace
// setting, is refused before any apply: errata does not guess where a
// reconciler would apply it. A cluster scoped object needs none. Planted
// break: the object applied in default when the setting is left out.
func TestANamespacedObjectWithNoNamespaceIsAnError(t *testing.T) {
	s := running(t)
	got := paths(predictOf(t, `{"settings":[{"key":"field_manager","value":"flux"}]}`, 1<<20, map[string]string{"m/a.yaml": configMap}))
	if len(got) != 1 || got[0] != "error: m/a.yaml: object 1, ConfigMap settings: the kind ConfigMap is namespaced and the object names no namespace; set namespace, the one a reconciler applies it in, under the entry's predict" {
		t.Errorf("no namespace: %v", got)
	}
	if w := s.Writes(); len(w) != 0 {
		t.Errorf("the server got %v", w)
	}
	if got := paths(predictOf(t, argo, 1<<20, map[string]string{"m/c.json": `{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "prod"}}`})); len(got) != 1 || got[0] != "m/c.json" {
		t.Errorf("a Namespace: %v", got)
	}
}

// metrics are pods of metrics.k8s.io, a kind an aggregated API server
// serves.
var metrics = clustertest.Resource{Group: "metrics.k8s.io", Version: "v1beta1", Kind: "PodMetrics", Plural: "pods", Namespaced: true}

// A kind whose APIService names a service is served by an aggregated API
// server, which kube-apiserver does not hold to dryRun, so errata sends it
// no apply; a kind with no APIService, and an APIService errata may not
// read, are errors too, never the gap. Each group and version's APIService
// is read once. Planted breaks: aggregated not reading spec.service; the
// failed read let through; servedBy not keeping what it read.
func TestAKindAnAggregatedServerServesIsNeverApplied(t *testing.T) {
	const pod = "apiVersion: metrics.k8s.io/v1beta1\nkind: PodMetrics\nmetadata: {name: a}\n"
	s := clustertest.New(t, clustertest.ConfigMaps, metrics, clustertest.APIServices)
	s.Register("", clustertest.ConfigMaps)
	s.Register("kube-system/metrics-server", metrics)
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": pod})); len(got) != 1 ||
		got[0] != "error: m/a.yaml: object 1, PodMetrics a: metrics.k8s.io/v1beta1 is served by the aggregated API server of the service kube-system/metrics-server, which kube-apiserver does not hold to dryRun, so errata sends it no apply, even a dry run" {
		t.Errorf("an aggregated kind: %v", got)
	}
	if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap + "---\n" + configMap})); len(got) != 1 || got[0] != "m/a.yaml" {
		t.Errorf("two ConfigMaps: %v", got)
	}
	reads := 0
	for _, r := range s.Requests() {
		if strings.Contains(r, "/apiservices/v1.") {
			reads++
		}
	}
	if w := s.Writes(); len(w) != 2 || reads != 1 {
		t.Errorf("the server got the writes %v and %d reads of the ConfigMaps' APIService", w, reads)
	}
	bare := clustertest.New(t, clustertest.ConfigMaps, clustertest.APIServices)
	t.Setenv("KUBECONFIG", bare.Kubeconfig(t))
	if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap})); len(got) != 1 ||
		!strings.HasPrefix(got[0], "error: m/a.yaml: object 1, ConfigMap settings: errata reads the APIService v1. to tell that kube-apiserver serves v1 itself, and so holds a dry run to dryRun, and the read failed: ") {
		t.Errorf("no APIService: %v", got)
	}
	fronted(t, func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/apiservices/") }, http.StatusForbidden,
		forbidden("Forbidden", `{"group":"apiregistration.k8s.io","kind":"apiservices","name":"v1."}`, `apiservices.apiregistration.k8s.io "v1." is forbidden: User "u" cannot get resource "apiservices"`))
	if got := paths(predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap})); len(got) != 1 || !strings.HasPrefix(got[0], "error: m/a.yaml: object 1, ConfigMap settings: errata reads the APIService v1.") {
		t.Errorf("the APIService refused: %v", got)
	}
}

// An object whose live copy shows a client-side apply, by the
// last-applied-configuration annotation or an Update entry of the field
// manager, is refused, since the prediction is a server-side apply's; an
// Update entry of another manager, and an Apply entry of this one, are
// not. The message says how to clear the signs a past client-side apply
// left. Planted breaks: the annotation not read; the entry's manager not
// compared; its operation not compared; the advice left out.
func TestAnObjectAppliedClientSideIsAnError(t *testing.T) {
	const want = "error: m/a.yaml: object 1, Deployment api: the live object shows a client-side apply, "
	for _, tc := range []struct {
		name string
		meta map[string]any
		want string
	}{
		{"annotation", map[string]any{"annotations": map[string]any{"kubectl.kubernetes.io/last-applied-configuration": "{}"}}, want + "its kubectl.kubernetes.io/last-applied-configuration annotation"},
		{"update", map[string]any{"managedFields": []any{map[string]any{"manager": "argocd-controller", "operation": "Update"}}}, want + "an Update entry of argocd-controller in its managedFields"},
		{"another manager", map[string]any{"managedFields": []any{map[string]any{"manager": "kubectl", "operation": "Update"}}}, "m/a.yaml"},
		{"apply", map[string]any{"managedFields": []any{map[string]any{"manager": "argocd-controller", "operation": "Apply"}}}, "m/a.yaml"},
	} {
		s := clustertest.New(t, clustertest.Deployments, clustertest.APIServices)
		s.Register("", clustertest.Deployments)
		m := map[string]any{"name": "api", "namespace": "prod"}
		for k, v := range tc.meta {
			m[k] = v
		}
		s.Add(clustertest.Deployments, map[string]any{"metadata": m, "spec": map[string]any{"replicas": 3}})
		t.Setenv("KUBECONFIG", s.Kubeconfig(t))
		got := paths(predictOf(t, argo, 1<<20, map[string]string{"m/a.yaml": deploy}))
		if len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, got, tc.want)
		}
		const clear = "once the reconciler applies it server side, remove the kubectl.kubernetes.io/last-applied-configuration annotation and the argocd-controller Update entry of metadata.managedFields"
		if strings.HasPrefix(tc.want, "error: ") && !strings.HasSuffix(got[0], clear) {
			t.Errorf("%s: %v, want it to end %q", tc.name, got, clear)
		}
	}
}

// jobs are batch's Jobs, which the TTL controller deletes once finished
// when they set spec.ttlSecondsAfterFinished.
var jobs = clustertest.Resource{Group: "batch", Version: "v1", Kind: "Job", Plural: "jobs", Namespaced: true}

// A refusal stands only against a live copy the reconciler's apply will
// meet as the dry run met it, which errata reads by a GET: one that shows
// a client-side apply, by the last-applied-configuration annotation or an
// Update entry of the field manager, whose three-way merge deletes fields
// the dry run keeps; one being deleted; a Job the TTL controller deletes;
// and one errata cannot read make it an error. An Update entry of another
// manager leaves it. Planted breaks: standing not asked; the client-side
// signs not read; the deletionTimestamp not read; the TTL not read; a
// failed read taken as standing.
func TestARefusalAgainstALiveCopyThatMayNotStandIsAnError(t *testing.T) {
	const (
		migrate = "apiVersion: batch/v1\nkind: Job\nmetadata: {name: migrate, namespace: prod}\nspec: {template: {spec: {containers: [{name: m, image: m:2}]}}}\n"
		invalid = `Job.batch "migrate" is invalid: spec.template: Invalid value: {}: field is immutable`
		unknown = "error: m/a.yaml: object 1, Job migrate: the server refuses the apply, and "
	)
	refuses := status(422, "Invalid", `{"group":"batch","kind":"Job","name":"migrate","causes":[{"reason":"FieldValueInvalid","message":"Invalid value: {}: field is immutable","field":"spec.template"}]}`, invalid)
	for _, tc := range []struct {
		name       string
		meta, spec map[string]any
		want       string
	}{
		{"stands", nil, nil, "refused: m/a.yaml: object 1, Job migrate: the server refuses the apply: " + invalid},
		{"annotation", map[string]any{"annotations": map[string]any{lastApplied: "{}"}}, nil, unknown + "the live object shows a client-side apply, its " + lastApplied + " annotation"},
		{"update", map[string]any{"managedFields": []any{map[string]any{"manager": "argocd-controller", "operation": "Update"}}}, nil, unknown + "the live object shows a client-side apply, an Update entry of argocd-controller"},
		{"another manager's update", map[string]any{"managedFields": []any{map[string]any{"manager": "kubectl", "operation": "Update"}}}, nil, "refused: "},
		{"being deleted", map[string]any{"deletionTimestamp": "2026-11-30T00:00:00Z", "finalizers": []any{"example.com/hold"}}, nil, unknown + "the live object is being deleted"},
		{"ttl", nil, map[string]any{"ttlSecondsAfterFinished": 600}, unknown + "the live object sets spec.ttlSecondsAfterFinished"},
		{"no live copy", nil, nil, unknown + "errata reads the live object to tell the refusal stands, and the read failed: "},
	} {
		s := clustertest.New(t, jobs, clustertest.APIServices)
		s.Register("", jobs)
		if tc.name != "no live copy" {
			m := map[string]any{"name": "migrate", "namespace": "prod"}
			for k, v := range tc.meta {
				m[k] = v
			}
			s.Add(jobs, map[string]any{"metadata": m, "spec": tc.spec})
		}
		front(t, s, isPatch, 422, refuses)
		if got := paths(predictOf(t, argo, 1<<20, map[string]string{"m/a.yaml": migrate})); len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, got, tc.want)
		}
	}
}

// The reply holds at most max_bytes in paths and bytes together. Planted
// break: the path's bytes left out of the count.
func TestAPredictIsBoundedByMaxBytes(t *testing.T) {
	running(t)
	r := predictOf(t, inProd, 1<<20, map[string]string{"m/a.yaml": configMap})
	if len(r.Files) != 1 {
		t.Fatalf("reply = %v", paths(r))
	}
	exact := int64(len(r.Files[0].Path) + len(r.Files[0].Data))
	if r := predictOf(t, inProd, exact, map[string]string{"m/a.yaml": configMap}); len(r.Files) != 1 {
		t.Errorf("at max_bytes %d: %v", exact, paths(r))
	}
	if got := paths(predictOf(t, inProd, exact-1, map[string]string{"m/a.yaml": configMap})); len(got) != 1 || !strings.Contains(got[0], "more than max_bytes") {
		t.Errorf("past max_bytes: %v", got)
	}
}
