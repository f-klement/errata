package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// show is the path of a fleet's reply, as fleet sends it.
const show = "systemctl/bouncer.service/show"

// fleetOnWitness builds an entry with hosts with p and extracts it as the
// entry running, on the witness whose fixture holds files, with nodes the
// values of the extractor hosts: {from: nodes} reads.
func fleetOnWitness(t *testing.T, hosts Hosts, p provider.Provider, nodes []string, files map[string]string) ([]check.Value, error) {
	t.Helper()
	x, err := Build(fleetSpec(t, hosts), p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, fixture := onFixture(t, "running", files)
	values := map[string][]check.Value{}
	for _, n := range nodes {
		values["nodes"] = append(values["nodes"], check.Value{Text: n})
	}
	return x.ExtractWith(ctx, fixture, values)
}

// hostTexts are the texts of vs, each with its host and place.
func hostTexts(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Text+" at "+v.At.String()+" on "+v.Host)
	}
	return strings.Join(out, ", ")
}

// On a witness an entry with hosts reads each host's reply below the
// host's own directory, _live/<provider>/<entry>/<host>/, and each value
// carries its host, whether the entry lists its hosts or takes them from
// another extractor; the provider is never asked, not to read and not
// about the hosts. A reply at the entry's directory itself, as an entry of
// one host records it, is no host's. The planted breaks: the host left out
// of the read's context (withHost), which read the entry's directory for
// every host; replyAt ignoring the host; asked called on a witness.
func TestAWitnessReadsEachHostsRecordedReply(t *testing.T) {
	n := 0
	listed := called{name: "baremetal", n: &n}
	files := map[string]string{
		"_live/baremetal/running/web1/" + show: "ActiveState=active\n",
		"_live/baremetal/running/web2/" + show: "ActiveState=failed\n",
		"_live/baremetal/running/web3/" + show: "ActiveState=reloading\n",
		"_live/baremetal/running/" + show:      "ActiveState=flat\n",
	}
	web := []string{"web1", "web2", "web3"}
	want := "active at " + show + ":1 on web1, failed at " + show + ":1 on web2, reloading at " + show + ":1 on web3"
	for _, row := range []struct {
		hosts Hosts
		p     provider.Provider
	}{{Hosts{List: web}, listed}, {Hosts{From: "nodes"}, askCounted{listed}}} {
		vs, err := fleetOnWitness(t, row.hosts, row.p, web, files)
		if err != nil || hostTexts(vs) != want {
			t.Errorf("%+v: values %s, %v; want %s", row.hosts, hostTexts(vs), err, want)
		}
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times on a witness, want none", n)
	}
}

// On a witness a host whose reply the fixture does not record, neither
// its directory nor its .none, is unknown, named with the directory its
// reply goes in, and the other hosts' values are shown; it is never read
// as a reply of no file. A host's .none is its reply of no file, which
// exists reads as false for that host alone. A fixture that records the
// entry's reply as an entry of one host does records no host's. The
// planted breaks: a missing reply read as a reply of no file; the host's
// .none looked for beside the entry's directory; the host level dropped,
// which read the entry's one directory as every host's.
func TestAWitnessOfAHostWithNoRecordedReplyIsUnknown(t *testing.T) {
	n := 0
	p := called{name: "baremetal", n: &n}
	web := []string{"web1", "web2"}
	vs, err := fleetOnWitness(t, Hosts{List: web}, p, nil, map[string]string{"_live/baremetal/running/web1/" + show: "ActiveState=active\n"})
	var in *check.Incomplete
	if !errors.As(err, &in) || hostTexts(in.Values) != "active at "+show+":1 on web1" || !strings.Contains(in.Why, `host "web2": `) || !strings.Contains(in.Why, `the witness records no reply of entry "running" on host "web2": commit the files baremetal would reply with below _live/baremetal/running/web2/, or an empty _live/baremetal/running/web2.none`) {
		t.Fatalf("values %s, error %v; want web2 unknown, named with its directory, and web1 shown", hostTexts(vs), err)
	}
	if _, err := fleetOnWitness(t, Hosts{List: web}, p, nil, map[string]string{"_live/baremetal/running/" + show: "ActiveState=active\n"}); err == nil || !strings.Contains(err.Error(), `no reply of entry "running" on host "web1"`) || !strings.Contains(err.Error(), `no reply of entry "running" on host "web2"`) {
		t.Fatalf("error %v; want a reply recorded at the entry's directory read as no host's", err)
	}
	s := fleetSpec(t, Hosts{List: web})
	s.Read = readSpec(t, `{"exists": {}}`)
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, fixture := onFixture(t, "running", map[string]string{"_live/baremetal/running/web1/" + show: "x\n", "_live/baremetal/running/web2.none": ""})
	vs, err = x.ExtractWith(ctx, fixture, nil)
	if err != nil || placedTexts(vs) != "true at "+show+`, false at baremetal {"host":"web2","unit":"bouncer.service","properties":["ActiveState"]}` || vs[1].Host != "web2" {
		t.Fatalf("values %s, %v; want web1 true and web2's .none false", hostTexts(vs), err)
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times on a witness, want none", n)
	}
}

