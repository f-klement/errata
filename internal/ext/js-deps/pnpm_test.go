package jsdeps

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

const workspaceYAML = `packages:
  - packages/*
catalog:
  zod: ^3.22.0
  react: 18.3.1
catalogs:
  old:
    zod: 3.20.0
  aliased:
    zod-v2: npm:zod@2.1.0
`

// The workspace file gives the package's range in each catalog, the
// default one and each named one, under the catalog's name as the
// condition; an alias in a catalog gives the range of the package it
// installs. Planted break: named reading only the default catalog.
func TestTheWorkspaceGivesEachCatalogsRange(t *testing.T) {
	same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", workspaceYAML)),
		"pnpm-workspace.yaml:4=^3.22.0 {catalog default}",
		"pnpm-workspace.yaml:8=3.20.0 {catalog old}",
		"pnpm-workspace.yaml:10=2.1.0 {catalog aliased}")
}

// A package.json range catalog: or catalog:<name> is the range that
// catalog gives, at the catalog's line in the workspace file, with the
// package.json's line in the condition; the workspace file is read first
// whatever the files' order, and a package governs from the nearest
// workspace at or above its directory. catalog:default is catalog:, and a
// name is trimmed as pnpm trims it. Any other range is the dependency
// extractor's. Planted breaks: governing reading only the package's own
// directory; catalogName keeping the blanks.
func TestACatalogRangeIsTheCatalogs(t *testing.T) {
	pkg := `{
  "dependencies": {"zod": "catalog:"},
  "devDependencies": {"zod": "catalog: old "},
  "peerDependencies": {"zod": "catalog:default"},
  "optionalDependencies": {"zod": "^3", "zod-v2": "catalog:aliased"}
}`
	same(t, read(t, "zod", accepttest.File("packages/a/package.json", pkg), accepttest.File("pnpm-workspace.yaml", workspaceYAML)),
		"pnpm-workspace.yaml:4=^3.22.0 {catalog default of packages/a/package.json:2}",
		"pnpm-workspace.yaml:8=3.20.0 {catalog old of packages/a/package.json:3}",
		"pnpm-workspace.yaml:4=^3.22.0 {catalog default of packages/a/package.json:4}",
		"packages/a/package.json:5=^3",
		"pnpm-workspace.yaml:10=2.1.0 {catalog aliased of packages/a/package.json:5}",
		"pnpm-workspace.yaml:4=^3.22.0 {catalog default}",
		"pnpm-workspace.yaml:8=3.20.0 {catalog old}",
		"pnpm-workspace.yaml:10=2.1.0 {catalog aliased}")
}

// A catalog the workspace file does not define, one that does not hold
// the package, and a package.json no workspace file of the request
// governs, and a catalog range pnpm refuses (recursive, or of the
// workspace, link or file protocol), each make the rule unknown, naming
// the package.json's line; a catalog range of another package that pnpm
// would refuse is passed over. A range that only holds catalog: past its
// start is pnpm's to take. Planted breaks: catalogRef passing over every
// failed look up; usable taking link:.
func TestACatalogTheWorkspaceLacksIsUnknown(t *testing.T) {
	ws := accepttest.File("pnpm-workspace.yaml", workspaceYAML)
	same(t, read(t, "zod", accepttest.File("a/package.json", `{"dependencies": {"zod": "catalog:new"}}`), ws),
		`error: a/package.json:1: the catalog "new", which pnpm-workspace.yaml does not define, and pnpm refuses the range`)
	same(t, read(t, "react", accepttest.File("package.json", `{"dependencies": {"react": "catalog:old"}}`), ws),
		`error: package.json:1: the catalog "old" of pnpm-workspace.yaml holds no "react", and pnpm refuses the range`)
	same(t, read(t, "zod", accepttest.File("other/package.json", `{"dependencies": {"zod": "catalog:"}}`), accepttest.File("app/pnpm-workspace.yaml", workspaceYAML)),
		"error: other/package.json:1: the range catalog:default is read from the workspace's pnpm-workspace.yaml, and the entry's files hold none in other or a directory above it; add it to files")
	for rng, why := range map[string]string{"'catalog:'": "a catalog range, which pnpm refuses in a catalog", "' catalog:x'": "", "workspace:*": "a range of the workspace protocol, which pnpm refuses in a catalog", "link:../z": "a range of the link protocol, which pnpm refuses in a catalog", "file:z.tgz": "a range of the file protocol, which pnpm refuses in a catalog"} {
		got := read(t, "zod", accepttest.File("package.json", `{"dependencies": {"zod": "catalog:"}}`), accepttest.File("pnpm-workspace.yaml", "catalog:\n  zod: "+rng+"\n"))
		if why == "" {
			same(t, got, "pnpm-workspace.yaml:2= catalog:x ~ {catalog default of package.json:1}", "pnpm-workspace.yaml:2= catalog:x ~ {catalog default}")
			continue
		}
		text := strings.Trim(rng, "'")
		same(t, got, `error: package.json:1: the catalog "default" of pnpm-workspace.yaml gives "zod" "`+text+`", `+why)
	}
	same(t, read(t, "zod", accepttest.File("package.json", `{"dependencies": {"left-pad": "catalog:new", "zod": "1.0.0"}}`), ws),
		"package.json:1=1.0.0", "pnpm-workspace.yaml:4=^3.22.0 {catalog default}", "pnpm-workspace.yaml:8=3.20.0 {catalog old}", "pnpm-workspace.yaml:10=2.1.0 {catalog aliased}")
}

