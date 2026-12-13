package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ownRead is a read of provider's own object through reader.
func ownRead(provider, reader, object string) OwnRead {
	return OwnRead{Provider: provider, Reader: reader, Object: json.RawMessage(object)}
}

// A plugin of protocol 4 gets one spec request at load for all its
// entries, each reader and object once, and its verdict on each is kept
// with the entry; a plugin of protocol 2 gets none and refuses every
// entry, since only protocol 4 reads a provider's own object, and a
// plugin errata cannot run gets none, and its read says why. Planted
// breaks: each entry sent in a request of its own; the same entry sent
// twice; the reader left out of the key; a protocol 2 plugin asked; a
// protocol 2 plugin's entry taken unasked.
func TestASpecRequestCarriesEachEntryOnceWithItsReader(t *testing.T) {
	root := newRepo(t, nil, "metal4", "baremetal", "broken")
	logs := t.TempDir()
	log, old := filepath.Join(logs, "metal4"), filepath.Join(logs, "baremetal")
	host := `{"host":"nas1","file":"/etc/x","log":` + quoteJSON(log) + `}`
	set := openSet(t, root)
	set.CheckSpecs(t.Context(), []OwnRead{
		ownRead("metal4", "exists", host),
		ownRead("baremetal", "ini", `{"host":"nas1","file":"/etc/x","log":`+quoteJSON(old)+`}`),
		ownRead("metal4", "ini", host),
		ownRead("metal4", "exists", host),
		ownRead("broken", "ini", `{"host":"nas1"}`),
	})
	data, err := os.ReadFile(log)
	if err != nil || string(data) != "exists ini \n" {
		t.Errorf("the requests metal4 got: %q, %v; want one carrying exists and ini", data, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a plugin of protocol 2 got a spec request: %v", err)
	}
	oldObj := `{"host":"nas1","file":"/etc/x","log":` + quoteJSON(old) + `}`
	for name, want := range map[string]string{
		"metal4":    "",
		"broken":    "",
		"baremetal": "plugin errata-ext-baremetal 0.1.0 speaks protocol 2, and a live entry reads a provider's own object only through protocol 4, whose spec request asks the provider whether it reads it; install a release that speaks 4",
	} {
		v := set.Providers(t.Context(), []string{name})[0].(*Provider)
		obj := host
		if name != "metal4" {
			obj = oldObj
		}
		refused, failed := v.Checked(json.RawMessage(obj), "ini")
		if got := fmt.Sprint(refused); failed != nil || (want == "") != (refused == nil) || (refused != nil && got != want) {
			t.Errorf("%s: Checked = %v, %v; want the refusal %q", name, refused, failed, want)
		}
	}
	metal := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
	if _, failed := metal.Checked(json.RawMessage(host), "text"); failed == nil || !strings.Contains(failed.Error(), "plugin errata-ext-metal4 0.1.0 was not asked at load whether it reads the object "+host+" under read: text") {
		t.Errorf("a reader no request carried: %v", failed)
	}
}

// A spec request runs without the variables the plugin's env names, which
// only read and predict get, so it carries none of a read's credentials:
// argo names FAKE_KUBE and its lock records it, and the fake writes the
// variable into its log when it has it. Planted break: the spec request
// given the read's variables.
func TestASpecRequestGetsNoVariableTheReadGets(t *testing.T) {
	t.Setenv("FAKE_KUBE", "/abs/kubeconfig")
	log := filepath.Join(t.TempDir(), "argo")
	set := openSet(t, newRepo(t, nil, "argo"))
	set.CheckSpecs(t.Context(), []OwnRead{ownRead("argo", "ini", `{"log":`+quoteJSON(log)+`}`)})
	if data, err := os.ReadFile(log); err != nil || string(data) != "ini \n" {
		t.Errorf("the spec request argo got: %q, %v; want one carrying ini and no FAKE_KUBE", data, err)
	}
}

// quoteJSON is s as a JSON string.
func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// The plugin's refusal of an entry is the entry's, naming the plugin, the
// object, the reader and the plugin's words quoted; the other entries of
// the request stand. Planted breaks: a refusal read as a failure; the
// refusal applied to every entry.
func TestASpecTheReplyRefusesIsTheEntrysRefusal(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal4"))
	bad, good := `{"host":"nas1","refuse":"no\nsuch key"}`, `{"host":"nas1","file":"/etc/x"}`
	set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal4", "ini", bad), ownRead("metal4", "ini", good)})
	v := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
	refused, failed := v.Checked(json.RawMessage(bad), "ini")
	if failed != nil || refused == nil || refused.Error() != `plugin errata-ext-metal4 0.1.0 refuses the object `+bad+` under read: ini: "no\nsuch key under ini"` {
		t.Errorf("the refused entry: %v, %v", refused, failed)
	}
	if refused, failed := v.Checked(json.RawMessage(good), "ini"); refused != nil || failed != nil {
		t.Errorf("the entry beside it: %v, %v", refused, failed)
	}
	if _, _, err := v.ReadFiles(t.Context(), json.RawMessage(bad), 1000); err == nil || !strings.Contains(err.Error(), "took no spec request for the object") {
		t.Errorf("a read of the refused object: %v", err)
	}
}

// A reply that breaks the protocol fails every entry of its request,
// which then reads nothing and declares no root path: an empty reply, a
// result missing, one that says nothing or says both, root null, not a
// list or a path errata could not record, and a plugin that fails. None
// of them is read as an entry taken with no root path. Planted breaks:
// readSpecs skipping the count; SpecResult taking a result of no member;
// rootPath dropped; a failure kept as no verdict.
func TestASpecReplyThatBreaksTheProtocolFailsClosed(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal4"))
	for reply, want := range map[string]string{
		"none":                                          "the message is empty",
		"fail":                                          "exit status 2",
		`{}`:                                            `the member "specs" is missing`,
		`{"specs":[]}`:                                  "it holds 0 results for 1 entries",
		`{"specs":[{"root":[]},{"root":[]}]}`:           "it holds 2 results for 1 entries",
		`{"specs":[{}]}`:                                "a spec result holds exactly one of root and error",
		`{"specs":[{"root":[],"error":"x"}]}`:           "a spec result holds exactly one of root and error",
		`{"specs":[{"root":null}]}`:                     "null",
		`{"specs":[{"root":"/etc/x"}]}`:                 "cannot unmarshal string",
		`{"specs":[{"root":[""]}]}`:                     `the path "" is not absolute`,
		`{"specs":[{"root":["etc/x"]}]}`:                `the path "etc/x" is not absolute`,
		`{"specs":[{"root":["/etc/x/"]}]}`:              "written clean",
		`{"specs":[{"root":["/"]}]}`:                    "written clean",
		`{"specs":[{"root":["/etc/a b"]}]}`:             "holds a space or a control character",
		`{"specs":[{"root":["/etc/a\u0007"]}]}`:         "holds a space or a control character",
		`{"specs":[{"root":["/root/x,/bin/sh"]}]}`:      "which sudoers reads as syntax",
		`{"specs":[{"root":["/etc/a\u00a0b"]}]}`:        "holds a space or a control character",
		`{"specs":[{"root":["nft -j a,b"]}]}`:           `the command "nft -j a,b" holds an argument "a,b"`,
		`{"specs":[{"root":[],"ok":true}]}`:             `unknown field "ok"`,
		`{"specs":[{"Root":[]}]}`:                       `the member "Root" must be written "root"`,
		`{"specs":[{"root":[]}]} {"specs":[]}`:          "more than one JSON value",
		`{"specs":[{"root":[]}],"specs":[{"root":[]}]}`: `the member "specs" is written twice`,
	} {
		obj := `{"host":"nas1","file":"/etc/x","spec":` + quoteJSON(reply) + `}`
		set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal4", "ini", obj)})
		v := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
		refused, failed := v.Checked(json.RawMessage(obj), "ini")
		if refused != nil || failed == nil || !strings.Contains(failed.Error(), want) {
			t.Errorf("%s: Checked = %v, %v; want a failure naming %q", reply, refused, failed, want)
		}
		if _, _, err := v.ReadFiles(t.Context(), json.RawMessage(obj), 1000); err == nil || !strings.Contains(err.Error(), "took no spec request") {
			t.Errorf("%s: a read after it: %v", reply, err)
		}
	}
	if paths, err := set.RootPaths(); err == nil || !strings.Contains(err.Error(), "plugin errata-ext-metal4 0.1.0 cannot say which paths its reads read as root") {
		t.Errorf("RootPaths after a failed request: %v, %v", paths, err)
	}
}

// RootPaths are the paths each plugin declared, sorted and each once, for
// the entries it took; a plugin that declared none has no key. A plugin
// the lock does not pin, that errata cannot run or that speaks protocol 2,
// and a nil set, are errors, never a plugin that reads nothing as root.
// Planted breaks: cannotDeclare left out; the paths not sorted or not
// made unique; a refused entry's paths counted; a protocol 2 plugin left
// out; a nil set read as empty.
func TestRootPathsAreWhatEachPluginDeclared(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal4"))
	set.CheckSpecs(t.Context(), []OwnRead{
		ownRead("metal4", "ini", `{"host":"a","root":["/etc/shadow"]}`),
		ownRead("metal4", "text", `{"host":"b","root":["/etc/sudoers","/etc/gshadow","/etc/shadow"]}`),
		ownRead("metal4", "text", `{"host":"c","root":["/root/x"],"refuse":"no"}`),
		ownRead("metal4", "exists", `{"host":"d"}`),
	})
	paths, err := set.RootPaths()
	if want := map[string][]string{"metal4": {"/etc/gshadow", "/etc/shadow", "/etc/sudoers"}}; err != nil || !reflect.DeepEqual(paths, want) {
		t.Errorf("RootPaths = %v, %v; want %v", paths, err, want)
	}
	v := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
	if got, err := v.p.declared(json.RawMessage(`{"host":"b","root":["/etc/sudoers","/etc/gshadow","/etc/shadow"]}`)); err != nil || !reflect.DeepEqual(got, []string{"/etc/gshadow", "/etc/shadow", "/etc/sudoers"}) {
		t.Errorf("declared = %v, %v", got, err)
	}
	if got, err := v.p.declared(json.RawMessage(`{"host":"d"}`)); err != nil || len(got) != 0 {
		t.Errorf("declared of an object with no root path = %v, %v", got, err)
	}

	set = openSet(t, newRepo(t, nil, "metal4", "broken", "baremetal"))
	set.CheckSpecs(t.Context(), []OwnRead{
		ownRead("nope", "ini", `{"host":"a"}`),
		ownRead("broken", "ini", `{"host":"a"}`),
		ownRead("baremetal", "ini", `{"host":"a","root":["/etc/passwd"]}`),
	})
	_, err = set.RootPaths()
	for _, want := range []string{
		"plugin errata-ext-broken cannot say",
		"plugin errata-ext-nope cannot say which paths its reads read as root: errata-ext-nope is not installed",
		"plugin errata-ext-baremetal cannot say which paths its reads read as root: plugin errata-ext-baremetal 0.1.0 speaks protocol 2",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("RootPaths of plugins errata cannot ask: %v, want %q", err, want)
		}
	}
	var none *Set
	if paths, err := none.RootPaths(); err == nil || paths != nil {
		t.Errorf("a nil set: %v, %v; want an error", paths, err)
	}
}

