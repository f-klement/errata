package openapi

import (
	"encoding/json"
	"testing"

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
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "api/openapi.yaml", Data: doc}, {Path: "api/frag.yaml", Data: frag}}
		reply := ext.Within(1<<20).ExtractBuilt(t, b, files...)
		for _, v := range reply.Values {
			checkOnALine(t, v)
		}
	})
}

// checkOnALine fails the test unless v lies on a line of its file and not
// at line 0, the file as a whole. That the file is one of the request's
// and has the line, errata's acceptance holds (ext).
func checkOnALine(t tb, v wire.Value) {
	t.Helper()
	if v.Line < 1 {
		t.Fatalf("the value %+v lies at line 0", v)
	}
}
