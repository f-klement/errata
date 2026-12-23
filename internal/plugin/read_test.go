package plugin

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/provider"
)

// ReadObjects sends the query's selector as the read's spec, with its
// bound, and reads each reply file as an object at that file's path.
// Planted breaks: the query's name left out of the spec; File left empty.
func TestReadObjectsReadsEachFileAsAnObject(t *testing.T) {
	v := kubeProvider(t)
	objs, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Deployment", Namespace: "prod", Name: "api", MaxBytes: 1000})
	if err != nil || gap != "" {
		t.Fatal(err, gap)
	}
	if len(objs) != 1 {
		t.Fatalf("objects %v, want the one named api", objs)
	}
	o := objs[0]
	if got := strings.Join([]string{o.File, o.APIVersion, o.Kind, o.Namespace, o.Name}, " "); got != "apps/v1/Deployment/prod/api.json apps/v1 Deployment prod api" {
		t.Errorf("object %q", got)
	}
	if r := o.Doc["spec"].(map[string]any)["replicas"]; r != 3 {
		t.Errorf("replicas %v", r)
	}
}

// A gap is returned as the plugin gave it, a reply with no file is no
// object, and an object the query did not select is refused. Planted
// breaks: the gap dropped; q.Check not called.
func TestReadObjectsGapAndRefusal(t *testing.T) {
	v := kubeProvider(t)
	if _, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Gap"}); err != nil || !strings.Contains(gap, "no cluster here") {
		t.Errorf("gap %q, %v", gap, err)
	}
	if objs, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "None"}); err != nil || gap != "" || len(objs) != 0 {
		t.Errorf("none: %v %q %v", objs, gap, err)
	}
	if _, _, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Other"}); err == nil || !strings.Contains(err.Error(), "which the read did not select") {
		t.Errorf("another kind: %v", err)
	}
}

// Each object of a protocol 4 read carries the reconciler the reply gives
// its file, its facts as the plugin wrote them and its interval in
// seconds; an object of a file the reply gives none has none, and so has
// every object a plugin of protocol 2 reads, as one from before protocol
// 4 replies. Planted breaks: reconcilerOf dropping the sources, or a
// source's compared revision; ReadObjects leaving the reconciler off; the
// interval read as nanoseconds.
func TestReadObjectsCarriesEachObjectsReconciler(t *testing.T) {
	t.Setenv("FAKE_KUBE", `{"file": "", "kind": "Application", "namespace": "argocd", "name": "web", "sources": [{"repository": "https://gitlab.com/team/deploy.git", "revision": "1a2b", "operated": "3c4d", "compared": "5e6f"}], "automated": true, "self_heal": true, "prune": true, "sync": "OutOfSync", "phase": "Failed", "any_revision": true, "interval": 180}`)
	old, gap, err := kubeProvider(t).ReadObjects(t.Context(), provider.Query{Kind: "Tracked", Namespace: "prod"})
	if err != nil || gap != "" || len(old) != 2 || old[0].Reconciler != nil || old[1].Reconciler != nil {
		t.Fatalf("a read in protocol 2: %+v, %q, %v", old, gap, err)
	}
	v := fakeProvider(t, "argo")
	objs, gap, err := v.ReadObjects(t.Context(), provider.Query{Kind: "Tracked", Namespace: "prod"})
	if err != nil || gap != "" || len(objs) != 2 {
		t.Fatal(objs, gap, err)
	}
	want := provider.Reconciler{
		Kind: "Application", Namespace: "argocd", Name: "web",
		Sources:   []provider.ReconcilerSource{{Repository: "https://gitlab.com/team/deploy.git", Revision: "1a2b", Operated: "3c4d", Compared: "5e6f"}},
		Automated: true, SelfHeals: true, Prunes: true, Sync: "OutOfSync", Phase: "Failed", AnyRevision: true, Interval: 3 * time.Minute,
	}
	for _, o := range objs {
		if o.Reconciler == nil || !reflect.DeepEqual(*o.Reconciler, want) {
			t.Errorf("%s: reconciler %+v, want %+v", o.Name, o.Reconciler, want)
		}
	}
	objs, _, err = v.ReadObjects(t.Context(), provider.Query{Kind: "Deployment", Namespace: "prod", Name: "api"})
	if err != nil || len(objs) != 1 || objs[0].Reconciler != nil {
		t.Errorf("an untracked object: %+v, %v", objs, err)
	}
}

