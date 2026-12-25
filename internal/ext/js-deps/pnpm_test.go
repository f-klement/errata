package jsdeps

import (
	"fmt"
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
// shape, and over !!int; keyRefused passing over a tagged key, and over a
// merge key under !; keys walking values as keys; firstTag taking the
// later line.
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
		"b: !custom x\n!!seq a: 1\n" + cat:                                   1,
	} {
		same(t, read(t, "zod", accepttest.File("pnpm-workspace.yaml", data)), fmt.Sprintf("error: pnpm-workspace.yaml:%d: %s", line, why))
	}
	for _, data := range []string{"catalog:\n  zod: !!str ^1.0.0\n", "catalog: !!map\n  zod: ^1.0.0\n", cat + "packages: !!seq [a]\n", cat + "other: ! {a: 1}\n"} {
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
// than a string when plain is refused, quoted or not, at its line: pnpm
// 10 read the catalog 1.10 as 1.1, 0o17 as 15, 2001-01-01 as a date's
// text, and refused ~ beside null as a repeated key. A key js-yaml keeps
// as a string, yes, on, 1_000 and 1:20 among them, reads as written.
// Each text's typing is js-yaml 4.3.3's (pnpm 10.26's loader), read in a
// pod; a text js-yaml keeps as a string that the check refuses too, such
// as -.5 or 1_000, is listed as refused. Planted breaks: jsTyped passing
// over a number; plainKey dropped from named, and from catalog.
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
		"catalogs:\n  1.10:\n    zod: ^1.0.0\n":                        `error: pnpm-workspace.yaml:2: the catalog name "1.10" is a number to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalogs:\n  null:\n    zod: ^1.0.0\n  ~:\n    zod: ^2.0.0\n": `error: pnpm-workspace.yaml:2: the catalog name "null" is null to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalogs:\n  '1':\n    zod: ^1.0.0\n":                         `error: pnpm-workspace.yaml:2: the catalog name "1" is a number to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalogs:\n  2001-01-01: {zod: ^1.0.0}\n":                     `error: pnpm-workspace.yaml:2: the catalog name "2001-01-01" is a date to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalog:\n  zod: ^2.0.0\n  0o17: ^1.0.0\n":                    `error: pnpm-workspace.yaml:3: the package "0o17" is a number to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalogs:\n  x:\n    true: ^1.0.0\n":                          `error: pnpm-workspace.yaml:3: the package "true" is a boolean to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalogs:\n  yes:\n    zod: ^1.0.0\n  1_0:\n    zod: ^2\n":    `error: pnpm-workspace.yaml:4: the catalog name "1_0" is a number to pnpm's YAML loader when it is not quoted, which pnpm reads under another name; the plugin cannot tell a quoted key, so rename it`,
		"catalogs:\n  1:20:\n    zod: ^1.0.0\n":                        "pnpm-workspace.yaml:3=^1.0.0 {catalog 1:20}",
		"catalogs:\n  on:\n    zod: ^1.0.0\n":                          "pnpm-workspace.yaml:3=^1.0.0 {catalog on}",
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
