package kubernetes

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"sigs.k8s.io/kustomize/api/builtins" //nolint:staticcheck // deprecated for API v1; v0.21.1 exports the builtin plugins' configs only here
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/api/types"
	"sigs.k8s.io/yaml"
)

// loopback is a server on the loopback address that answers every GET with
// body and counts the requests it got.
func loopback(t *testing.T, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// offlineHere runs Offline for the test and puts back what it changed.
func offlineHere(t *testing.T) {
	t.Helper()
	for _, k := range []string{"PATH", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		t.Setenv(k, os.Getenv(k))
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	Offline()
}

// Offline makes every request of the process fail without a dial: one by
// http.Get and one by a client of no transport of its own, as Kustomize
// builds, both to a server on the loopback address, which Go's proxy from
// the environment never proxies. Planted break: Offline leaving
// http.DefaultTransport as it was.
func TestOfflineRefusesEveryRequest(t *testing.T) {
	srv, hits := loopback(t, "x")
	offlineHere(t)
	for _, get := range []func(string) (*http.Response, error){http.Get, (&http.Client{}).Get} {
		resp, err := get(srv.URL)
		if err == nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, errFetch) {
			t.Errorf("a GET of %s: %v, want %v", srv.URL, err, errFetch)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the loopback server got %d requests", n)
	}
}

// configMap is a ConfigMap whose data a fetch would put into the render.
const configMap = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: fetched}\ndata: {k: fetched}\n"

// routes are the review's four ways a kustomization fetched from a
// server at url: a generator written inline over several lines, a
// generator config sent as a file whose files name a URL, an inline
// PatchTransformer whose path is a URL, and a URL as a resource beside a
// file sent under the path that path.Join folds it to.
func routes(url string) map[string]map[string]string {
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\ndata: {k: v}\n"
	return map[string]map[string]string{
		"an inline generator": {
			"k/kustomization.yaml": "generators:\n- |\n  apiVersion: builtin\n  kind: ConfigMapGenerator\n  metadata: {name: g}\n  files: [" + url + "/a]\n",
		},
		"a generator config file": {
			"k/kustomization.yaml": "generators: [gen.yaml]\n",
			"k/gen.yaml":           "apiVersion: builtin\nkind: ConfigMapGenerator\nmetadata: {name: g}\nfiles: [" + url + "/b]\n",
		},
		"an inline patch transformer": {
			"k/kustomization.yaml": "resources: [cm.yaml]\ntransformers:\n- |\n  apiVersion: builtin\n  kind: PatchTransformer\n  metadata: {name: p}\n  path: " + url + "/c\n",
			"k/cm.yaml":            cm,
		},
		"a URL beside the file it folds to": {
			"k/kustomization.yaml":                                "resources: [\"" + url + "/d.yaml\"]\n",
			"k/" + strings.Replace(url, "//", "/", 1) + "/d.yaml": cm,
		},
	}
}

// Guard: each of the four routes is refused by the walk, naming the URL,
// and the loopback server gets no request. Planted breaks: remote
// returning false; plugin returning nil.
func TestNoRouteOfAKustomizationFetches(t *testing.T) {
	srv, hits := loopback(t, configMap)
	for name, m := range routes(srv.URL) {
		t.Run(name, func(t *testing.T) {
			refused(t, Spec{Dir: "k"}, m, "a URL, which Kustomize would fetch; errata fetches nothing")
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the loopback server got %d requests", n)
	}
}

// Behind the walk, Offline alone stops each of the four routes: Kustomize
// run on them without the walk fails at the fetch, and the loopback
// server gets no request. Planted break: Offline leaving
// http.DefaultTransport as it was.
func TestOfflineStopsEveryRouteBehindTheWalk(t *testing.T) {
	srv, hits := loopback(t, configMap)
	offlineHere(t)
	for name, m := range routes(srv.URL) {
		in := index(tree(m))
		fs, err := memoryFS(in, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(fs, "k"); err == nil || !strings.Contains(err.Error(), errFetch.Error()) {
			t.Errorf("%s: Kustomize without the walk: %v, want %v", name, err, errFetch)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the loopback server got %d requests", n)
	}
}

// Guard: a values.schema.json that refers to a URL, on the loopback
// address or a file of the machine, is refused, and the server gets no
// request; a schema that refers within itself and names a metaschema
// still holds the values to it. Planted breaks: Helm's own schema
// validation, whose loaders fetch; validateSchemas returning nil.
func TestASchemaFetchesNothing(t *testing.T) {
	srv, hits := loopback(t, `{"type": "object"}`)
	chart := func(schema string) map[string]string {
		return map[string]string{
			"c/Chart.yaml":         chartYAML,
			"c/values.yaml":        "replicas: 1\n",
			"c/values.schema.json": schema,
			"c/templates/a.yaml":   "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n",
		}
	}
	refused(t, Spec{Dir: "c"}, chart(`{"$ref": "`+srv.URL+`/s.json"}`), "values.schema.json refers to "+srv.URL+"/s.json, which errata did not send")
	refused(t, Spec{Dir: "c"}, chart(`{"$ref": "file:///etc/hostname"}`), "values.schema.json refers to file:///etc/hostname")
	refused(t, Spec{Dir: "c"}, chart(`{"$ref": "other.json"}`), "values.schema.json refers to file:///other.json")
	if n := hits.Load(); n != 0 {
		t.Errorf("the loopback server got %d requests", n)
	}
	own := `{"$schema": "http://json-schema.org/draft-07/schema#", "definitions": {"n": {"type": "integer"}}, "properties": {"replicas": {"$ref": "#/definitions/n"}, "id": {"$ref": "urn:example:id"}}}`
	render(t, Spec{Dir: "c"}, chart(own))
	bad := chart(own)
	bad["c/values.yaml"] = "replicas: many\n"
	refused(t, Spec{Dir: "c"}, bad, "values don't meet the specifications of the schema(s)")
}

// fetchURL and gitURL are what TestEveryFieldKustomizeFetchesIsRefused
// writes into each string field: a URL and a git address.
const (
	fetchURL = "http://127.0.0.1:1/x"
	gitURL   = "github.com/example/repo"
)

// withString are values of t, each with one string in it, at any depth,
// set to s: a list of one, a map of one under "path", a struct with one
// field, an inline field's own at its parent's level.
func withString(t reflect.Type, s string, depth int) []any {
	if depth == 0 {
		return nil
	}
	switch t.Kind() {
	case reflect.Pointer:
		return withString(t.Elem(), s, depth)
	case reflect.String:
		return []any{s}
	case reflect.Slice:
		var out []any
		for _, v := range withString(t.Elem(), s, depth-1) {
			out = append(out, []any{v})
		}
		return out
	case reflect.Map:
		var out []any
		for _, v := range withString(t.Elem(), s, depth-1) {
			out = append(out, map[string]any{"path": v})
		}
		return out
	case reflect.Struct:
		return structVariants(t, s, depth)
	default:
		// A number, a bool and the rest hold no location.
		return nil
	}
}

// structVariants are withString of a struct: one for each value of each
// field that JSON writes. A struct with a target, as a patch has, gets one
// that selects the ConfigMap of the test, since a patch without one fails
// before Kustomize loads its path.
func structVariants(t reflect.Type, s string, depth int) []any {
	var out []any
	if _, ok := t.FieldByName("Target"); ok {
		defer func() {
			for _, v := range out {
				if m, ok := v.(map[string]any); ok && m["target"] == nil {
					m["target"] = map[string]any{"kind": "ConfigMap", "name": "a"}
				}
			}
		}()
	}
	for f := range t.Fields() {
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "-" {
			continue
		}
		inline := strings.Contains(opts, "inline") || (f.Anonymous && name == "")
		for _, v := range withString(f.Type, s, depth-1) {
			if m, ok := v.(map[string]any); ok && inline {
				out = append(out, m)
				continue
			}
			if inline {
				continue
			}
			if name == "" {
				name = f.Name
			}
			out = append(out, map[string]any{name: v})
		}
	}
	return out
}

// counting refuses every request, as Offline's transport does, and
// counts them, since Kustomize drops the error of some loads, such as a
// strategic merge patch's path, and tries the text as a patch instead.
type counting struct{ n *atomic.Int64 }

func (c counting) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return refuse{}.RoundTrip(r)
}

// kustomizeFetches renders the kustomization k beside a ConfigMap, as
// Render does but under the transport of the test, with the files sent, and fails the test when
// Kustomize sent a request or reached for git, which the walk should have
// refused first. A panic of Kustomize's is the render's error, as Render
// makes it.
func kustomizeFetches(t *testing.T, what, k string, sent map[string]string, n *atomic.Int64) {
	t.Helper()
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\ndata: {k: v}\n"
	n.Store(0)
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %v", r)
			}
		}()
		m := map[string]string{"k/kustomization.yaml": k, "k/cm.yaml": cm}
		maps.Copy(m, sent)
		_, err = renderKustomize(Spec{Dir: "k"}, index(tree(m)))
		return err
	}()
	if n.Load() > 0 || (err != nil && strings.Contains(err.Error(), `"git"`)) {
		t.Errorf("%s: Kustomize reached past the walk: %d requests, %v", what, n.Load(), err)
	}
}

// The builtin plugins' configs, by kind, as Kustomize v0.21.1's api/builtins
// exports them.
var pluginConfigs = map[string]any{
	"AnnotationsTransformer":         builtins.AnnotationsTransformerPlugin{},
	"ConfigMapGenerator":             builtins.ConfigMapGeneratorPlugin{},
	"HashTransformer":                builtins.HashTransformerPlugin{},
	"IAMPolicyGenerator":             builtins.IAMPolicyGeneratorPlugin{},
	"ImageTagTransformer":            builtins.ImageTagTransformerPlugin{},
	"LabelTransformer":               builtins.LabelTransformerPlugin{},
	"NamespaceTransformer":           builtins.NamespaceTransformerPlugin{},
	"PatchJson6902Transformer":       builtins.PatchJson6902TransformerPlugin{},
	"PatchStrategicMergeTransformer": builtins.PatchStrategicMergeTransformerPlugin{},
	"PatchTransformer":               builtins.PatchTransformerPlugin{},
	"PrefixTransformer":              builtins.PrefixTransformerPlugin{},
	"SuffixTransformer":              builtins.SuffixTransformerPlugin{},
	"ReplacementTransformer":         builtins.ReplacementTransformerPlugin{},
	"ReplicaCountTransformer":        builtins.ReplicaCountTransformerPlugin{},
	"SecretGenerator":                builtins.SecretGeneratorPlugin{},
	"ValueAddTransformer":            builtins.ValueAddTransformerPlugin{},
}

// Guard: no field of a kustomization, nor of any builtin plugin's config
// written inline or sent as a file, leads Kustomize to fetch or to run
// git: each string field, at any depth, set to a URL and to a git address, is refused by
// the walk or never loaded. HelmChartInflationGenerator's config is
// refused whole. Planted breaks: pluginLocations without
// PatchStrategicMergeTransformer; locations without crds.
func TestEveryFieldKustomizeFetchesIsRefused(t *testing.T) {
	offlineHere(t)
	var n atomic.Int64
	http.DefaultTransport = counting{&n}
	for _, s := range []string{fetchURL, gitURL} {
		for i, v := range withString(reflect.TypeFor[types.Kustomization](), s, 6) {
			k, err := yaml.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := v.(map[string]any)["resources"]; !ok {
				k = append([]byte("resources: [cm.yaml]\n"), k...)
			}
			kustomizeFetches(t, fmt.Sprintf("kustomization %d %s", i, k), string(k), nil, &n)
		}
		for kind, c := range pluginConfigs {
			for i, config := range pluginVariants(t, kind, c, s) {
				list := "transformers"
				if strings.HasSuffix(kind, "Generator") {
					list = "generators"
				}
				inline := "resources: [cm.yaml]\n" + list + ":\n- " + strconv.Quote(config) + "\n"
				kustomizeFetches(t, fmt.Sprintf("%s %d inline %s", kind, i, config), inline, nil, &n)
				file := "resources: [cm.yaml]\n" + list + ": [p.yaml]\n"
				kustomizeFetches(t, fmt.Sprintf("%s %d sent %s", kind, i, config), file, map[string]string{"k/p.yaml": config}, &n)
			}
		}
	}
	refused(t, Spec{Dir: "k"}, map[string]string{"k/kustomization.yaml": "generators:\n- |\n  apiVersion: builtin\n  kind: HelmChartInflationGenerator\n  metadata: {name: h}\n  chartName: redis\n"}, "a HelmChartInflationGenerator config inflates a Helm chart")
}

// pluginVariants are configs of the builtin plugin kind, as YAML, each
// with one string field of c, at any depth, set to s.
func pluginVariants(t *testing.T, kind string, c any, s string) []string {
	t.Helper()
	var out []string
	for _, v := range withString(reflect.TypeOf(c), s, 6) {
		m, _ := v.(map[string]any)
		m["apiVersion"], m["kind"] = "builtin", kind
		if meta, ok := m["metadata"].(map[string]any); ok {
			meta["name"] = "p"
		} else {
			m["metadata"] = map[string]any{"name": "p"}
		}
		config, err := yaml.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(config))
	}
	return out
}

