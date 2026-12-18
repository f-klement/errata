package openapi

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever the document and the file beside it hold, and whatever path or
// selector errata sends, the plugin replies with a reply errata reads,
// and each value lies inside one of the request's files: on a line from 1
// to its last as errata counts lines, with its text. Planted break: the
// selection's add putting each value a line below its node, which the
// seed of a one line Swagger document fails.
func FuzzOpenAPI(f *testing.F) {
	f.Add([]byte("openapi: 3.1.0\nservers:\n  - url: https://{h}/\n    variables: {h: {default: a}}\npaths:\n  /a:\n    $ref: 'frag.yaml#/A'\n"), []byte("A:\n  get: {operationId: x}\n"), "paths[*].get.operationId", 1)
	f.Add([]byte(`{"swagger": "2.0", "host": "h", "schemes": ["https"], "paths": {"/a": {"$ref": "frag.yaml"}}}`), []byte("get:\n  operationId: y\n"), "host", 2)
	f.Add([]byte("openapi: 3.0.0\na: &x {b: 1}\nc: *x\n"), []byte("{}"), "c.b", 3)
	f.Add([]byte("openapi: 3.0.0\npaths:\n  /a: {get: {operationId: z}}\n"), []byte(""), "x", 0)
	f.Fuzz(func(t *testing.T, doc, frag []byte, path string, which int) {
		spec := map[string]string{"path": path}
		if which >= 0 && which < len(selectors) {
			spec = map[string]string{"select": selectors[which]}
		}
		raw, _ := json.Marshal(spec)
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "api/openapi.yaml", Data: doc}, {Path: "api/frag.yaml", Data: frag}}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		for _, v := range reply.Values {
			checkInside(t, v, files)
		}
	})
}

// checkInside fails the test unless v has a text and lies on a line of one
// of files.
func checkInside(t tb, v wire.Value, files []wire.File) {
	t.Helper()
	for _, f := range files {
		if f.Path == v.File {
			if v.Text == nil || v.Line < 1 || v.Line > len(lineend.Starts(f.Data)) || v.Data != nil {
				t.Fatalf("the value %+v lies outside %s, of %d lines, or lacks its text", v, f.Path, len(lineend.Starts(f.Data)))
			}
			return
		}
	}
	t.Fatalf("the value %+v names a file the request does not hold", v)
}
