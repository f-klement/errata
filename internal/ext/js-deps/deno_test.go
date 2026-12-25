package jsdeps

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// deno.json and deno.jsonc give the range of each import npm:<name>@<range>
// or jsr:<name>@<range>, with the registry as the condition and the import
// as the key; a JSR name keeps its scope. testdata/deno.jsonc is the
// configuration the lockfiles below came from, with a comment and a
// trailing comma, which Deno read. Planted break: denoSpecifier keeping
// the scope's / as the name's end.
func TestDenoJSONGivesEachImportsRange(t *testing.T) {
	for _, name := range []string{"deno.json", "deno.jsonc"} {
		cfg := accepttest.File("app/"+name, string(fixture(t, "deno.jsonc")))
		same(t, read(t, "zod", cfg), "app/"+name+":4=^3.22.0 [zod] {npm}")
		same(t, read(t, "@std/assert", cfg), "app/"+name+":7=^1.0.0 [@std/assert] {jsr}")
		same(t, read(t, "react-dom", cfg), "app/"+name+":6=18.3.1 [rdom] {npm}")
	}
}

// An import with a subpath gives the range before it, one with no range is
// "" and not literal, and an import of the package's name that maps to a
// URL or a path names no range and is its text, not literal; an npm and a
// JSR package of one name stay apart by their condition. importMap is
// refused, since the imports are in another file. Planted break: the case
// of a URL under the package's name passed over.
func TestDenoImportsOfEveryForm(t *testing.T) {
	cfg := `{
  "imports": {
    "zod": "https://esm.sh/zod@3.22.0",
    "zod/": "npm:/zod@^3.22.0/",
    "zod/mini": "npm:zod@3.24/mini",
    "z": "npm:zod",
    "jz": "jsr:zod@1",
    "other": "./zod/",
    "@a/b": "jsr:@a/b",
    "c": "npm:@a",
    "d": "npm:",
    "e": "npm:@a/",
  },
}`
	same(t, read(t, "zod", accepttest.File("deno.json", cfg)),
		"deno.json:3=https://esm.sh/zod@3.22.0 ~ [zod]",
		"deno.json:4=^3.22.0 [zod/] {npm}",
		"deno.json:5=3.24 [zod/mini] {npm}",
		`deno.json:6="" ~ [z] {npm}`,
		"deno.json:7=1 [jz] {jsr}")
	same(t, read(t, "@a/b", accepttest.File("deno.json", cfg)), `deno.json:9="" ~ [@a/b] {jsr}`)
	same(t, read(t, "@a", accepttest.File("deno.json", cfg)))
	for data, want := range map[string]string{
		`{"importMap": "./import_map.json"}`: "error: deno.json:1: the file names an import map of its own in importMap, which the plugin does not read; move its imports into the imports of the file",
		`{"imports": []}`:                    "error: deno.json:1: imports is a list, and Deno reads a mapping of each specifier to what it maps to",
		`{"imports": {"zod": 1}}`:            `error: deno.json:1: the import "zod" maps to a number, and Deno reads a string`,
		`[]`:                                 "error: deno.json:1: the file is a list, and Deno reads a mapping of its settings",
	} {
		same(t, read(t, "zod", accepttest.File("deno.json", data)), want)
	}
	same(t, read(t, "zod", accepttest.File("deno.json", `{"imports": {"y": 1}, "tasks": {}}`)))
	same(t, read(t, "zod", accepttest.File("deno.json", `{"imports": null}`)))
}

