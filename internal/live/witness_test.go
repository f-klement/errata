package live

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// called is a provider installed and reachable that counts each read it
// is asked, so a test sees a witness that asks it: it replies as a host
// with files, or as a cluster with objs.
type called struct {
	name  string
	files []provider.File
	objs  []provider.Object
	n     *int
}

func (c called) Name() string                      { return c.name }
func (called) Capabilities() provider.Capabilities { return provider.Capabilities{Read: true} }
func (called) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, nil
}
func (c called) ReadFiles(context.Context, json.RawMessage, int64) ([]provider.File, string, error) {
	*c.n++
	return c.files, "", nil
}
func (c called) ReadObjects(context.Context, provider.Query) ([]provider.Object, string, error) {
	*c.n++
	return c.objs, "", nil
}

// askCounted is called as a provider.SpecAsker whose Ask counts as a call too,
// so a test sees an entry with hosts from another extractor ask it.
type askCounted struct{ called }

func (a askCounted) Ask(_ context.Context, objects []json.RawMessage, _ string) ([]error, error) {
	*a.n++
	return make([]error, len(objects)), nil
}

var _ provider.SpecAsker = askCounted{}

// onFixture is the context of a run of the entry entry on the witness w,
// whose fixture holds files, each committed to git's index, and the
// fixture's root, as the engine hands them to a live rule
// (core.OnFixture, core.HideReplies).
func onFixture(t *testing.T, entry string, files map[string]string) (context.Context, string) {
	t.Helper()
	root := t.TempDir()
	fixture := filepath.Join(root, ".errata", "witness", "w")
	if err := os.MkdirAll(fixture, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		p := filepath.Join(fixture, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(fixture, ".keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	dir, err := os.OpenRoot(fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	ctx, err := core.OnFixture(check.OnWitness(t.Context(), root), fixture, dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx = core.HideReplies(ctx)
	if entry != "" {
		ctx = check.WithEntry(ctx, entry)
	}
	return ctx, fixture
}

// extractOn builds s with p and extracts it as the entry running, on the
// witness whose fixture holds files.
func extractOn(t *testing.T, s Spec, p provider.Provider, files map[string]string) ([]check.Value, error) {
	t.Helper()
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, fixture := onFixture(t, "running", files)
	return x.ExtractWith(ctx, fixture, nil)
}

// placedTexts are the texts of vs, each at its place.
func placedTexts(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Text+" at "+v.At.String())
	}
	return strings.Join(out, ", ")
}

// On a witness an entry of a provider's own object reads the reply its
// fixture records below _live/<provider>/<entry>/, with the entry's
// reader, at the reply's path, and never asks the provider, though it is
// installed and replies; an exists entry reads <entry>.none as a reply of
// no file. The planted breaks: the witness asking the provider
// (onWitness ignored); the reply's path kept with its directory; .none
// read as no reply recorded.
func TestAWitnessReadsTheRecordedReplyOfAHost(t *testing.T) {
	n := 0
	p := called{name: "baremetal", files: []provider.File{{Path: "etc/modprobe.d/x.conf", Data: []byte("options = live\n")}}, n: &n}
	vs, err := extractOn(t, hostSpec(t, `{"ini": {"key": "options"}}`), p, map[string]string{
		"_live/baremetal/running/etc/modprobe.d/x.conf": "options = planted\n",
	})
	if err != nil || placedTexts(vs) != "planted at etc/modprobe.d/x.conf:1" {
		t.Fatalf("values %s, %v; want planted at the reply's path", placedTexts(vs), err)
	}
	vs, err = extractOn(t, hostSpec(t, `{"exists": {}}`), p, map[string]string{"_live/baremetal/running.none": ""})
	if err != nil || len(vs) != 1 || vs[0].Text != "false" {
		t.Fatalf("values %s, %v; want exists false for a recorded reply of no file", placedTexts(vs), err)
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times on a witness, want none", n)
	}
}

// On a witness a kubernetes entry reads the objects its fixture records,
// one JSON object a file at its reply path, through the k8s reader, and
// judges them as they stand: a recorded reply holds no reconciler, so the
// witness is never pending, and the provider is never asked. The planted
// breaks: the settle kept on a witness, which made it pending; the
// provider asked.
func TestAWitnessReadsTheRecordedObjectsOfACluster(t *testing.T) {
	n := 0
	p := called{name: Kubernetes, objs: []provider.Object{deployment("api", "x", 3)}, n: &n}
	x, err := Build(spec("spec.replicas", k8s.Object{Kind: "Deployment", Namespace: "prod", Name: "api"}), p)
	if err != nil {
		t.Fatal(err)
	}
	x.(*extractor).settle = func(context.Context, string, []provider.Object) judgement {
		return judgement{state: "pending"}
	}
	ctx, fixture := onFixture(t, "running", map[string]string{
		"_live/kubernetes/running/apps/v1/Deployment/prod/api.json": `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "api", "namespace": "prod"}, "spec": {"replicas": 9007199254740993}}`,
	})
	vs, err := x.ExtractWith(ctx, fixture, nil)
	if err != nil || placedTexts(vs) != "9007199254740993 at apps/v1/Deployment/prod/api.json" || n != 0 {
		t.Fatalf("values %s, %v, provider asked %d times; want the recorded replicas, as written, and no read", placedTexts(vs), err, n)
	}
}

// A witness whose fixture records no reply for the entry, or records it
// both as files and as no file, or holds an object at another path than
// its reply's, or one the entry does not select, or a link, makes the
// entry unknown naming the entry; so does a run that gave the entry no
// name. Each would otherwise read as a reply the provider never sent.
// The planted breaks: each refusal removed in turn.
func TestAWitnessRefusesAReplyItCannotStandBy(t *testing.T) {
	n := 0
	host := called{name: "baremetal", n: &n}
	kube := called{name: Kubernetes, n: &n}
	ini := hostSpec(t, `{"ini": {"key": "options"}}`)
	sel := spec("spec.replicas", k8s.Object{Kind: "Deployment", Namespace: "prod", Name: "api"})
	const api = `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "api", "namespace": "prod"}, "spec": {"replicas": 3}}`
	for _, tc := range []struct {
		name  string
		s     Spec
		p     provider.Provider
		files map[string]string
		want  string
	}{
		{"missing", ini, host, map[string]string{"_live/baremetal/other/x": "options = 1\n"}, `the witness records no reply of entry "running": commit the files baremetal would reply with below _live/baremetal/running/, or an empty _live/baremetal/running.none`},
		{"other provider", ini, host, map[string]string{"_live/kubernetes/running/x": "options = 1\n"}, `the witness records no reply of entry "running"`},
		{"both", ini, host, map[string]string{"_live/baremetal/running/x": "options = 1\n", "_live/baremetal/running.none": ""}, `records two replies of entry "running"`},
		{"no file to read", ini, host, map[string]string{"_live/baremetal/running.none": ""}, "the witness records _live/baremetal/running.none, a reply of no file, and only exists under read takes one"},
		{"elsewhere", sel, kube, map[string]string{"_live/kubernetes/running/apps/v1/Deployment/dev/api.json": api}, "apps/v1/Deployment/dev/api.json holds apps/v1 Deployment prod/api, whose reply path is apps/v1/Deployment/prod/api.json"},
		{"not selected", sel, kube, map[string]string{"_live/kubernetes/running/apps/v1/Deployment/prod/web.json": strings.Replace(api, `"api"`, `"web"`, 1)}, "is Deployment prod/web, which the read did not select"},
		{"two values", sel, kube, map[string]string{"_live/kubernetes/running/apps/v1/Deployment/prod/api.json": api + api}, "holds more than one JSON value"},
		{"no object", sel, kube, map[string]string{"_live/kubernetes/running.none": ""}, `holds no object of kind "Deployment"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs, err := extractOn(t, tc.s, tc.p, tc.files)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("values %s, error %v; want %q", placedTexts(vs), err, tc.want)
			}
		})
	}
	x, err := Build(ini, host)
	if err != nil {
		t.Fatal(err)
	}
	ctx, fixture := onFixture(t, "", map[string]string{"_live/baremetal/running/x": "options = 1\n"})
	if _, err := x.ExtractWith(ctx, fixture, nil); err == nil || !strings.Contains(err.Error(), "on a witness without its name") {
		t.Fatalf("error %v, want the nameless entry refused", err)
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times on a witness, want none", n)
	}
}

// On a witness, and on a record, an entry with pinned or orphans is
// unknown: its fixture would record one read where it makes several.
// The planted break: unwitnessed not called, which asked the provider.
func TestPinnedAndOrphansAreNotWitnessedYet(t *testing.T) {
	n := 0
	p := called{name: Kubernetes, n: &n}
	pinned := Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod", Namespace: "prod"}), Pinned: &Pinned{Where: core.Where{File: "deploy.yaml"}}}
	orphans := Spec{Provider: Kubernetes, Orphans: &Orphans{Application: "argocd/web"}}
	for _, s := range []Spec{pinned, orphans} {
		x, err := Build(s, p)
		if err != nil {
			t.Fatal(err)
		}
		ctx, fixture := onFixture(t, "running", nil)
		if _, err := x.ExtractWith(ctx, fixture, nil); err == nil || !strings.Contains(err.Error(), "a witness cannot stand in for an entry with") {
			t.Errorf("witness error %v, want it refused", err)
		}
		rec := check.WithRecorder(check.WithEntry(t.Context(), "running"), &check.Recorder{})
		if _, err := x.ExtractWith(rec, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "errata plugin record cannot record an entry with") {
			t.Errorf("record error %v, want it refused", err)
		}
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times, want none", n)
	}
}

// On a witness, and on a record, an entry with hosts is unknown, whether
// it lists its hosts or takes them from another extractor: its fixture
// would record one reply where it reads one on each host, and asking
// about the hosts another extractor gives would call the provider.
// The planted breaks: unwitnessed not called for hosts; the provider
// asked about the hosts (hostsOf, asked) before unwitnessed runs.
func TestAnEntryWithHostsIsNotWitnessedYet(t *testing.T) {
	n := 0
	listed := called{name: "baremetal", n: &n}
	from := askCounted{listed}
	for _, row := range []struct {
		hosts Hosts
		p     provider.Provider
	}{{Hosts{List: []string{"web1", "web2"}}, listed}, {Hosts{From: "nodes"}, from}} {
		hosts := row.hosts
		x, err := Build(fleetSpec(t, hosts), row.p)
		if err != nil {
			t.Fatal(err)
		}
		values := map[string][]check.Value{"nodes": {{Text: "web1"}}}
		ctx, fixture := onFixture(t, "running", map[string]string{"_live/baremetal/running/unit": "ActiveState=failed\n"})
		if _, err := x.ExtractWith(ctx, fixture, values); err == nil || !strings.Contains(err.Error(), "a witness cannot stand in for an entry with hosts") {
			t.Errorf("%+v: witness error %v, want it refused", hosts, err)
		}
		rec := check.WithRecorder(check.WithEntry(t.Context(), "running"), &check.Recorder{})
		if _, err := x.ExtractWith(rec, t.TempDir(), values); err == nil || !strings.Contains(err.Error(), "errata plugin record cannot record an entry with hosts") {
			t.Errorf("%+v: record error %v, want it refused", hosts, err)
		}
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times, want none", n)
	}
}

// A record hands the recorder each entry's reply under the entry's name:
// a host's files as the provider sent them, none for a reply of no file,
// and a cluster's objects as JSON at their reply paths; a Secret, of any
// group, is refused, since a fixture is committed with its data; an entry
// run without its name, empty or none, is refused, since its reply would
// be filed under no entry. The planted breaks: record not called; the
// Secret's refusal removed, or held to v1; EntryOf taking an empty name;
// record's refusal of a nameless entry removed.
func TestARecordKeepsTheReplyAndRefusesASecret(t *testing.T) {
	n := 0
	rec := &check.Recorder{}
	ctx := check.WithRecorder(check.WithEntry(t.Context(), "running"), rec)
	host := called{name: "baremetal", files: []provider.File{{Path: "etc/x.conf", Data: []byte("options = 1\n")}}, n: &n}
	x, err := Build(hostSpec(t, `{"ini": {"key": "options"}}`), host)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.ExtractWith(ctx, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	empty := called{name: "baremetal", n: &n}
	if x, err = Build(hostSpec(t, `{"exists": {}}`), empty); err != nil {
		t.Fatal(err)
	}
	if _, err := x.ExtractWith(check.WithEntry(ctx, "gone"), t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	kube := called{name: Kubernetes, objs: []provider.Object{deployment("api", "x", 3)}, n: &n}
	sel := spec("spec.replicas", k8s.Object{Kind: "Deployment", Namespace: "prod", Name: "api"})
	if x, err = Build(sel, kube); err != nil {
		t.Fatal(err)
	}
	x.(*extractor).settle = nil
	if _, err := x.ExtractWith(check.WithEntry(ctx, "replicas"), t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rec.Replies() {
		var line strings.Builder
		line.WriteString(r.Provider + "/" + r.Entry + ":")
		for _, f := range r.Files {
			line.WriteString(" " + f.Path + "=" + strings.ReplaceAll(string(f.Data), "\n", "|"))
		}
		got = append(got, line.String())
	}
	want := []string{
		"baremetal/running: etc/x.conf=options = 1|",
		"baremetal/gone:",
		`kubernetes/replicas: apps/v1/Deployment/prod/api.json={|  "apiVersion": "apps/v1",|  "kind": "Deployment",|  "metadata": {|    "name": "api",|    "namespace": "prod"|  },|  "spec": {|    "replicas": 3,|    "template": {|      "spec": {|        "containers": [|          {|            "args": [|              "--port=$(PORT)"|            ],|            "image": "x",|            "name": "api"|          }|        ]|      }|    }|  }|}|`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("recorded:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, group := range []string{"v1", "example.io/v1"} {
		secret := provider.Object{File: group + "/Secret/prod/db.json", APIVersion: group, Kind: "Secret", Namespace: "prod", Name: "db", Doc: map[string]any{"data": map[string]any{"password": "aHVudGVyMg=="}}}
		if x, err = Build(spec("data.password", k8s.Object{APIVersion: group, Kind: "Secret", Namespace: "prod"}), called{name: Kubernetes, objs: []provider.Object{secret}, n: &n}); err != nil {
			t.Fatal(err)
		}
		x.(*extractor).settle = nil
		before := len(rec.Replies())
		if _, err := x.ExtractWith(ctx, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "errata plugin record does not write the Secret prod/db into a fixture") || len(rec.Replies()) != before {
			t.Fatalf("%s: error %v, %d replies recorded; want the Secret refused and nothing recorded", group, err, len(rec.Replies())-before)
		}
	}
	if x, err = Build(hostSpec(t, `{"ini": {"key": "options"}}`), host); err != nil {
		t.Fatal(err)
	}
	before := len(rec.Replies())
	for _, nameless := range []context.Context{check.WithRecorder(t.Context(), rec), check.WithEntry(ctx, "")} {
		if _, err := x.ExtractWith(nameless, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "errata recorded the entry without its name") || len(rec.Replies()) != before {
			t.Fatalf("error %v, %d replies recorded; want the nameless entry refused", err, len(rec.Replies())-before)
		}
	}
}

// A recorded reply holds files: a symlink below the entry's directory is
// refused, and so are files that come to more than the entry's max_bytes,
// as a provider's reply past it is. The planted breaks: the link's refusal
// removed, which read the file it leads to; the budget's refusal removed.
func TestAWitnessHoldsTheRecordedReplyToFilesAndItsBound(t *testing.T) {
	n := 0
	host := called{name: "baremetal", n: &n}
	s := hostSpec(t, `{"text": {"pattern": "(.)"}}`)
	x, err := Build(s, host)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fixture := filepath.Join(root, ".errata", "witness", "w")
	reply := filepath.Join(fixture, "_live", "baremetal", "running")
	if err := os.MkdirAll(reply, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "target"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../target", filepath.Join(reply, "link")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	dir, err := os.OpenRoot(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	ctx, err := core.OnFixture(check.OnWitness(t.Context(), root), fixture, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.ExtractWith(check.WithEntry(ctx, "running"), fixture, nil); err == nil || !strings.Contains(err.Error(), "holds the symlink _live/baremetal/running/link") {
		t.Fatalf("error %v, want the symlink refused", err)
	}
	s.MaxBytes = 4
	_, err = extractOn(t, s, host, map[string]string{"_live/baremetal/running/a": "abcd", "_live/baremetal/running/b": "efgh"})
	if err == nil || !strings.Contains(err.Error(), `the recorded reply of entry "running" comes to more than max_bytes, 4`) {
		t.Fatalf("error %v, want the reply past max_bytes refused", err)
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times on a witness, want none", n)
	}
}
