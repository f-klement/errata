package live

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/provider"
)

// host is a provider that reads a host's files, as the bare metal provider
// will: it replies with files, records the spec and bound it was sent,
// and answers with gap or err instead when they are set.
type host struct {
	files []provider.File
	gap   string
	err   error
	got   *json.RawMessage
	bound *int64
}

func (host) Name() string                        { return "baremetal" }
func (host) Capabilities() provider.Capabilities { return provider.Capabilities{Read: true} }
func (host) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, errors.New("a host renders nothing")
}
func (h host) ReadFiles(_ context.Context, spec json.RawMessage, maxBytes int64) ([]provider.File, string, error) {
	if h.got != nil {
		*h.got, *h.bound = spec, maxBytes
	}
	return h.files, h.gap, h.err
}

// modprobe is the object of the ticket's example, as a config writes it.
const modprobe = `{"host":"nas1","file":"/etc/modprobe.d/x.conf"}`

// readSpec is the extract.Spec a config writes under read, such as
// {"ini": {"key": "options"}}.
func readSpec(t *testing.T, raw string) *extract.Spec {
	t.Helper()
	var s extract.Spec
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// hostSpec is an entry of baremetal that reads modprobe with read.
func hostSpec(t *testing.T, read string) Spec {
	t.Helper()
	return Spec{Provider: "baremetal", Object: json.RawMessage(modprobe), Read: readSpec(t, read)}
}

// A provider's own object goes to its read unchanged, with the entry's
// bound, and each file of the reply is read with the reader read names,
// each value at that file's path and line, marked as no file of the
// repository. Planted breaks: an empty object and no bound sent; every
// file read under the first file's path; Missing not set.
func TestAProvidersOwnObjectIsReadThroughTheNamedReader(t *testing.T) {
	var got json.RawMessage
	var bound int64
	h := host{got: &got, bound: &bound, files: []provider.File{
		{Path: "etc/modprobe.d/x.conf", Data: []byte("# set by hand\noptions = zfs_arc_max=8589934592\n")},
		{Path: "etc/modprobe.d/y.conf", Data: []byte("options = i915 enable_guc=3\n")},
	}}
	s := hostSpec(t, `{"ini": {"key": "options"}}`)
	s.MaxBytes = 4096
	vs, err := run(t, s, h)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != modprobe || bound != 4096 {
		t.Errorf("sent %s within %d, want %s within 4096", got, bound, modprobe)
	}
	want := []check.Value{
		{Text: "zfs_arc_max=8589934592", At: check.Location{File: "etc/modprobe.d/x.conf", Line: 2, Missing: true}},
		{Text: "i915 enable_guc=3", At: check.Location{File: "etc/modprobe.d/y.conf", Line: 1, Missing: true}},
	}
	if len(vs) != len(want) {
		t.Fatalf("values %+v, want %+v", vs, want)
	}
	for i := range want {
		if vs[i].Text != want[i].Text || vs[i].At != want[i].At || vs[i].NotLiteral {
			t.Errorf("value %d: %+v, want %+v", i, vs[i], want[i])
		}
	}
}

// The reader's own refusal of a file's bytes names the reply's path, and a
// path the reader chooses by, as text reads Markdown, is the reply's.
// Planted break: the reader built once, for the probe, and not for each
// file.
func TestAReplyFileIsReadUnderItsOwnPath(t *testing.T) {
	h := host{files: []provider.File{{Path: "etc/motd", Data: []byte("Welcome to *nas1*.\n")}}}
	vs, err := run(t, hostSpec(t, `{"text": {"pattern": "Welcome to (\\S+)"}}`), h)
	if err != nil || len(vs) != 1 || vs[0].Text != "nas1." || vs[0].At.File != "etc/motd" {
		t.Errorf("text: %+v, %v, want nas1. at etc/motd", vs, err)
	}
	h = host{files: []provider.File{{Path: "etc/app.yaml", Data: []byte("a: [\n")}}}
	if _, err := run(t, hostSpec(t, `{"yaml": {"path": "a"}}`), h); err == nil || !strings.Contains(err.Error(), "live: etc/app.yaml") {
		t.Errorf("a file the reader refuses: %v", err)
	}
}

// The files of a reply share one budget, as a file set's do: two files
// whose aliases each add more than half of what one file may add read
// alone, and together are refused at the second. Planted break: a fresh
// budget for each file, which read both.
func TestTheFilesOfAReplyShareTheReadersBudget(t *testing.T) {
	items := strings.Repeat("0, ", core.MaxExpanded/1000-2) + "0"
	aliases := strings.Repeat("*a, ", core.MaxExpanded/1000*6/10-1) + "*a"
	data := []byte("a: &a [" + items + "]\nb: [" + aliases + "]\ns: x\n")
	s := hostSpec(t, `{"yaml": {"path": "s"}}`)
	one := host{files: []provider.File{{Path: "etc/a.yaml", Data: data}}}
	if vs, err := run(t, s, one); err != nil || len(vs) != 1 {
		t.Fatalf("one file: %+v, %v", vs, err)
	}
	two := host{files: []provider.File{{Path: "etc/a.yaml", Data: data}, {Path: "etc/b.yaml", Data: data}}}
	_, err := run(t, s, two)
	if err == nil || !strings.Contains(err.Error(), "etc/b.yaml") || !strings.Contains(err.Error(), "aliases and merge keys expand to more than") {
		t.Errorf("two files: %v, want the second refused on the aliases", err)
	}
}

// Each file of a reply is read within the entry's max_bytes, the bound
// the reader is built with, which bounds how many nodes a YAML file may
// hold as a repository file's max_bytes does. Planted break: the reader
// built with the default bound, which read the file.
func TestAReplyFileIsReadWithinTheEntrysBound(t *testing.T) {
	s := hostSpec(t, `{"yaml": {"path": "s[0]"}}`)
	s.MaxBytes = 30
	h := host{files: []provider.File{{Path: "etc/app.yaml", Data: []byte("s: [1, 2, 3, 4, 5, 6, 7]\n")}}}
	if _, err := run(t, s, h); err == nil || !strings.Contains(err.Error(), "live: etc/app.yaml: the file can hold up to") || !strings.Contains(err.Error(), "of max_bytes") {
		t.Errorf("a file over the bound: %v, want the reader's refusal on max_bytes", err)
	}
	s.MaxBytes = 0
	if vs, err := run(t, s, h); err != nil || len(vs) != 1 || vs[0].Text != "1" {
		t.Errorf("within the default bound: %+v, %v, want 1", vs, err)
	}
}

// Describe gives the reader's shape and literal mark (yaml may mark a
// value not literal, text never does), and the live label,
// scope, provider and bound. Planted break: the kubernetes description
// for every provider, which marks every value not literal.
func TestDescribeOfAProvidersOwnObjectIsItsReaders(t *testing.T) {
	s := hostSpec(t, `{"yaml": {"path": "a", "fields": {"b": "b", "c": "c"}, "as": "record"}}`)
	s.MaxBytes = 7
	d := Describe(s)
	if d.Label != Key || !d.NotLiteral || d.Shape != check.ShapeRecord || strings.Join(d.Fields, ",") != "b,c" || d.Scope != check.ScopeLive || d.Provider != "baremetal" || d.MaxBytes != 7 {
		t.Errorf("Describe of yaml %+v", d)
	}
	if d := Describe(hostSpec(t, `{"text": {"pattern": "(x)"}}`)); d.NotLiteral || d.Shape != check.ShapeFlat {
		t.Errorf("Describe of text %+v, want flat and literal, as text's", d)
	}
}

// A gap skips the rule, an error and a reply of no file make it unknown,
// and a provider that does not read files, or is not installed, says so.
// Planted breaks: the gap returned as a plain error; an empty reply
// returning no value, which allow_empty would excuse.
func TestAHostReadThatFails(t *testing.T) {
	s := hostSpec(t, `{"text": {"pattern": "(x)"}}`)
	_, err := run(t, s, host{gap: "no route to nas1"})
	var u *check.Unreached
	if !errors.As(err, &u) || u.Gap != "no route to nas1" {
		t.Errorf("gap: %v, want Unreached", err)
	}
	if _, err := run(t, s, host{err: errors.New("permission denied")}); err == nil || errors.As(err, &u) || !strings.Contains(err.Error(), "live: baremetal could not read "+modprobe+": permission denied") {
		t.Errorf("error: %v", err)
	}
	if _, err := run(t, s, host{}); err == nil || !strings.Contains(err.Error(), "replied with no file for "+modprobe) || !strings.Contains(err.Error(), "allow_empty does not apply") {
		t.Errorf("no file: %v", err)
	}
	if _, err := run(t, s, fake{}); err == nil || !strings.Contains(err.Error(), "provider fake does not read") {
		t.Errorf("a provider of objects alone: %v", err)
	}
	if _, err := run(t, s, missing{}); err == nil || !strings.Contains(err.Error(), "errata-ext-fake is not installed") {
		t.Errorf("not installed: %v", err)
	}
}

// exists under read says whether the provider found what its object
// names: true at the path of each file of the reply, and false for a
// reply of no file, at the provider and the object, since no reply path
// names what is not there (ADR 0006). Each is marked as no file of the
// repository, and the entry describes exists' flat, literal values. A gap
// still skips the rule and an error still makes it unknown. Planted
// breaks: exists not let through newReplyReader, which refused it as
// before; no file read as true; the exists case after the no file case,
// which made it unknown.
func TestExistsUnderReadIsWhetherTheReplyHoldsAFile(t *testing.T) {
	s := hostSpec(t, `{"exists": {}}`)
	vs, err := run(t, s, host{files: []provider.File{{Path: "etc/modprobe.d/x.conf", Data: []byte("options zfs\n")}}})
	if err != nil || len(vs) != 1 || vs[0] != (check.Value{Text: "true", At: check.Location{File: "etc/modprobe.d/x.conf", Missing: true}}) {
		t.Errorf("a file there: %+v, %v, want true at its path", vs, err)
	}
	vs, err = run(t, s, host{})
	if err != nil || len(vs) != 1 || vs[0] != (check.Value{Text: "false", At: check.Location{File: "baremetal " + modprobe, Missing: true}}) {
		t.Errorf("no file there: %+v, %v, want false at the object", vs, err)
	}
	var u *check.Unreached
	if _, err := run(t, s, host{gap: "no route to nas1"}); !errors.As(err, &u) {
		t.Errorf("gap: %v, want Unreached", err)
	}
	if _, err := run(t, s, host{err: errors.New("not a regular file")}); err == nil || errors.As(err, &u) {
		t.Errorf("error: %v, want an error", err)
	}
	if d := Describe(s); d.NotLiteral || d.Shape != check.ShapeFlat || d.Provider != "baremetal" {
		t.Errorf("Describe of exists %+v, want flat and literal", d)
	}
}

// Build refuses, naming the form to write: the selectors of a kubernetes
// object under another provider, an object that names nothing, no read,
// a read that names its own place or reads no one file, such as size,
// and read under kubernetes. Planted breaks: kubernetesKeys leaving out pinned; the
// place keys not checked; the FileReader assertion dropped; read under
// kubernetes not checked.
func TestBuildRefusesTheWrongFormOfLive(t *testing.T) {
	form := "for provider baremetal write object, a mapping of the provider's own keys that names what it reads, and read, the reader of the files it replies with, such as read: {ini: {key: options}}"
	text := readSpec(t, `{"text": {"pattern": "(x)"}}`)
	for _, c := range []struct {
		name string
		s    Spec
		want string
	}{
		{"path", Spec{Provider: "baremetal", Object: json.RawMessage(modprobe), Read: text, Path: "a"}, "live: only a kubernetes object takes path; " + form},
		{"selectors", Spec{Provider: "baremetal", Object: json.RawMessage(modprobe), Container: "a", Port: "p", Volume: "v", Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "live: only a kubernetes object takes container, port, volume, pinned; "},
		{"orphans", Spec{Provider: "baremetal", Object: json.RawMessage(modprobe), Read: text, Orphans: &Orphans{Application: "argocd/shop"}}, "live: only a kubernetes object takes orphans; " + form},
		{"no object", Spec{Provider: "baremetal", Read: text}, "live: object names nothing to read; " + form},
		{"empty object", Spec{Provider: "baremetal", Object: json.RawMessage(`{}`), Read: text}, "object names nothing to read"},
		{"object not a mapping", Spec{Provider: "baremetal", Object: json.RawMessage(`"nas1"`), Read: text}, "object names nothing to read"},
		{"no read", Spec{Provider: "baremetal", Object: json.RawMessage(modprobe)}, "live: read names no reader; " + form},
		{"no reader", Spec{Provider: "baremetal", Object: json.RawMessage(modprobe), Read: &extract.Spec{}}, "live: read sets exactly one reader"},
		{"file", hostSpec(t, `{"ini": {"file": "x.conf", "key": "options"}}`), "live: read.ini.file: the reader reads each file of the reply, under the reply's path and within the entry's max_bytes; leave out file"},
		{"files", hostSpec(t, `{"yaml": {"files": ["*.yaml"], "path": "a"}}`), "read.yaml.files"},
		{"max_bytes", hostSpec(t, `{"text": {"pattern": "(x)", "max_bytes": 9}}`), "read.text.max_bytes"},
		{"size", hostSpec(t, `{"size": {}}`), "live: read: size does not read one file from the bytes it is handed"},
		{"exists with its file", hostSpec(t, `{"exists": {"file": "x"}}`), "live: read.exists.file: "},
		{"etc", hostSpec(t, `{"etc": {"dialect": "modprobe", "key": "options"}}`), "live: read: etc does not read one file from the bytes it is handed"},
		{"the reader's own refusal", hostSpec(t, `{"text": {"pattern": "("}}`), "live: read: text"},
		{"read under kubernetes", Spec{Provider: Kubernetes, Object: json.RawMessage(`{"kind":"Pod"}`), Read: text}, "live: read reads the files a provider other than kubernetes replies with"},
	} {
		if _, err := Build(c.s, host{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// A kubernetes object takes the four selector keys as written, each a
// string or null, and refuses another key, another case and another
// type, naming the form. Planted breaks: the key's case not checked; a
// number read as no string, which leaves the key out.
func TestAKubernetesObjectIsItsSelector(t *testing.T) {
	for _, c := range []struct{ object, want string }{
		{`{"host":"nas1","file":"x"}`, "live: object.file: kubernetes selects objects by kind, apiVersion, namespace and name, as for k8s; a mapping of a provider's own keys, read with read, is the object of a provider other than kubernetes"},
		{`{"Kind":"Pod"}`, `live: object: key "Kind" must be spelled "kind"`},
		{`{"kind":"Pod","name":7}`, "live: object.name is 7, not a string; write it quoted"},
		{`{"kind":"Pod","name":true}`, "live: object.name is true, not a string"},
		{`["Pod"]`, "live: object is a mapping of kind, apiVersion, namespace and name, as for k8s"},
	} {
		if _, err := Build(Spec{Provider: Kubernetes, Object: json.RawMessage(c.object), Path: "a"}, fake{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.object, err, c.want)
		}
	}
	var q provider.Query
	p := fake{objs: []provider.Object{deployment("api", "api:2", 3)}, got: &q}
	vs, err := run(t, Spec{Provider: Kubernetes, Object: json.RawMessage(`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"prod","name":null}`), Path: "spec.replicas"}, p)
	if err != nil || len(vs) != 1 || vs[0].Text != "3" {
		t.Fatalf("values %+v, %v", vs, err)
	}
	if q != (provider.Query{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "prod", MaxBytes: check.DefaultMaxBytes}) {
		t.Errorf("query %+v, want the name null left out", q)
	}
}

// checkedHost is host as a provider that was asked at load whether it
// reads an object (provider.SpecChecker): it says refused and failed of
// every object, and records the object and reader it was asked after.
type checkedHost struct {
	host
	refused, failed error
	asked           *[]string
}

func (h checkedHost) Checked(object json.RawMessage, reader string) (error, error) {
	*h.asked = append(*h.asked, reader+" "+string(object))
	return h.refused, h.failed
}

// Build asks a provider that checks specs what it said of the entry's
// object under its reader: a refusal is the entry's config error, a
// failure makes it unknown when it runs, before any read, and an object
// it takes reads as before. OwnReader names the reader of an entry of a
// provider's own object, and no reader for any other form. Planted
// breaks: Checked asked with read's spec in place of its key; failed
// ignored; the refusal dropped; OwnReader taking kubernetes.
func TestBuildAsksTheProviderWhatItSaidOfTheObject(t *testing.T) {
	var asked []string
	s := hostSpec(t, `{"exists": {}}`)
	refused := checkedHost{host: host{}, refused: errors.New("plugin errata-ext-baremetal refuses the object"), asked: &asked}
	if _, err := Build(s, refused); err == nil || err.Error() != "live: plugin errata-ext-baremetal refuses the object" {
		t.Errorf("a refused object: %v", err)
	}
	if len(asked) != 1 || asked[0] != "exists "+modprobe {
		t.Errorf("asked %q, want exists and the object", asked)
	}
	var got json.RawMessage
	var bound int64
	failed := checkedHost{host: host{got: &got, bound: &bound}, failed: errors.New("plugin errata-ext-baremetal replied to spec with a reply errata refuses"), asked: &asked}
	if _, err := run(t, s, failed); err == nil || err.Error() != "live: plugin errata-ext-baremetal replied to spec with a reply errata refuses" || got != nil {
		t.Errorf("a failed check: %v, and the read was sent %s", err, got)
	}
	took := checkedHost{host: host{files: []provider.File{{Path: "etc/modprobe.d/x.conf"}}}, asked: &asked}
	if vs, err := run(t, s, took); err != nil || len(vs) != 1 || vs[0].Text != "true" {
		t.Errorf("an object taken: %v, %v", vs, err)
	}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{s, "exists"},
		{hostSpec(t, `{"ini": {"key": "options"}}`), "ini"},
		{Spec{Provider: Kubernetes, Object: json.RawMessage(`{"kind":"Pod"}`), Read: readSpec(t, `{"exists": {}}`)}, ""},
		{Spec{Provider: "", Object: json.RawMessage(modprobe), Read: readSpec(t, `{"exists": {}}`)}, ""},
		{Spec{Provider: "baremetal", Object: json.RawMessage(modprobe)}, ""},
		{Spec{Provider: "baremetal", Object: json.RawMessage(`{}`), Read: readSpec(t, `{"exists": {}}`)}, ""},
		{Spec{Provider: "baremetal", Object: json.RawMessage(modprobe), Read: readSpec(t, `{"exists": {}}`), Path: "a"}, ""},
		{hostSpec(t, `{"size": {}}`), ""},
	} {
		if got, ok := OwnReader(c.s); got != c.want || ok != (c.want != "") {
			t.Errorf("OwnReader(%+v) = %q, %v; want %q", c.s, got, ok, c.want)
		}
	}
}