// pnpm refuses a workspace file that defines the default catalog twice, a
// catalog that is no mapping, a range that is no string, and a packages
// that is no list of strings, and so does the plugin; null and an empty
// file define nothing. Planted break: the check of the default catalog
// defined twice dropped.
func TestAWorkspaceFilePnpmRefusesIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"catalog:\n  zod: ^3\ncatalogs:\n  default:\n    zod: ^2\n": "error: pnpm-workspace.yaml:5: the default catalog is defined twice, under catalog and under catalogs.default, which pnpm refuses",
		"catalog: [zod]\n":              `error: pnpm-workspace.yaml:1: the catalog "default" is a list, and pnpm reads a mapping of each package to its range`,
		"catalog:\n  zod: 3\n":          `error: pnpm-workspace.yaml:2: the range of "zod" in the catalog "default" is a number, and pnpm reads a string; quote it`,
		"catalogs:\n  a: 1\n":           `error: pnpm-workspace.yaml:2: the catalog "a" is a number, and pnpm reads a mapping of each package to its range`,
		"catalogs: [a]\n":               "error: pnpm-workspace.yaml:1: catalogs is a list, and pnpm reads a mapping of each catalog by its name",
		"packages: a\n":                 "error: pnpm-workspace.yaml:1: packages is a string, and pnpm reads a list of the workspace's directories",
		"packages: [1]\n":               "error: pnpm-workspace.yaml:1: an item of packages is a number, and pnpm reads a string",
		"- a\n":                         "error: pnpm-workspace.yaml:1: the file is a list, and pnpm reads a mapping of its settings",
		"catalog:\n  zod: ^3\n---\n":    "",
		"":                              "",
		"catalog:\ncatalogs:\n":         "",
		"catalog:\n  zod: 2024-01-01\n": `error: pnpm-workspace.yaml:2: the range of "zod" in the catalog "default" is a date or a time, and pnpm reads a string; quote it`,
	} {
		got := read(t, "zod", accepttest.File("pnpm-workspace.yaml", data))
		if want == "" {
			if len(got) > 1 || len(got) == 1 && got[0] != "pnpm-workspace.yaml:2=^3 {catalog default}" {
				t.Errorf("%q: got %q", data, got)
			}
			continue
		}
		same(t, got, want)
	}
}

// A package.json reads as the dependency extractor reads it: each section
// in npm's order, an alias by the package it installs, a range npm reads
// from elsewhere not literal, an empty one written "", and a range that is
// no string refused for the package and passed over for another. Planted
// break: rangeOf reading an alias by its key.
func TestPackageJSONReadsAsTheDependencyExtractor(t *testing.T) {
	pkg := "\ufeff" + `{
  "dependencies": {"zod": "latest", "old": "npm:zod@3.1.0", "zod-x": "^1", "other": "npm:left@1"},
  "devDependencies": {"zod": ""},
  "peerDependencies": {"zod": "workspace:*", "left": 3}
}`
	same(t, read(t, "zod", accepttest.File("package.json", pkg)),
		"package.json:2=latest ~", "package.json:2=3.1.0", `package.json:3="" ~`, "package.json:4=workspace:* ~")
	same(t, read(t, "left", accepttest.File("package.json", pkg)),
		`error: package.json:4: the range of "left" is a number, not a string, which npm refuses`)
	same(t, read(t, "zod", accepttest.File("package.json", "{")), "error: package.json: unexpected end of JSON input")
}

