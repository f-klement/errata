package config

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/live"
	"github.com/f-klement/errata/internal/rendered"
)

// Each row of the kind decision builds the kind Kinds names for it, so the
// list engine's and report's tests hold their tables to is the list of
// what loads. The planted break: the rule's row naming a generated check
// as its kind.
func TestKindsAreWhatTheRowsBuild(t *testing.T) {
	cfg, err := parseRaw([]byte("checks:\n" +
		"- {id: p, reason: r, scope: repo, run: [x]}\n" +
		"- {id: r, reason: r, scope: repo, extract: {v: {json: {file: f.json, path: a}}}, agree: [v]}\n" +
		"- {id: g, reason: r, scope: repo, generated: {file: f, run: [g]}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	kinds := Kinds()
	if len(kinds) != len(cfg.Checks) {
		t.Fatalf("Kinds names %d kinds, and the config loads one of each of %d", len(kinds), len(cfg.Checks))
	}
	for i, c := range cfg.Checks {
		if got, want := reflect.TypeOf(c.Kind), reflect.TypeOf(kinds[i]); got != want {
			t.Errorf("check %s is a %s, and Kinds names %s for its row", c.ID, got, want)
		}
	}
	if Kinds()[0] == kinds[0] {
		t.Error("Kinds returned the same value twice, which a caller could change for the next")
	}
}

// Exactly one kind row is the default. defaultRow takes the first it
// finds, so a second marked row would be ignored without a word. Planted
// break: the rule row marked isDefault too.
func TestOneKindRowIsTheDefault(t *testing.T) {
	n := 0
	for _, row := range kindRows {
		if row.isDefault {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d kind rows are marked isDefault, and an entry that writes no kind's keys needs one", n)
	}
}

// object_fields is a key of the kinds that read Kubernetes objects
// whole, k8s, rendered and live, and of no other: yaml, json and applied
// refuse it as the unknown key it is to them, with the message of any
// unknown key. Planted breaks: yaml's spec given object_fields; applied's
// spec given it (through Select).
func TestObjectFieldsIsAKeyOfKubernetesObjectsAlone(t *testing.T) {
	const rec = `"as": "record", "fields": {"a": "a"}, "object_fields": {"b": "b"}`
	const unknown = `json: unknown field "object_fields"`
	for key, raw := range map[string]string{
		"k8s":  `{"file": "a.yaml", "object": {"kind": "Pod"}, ` + rec + `}`,
		"yaml": `{"file": "a.yaml", "path": "a", ` + rec + `}`,
		"json": `{"file": "a.json", "path": "a", ` + rec + `}`,
	} {
		var s extract.Spec
		err := json.Unmarshal([]byte(`{"`+key+`": `+raw+`}`), &s)
		wantDecoded(t, key, err, key == "k8s", unknown)
	}
	kinds := providerKinds(t.Context(), nil)
	for key, raw := range map[string]string{
		rendered.Key:        `{"provider": "kube", "dir": "c", "object": {"kind": "Pod"}, ` + rec + `}`,
		live.Key:            `{"provider": "kube", "object": {"kind": "Pod"}, ` + rec + `}`,
		rendered.AppliedKey: `{"provider": "kube", "object": {"kind": "Pod"}, "object_fields": {"b": "b"}}`,
	} {
		_, err := kinds[key].Decode(json.RawMessage(raw))
		wantDecoded(t, key, err, key != rendered.AppliedKey, unknown)
	}
}

// wantDecoded holds err, the decode of an entry of the kind key, to no
// error when loads, and to the refusal unknown otherwise.
func wantDecoded(t *testing.T, key string, err error, loads bool, unknown string) {
	t.Helper()
	if loads && err != nil || !loads && (err == nil || err.Error() != unknown) {
		t.Errorf("%s: %v; want it to load: %v, else %s", key, err, loads, unknown)
	}
}