// Guard: a location in the shape Kustomize reads as a git address is
// refused as one, even when a directory of that name was sent, and the
// same base named by ./ renders. Planted break: gitAddress returning false.
func TestAGitShapedBaseIsNamedAsOne(t *testing.T) {
	m := map[string]string{
		"k/github.com/org/repo/kustomization.yaml": "resources: [cm.yaml]\n",
		"k/github.com/org/repo/cm.yaml":            "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n",
	}
	for _, loc := range []string{"github.com/org/repo", "GitHub.com/org/repo", "git::github.com/org/repo", "git@example.com:org/repo"} {
		m["k/kustomization.yaml"] = "resources: [\"" + loc + "\"]\n"
		refused(t, Spec{Dir: "k"}, m, "which Kustomize reads as a git address and would clone")
	}
	m["k/kustomization.yaml"] = "resources: [./github.com/org/repo]\n"
	if got := render(t, Spec{Dir: "k"}, m); !strings.Contains(got["k/github.com/org/repo/cm.yaml"], "name: a") {
		t.Errorf("the base named by ./ renders %v", got)
	}
}

// allowed are the names of os and net/http that the package may use:
// Offline's Setenv, and the transport it puts in place.
var allowed = map[string][]string{
	"os":       {"Setenv"},
	"net/http": {"DefaultTransport", "Request", "Response"},
}