// A workspace file with a tag the yaml reader does not read as written,
// anywhere in it, is refused at the first line it marks: pnpm 10's loader
// refused each with !custom, a tag of another domain, or one of a %TAG,
// and the plugin refuses !!binary, !!set, !!omap and !!pairs too, which
// js-yaml decodes into no string, though pnpm reads such a setting
// outside a catalog. pnpm refused !!seq on a mapping, !!map on a string,
// !!int 1_0 and !!null ”, so the plugin refuses !!str, !!map and !!seq
// on a node of another shape, and every !!int, !!float, !!bool, !!null,
// !!timestamp and !!merge node. !!str, !!map and !!seq on their own
// shape, a %TAG handle for YAML's own domain, and the non-specific !,
// read as pnpm reads them. A scalar key under any tag but !!str is
// refused too, in a block or a flow mapping, written !!seq, verbatim or
// through a %TAG handle (pnpm 10 refused each row marked k in a pod), and
// so is a merge key << under ! or an anchor, which yaml.v3 merges and
// js-yaml reads as a key: pnpm refused m02 and read no catalog from m09.
// !!int 10 and !!merge << on a key, which pnpm reads, are refused on the
// safe side. A plain merge key reads, wherever it stands on its
// line and whatever line breaks the file has. Planted breaks:
// firstDocument passing over a marked node; tagRefused passing over a
// shape, and over !!int; refused passing over a tagged key, and over a
// merge key under !; note taking a later refused key's line; firstTag
// taking the later line; keys.tagged passing over where the tag stands,
// over a quoted value, and taking a later line; ks.tagged not passed to
// the reader.
func TestAWorkspaceFileWithATagIsRefused(t *testing.T) {
	const why = "a YAML tag the plugin does not read, such as !custom, !!binary or !!int; pnpm's loader refuses a tag it does not know, a tag of YAML's own it cannot resolve on its node, and reads !!binary, !!set, !!omap and !!pairs into no string, so remove the tag"
	cat := "catalog:\n  zod: ^1.0.0\n"
	for data, line := range map[string]int{
		"catalog:\n  zod: ^1.0.0\n  react: !custom x\n":                      3,
		cat + "other: !custom x\n":                                           3,
		cat + "!custom other: x\n":                                           1,
		cat + "other: !<tag:example.com,2000:x> y\n":                         3,
		cat + "other: !custom\n  - a\n":                                      3,
		"%TAG !e! tag:example.com,2000:\n---\n" + cat + "o: !e!x y\n":        5,
		cat + "base: &b !custom {zod: ^2}\n":                                 3,
		cat + "other: !!python/str x\n":                                      3,
		"catalog:\n  zod: !!binary aGVsbG8=\n":                               2,
		cat + "other: !!binary aGVsbG8=\n":                                   3,
		cat + "other: !!set {a}\n":                                           3,
		cat + "other: !!omap [{a: 1}]\n":                                     3,
		cat + "other: !!pairs [{a: 1}]\n":                                    3,
		"catalog: !!seq\n  zod: ^1.0.0\n":                                    1,
		"catalog:\n  zod: !!map ^1.0.0\n":                                    2,
		cat + "other: !!int 1_0\n":                                           3,
		cat + "other: !!null ''\n":                                           3,
		"catalog: !!map\n":                                                   1,
		cat + "other: !!timestamp 2001-01-01\n":                              3,
		cat + "other: !!float 1.5\n":                                         3,
		cat + "other: !!bool true\n":                                         3,
		cat + "other: !!merge x\n":                                           3,
		cat + "other: !!str [a]\n":                                           3,
		cat + "other: !<tag:yaml.org,2002:seq> {a: 1}\n":                     3,
		cat + "!!seq other: 1\n":                                             3, // k01
		cat + "!!int 1_0: 1\n":                                               3, // k03
		"!!seq catalog:\n  zod: ^1.0.0\n":                                    1, // k09
		"catalog:\n  !!seq zod: ^1.0.0\n":                                    2, // k16
		cat + "!!binary aGk=: 1\n":                                           3, // k22
		"{!!seq catalog: {zod: ^1.0.0}}\n":                                   1,
		"? !!seq catalog\n: {zod: ^1.0.0}\n":                                 1,
		"!<tag:yaml.org,2002:seq> catalog:\n  zod: ^1.0.0\n":                 1,
		"%TAG !e! tag:yaml.org,2002:\n---\n!e!seq catalog:\n  zod: ^1.0.0\n": 3,
		cat + "!!int 10: 1\n":                                                3,
		"b: &b {zod: ^1.0.0}\ncatalog:\n  !!merge <<: *b\n":                  3,
		"!!seq a: 1\nb: !custom x\n" + cat:                                   1,
		"!!seq a: 1\n!!seq b: 1\n" + cat:                                     1,
		"b: !custom x\n!!seq a: 1\n" + cat:                                   1,
		"!!seq a: 1\nb: !!str\n  true\n" + cat:                               1,
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), fmt.Sprintf("error: pnpm-workspace.yaml:%d: %s", line, why))
	}
	// A value under !!str on the line above a text js-yaml types: pnpm 10
	// refused zod: !!str, then 1.10 on the next line, as a range that is a
	// number (a20, a22, a23 of i431's fix round). It read !!str 1.10 on one
	// line (a21), and !!str above a text it keeps as a string (a30).
	const strTag = "a value under the tag !!str on the line above its text, which pnpm's YAML loader drops there and reads the text as no string, such as 1.10 as a number; quote the value instead"
	for data, line := range map[string]int{
		"catalogs:\n  x:\n    zod: !!str\n      1.10\n": 3,
		"catalog:\n  zod: !!str\n    1.10\n":            2,
		"packages:\n  - !!str\n    1.10\n" + cat:        2,
		cat + "other: !custom x\nmore: !!str\n  true\n": 3,
		cat + "more: !!str\n  true\nother: !custom x\n": 3,
	} {
		w := strTag
		if strings.Contains(data, "!custom x\nmore") {
			w = why
		}
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), fmt.Sprintf("error: pnpm-workspace.yaml:%d: %s", line, w))
	}
	same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", "catalogs:\n  x:\n    zod: !!str 1.10\n    react: !!str '1.10'\n")), "pnpm-workspace.yaml:3=1.10 {catalog x}")
	for _, data := range []string{"catalog:\n  zod: !!str ^1.0.0\n", "catalog:\n  zod: !!str\n    ^1.0.0\n", "catalog: !!map\n  zod: ^1.0.0\n", cat + "packages: !!seq [a]\n", cat + "other: ! {a: 1}\n"} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), "pnpm-workspace.yaml:2=^1.0.0 {catalog default}")
	}
	for _, data := range []string{"%TAG ! tag:yaml.org,2002:\n---\ncatalog:\n  zod: !str ^1.0.0\n", "%TAG !e! tag:yaml.org,2002:\n---\ncatalog:\n  zod: !e!str ^1.0.0\n"} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), "pnpm-workspace.yaml:4=^1.0.0 {catalog default}")
	}
	const merge = "a merge key << under the non-specific tag !, with an anchor or as an explicit ? key, which the plugin's YAML reader merges and pnpm's loader may read as a key named <<; write << alone"
	for data, line := range map[string]int{
		"b: &b\n  zod: ^1.0.0\ncatalog:\n  ! <<: *b\n":                  4, // m02
		"b: &b\n  catalog:\n    zod: ^1.0.0\n! <<: *b\n":                4, // m09
		"b: &b {zod: ^1.0.0}\ncatalog: {x: y, ! <<: *b}\n":              2,
		"b: &b {zod: ^1.0.0}\ncatalog:\n  &m <<: *b\n":                  3,
		"b: &b {zod: ^1.0.0}\ncatalog: {<<: *b}\nc: {x: y, ! <<: *b}\n": 3,
		"b: &b {zod: ^1.0.0}\ncatalog:\n  ? <<\n  : *b\n":               3,
		"b: &b\n  catalog: {zod: ^1.0.0}\n? <<\n: *b\n":                 3,
		"b: &b {zod: ^1.0.0}\ncatalog:\n  ?\n    <<\n  : *b\n":          4,
		"b: &b {zod: ^1.0.0}\ncatalog:\n  ? << # c\n  : *b\n":           3,
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), fmt.Sprintf("error: pnpm-workspace.yaml:%d: %s", line, merge))
	}
	for _, data := range []string{
		"b: &b\n  zod: ^1.0.0\ncatalog:\n  <<: *b\n",
		"\ufeffb: &b\n  zod: ^1.0.0\ncatalog:\n  <<: *b\n",
		"b: &b\r\n  zod: ^1.0.0\r\ncatalog:\r\n  <<: *b\r\n",
		"b: &b\n  zod: ^1.0.0\ncatalog: {\"\u00e9\u00e9\": x, <<: *b}\n",
		"b: &b\n  zod: ^1.0.0\nc: {<<: *b}\ncatalog: {<<: *b}\n",
		"b: &b\n  zod: ^1.0.0\ncatalog:\n  !!str x: y\n  <<: *b\n",
		"b: &b\n  zod: ^1.0.0\ncatalog:\n  << : *b\n",
		"b: &b\n  zod: ^1.0.0\ncatalog: {? << : *b}\n",
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), "pnpm-workspace.yaml:2=^1.0.0 {catalog default}")
	}
	same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", "!!str catalog:\n  ! zod: ^1.0.0\n")), "pnpm-workspace.yaml:2=^1.0.0 {catalog default}")
}

