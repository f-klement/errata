package wire

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// describeOf decodes raw as a describe reply and checks it.
func describeOf(raw string) (DescribeReply, error) {
	var d DescribeReply
	if err := Decode([]byte(raw), &d); err != nil {
		return d, err
	}
	return d, d.Check()
}

// A describe reply holds the members its version requires and none it
// does not define: protocol 1 has no operations or env, and in protocol 2
// where and fields come with extract alone. Its operations and env are
// checked. Planted breaks: each case of versionMembers dropped in turn;
// checkEnv not called; > made >= at MaxEnv.
func TestADescribeReplyHoldsItsVersionsMembers(t *testing.T) {
	const head = `"name": "k", "version": "0.1.0"`
	for raw, want := range map[string]string{
		`{"protocol": 1, ` + head + `, "where": "file", "fields": [], "operations": ["extract"]}`: "protocol 1 has no member operations or env",
		`{"protocol": 1, ` + head + `, "fields": []}`:                                             `the member "where" is missing`,
		`{"protocol": 2, ` + head + `}`:                                                           `the member "operations" is missing`,
		`{"protocol": 2, ` + head + `, "operations": ["extract"], "where": "file"}`:               `the member "fields" is missing`,
		`{"protocol": 2, ` + head + `, "operations": ["read"], "where": "file", "fields": []}`:    "where, fields, rendered and needs_file are for a plugin that provides extract",
		`{"protocol": 3, ` + head + `}`:                                                           `the member "operations" is missing`,
		`{"protocol": 5, ` + head + `}`:                                                           `the member "operations" is missing`,
		`{"protocol": 9, ` + head + `}`:                                                           "protocol 9 is not one this errata speaks",
		`{"protocol": 2, ` + head + `, "operations": []}`:                                         "operations names no operation",
		`{"protocol": 2, ` + head + `, "operations": ["apply"]}`:                                  `operations names "apply", which is none of`,
		`{"protocol": 2, ` + head + `, "operations": ["read", "read"]}`:                           "operations names read twice",
		`{"protocol": 2, ` + head + `, "operations": ["render"], "env": ["HOME"]}`:                "env is for read and predict, and the plugin provides neither",
		`{"protocol": 2, ` + head + `, "operations": ["read"], "env": ["1HOME"]}`:                 `env lists "1HOME", which is not`,
		`{"protocol": 2, ` + head + `, "operations": ["read"], "env": ["A", "A"]}`:                "env lists A twice",
		`{"protocol": 2, ` + head + `, "operations": ["extract"], "where": "x", "fields": []}`:    `where is "x"`,
	} {
		if _, err := describeOf(raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", raw, err, want)
		}
	}
	names := make([]string, MaxEnv+1)
	for i := range names {
		names[i] = `"E` + strings.Repeat("x", i) + `"`
	}
	many := strings.Join(names, ", ")
	if _, err := describeOf(`{"protocol": 2, ` + head + `, "operations": ["predict"], "env": [` + many + `]}`); err == nil || !strings.Contains(err.Error(), "more than 32") {
		t.Errorf("33 names: %v", err)
	}
	if _, err := describeOf(`{"protocol": 2, ` + head + `, "operations": ["predict"], "env": [` + strings.Join(names[:MaxEnv], ", ") + `]}`); err != nil {
		t.Errorf("32 names: %v", err)
	}
	d, err := describeOf(`{"protocol": 2, ` + head + `, "operations": ["render", "predict"], "env": ["KUBECONFIG", "_x9"]}`)
	if err != nil || !d.Provides(OpPredict) || d.Provides(OpRead) || d.Provides(OpExtract) {
		t.Fatalf("a good provider reply: %+v, %v", d, err)
	}
}