// deno.lock gives the version each specifier of the package resolved to,
// in versions 3, 4 and 5, each as Deno 1.46.3, 2.2.12 and 2.6.0 wrote it
// for testdata/deno.jsonc, with the specifier as the key and the registry
// as the condition; the peers after an npm version are no part of it.
// deno info read zod 3.25.76 and react-dom 18.3.1 from each. Planted
// breaks: lockEntry keeping the peers; version 3's value read whole.
func TestDenoLockGivesEachSpecifiersVersion(t *testing.T) {
	for file, want := range map[string][]string{
		"deno.v3.lock": {"deno.lock:11=3.25.76 [npm:zod@^3.22.0] {npm}", "deno.lock:9=18.3.1 [npm:react-dom@18.3.1] {npm}", "deno.lock:5=1.0.19 [jsr:@std/assert@^1.0.0] {jsr}"},
		"deno.v4.lock": {"deno.lock:10=3.25.76 [npm:zod@^3.22.0] {npm}", "deno.lock:8=18.3.1 [npm:react-dom@18.3.1] {npm}", "deno.lock:4=1.0.19 [jsr:@std/assert@1] {jsr}"},
		"deno.v5.lock": {"deno.lock:10=3.25.76 [npm:zod@^3.22.0] {npm}", "deno.lock:8=18.3.1 [npm:react-dom@18.3.1] {npm}", "deno.lock:4=1.0.19 [jsr:@std/assert@1] {jsr}"},
	} {
		lock := accepttest.File("deno.lock", string(fixture(t, file)))
		same(t, append(append(read(t, "zod", lock), read(t, "react-dom", lock)...), read(t, "@std/assert", lock)...), want...)
	}
}

// A deno.lock of a version the plugin does not know, or with none, makes
// the rule unknown, naming it; so does a specifier whose version is no
// string. Planted break: lockSpecifiers reading version 6 as 5.
func TestDenoLockOfAnotherVersionIsUnknown(t *testing.T) {
	for data, want := range map[string]string{
		`{"version": "6", "specifiers": {}}`:               `error: deno.lock:1: the version is "6", a deno.lock version the plugin does not know; it reads versions 3, 4 and 5`,
		`{"version": "2", "remote": {}}`:                   `error: deno.lock:1: the version is "2", a deno.lock version the plugin does not know; it reads versions 3, 4 and 5`,
		`{"version": 4, "specifiers": {}}`:                 `error: deno.lock:1: the version is a number, a deno.lock version the plugin does not know; it reads versions 3, 4 and 5`,
		`{"specifiers": {}}`:                               "error: deno.lock:1: the file has no version; the plugin reads deno.lock versions 3, 4 and 5",
		`{"version": "4", "specifiers": {"npm:zod@1": 1}}`: `error: deno.lock:1: the specifier "npm:zod@1" resolves to a number, and Deno reads a string`,
		`{"version": "4", "specifiers": []}`:               "error: deno.lock:1: specifiers is a list, and Deno reads a mapping of each specifier to its version",
		`[]`:                                               "error: deno.lock:1: the file is a list, and Deno reads a mapping",
	} {
		same(t, read(t, "zod", accepttest.File("deno.lock", data)), want)
	}
	same(t, read(t, "zod", accepttest.File("deno.lock", `{"version": "3", "remote": {}}`)))
	same(t, read(t, "zod", accepttest.File("deno.lock", `{"version": "4", "specifiers": {"npm:zod@1": "file:../zod", "npm:left@1": 1}}`)), "deno.lock:1=file:../zod ~ [npm:zod@1] {npm}")
}