// A catalog name or a package of a catalog that js-yaml types as other
// than a string when plain is refused at its line unless the file wrote it
// as a string: pnpm 10 read the catalog 1.10 as 1.1, 0o17 as 15,
// 2001-01-01 as a date's text, and refused ~ beside null as a repeated
// key. A key js-yaml keeps as a string, yes, on, 1_000 and 1:20 among
// them, reads as written, and so does a key quoted, a block scalar, under
// !!str or the non-specific ! on its text's line, or an alias of a quoted
// anchor, as pnpm 10 read each (pod, rows r01 to r17 of i431). A plain
// alias and a quoted key a merge key gives are refused, the last on the
// safe side.
// Each text's typing is js-yaml 4.3.3's (pnpm 10.26's loader), read in a
// pod; a text js-yaml keeps as a string that the check refuses too, such
// as -.5 or 1_000, is listed as refused. Planted breaks: jsTyped passing
// over a number; plainKey dropped from named, and from catalog; keys
// noting any key as quoted; quoted passing over the mapping; stringTagAt
// keeping a tag across a line break, taking a comment for the text, the
// file's end for an empty text, at a token and after spaces, and an anchor
// for a tag; merges left unset, and plainKey passing over them.
func TestAKeyJSYAMLTypesIsRefused(t *testing.T) {
	typed := map[string]string{"": "null", "~": "null", "null": "null", "Null": "null", "NULL": "null",
		"true": "a boolean", "True": "a boolean", "TRUE": "a boolean", "false": "a boolean", "False": "a boolean", "FALSE": "a boolean"}
	for _, n := range []string{"1", "-1", "+1", "0", "-0", "00", "017", "08", "0o17", "0b11", "0x1a", "0x1A", "-0x1", "+0x1", "-0b1", "-0o1",
		"1.", "1.0", "1.10", ".5", "1e3", "1E3", "1e+3", "1e-3", "1.5e3", "1.e3", "-1e3", ".inf", ".Inf", ".INF", "+.inf", "-.inf", ".nan", ".NaN",
		".NAN", "20010101", "1.2", "1_000", "-.5", "+.5", "._5", "1_"} {
		typed[n] = "a number"
	}
	for _, d := range []string{"2001-01-01", "2001-01-01t00:00:00Z", "2001-01-01T00:00:00Z", "2001-01-01 00:00:00", "2001-01-01T00:00:00.5+01:00", "2001-01-01 0:00:00", "2001-1-1"} {
		typed[d] = "a date"
	}
	for text, want := range typed {
		if got := jsTyped(text); got != want {
			t.Errorf("%q: got %q, js-yaml reads %s", text, got, want)
		}
	}
	for _, text := range []string{"0o8", "0O17", "0b2", "0B11", "0X1a", "0xG", "0x", "0b", "0o", "1e", "e3", ".e3", "1,000", "inf", "Infinity", ".iNf",
		"nan", "NaN", ".nAn", "nulL", "tRUE", "yes", "Yes", "no", "on", "off", "y", "n", "2001-01-01x", "1:20", "190:20:30", "zod", "react17",
		"v1", "1.2.3", "+", ".", "default", "old"} {
		if got := jsTyped(text); got != "" {
			t.Errorf("%q: got %q, js-yaml reads a string", text, got)
		}
	}
	for data, want := range map[string]string{
		"catalogs:\n  1.10:\n    zod: ^1.0.0\n":                           `error: pnpm-workspace.yaml:2: the catalog name "1.10", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  null:\n    zod: ^1.0.0\n  ~:\n    zod: ^2.0.0\n":    `error: pnpm-workspace.yaml:2: the catalog name "null", not quoted, is null to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  2001-01-01: {zod: ^1.0.0}\n":                        `error: pnpm-workspace.yaml:2: the catalog name "2001-01-01", not quoted, is a date to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalog:\n  zod: ^2.0.0\n  0o17: ^1.0.0\n":                       `error: pnpm-workspace.yaml:3: the package "0o17", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  x:\n    true: ^1.0.0\n":                             `error: pnpm-workspace.yaml:3: the package "true", not quoted, is a boolean to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  yes:\n    zod: ^1.0.0\n  1_0:\n    zod: ^2\n":       `error: pnpm-workspace.yaml:4: the catalog name "1_0", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  1:20:\n    zod: ^1.0.0\n":                           "pnpm-workspace.yaml:3=^1.0.0 {catalog 1:20}",
		"catalogs:\n  1:\n    zod: ^1.0.0\n":                              `error: pnpm-workspace.yaml:2: the catalog name "1", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"n: &n 1.10\ncatalogs:\n  *n : {zod: ^1.0.0}\n":                   `error: pnpm-workspace.yaml:3: the catalog name "1.10", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"b: &b {'1.10': {zod: ^1.0.0}}\ncatalogs:\n  <<: *b\n":            `error: pnpm-workspace.yaml:1: the catalog name "1.10", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  '1.10': {zod: ^1.0.0}\n  x: {1.10: ^2}\n":           `error: pnpm-workspace.yaml:3: the package "1.10", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`,
		"catalogs:\n  '1':\n    zod: ^1.0.0\n":                            "pnpm-workspace.yaml:3=^1.0.0 {catalog 1}",
		"catalogs:\n  \"1.10\":\n    zod: ^1.0.0\n":                       "pnpm-workspace.yaml:3=^1.0.0 {catalog 1.10}",
		"catalogs:\n  !!str 1.10:\n    zod: ^1.0.0\n":                     "pnpm-workspace.yaml:3=^1.0.0 {catalog 1.10}",
		"catalogs:\n  ? '1.10'\n  : {zod: ^1.0.0}\n":                      "pnpm-workspace.yaml:3=^1.0.0 {catalog 1.10}",
		"catalogs:\n  ? |-\n    1.10\n  : {zod: ^1.0.0}\n":                "pnpm-workspace.yaml:4=^1.0.0 {catalog 1.10}",
		"n: &n '1.10'\ncatalogs:\n  *n : {zod: ^1.0.0}\n":                 "pnpm-workspace.yaml:3=^1.0.0 {catalog 1.10}",
		"catalogs:\n  &a '1.10': {zod: ^1.0.0}\n":                         "pnpm-workspace.yaml:2=^1.0.0 {catalog 1.10}",
		"catalogs:\n  'null': {zod: ^1.0.0}\n  '~': {zod: ^2.0.0}\n":      "pnpm-workspace.yaml:2=^1.0.0 {catalog null}\npnpm-workspace.yaml:3=^2.0.0 {catalog ~}",
		"catalogs: {'1.10': {zod: ^1.0.0}, '2001-01-01': {react: ^2}}\n":  "pnpm-workspace.yaml:1=^1.0.0 {catalog 1.10}",
		"catalog:\n  '0o17': ^1.0.0\n  \"true\": ^1.0.0\n  zod: ^2.0.0\n": "pnpm-workspace.yaml:4=^2.0.0 {catalog default}",
		"catalogs:\n  on:\n    zod: ^1.0.0\n":                             "pnpm-workspace.yaml:3=^1.0.0 {catalog on}",
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), want)
	}
	// A tag on the line above a plain key's text: js-yaml drops it (pod
	// rows a01, a06 to a08, a26, a34 of i431's fix round; a19 for a
	// package); a key quoted, literal or folded below its tag, or with its
	// text on the tag's line, keeps it (a02 to a05, a09, a14 to a17). A flow
	// mapping keeps it too (a10), and an alias of a tagged anchor on one
	// line reads (a13); both are refused on the safe side.
	notQuoted := `error: pnpm-workspace.yaml:%d: the catalog name "1.10", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`
	for data, line := range map[string]int{
		"catalogs:\n  ? !!str\n    1.10\n  : {zod: ^1.0.0}\n":                        2,
		"catalogs:\n  ? !!str # c\n    1.10\n  : {zod: ^1.0.0}\n":                    2,
		"catalogs:\n  ? &a !!str\n    1.10\n  : {zod: ^1.0.0}\n":                     2,
		"catalogs:\n  ? !!str &a\n    1.10\n  : {zod: ^1.0.0}\n":                     2,
		"catalogs:\n  ? !!str\n\n    1.10\n  : {zod: ^1.0.0}\n":                      2,
		"catalogs:\n  ? !<tag:yaml.org,2002:str>\n    1.10\n  : {zod: ^1.0.0}\n":     2,
		"catalogs:\n  ? !!str\r\n    1.10\n  : {zod: ^1.0.0}\n":                      2,
		"catalogs:\n  ? !!str\n    1.10\n  : {zod: ^1.0.0}\n  ? !!str 1.1\n  : {}\n": 2,
		"catalogs: {? !!str\n    1.10 : {zod: ^1.0.0}}\n":                            1,
		"x: &a !!str 1.10\ncatalogs:\n  *a : {zod: ^1.0.0}\n":                        3,
		"catalogs:\n  ? !!str\n    1.10\n  : !!map\n    zod: ^1.0.0\n":               2,
		"catalogs:\n  ? !\n    1.10\n  : {zod: ^1.0.0}\n":                            2,
		"catalogs:\n  &a 1.10: {zod: ^1.0.0}\n":                                      2,
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), fmt.Sprintf(notQuoted, line))
	}
	same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", "x: &a !!str\n  1.10\ncatalogs:\n  *a : {zod: ^1.0.0}\n")),
		"error: pnpm-workspace.yaml:1: a value under the tag !!str on the line above its text, which pnpm's YAML loader drops there and reads the text as no string, such as 1.10 as a number; quote the value instead")
	for _, data := range []string{"catalogs:\n  ? !!str", "catalogs:\n  ? !!str  "} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)),
			`error: pnpm-workspace.yaml:2: the catalog name "", not quoted, is null to pnpm's YAML loader, which pnpm may read under another name; quote it`)
	}
	same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", "catalogs:\n  x:\n    ? !!str\n      1.10\n    : ^1.0.0\n    zod: ^2\n")),
		`error: pnpm-workspace.yaml:3: the package "1.10", not quoted, is a number to pnpm's YAML loader, which pnpm may read under another name; quote it`)
	for data, line := range map[string]int{
		"catalogs:\n  ? !!str\n    '1.10'\n  : {zod: ^1.0.0}\n":       4,
		"catalogs:\n  ? !!str\n    \"1.10\"\n  : {zod: ^1.0.0}\n":     4,
		"catalogs:\n  ? !!str\n    |-\n    1.10\n  : {zod: ^1.0.0}\n": 5,
		"catalogs:\n  ? !!str\n    >-\n    1.10\n  : {zod: ^1.0.0}\n": 5,
		"catalogs:\n  ? !!str 1.10\n  : {zod: ^1.0.0}\n":              3,
		"catalogs:\n  ? !!str\t1.10\n  : {zod: ^1.0.0}\n":             3,
		"catalogs:\n  ? !!str &a 1.10\n  : {zod: ^1.0.0}\n":           3,
		"catalogs:\n  ? &a\n    !!str 1.10\n  : {zod: ^1.0.0}\n":      4,
		"catalogs:\n  !!str 1.10 : {zod: ^1.0.0}\n":                   2,
		"catalogs:\n  ! 1.10: {zod: ^1.0.0}\n":                        2,
		"catalogs:\n  ? !\n    '1.10'\n  : {zod: ^1.0.0}\n":           4,
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), fmt.Sprintf("pnpm-workspace.yaml:%d=^1.0.0 {catalog 1.10}", line))
	}
	// A quoted key js-yaml would type, in a mapping with a merge key: a
	// merged plain key of its text is a second key to js-yaml, which
	// yaml.v3's merge drops (b01, b02, b05 to b07: pnpm read the catalog
	// 1.1 beside '1.10'). Refused wherever the merge stands and whatever it
	// brings (b03, b04, b08 on the safe side); a merge beside keys js-yaml
	// keeps as strings reads (b10).
	besideMerge := `error: pnpm-workspace.yaml:%d: the %s "%s" is quoted in a mapping with a merge key <<, and a merged %[3]s, not quoted, is a number to pnpm's YAML loader, which keeps it as another key where the plugin's reader drops it; write the merged keys out`
	for data, want := range map[string]string{
		"b: &b {1.10: {zod: ^2.0.0}}\ncatalogs:\n  '1.10': {zod: ^1.0.0}\n  <<: *b\n":                                 fmt.Sprintf(besideMerge, 3, "catalog name", "1.10"),
		"b: &b {1.10: {zod: ^2.0.0}}\ncatalogs:\n  <<: *b\n  '1.10': {zod: ^1.0.0}\n":                                 fmt.Sprintf(besideMerge, 4, "catalog name", "1.10"),
		"catalogs:\n  '1.10': {zod: ^1.0.0}\n  <<: {1.10: {zod: ^2.0.0}}\n":                                           fmt.Sprintf(besideMerge, 2, "catalog name", "1.10"),
		"b: &b {1.10: ^2.0.0}\ncatalog:\n  '1.10': ^1.0.0\n  <<: *b\n  zod: ^3\n":                                     fmt.Sprintf(besideMerge, 3, "package", "1.10"),
		"b: &b {1.10: {zod: ^2.0.0}}\nc: &c {x: {zod: ^3.0.0}}\ncatalogs:\n  '1.10': {zod: ^1.0.0}\n  <<: [*c, *b]\n": fmt.Sprintf(besideMerge, 4, "catalog name", "1.10"),
		"b: &b {1.10: {zod: ^2.0.0}}\ncatalogs:\n  '1.1': {zod: ^1.0.0}\n  <<: *b\n":                                  fmt.Sprintf(besideMerge, 3, "catalog name", "1.1"),
		"b: &b {x: {zod: ^2.0.0}}\ncatalogs:\n  '1.10': {zod: ^1.0.0}\n  <<: *b\n":                                    fmt.Sprintf(besideMerge, 3, "catalog name", "1.10"),
		"b: &b {x: {zod: ^2.0.0}}\ncatalogs:\n  'y': {zod: ^1.0.0}\n  <<: *b\n":                                       "pnpm-workspace.yaml:3=^1.0.0 {catalog y}\npnpm-workspace.yaml:1=^2.0.0 {catalog x}",
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), want)
	}
}