// A protocol 1 plugin provides extract alone, and is written with where
// and fields, even when it declares none; a provider is written without
// them. Planted breaks: Provides reading operations in protocol 1;
// MarshalJSON leaving out an empty fields.
func TestADescribeReplyIsWrittenAsItsVersionReadsIt(t *testing.T) {
	v1 := DescribeReply{Protocol: Protocol, Name: "k", Version: "0.1.0", Where: WhereFile, Operations: []string{OpRead}}
	if !v1.Provides(OpExtract) || v1.Provides(OpRead) {
		t.Fatal("a protocol 1 plugin provides extract alone")
	}
	v1.Operations = nil
	for _, d := range []DescribeReply{v1, {Protocol: Protocol2, Name: "k", Version: "0.1.0", Operations: []string{OpRead}, Env: []string{"HOME"}}} {
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := describeOf(string(raw)); err != nil {
			t.Errorf("%s does not read back: %v", raw, err)
		}
	}
}

// A render, read or predict request is strict about its op, spec and
// bound, and a reply holds exactly one of files, error, gap and refused,
// whose every object names each of its members; files null is refused, and
// a file of nil data is written as an empty one. Planted breaks: the op
// check dropped; the reply's count check dropped; File.MarshalJSON leaving
// nil data nil; MarshalJSON writing a refusal as files; an empty refused
// let through; a refused object's member left out let through; reconcilers
// let through without files; MarshalJSON dropping the reconcilers.
func TestProviderRequestsAndReplies(t *testing.T) {
	const refusal = `{"file": "m/a.yaml", "index": 1, "api_version": "v1", "kind": "ConfigMap", "namespace": "", "name": "a", "message": "no"}`
	for raw, want := range map[string]string{
		`{"protocol": 2, "op": "apply", "spec": {}, "files": [], "max_bytes": 1}`: `the op "apply" is none of`,
		`{"protocol": 2, "op": "read", "spec": [], "files": [], "max_bytes": 1}`:  "the spec: an object is required",
		`{"protocol": 2, "op": "read", "spec": {}, "files": [], "max_bytes": 0}`:  "max_bytes is 0",
		`{"protocol": 2, "op": "read", "spec": {}, "max_bytes": 1}`:               `the member "files" is missing`,
	} {
		var r ProviderRequest
		if err := Decode([]byte(raw), &r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", raw, err, want)
		}
	}
	var req ProviderRequest
	if err := Decode([]byte(`{"protocol": 2, "op": "predict", "spec": {"a": 1}, "files": [], "max_bytes": 1}`), &req); err != nil {
		t.Errorf("a good request: %v", err)
	}
	// reconciler is one a read reply holds beside files: those after
	// namespace are optional, and a source's repository and revision are
	// required.
	const reconciler = `{"file": "a", "kind": "Application", "namespace": "argocd", "name": "web", "sources": [{"repository": "r", "revision": "1a2b"}], "self_heal": true}`
	for raw, ok := range map[string]bool{
		`{"files": []}`:                  true,
		`{"gap": "g"}`:                   true,
		`{"error": "e"}`:                 true,
		`{"refused": [` + refusal + `]}`: true,
		`{"refused": []}`:                false,
		`{"refused": null}`:              false,
		`{"refused": "r"}`:               false,
		`{"refused": [` + strings.Replace(refusal, `"namespace": "", `, "", 1) + `]}`: false,
		`{"refused": [` + strings.Replace(refusal, `"name"`, `"Name"`, 1) + `]}`:      false,
		`{"files": [], "gap": "g"}`:                  false,
		`{"gap": "g", "refused": [` + refusal + `]}`: false,
		`{}`:                         false,
		`{"files": [{"path": "a"}]}`: false,
		`{"files": [], "reconcilers": [` + reconciler + `]}`:                                                                         true,
		`{"files": [], "reconcilers": []}`:                                                                                           true,
		`{"reconcilers": [` + reconciler + `]}`:                                                                                      false,
		`{"gap": "g", "reconcilers": [` + reconciler + `]}`:                                                                          false,
		`{"files": [], "reconcilers": [` + strings.Replace(reconciler, `"namespace": "argocd", `, "", 1) + `]}`:                      false,
		`{"files": [], "reconcilers": [` + strings.Replace(reconciler, `"revision": "1a2b"`, `"revision": "1a2b", "x": 1`, 1) + `]}`: false,
		`{"files": [], "reconcilers": [` + strings.Replace(reconciler, `, "revision": "1a2b"`, "", 1) + `]}`:                         false,
	} {
		var r ProviderReply
		if err := Decode([]byte(raw), &r); (err == nil) != ok {
			t.Errorf("%s: got %v, want ok %v", raw, err, ok)
		}
	}
	gap := "g"
	refused := []Refusal{{File: "m/a.yaml", Index: 1, APIVersion: "v1", Kind: "ConfigMap", Name: "a", Message: "no"}}
	for _, r := range []ProviderReply{{}, {Gap: &gap}, {Error: &gap}, {Refused: refused}} {
		raw, _ := json.Marshal(r)
		var back ProviderReply
		if err := Decode(raw, &back); err != nil || !reflect.DeepEqual(back.Refused, r.Refused) {
			t.Errorf("%s does not read back: %+v, %v", raw, back, err)
		}
	}
	var empty ProviderReply
	if err := Decode([]byte(`{"files": []}`), &empty); err != nil || empty.Files == nil {
		t.Errorf("an empty files reply: %+v, %v", empty, err)
	}
	if err := Decode([]byte(`{"files": null}`), &empty); err == nil || !strings.Contains(err.Error(), "holds null") {
		t.Errorf("files null: %v", err)
	}
	raw, err := json.Marshal(ProviderReply{Files: []File{{Path: "a"}}})
	var back ProviderReply
	if err != nil || string(raw) != `{"files":[{"path":"a","data":""}]}` || Decode(raw, &back) != nil || back.Files[0].Data == nil {
		t.Errorf("a file of nil data is written %s, %v, and reads back as %+v", raw, err, back)
	}
	tracked := ProviderReply{Files: []File{{Path: "a", Data: []byte{}}}, Reconcilers: []Reconciler{{File: "a", Kind: "Application", Name: "web", Sources: []ReconcilerSource{{Repository: "r", Revision: "1a2b"}}}}}
	raw, err = json.Marshal(tracked)
	back = ProviderReply{}
	if err != nil || Decode(raw, &back) != nil || !reflect.DeepEqual(back, tracked) {
		t.Errorf("a reply with reconcilers is written %s, %v, and reads back as %+v", raw, err, back)
	}
}