// A host's directory in a fixture is the host escaped (check.HostDir), so
// a host with a separator, a glob character or a port reads its own reply
// and no other's: "*" does not read web1's as a glob would, and "../web1"
// does not climb to it. A host that would name no directory of its own,
// or two that differ in case alone, make the entry unknown on a witness
// and on a record, before any read and with no provider asked. The
// planted breaks: the host written unescaped; check.HostDirs not called,
// which read ".." as the provider's whole directory.
func TestAHostsDirectoryInAFixtureIsItsOwn(t *testing.T) {
	n := 0
	p := called{name: "baremetal", n: &n}
	odd := "ssh://admin@web1:2222"
	vs, err := fleetOnWitness(t, Hosts{From: "nodes"}, askCounted{p}, []string{odd}, map[string]string{
		"_live/baremetal/running/ssh%3A%2F%2Fadmin@web1%3A2222/" + show: "ActiveState=active\n",
	})
	if err != nil || hostTexts(vs) != "active at "+show+":1 on "+odd {
		t.Fatalf("values %s, %v; want the escaped host's reply", hostTexts(vs), err)
	}
	web1 := map[string]string{"_live/baremetal/running/web1/" + show: "ActiveState=active\n"}
	for _, host := range []string{"*", "../web1", "web?"} {
		if vs, err := fleetOnWitness(t, Hosts{From: "nodes"}, askCounted{p}, []string{host}, web1); err == nil || len(vs) > 0 {
			t.Errorf("host %q: values %s, %v; want no reply of web1 read as its", host, hostTexts(vs), err)
		}
	}
	for host, why := range map[string]string{
		"":          "the host is empty",
		".":         `the host "." would name its entry's own directory`,
		"..":        `the host ".." would name its entry's own directory`,
		"web1.none": `the host "web1.none" ends with .none`,
	} {
		if _, err := fleetOnWitness(t, Hosts{From: "nodes"}, askCounted{p}, []string{"web1", host}, web1); err == nil || !strings.Contains(err.Error(), "a fixture records each host's reply in a directory of its own, and "+why) {
			t.Errorf("host %q: error %v; want %q", host, err, why)
		}
	}
	x, err := Build(fleetSpec(t, Hosts{List: []string{"web1", "WEB1"}}), p)
	if err != nil {
		t.Fatal(err)
	}
	const folded = `the hosts "web1" and "WEB1" differ in case alone`
	ctx, fixture := onFixture(t, "running", web1)
	if _, err := x.ExtractWith(ctx, fixture, nil); err == nil || !strings.Contains(err.Error(), folded) {
		t.Errorf("witness error %v; want %q", err, folded)
	}
	rec := check.WithRecorder(check.WithEntry(t.Context(), "running"), &check.Recorder{})
	if _, err := x.ExtractWith(rec, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), folded) {
		t.Errorf("record error %v; want %q", err, folded)
	}
	if n != 0 {
		t.Fatalf("the provider was asked %d times, want none", n)
	}
}

// A record of an entry with hosts hands the recorder each host's reply
// under the entry's name and the host, a reply of no file as none, so
// record writes each in the host's own directory. The planted break: the
// host left out of the record.
func TestARecordKeepsEachHostsReply(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active"})
	rec := &check.Recorder{}
	s := fleetSpec(t, Hosts{List: []string{"web1", "web2"}})
	s.Read = readSpec(t, `{"exists": {}}`)
	x, err := Build(s, f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.ExtractWith(check.WithRecorder(check.WithEntry(t.Context(), "running"), rec), t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rec.Replies() {
		var line strings.Builder
		fmt.Fprintf(&line, "%s/%s@%s %v:", r.Provider, r.Entry, r.Host, r.OnHost)
		for _, file := range r.Files {
			line.WriteString(" " + file.Path + "=" + strings.TrimSpace(string(file.Data)))
		}
		got = append(got, line.String())
	}
	slices.Sort(got)
	want := "baremetal/running@web1 true: " + show + "=ActiveState=active\nbaremetal/running@web2 true:"
	if strings.Join(got, "\n") != want {
		t.Fatalf("recorded:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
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