// The cursor finds a merge key's << at the line and column yaml.v3 gives,
// counting columns in runes from 1 past a byte order mark, and refuses a place before one it reached, a
// column past its line's end and a line past the file's end, each of which
// refuses the key. Planted breaks: seek's check of a place behind it
// dropped; nextRune running past a line break; a line's first column
// counted 0; the byte order mark counted; a rune counted one byte.
func TestTheCursorReachesOnlyForward(t *testing.T) {
	c := newCursor([]byte("a: 1\n\u00e9: {<<: *b}\nc: 2\n"))
	if c.plainAt(2, 4) {
		t.Error("the { at line 2, column 4: taken for <<")
	}
	if !c.plainAt(2, 5) {
		t.Error("the << at line 2, column 5, after a two byte rune: not found")
	}
	if c.plainAt(1, 1) || c.plainAt(2, 1) {
		t.Error("a place before the cursor: found")
	}
	if c.plainAt(3, 9) {
		t.Error("a column past line 3's end: found")
	}
	if newCursor([]byte("a: 1\n<<: *b\n")).plainAt(1, 6) {
		t.Error("a column past line 1's end, where line 2's << is: found")
	}
	if !newCursor([]byte("\ufeff<<: *b\n")).plainAt(1, 1) {
		t.Error("the << after a byte order mark: not found")
	}
	if newCursor([]byte("a: 1\n")).plainAt(4, 1) {
		t.Error("a line past the file's end: found")
	}
}

