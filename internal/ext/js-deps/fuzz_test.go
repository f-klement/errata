package jsdeps

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzNames are the files a fuzzed request may hold, by their index.
var fuzzNames = []string{"package.json", "pnpm-workspace.yaml", "bun.lock", "bun.lockb", "deno.json", "deno.jsonc", "deno.lock", "packages/a/package.json"}

// Whatever two files hold and whatever name an entry reads, the plugin
// replies with a reply errata takes (accepttest refuses any other), and
// every value lies inside a file of the request: on a line from 1 to the
// file's last as errata counts lines. Planted break: catalogRef placing a
// catalog's range at the package.json's line, past the end of a workspace
// file of one line.
func FuzzJSDeps(f *testing.F) {
	f.Add(uint8(7), []byte("{\n\"dependencies\":\n{\"zod\": \"catalog:\"}}"), uint8(1), []byte("catalog: {zod: ^3}\n"), "zod")
	f.Add(uint8(0), []byte(`{"dependencies": {"zod": "catalog:x"}}`), uint8(1), []byte("catalogs:\n  x:\n    zod: '1'\n"), "zod")
	f.Add(uint8(2), []byte("{\"lockfileVersion\": 1, \"workspaces\": {\"\": {}}, \"packages\": {\"z\": [\"zod@1\",],},}"), uint8(0), []byte(`{}`), "zod")
	f.Add(uint8(4), []byte(`{"imports": {"zod": "npm:/zod@^3/x", "a": "jsr:@a/b@1"}}`), uint8(6), []byte(`{"version": "4", "specifiers": {"npm:zod@^3": "3.1.0_a@1"}}`), "zod")
	f.Add(uint8(6), []byte(`{"version": "3", "packages": {"specifiers": {"jsr:@a/b@1": "jsr:@a/b@1.0.0"}}}`), uint8(5), []byte("{\r\"imports\":\r{\"@a/b\": \"jsr:@a/b\"}}"), "@a/b")
	f.Add(uint8(3), []byte("\x00"), uint8(1), []byte(""), "zod")
	f.Fuzz(func(t *testing.T, a uint8, adata []byte, b uint8, bdata []byte, name string) {
		raw, err := json.Marshal(map[string]string{"name": name})
		if err != nil {
			return
		}
		built := ext.Build(t, string(raw))
		if built.Error != nil {
			return
		}
		files := []wire.File{{Path: fuzzNames[int(a)%len(fuzzNames)], Data: adata}}
		if p := fuzzNames[int(b)%len(fuzzNames)]; p != files[0].Path {
			files = append(files, wire.File{Path: p, Data: bdata})
			slices.SortFunc(files, func(x, y wire.File) int { return cmpPath(x.Path, y.Path) })
		}
		reply := ext.ExtractBuilt(t, built, files...)
		for _, v := range reply.Values {
			data := accepttest.Data(files, v)
			if data == nil {
				t.Fatalf("the value %s lies in no file of the request", accepttest.JSON(v))
			}
			if last := lineend.Line(data, len(data)); v.Line < 1 || v.Line > last {
				t.Fatalf("the value %s lies outside the %d lines of its file\n%q", accepttest.JSON(v), last, data)
			}
		}
	})
}

// cmpPath orders paths as errata orders an entry's files.
func cmpPath(x, y string) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}