// errata refuses reconcilers in a reply of protocol 2 or 3, which an
// errata from before protocol 4 would refuse too, in a reply to anything
// but read, one that names no file of the reply or one another names too,
// that has no kind or no name, or that has no unread and does not say
// any_revision, and counts them toward max_bytes as Go writes them.
// Planted breaks: checkReconcilers taking reconcilers in protocol 3;
// taking them in a predict reply; skipping the file check; not counting
// the member; checkFiles starting from 0; an entry that does not say
// any_revision taken, which would read it as false and the drift as
// pending (#340 F14).
func TestCheckReconcilersRefuses(t *testing.T) {
	files := []wire.File{{Path: "a", Data: []byte("x")}, {Path: "b"}}
	app := func(file string) wire.Reconciler {
		return wire.Reconciler{File: file, Kind: "Application", Name: "web", AnyRevision: new(false)}
	}
	for name, c := range map[string]struct {
		protocol int
		op       string
		recs     []wire.Reconciler
		want     string
	}{
		"protocol 2":      {wire.Protocol2, wire.OpRead, []wire.Reconciler{app("a")}, "protocol 2 has no member reconcilers"},
		"protocol 3":      {wire.Protocol3, wire.OpRead, []wire.Reconciler{app("a")}, "protocol 3 has no member reconcilers"},
		"predict":         {wire.Protocol4, wire.OpPredict, []wire.Reconciler{app("a")}, "only a read reply holds reconcilers"},
		"no file":         {wire.Protocol4, wire.OpRead, []wire.Reconciler{app("c")}, `reconciler 1 names the file "c", which the reply does not hold`},
		"twice":           {wire.Protocol4, wire.OpRead, []wire.Reconciler{app("a"), app("a")}, `reconciler 2 names the file "a", which an earlier one names`},
		"no name":         {wire.Protocol4, wire.OpRead, []wire.Reconciler{{File: "b", Kind: "Application"}}, `reconciler 1, of the file "b", has no kind or no name`},
		"no kind":         {wire.Protocol4, wire.OpRead, []wire.Reconciler{{File: "b", Name: "web"}}, `reconciler 1, of the file "b", has no kind or no name`},
		"two files":       {wire.Protocol4, wire.OpRead, []wire.Reconciler{app("a"), app("b")}, ""},
		"no any_revision": {wire.Protocol4, wire.OpRead, []wire.Reconciler{{File: "b", Kind: "Application", Name: "web"}}, `reconciler 1, of the file "b", does not say any_revision`},
		"unread":          {wire.Protocol4, wire.OpRead, []wire.Reconciler{{File: "b", Kind: "Application", Name: "web", Unread: "gone"}}, ""},
	} {
		_, err := checkReconcilers(c.protocol, c.op, wire.ProviderReply{Files: files, Reconcilers: c.recs})
		if got := fmt.Sprint(err); c.want == "" && err != nil || c.want != "" && got != c.want {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	recs := []wire.Reconciler{app("a")}
	spent, err := checkReconcilers(wire.Protocol4, wire.OpRead, wire.ProviderReply{Files: files, Reconcilers: recs})
	data, _ := json.Marshal(recs)
	if want := int64(len(`,"reconcilers":`) + len(data)); err != nil || spent != want {
		t.Errorf("spent %d, %v; want %d", spent, err, want)
	}
	if err := checkFiles(files, 3+spent, spent); err != nil {
		t.Errorf("a reply at max_bytes: %v", err)
	}
	if err := checkFiles(files, 2+spent, spent); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("with the %d bytes of the reconcilers and not_literal, come to %d bytes, more than max_bytes", spent, 3+spent)) {
		t.Errorf("a reply a byte past max_bytes: %v", err)
	}
	if spent, err := checkReconcilers(wire.Protocol2, wire.OpPredict, wire.ProviderReply{Files: files}); err != nil || spent != 0 {
		t.Errorf("a reply with no reconcilers: %d, %v", spent, err)
	}
}

// ReadFiles sends the spec as it was given, keys in their order, and
// returns the reply's files under the plugin's paths; a gap is the
// plugin's. It runs through a plugin of protocol 4 whose spec request
// took both objects, since only protocol 4 reads a provider's own object.
// Planted breaks: no spec sent; the files' paths dropped.
func TestReadFilesSendsTheSpecUnchanged(t *testing.T) {
	spec := json.RawMessage(`{"host":"nas1","file":"/etc/modprobe.d/x.conf"}`)
	set := openSet(t, newRepo(t, nil, "metal4"))
	set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal4", "ini", string(spec)), ownRead("metal4", "ini", `{"mode":"gap"}`)})
	v := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
	files, gap, err := v.ReadFiles(t.Context(), spec, 1000)
	if err != nil || gap != "" {
		t.Fatal(err, gap)
	}
	want := "spec = " + string(spec) + "\nhost = nas1\n"
	if len(files) != 1 || files[0].Path != "etc/modprobe.d/x.conf" || string(files[0].Data) != want {
		t.Errorf("files %+v, want etc/modprobe.d/x.conf holding %q", files, want)
	}
	if _, gap, err := v.ReadFiles(t.Context(), json.RawMessage(`{"mode":"gap"}`), 1000); err != nil || gap != `plugin errata-ext-metal4 0.1.0 says "no cluster\nhere"` {
		t.Errorf("gap %q, %v", gap, err)
	}
}