// jsTyped types every plain key js-yaml 4.3.3 types: of the 116 texts of
// the YAML reader's key corpus, each one js-yaml loaded in a pod as no
// string, or named by another text, such as True (true), ~ (null), 010
// (10) or 2001-01-01 (a date), and of the texts it reads as written only
// those the widened patterns take on the safe side. Planted breaks:
// jsTimestamp matching nothing; jsNumber without its 0x form.
func TestJSTypedTypesEveryKeyJSYAMLTypes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "extract", "yaml", "testdata", "keys", "js-yaml.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	var over []string
	for line := range strings.Lines(string(data)) {
		var row []string
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if strings.HasPrefix(row[0], "#") {
			continue
		}
		rows++
		typed := row[1] != "string" || row[2] != row[0]
		switch {
		case typed && jsTyped(row[0]) == "":
			t.Errorf("the key %q, which js-yaml loads as the %s %q, is no type to jsTyped", row[0], row[1], row[2])
		case !typed && jsTyped(row[0]) != "":
			over = append(over, row[0])
		}
	}
	slices.Sort(over)
	want := "+.5 -.5 0_1 0b_1 0x_1 1_ 1_000 1_000.5 1__0 1e400 2001-1-1 685.230_15e+03"
	if rows != 116 || strings.Join(over, " ") != want {
		t.Errorf("replayed %d rows, typed on the safe side %q; want 116 and %q", rows, strings.Join(over, " "), want)
	}
}