// A plugin of protocol 4 reads only an object a spec request took; one of
// protocol 2 reads none, since it was never asked. Planted breaks:
// ReadFiles not asking declared; declared taking any object; ReadFiles
// not asking oldProtocol; oldProtocol taking protocol 3.
func TestAReadOfProtocol4NeedsTheSpecChecked(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal4", "baremetal"))
	took := `{"host":"nas1","file":"/etc/x"}`
	set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal4", "ini", took)})
	ps := set.Providers(t.Context(), []string{"metal4", "baremetal"})
	metal, old := ps[0].(*Provider), ps[1].(*Provider)
	if files, gap, err := metal.ReadFiles(t.Context(), json.RawMessage(took), 1000); err != nil || gap != "" || len(files) != 1 || files[0].Path != "etc/x" {
		t.Errorf("a checked object: %v, %q, %v", files, gap, err)
	}
	other := `{"host":"nas1","file":"/etc/y"}`
	if _, _, err := metal.ReadFiles(t.Context(), json.RawMessage(other), 1000); err == nil || err.Error() != "plugin errata-ext-metal4 0.1.0 took no spec request for the object "+other+" at load, so errata does not read it" {
		t.Errorf("an object never checked: %v", err)
	}
	if files, _, err := old.ReadFiles(t.Context(), json.RawMessage(other), 1000); err == nil || files != nil || !strings.Contains(err.Error(), "plugin errata-ext-baremetal 0.1.0 speaks protocol 2, and a live entry reads a provider's own object only through protocol 4") {
		t.Errorf("a read of protocol 2: %v, %v; want it refused", files, err)
	}
	three := openSet(t, newRepo(t, nil, "metal3")).Providers(t.Context(), []string{"metal3"})[0].(*Provider)
	if files, _, err := three.ReadFiles(t.Context(), json.RawMessage(other), 1000); err == nil || files != nil || !strings.Contains(err.Error(), "plugin errata-ext-metal3 0.1.0 speaks protocol 3, and a live entry reads a provider's own object only through protocol 4") {
		t.Errorf("a read of protocol 3: %v, %v; want it refused", files, err)
	}
}