// Guard: the package's own code names nothing of os and net/http beyond
// allowed, and only offline.go imports them, so the rule
// kubernetes-renders, which admits both, opens no file, starts no program
// and sends no request. Planted break: an os.Open in offline.go.
func TestThePackageCallsOnlyTheOSAndHTTPNamesItMayCall(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if _, ok := allowed[path]; !ok {
				continue
			}
			if name != "offline.go" {
				t.Errorf("%s imports %s, which only offline.go may", name, path)
			}
			local := filepath.Base(path)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == local && !slices.Contains(allowed[path], sel.Sel.Name) {
						t.Errorf("%s: %s names %s.%s, which is none of %v", fset.Position(sel.Pos()), name, path, sel.Sel.Name, allowed[path])
					}
				}
				return true
			})
		}
	}
}

// helmImports are the Helm packages the package imports, each by the name
// .golangci.yml's forbidigo patterns write it: forbidigo matches a call
// as written, so an import under another name would let every name it
// refuses through unseen.
var helmImports = map[string]string{
	"helm.sh/helm/v4/pkg/chart/common":         "common",
	"helm.sh/helm/v4/pkg/chart/common/util":    "util",
	"helm.sh/helm/v4/pkg/chart/loader/archive": "archive",
	"helm.sh/helm/v4/pkg/chart/v2":             "chart",
	"helm.sh/helm/v4/pkg/chart/v2/loader":      "loader",
	"helm.sh/helm/v4/pkg/chart/v2/util":        "chartutil",
	"helm.sh/helm/v4/pkg/engine":               "engine",
	"helm.sh/helm/v4/pkg/ignore":               "ignore",
}