// describe's env names none of the variables errata itself reads, in any
// case, and the message says why; a job token errata does not read stays
// the plugin's choice. Planted breaks: errataOwn comparing in one case
// alone; checkEnv not asking it.
func TestEnvNamesNoneOfErratasOwn(t *testing.T) {
	const head = `"protocol": 2, "name": "k", "version": "0.1.0", "operations": ["read"]`
	for _, name := range append(slices.Clone(ErrataEnv), "github_token", "Errata_Plugin_Source") {
		_, err := describeOf(`{` + head + `, "env": ["HOME", "` + name + `"]}`)
		if err == nil || !strings.Contains(err.Error(), "a variable errata itself reads: errata passes its own credential and settings to no plugin") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := describeOf(`{` + head + `, "env": ["CI_JOB_TOKEN", "GITHUB_TOKENS"]}`); err != nil {
		t.Errorf("names errata does not read: %v", err)
	}
}

// A spec request holds its op, spec, and entries whose object is a JSON
// object and whose reader is named; a spec result holds exactly one of
// root and error, and writes root even when it is empty, so a reply that
// says nothing of an entry is never one that takes it. Planted breaks:
// SpecResult taking no member; the op check dropped; MarshalJSON leaving
// an empty root out; SpecEntry taking an object that is no object.
func TestASpecRequestAndItsResults(t *testing.T) {
	var req SpecRequest
	if err := Decode([]byte(`{"protocol":4,"op":"spec","entries":[{"reader":"exists","object":{"host":"a"}}]}`), &req); err != nil || len(req.Entries) != 1 || req.Entries[0].Reader != "exists" || string(req.Entries[0].Object) != `{"host":"a"}` {
		t.Fatalf("a good request: %+v, %v", req, err)
	}
	for raw, want := range map[string]string{
		`{"protocol":4,"op":"read","entries":[]}`:                            `the op "read" is not spec`,
		`{"protocol":4,"op":"spec"}`:                                         `the member "entries" is missing`,
		`{"protocol":4,"op":"spec","entries":[{"object":{}}]}`:               `the member "reader" is missing`,
		`{"protocol":4,"op":"spec","entries":[{"reader":"x"}]}`:              `the member "object" is missing`,
		`{"protocol":4,"op":"spec","entries":[{"reader":"x","object":[]}]}`:  "the object: an object is required",
		`{"protocol":4,"op":"spec","entries":[{"reader":"x","object":"a"}]}`: "the object: an object is required",
	} {
		var r SpecRequest
		if err := Decode([]byte(raw), &r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
	for raw, want := range map[string]string{
		`{"specs":[{}]}`:                     "exactly one of root and error",
		`{"specs":[{"root":[],"error":""}]}`: "exactly one of root and error",
		`{"specs":[{"root":null}]}`:          "null",
		`{"specs":[{"error":5}]}`:            "cannot unmarshal number",
		`{"specs":[{"root":[],"x":1}]}`:      `unknown field "x"`,
		`{"result":[]}`:                      `unknown field "result"`,
	} {
		var r SpecReply
		if err := Decode([]byte(raw), &r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
	// SpecResult holds its invariant on its own, not only behind
	// Decode's check of null: a member of null alone is neither.
	for _, raw := range []string{`{"error":null}`, `{"root":null}`} {
		var r SpecResult
		if err := json.Unmarshal([]byte(raw), &r); err == nil || !strings.Contains(err.Error(), "exactly one of root and error") {
			t.Errorf("%s through json.Unmarshal: %+v, %v; want it refused", raw, r, err)
		}
	}
	msg := "no"
	out, err := json.Marshal(SpecReply{Specs: []SpecResult{{}, {Root: []string{"/etc/shadow"}}, {Error: &msg}}})
	if want := `{"specs":[{"root":[]},{"root":["/etc/shadow"]},{"error":"no"}]}`; err != nil || string(out) != want {
		t.Errorf("Marshal = %s, %v; want %s", out, err, want)
	}
	var back SpecReply
	if err := Decode(out, &back); err != nil || len(back.Specs) != 3 || back.Specs[0].Root == nil || back.Specs[0].Error != nil || *back.Specs[2].Error != "no" {
		t.Errorf("the reply read back: %+v, %v", back, err)
	}
}

// A read reply holds not_literal beside files alone, each entry with both
// its members and no other, and writes it back as it reads it. Planted
// breaks: not_literal let through without files; an entry's member left
// out let through; MarshalJSON dropping not_literal.
func TestAReplyHoldsNotLiteralBesideFiles(t *testing.T) {
	const mark = `{"file": "a", "paths": ["/mode"]}`
	for raw, ok := range map[string]bool{
		`{"files": [], "not_literal": [` + mark + `]}`:                                                   true,
		`{"files": [], "reconcilers": [], "not_literal": [` + mark + `]}`:                                true,
		`{"not_literal": [` + mark + `]}`:                                                                false,
		`{"gap": "g", "not_literal": [` + mark + `]}`:                                                    false,
		`{"files": [], "not_literal": [{"file": "a"}]}`:                                                  false,
		`{"files": [], "not_literal": [{"paths": ["/mode"]}]}`:                                           false,
		`{"files": [], "not_literal": [` + strings.Replace(mark, `"paths"`, `"x": 1, "paths"`, 1) + `]}`: false,
	} {
		var r ProviderReply
		if err := Decode([]byte(raw), &r); (err == nil) != ok {
			t.Errorf("%s: got %v, want ok %v", raw, err, ok)
		}
	}
	marked := ProviderReply{Files: []File{{Path: "a", Data: []byte(`{"mode":""}`)}}, NotLiteral: []NotLiteral{{File: "a", Paths: []string{"/mode"}}}}
	raw, err := json.Marshal(marked)
	var back ProviderReply
	if err != nil || Decode(raw, &back) != nil || !reflect.DeepEqual(back, marked) {
		t.Errorf("a reply with not_literal is written %s, %v, and reads back as %+v", raw, err, back)
	}
}