// Ask, while a rule runs, sends one spec request with the objects no
// request asked about before, each once, and keeps each result: an object
// it took then reads as one the load took, and one it refused is refused
// with the plugin's words. A plugin of protocol 2 refuses every object,
// as Checked does. Planted breaks: the results not kept, so the read was
// refused; an object asked about twice; the refusal dropped.
func TestAskChecksObjectsWhileARuleRuns(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal4", "baremetal"))
	log := filepath.Join(t.TempDir(), "metal4")
	a := `{"host":"web1","file":"/etc/x","log":` + quoteJSON(log) + `}`
	b := `{"host":"-x","refuse":"starts with -","log":` + quoteJSON(log) + `}`
	v := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
	refused, failed := v.Ask(t.Context(), []json.RawMessage{json.RawMessage(a), json.RawMessage(b), json.RawMessage(a)}, "ini")
	if failed != nil || len(refused) != 3 || refused[0] != nil || refused[2] != nil || refused[1] == nil || !strings.Contains(refused[1].Error(), `"starts with - under ini"`) {
		t.Errorf("Ask = %v, %v; want b refused alone", refused, failed)
	}
	if _, _, err := v.ReadFiles(t.Context(), json.RawMessage(a), 1000); err != nil {
		t.Errorf("a read of the object Ask took: %v", err)
	}
	if refused, failed := v.Ask(t.Context(), []json.RawMessage{json.RawMessage(a)}, "ini"); failed != nil || refused[0] != nil {
		t.Errorf("asked again: %v, %v", refused, failed)
	}
	if data, err := os.ReadFile(log); err != nil || string(data) != "ini ini \n" {
		t.Errorf("the requests metal4 got: %q, %v; want one carrying a and b once each", data, err)
	}
	old := set.Providers(t.Context(), []string{"baremetal"})[0].(*Provider)
	if refused, failed := old.Ask(t.Context(), []json.RawMessage{json.RawMessage(a)}, "ini"); failed != nil || refused[0] == nil || !strings.Contains(refused[0].Error(), "speaks protocol 2") {
		t.Errorf("a plugin of protocol 2: %v, %v", refused, failed)
	}
}

// Ask fails whole when the plugin's spec reply cannot be read, as one
// that holds fewer results than the request's entries, naming why, and
// refuses no object on its own. Planted break: the failure of one object
// ignored, which let every object through.
func TestAskFailsWhenTheSpecReplyHoldsTooFewResults(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal4"))
	short := `{"host":"web1","spec":"{\"specs\":[]}"}`
	v := set.Providers(t.Context(), []string{"metal4"})[0].(*Provider)
	refused, failed := v.Ask(t.Context(), []json.RawMessage{json.RawMessage(short), json.RawMessage(`{"host":"web2"}`)}, "ini")
	if failed == nil || !strings.Contains(failed.Error(), "it holds 0 results for 2 entries") || refused != nil {
		t.Errorf("Ask = %v, %v; want it failed naming the count", refused, failed)
	}
}