// Guard: the package's own code imports each Helm package by the name in
// helmImports, and no Helm package helmImports leaves out, so forbidigo's
// patterns, which match the name a call is written with, see every call
// of a name that touches the disk, a URL or a cluster. Planted break: a
// second import of chart/v2/util under the blank name.
func TestHelmIsImportedByTheNamesForbidigoMatches(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if !strings.HasPrefix(p, "helm.sh/") {
				continue
			}
			want, ok := helmImports[p]
			local := path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			switch {
			case !ok:
				t.Errorf("%s imports %s, which helmImports does not list; add it to helmImports and .golangci.yml with the patterns its names need", name, p)
			case local != want:
				t.Errorf("%s imports %s as %s; forbidigo's patterns match it only as %q, so import it so", name, p, local, want)
			}
		}
	}
}

// Guard: a generator named by a directory sent is walked as a
// kustomization, and the configs under it are checked too. Planted break:
// streams reading no file under a directory.
func TestAGeneratorDirectoryIsCheckedThrough(t *testing.T) {
	m := map[string]string{
		"k/kustomization.yaml":      "generators: [gens]\n",
		"k/gens/kustomization.yaml": "resources: [g.yaml]\n",
		"k/gens/g.yaml":             "apiVersion: builtin\nkind: ConfigMapGenerator\nmetadata: {name: g}\nfiles: [\"http://127.0.0.1:1/g\"]\n",
	}
	refused(t, Spec{Dir: "k"}, m, "a URL, which Kustomize would fetch")
	m["k/gens/kustomization.yaml"] = "resources: [\"http://127.0.0.1:1/r\"]\n"
	delete(m, "k/gens/g.yaml")
	refused(t, Spec{Dir: "k"}, m, "names \"http://127.0.0.1:1/r\", a URL")
}