// Each range reads as Deno 1.46.3 and 2.6.0 read it, imported as
// npm:zod@<range> beside a deno.json and resolved with deno cache in a
// pod of each, the two alike: a range Deno resolves, a tag it looks up
// in the registry's dist-tags, and a range it refuses as an invalid
// package specifier. Planted breaks: denoReq taking a text a range
// leaves bytes after; xr taking a number past 64 bits; parts refusing a
// dot no identifier follows.
func TestDenoReadsARangeAsDenoDoes(t *testing.T) {
	for want, rngs := range map[int][]string{
		ranged: {"^3", "~3.23", "3", "3.x", "3.X", "3.*", "*", "x", "X", "3.22.x", "3.22", "x.1", "1.x.x", "x.x", "x.x.x", "*.*", "*.1", "X.1.2", "x.1.x",
			"^3.x", "~3.x", "^3.x.x", "^3.x.1", "~x", "^*", "~3", "~3.25.76", "3.1.x-beta", "3.22.0-0", "3.25.0-beta.1", "3.25.76+build.1",
			"^3.0.0-rc.1", "~3.0.0-rc.1", "~1.2.3-beta", "^3.25.76-beta", "^3.25.76+b", "3.0.0-01", "3.0.0-0a", "3.0.0-a-b", "3.0.0+01",
			"3.0.0-a+b.c", "^3.0.0-a.", "3.25.76-rc.1+b.2", "3.25.76-rc.1-", "3.1.0--", "3.0.0-99999999999999999999", "18446744073709551615"},
		tagged: {"latest", "next", "beta", "my-tag", "Latest", "v", "v3", "v3.1.0", "-1", "-", "_", "~", "~~", "~-1", "~a", "a~", "a~b", "a_b",
			"ab_c", "a.b", "a.b.c", "..", "A", "a1", "99999999999999999999", "18446744073709551616", "3.99999999999999999999"},
		refused: {"=3.1.0", ">=3", ">3", "<4", "<=4", "<=4.0.0", ">=3.22.0", ">=3.20.0 <3.23.0", "^3||^4", "^3 || ^4", "3||4", "3.25.76 || 3.25.75",
			"1.2.3 - 2.3.4", "3.25 - 3.26", "^3 ^3", " ^3", "^3 ", "^ 3", "~>3", "a b", "3,4", "^", "=", "!", "%20", "3%20", "ü", "3 ",
			"3.1.0.0", "1.2.3.", "x.x.x.x", "01.2.3", "^03", "3.25.076", "1e3", "1a", "3x", "x3", "^a", "*-x", "3-1", "3.1-1", "3.", "~3.", "3..1",
			"^3.22.0-", "3.0.0-", "3.1.0-", "3.1.0+", "3.1.0-+b", "3.1.0-.a", "3.1.0+.a", "3.0.0-a..b", "3.0.0+a+b", "3.1.0-a_b", "3.1.0-ü",
			"3.25.76_x", "3.25.76#x", "3.25.76?x", "3.25.76:x"},
	} {
		for _, rng := range rngs {
			if got := denoReq(rng); got != want {
				t.Errorf("%q reads as %d, and Deno reads it as %d", rng, got, want)
			}
		}
	}
}

// An import's range is read as Deno reads it after the URL parser: a
// blank or a tab at the end of the text, and a tab or a line break
// anywhere in it, are gone, and a blank inside the range is kept. A range
// Deno refuses, and a tag in a jsr: specifier, make the rule unknown; a
// tag of npm, v3.1.0 among them, is not literal. Deno 1.46.3 and 2.6.0
// each read every import here so. Planted breaks: urlText left out;
// importRange passing over a refused range, and over a jsr: tag.
func TestDenoRefusesARangeNpmTakes(t *testing.T) {
	for data, want := range map[string]string{
		`{"imports": {"zod": "npm:zod@>=3.20.0 <3.23.0"}}`: `error: deno.json:1: the import "zod" gives the range ">=3.20.0 <3.23.0", which Deno refuses: a specifier's range is a version, a ~ or ^ range of one, an x range such as 3.x, or a tag, and not npm's other ranges, such as >=1 <2`,
		`{"imports": {"z": "npm:zod@^3 /mini"}}`:           `error: deno.json:1: the import "z" gives the range "^3 ", which Deno refuses: a specifier's range is a version, a ~ or ^ range of one, an x range such as 3.x, or a tag, and not npm's other ranges, such as >=1 <2`,
		`{"imports": {"p": "jsr:@std/path@latest"}}`:       `error: deno.json:1: the import "p" gives the tag "latest", and Deno refuses a tag in a jsr: specifier`,
		`{"imports": {"zod": "npm:zod@^3 "}}`:              "deno.json:1=^3 [zod] {npm}",
		`{"imports": {"zod": " npm:zod@^\n3\t\u0000"}}`:    "deno.json:1=^3 [zod] {npm}",
		`{"imports": {"zod": "npm:zod@v3.1.0"}}`:           "deno.json:1=v3.1.0 ~ [zod] {npm}",
		`{"imports": {"zod": "npm:zod@3.x"}}`:              "deno.json:1=3.x [zod] {npm}",
		`{"imports": {"zod": "npm:zod@"}}`:                 `deno.json:1="" ~ [zod] {npm}`,
		`{"imports": {"x": "npm:other@>=1 <2"}}`:           "",
	} {
		name := "zod"
		if strings.Contains(data, "@std/path") {
			name = "@std/path"
		}
		var wants []string
		if want != "" {
			wants = []string{want}
		}
		same(t, read(t, name, accepttest.File("deno.json", data)), wants...)
	}
}
