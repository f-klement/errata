package jsdeps

import (
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Every value lies inside its file, on the line the file writes it: a
// project of each file the kind reads, its lines ended by LF, CRLF or, in
// the JSON files, a lone CR, with blank lines and blanks between, gives
// values each of whose text the line of its file holds as written, a
// catalog's range on the workspace file's line whichever package.json
// names it. The oracle counts lines with lineend, as every built in reader
// counts them (extracttest.RawLine). Planted break: catalogRef placing a
// catalog's range at the package.json's line.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		yamlEnd := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "yaml end")
		jsonEnd := rapid.SampledFrom([]string{"\n", "\r\n", "\r", "\n\n", " \n "}).Draw(t, "json end")
		version := rapid.StringMatching(`[1-9][0-9]?\.[0-9]\.[0-9](-beta\.[0-9])?`).Draw(t, "version")
		rng := rapid.SampledFrom([]string{"^", "~", ">=", ""}).Draw(t, "op") + version
		denoRng := rapid.SampledFrom([]string{"^", "~", ""}).Draw(t, "deno op") + version
		join := func(end string, lines ...string) string { return strings.Join(lines, end) + end }
		files := []wire.File{
			accepttest.File("pnpm-workspace.yaml", join(yamlEnd, "packages:", "  - web", "", "catalog:", "  zod: '"+rng+"'", "catalogs:", "  old:", "", "    zod: "+version)),
			accepttest.File("web/package.json", join(jsonEnd, "{", `"dependencies": {"zod": "catalog:"},`, `"devDependencies":`, `{"zod": "catalog:old"},`, `"peerDependencies": {"zod": "`+rng+`"}`, "}")),
			accepttest.File("bun.lock", join(jsonEnd, "{", `"lockfileVersion": 1,`, `"workspaces": {"": {}},`, `"packages": {`, `"zod":`, `["zod@`+version+`", "", {}, "sha512-x"],`, `"a/zod": ["zod@`+version+`", "", {}, "x"]`, "}}")),
			accepttest.File("svc/deno.jsonc", join(jsonEnd, "{ // the imports", `"imports": {`, `"zod": "npm:zod@`+denoRng+`",`, `"z": "npm:/zod@`+denoRng+`/mini",`, "}}")),
			accepttest.File("svc/deno.lock", join(jsonEnd, "{", `"version": "3",`, `"packages": {"specifiers": {`, `"npm:zod@`+denoRng+`":`, `"npm:zod@`+version+`_react@18.3.1"`, "}}}")),
		}
		got := ext.Extract(t, `{"name": "zod"}`, files...)
		if got.Error != nil || len(got.Values) != 10 {
			t.Fatalf("got %q, want 10 values", shown(got))
		}
		for _, v := range got.Values {
			data := accepttest.Data(files, v)
			if last := lineend.Line(data, len(data)); v.Line < 1 || v.Line > last {
				t.Fatalf("the value %s lies outside the %d lines of its file", accepttest.JSON(v), last)
			}
			if line := extracttest.RawLine(data, v.Line); !strings.Contains(line, *v.Text) {
				t.Fatalf("the value %s is not on its line, %q\n%q", accepttest.JSON(v), line, data)
			}
		}
	})
}
