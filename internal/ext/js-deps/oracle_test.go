package jsdeps

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The plugin is compared with each tool through corpora of generated
// projects and what the tool read from each (extracttest.OracleCase): pnpm
// 10's own catalog code over a workspace file and a package.json, Bun
// 1.3.4's bun pm ls over a bun.lock, and Deno 1.46.3, 2.2.12 and 2.6.0,
// each resolving a deno.json's imports from the registries and writing
// deno.lock versions 3, 4 and 5. None of the tools is in the CI image, so
// the oracles are programs of their own in testdata/oracle, run each in
// its tool's image, and the corpora are committed. They are written again
// in two steps, the inputs and then the tools' readings:
//
//	ERRATA_JSDEPS_ORACLE=<dir> go test ./internal/ext/js-deps -run TestRegenerateOracleCorpora
//	# for each corpus c, in <dir>/c the oracle over the inputs 0, 1, ... in order:
//	#   pnpm: (cd testdata/oracle/pnpm && npm install) in node:24, NODE_PATH=<its node_modules> node oracle.mjs ...
//	#   bun: sh oracle.sh ... in oven/bun:1.3.4
//	#   deno-<v>: sh oracle.sh <v> ... in denoland/deno:<v>
//	# each writing its lines to <dir>/c.results
//	ERRATA_JSDEPS_ORACLE=<dir> go test ./internal/ext/js-deps -run TestRegenerateOracleCorpora

// corpus is one corpus: its name, the seed of its inputs and how many.
type corpus struct {
	name  string
	seed  uint64
	cases int
	gen   func(*rand.Rand) string
}

var corpora = []corpus{
	{"pnpm", 81, extracttest.OracleCases, pnpmInput},
	{"bun", 82, extracttest.OracleCases, bunInput},
	{"deno-1.46.3", 83, 40, denoInput},
	{"deno-2.2.12", 84, 40, denoInput},
	{"deno-2.6.0", 85, 40, denoInput},
}

func (c corpus) path() string { return "testdata/oracle/" + c.name + ".json" }

// inputs are the corpus's files, drawn from a generator seeded with seed.
func (c corpus) inputs() []string {
	r := rand.New(rand.NewPCG(c.seed, c.seed))
	out := make([]string, c.cases)
	for i := range out {
		out[i] = c.gen(r)
	}
	return out
}

// TestRegenerateOracleCorpora writes each corpus's inputs to the directory
// ERRATA_JSDEPS_ORACLE names, or, where the oracle's results are there
// beside them, writes the corpus from them.
func TestRegenerateOracleCorpora(t *testing.T) {
	dir := os.Getenv("ERRATA_JSDEPS_ORACLE")
	if dir == "" {
		t.Skip("set ERRATA_JSDEPS_ORACLE to write the oracle corpora again")
	}
	for _, c := range corpora {
		inputs := c.inputs()
		results := filepath.Join(dir, c.name+".results")
		if _, err := os.Stat(results); err == nil {
			// The results are each oracle's lines, in the inputs' order;
			// WriteCorpus hands the command the inputs, which cat passes over.
			extracttest.WriteCorpus(t, c.path(), inputs, "sh", "-c", `cat "$0"`, results)
			continue
		}
		in := filepath.Join(dir, c.name)
		if err := os.MkdirAll(in, 0o700); err != nil {
			t.Fatal(err)
		}
		for i, s := range inputs {
			if err := os.WriteFile(filepath.Join(in, strconv.Itoa(i)), []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("wrote %d inputs to %s; run the oracle over them into %s", len(inputs), in, results)
	}
}

// pick is one of xs.
func pick[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

// The pieces of a generated workspace: the packages a catalog names, as
// YAML writes a key, the ranges it gives, as YAML writes a scalar, among
// them each that pnpm refuses or types other than as a string, and the
// names of catalogs.
var (
	pnpmKeys   = []string{"zod", "zod", "react", "'react'", `"left"`, "'@s/p'"}
	pnpmRanges = []string{"^3.22.0", "3.20.0", "'~1.2'", `"1.x"`, "3", "3.1", "true", "null", "''", "latest", "workspace:*",
		"link:../x", "file:x.tgz", "'catalog:'", "'catalog:old'", "2024-01-01", ">=1 <2", "'>=1 <2'", "&a ^1", "*a", "!!str 3",
		"|\n    ^4", "~", "^3 # c", "'^3' # c", `"^3"`, "1.2.3-beta.1"}
	pnpmCatalogNames = []string{"old", "new", "default", "react17", "'a b'", "'1'"}
	pnpmRefs         = []string{"catalog:", "catalog:old", "catalog: new ", "catalog:default", "catalog:missing", "^1",
		"catalog: old", `catalog:\u0085old`, "catalog:react17", "catalog:1", "catalog:a b", "latest"}
)

// pnpmInput is a workspace file, a line @@@@ and a package.json.
func pnpmInput(r *rand.Rand) string {
	var b strings.Builder
	if r.IntN(3) == 0 {
		b.WriteString(pick(r, "packages:\n  - packages/*\n", "packages: [a]\n", "packages: a\n", "packages: [1]\n", "packages:\n"))
	}
	if r.IntN(4) != 0 {
		b.WriteString("catalog:" + pnpmCatalog(r, "  "))
	}
	if r.IntN(2) == 0 {
		b.WriteString("catalogs:")
		if r.IntN(6) == 0 {
			b.WriteString(pick(r, " []\n", " 1\n", "\n"))
		} else {
			b.WriteString("\n")
			for range 1 + r.IntN(3) {
				b.WriteString("  " + pick(r, pnpmCatalogNames...) + ":" + pnpmCatalog(r, "    "))
			}
		}
	}
	b.WriteString("\n@@@@\n")
	pkg := map[string]map[string]string{}
	for _, section := range []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"} {
		if r.IntN(2) == 0 {
			continue
		}
		pkg[section] = map[string]string{}
		for range 1 + r.IntN(3) {
			ref := pick(r, pnpmRefs...)
			if strings.Contains(ref, `\u`) {
				ref, _ = strconv.Unquote(`"` + ref + `"`)
			}
			pkg[section][pick(r, "zod", "react", "left", "@s/p")] = ref
		}
	}
	data, _ := json.Marshal(pkg)
	b.Write(data)
	return b.String()
}

// pnpmCatalog is a catalog's value after its key's colon, at indent: a
// block or a flow mapping of entries, or a value pnpm refuses or reads as
// none.
func pnpmCatalog(r *rand.Rand, indent string) string {
	switch r.IntN(10) {
	case 0:
		return pick(r, "\n", " []\n", " 3\n", " ~\n", " {}\n")
	case 1:
		var parts []string
		for range 1 + r.IntN(2) {
			parts = append(parts, pick(r, pnpmKeys...)+": "+pick(r, "^1", "'2.0.0'", "3", `"x"`))
		}
		return " {" + strings.Join(parts, ", ") + "}\n"
	}
	var b strings.Builder
	b.WriteString(pick(r, "\n", " # c\n"))
	for range 1 + r.IntN(3) {
		b.WriteString(indent + pick(r, pnpmKeys...) + ": " + strings.ReplaceAll(pick(r, pnpmRanges...), "\n", "\n"+indent) + "\n")
	}
	return b.String()
}

// The pieces of a generated bun.lock: the entries' keys and what each
// resolved to, among them one Bun cannot read.
var (
	bunKeys     = []string{"zod", "zod", "zod-old", "left", "@s/p", "\\u007aod", "l\\u0065ft"}
	bunResolved = []string{`"zod@3.25.76"`, `"zod@1.0.0-beta.1"`, `"zod@github:o/r#abc1234"`, `"zod@https://example.com/z.tgz"`,
		`"left@1.2.3"`, `"left@workspace:pk/left"`, `"@s/p@2.0.0"`, `"zod@npm:x"`, `"zod"`, `1`, `"zod@3.0.0"`}
)

// bunInput is a bun.lock of a root workspace that depends on each entry,
// so bun pm ls lists each, in Bun's JSONC with comments and trailing
// commas here and there.
func bunInput(r *rand.Rand) string {
	comma := func() string { return pick(r, "", "", ",") }
	keys := []string{}
	var entries []string
	for range r.IntN(5) {
		k := pick(r, bunKeys...)
		keys = append(keys, k)
		res := pick(r, bunResolved...)
		rest := `, "", {}, "sha512-x"`
		switch {
		case strings.Contains(res, "workspace:"):
			rest = ""
		case strings.Contains(res, "github:"):
			rest = `, {}, "o-r-abc1234"`
		case strings.Contains(res, "https:"):
			rest = `, {}`
		}
		if r.IntN(8) == 0 {
			rest = pick(r, ``, `, {}`, `, "", {}, "sha512-x"`, `, {}, "x"`, `, "", "", "x"`, `, "", {}, "x", "y"`)
		}
		entry := "[" + res + rest + comma() + "]"
		if r.IntN(25) == 0 {
			entry = pick(r, `"zod@1"`, "[]", "{}")
		}
		entries = append(entries, `    "`+k+`": `+entry)
	}
	deps := make([]string, len(keys))
	for i, k := range keys {
		deps[i] = `"` + k + `": "*"`
	}
	version := pick(r, "1", "1", "1", "0", "2", `"1"`, "")
	var b strings.Builder
	b.WriteString(pick(r, "{\n", "{\n  // a comment\n", "{\n  /* a\n  comment */\n", "\ufeff{\n"))
	if version != "" {
		b.WriteString(`  "lockfileVersion": ` + version + ",\n")
	}
	b.WriteString(`  "workspaces": {"": {"name": "o", "dependencies": {` + strings.Join(deps, ", ") + "}}},\n")
	b.WriteString(`  "packages": {` + "\n" + strings.Join(entries, ",\n") + comma() + "\n  }" + comma() + "\n}\n")
	return b.String()
}

// The imports of a generated deno.json, each a key and what it maps to.
var denoImports = [][2]string{
	{"zod", "npm:zod@^3.22.0"}, {"zod", "npm:zod@3.24.1"}, {"z", "npm:/zod@~3.23.0"}, {"zod", "npm:zod"},
	{"ms", "npm:ms@^2.1.0"}, {"ms", "npm:ms@2.1.2"}, {"react-dom", "npm:react-dom@18.3.1"}, {"react", "npm:react@18"},
	{"@std/assert", "jsr:@std/assert@^1.0.0"}, {"@std/assert", "jsr:@std/assert@1.0.13"}, {"@std/path", "jsr:@std/path@1"},
	{"p", "jsr:/@std/path@^1.0.0"}, {"zm", "npm:zod@3.25.76/mini"},
}

// denoInput is a deno.json of one to four imports, written as JSON, which
// the oracle reads to write the module that imports each.
func denoInput(r *rand.Rand) string {
	seen := map[string]bool{}
	var parts []string
	for range 1 + r.IntN(4) {
		im := pick(r, denoImports...)
		if seen[im[0]] {
			continue
		}
		seen[im[0]] = true
		parts = append(parts, fmt.Sprintf("    %q: %q", im[0], im[1]))
	}
	return "{\n  \"imports\": {\n" + strings.Join(parts, ",\n") + "\n  }\n}\n"
}

// readAll is what an entry of each of names reads in files, a value as
// shown says, keyed by the name.
func readAll(t *testing.T, names []string, files ...wire.File) map[string]wire.ExtractReply {
	t.Helper()
	out := map[string]wire.ExtractReply{}
	for _, n := range names {
		b, ok := builds[n]
		if !ok {
			b = ext.Build(t, `{"name": `+strconv.Quote(n)+`}`)
			builds[n] = b
		}
		out[n] = ext.ExtractBuilt(t, b, files...)
	}
	return out
}

// builds are the build results of the names the corpora read, each built
// once: a corpus reads each of thousands of cases for every name.
var builds = map[string]wire.Built{}

// sorted is es, each entry as JSON, sorted.
func sorted(es [][]string) []string {
	out := []string{}
	for _, e := range es {
		b, _ := json.Marshal(e)
		out = append(out, string(b))
	}
	slices.Sort(out)
	return out
}

// btoi is 1 for true and 0 for false.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// unquoted is a value's text as the tool writes the range: "" for the
// empty one the plugin writes as "".
func unquoted(v wire.Value) string {
	if *v.Text == `""` {
		return ""
	}
	return *v.Text
}

// Every workspace of the pnpm corpus reads as pnpm 10 reads it: the range
// each catalog gives each package, and what each catalog: range of the
// package.json resolves to, are pnpm's, and the plugin refuses the
// workspace files pnpm refuses and the package whose catalog range pnpm
// finds misconfigured. It refuses on its own a workspace file with a
// quoted catalog name pnpm reads, such as '1' (ownPnpm). Planted break:
// named reading no catalog of catalogs:.
func TestPnpmAgreesWithPnpm(t *testing.T) {
	c := corpora[0]
	names := []string{"zod", "react", "left", "@s/p"}
	compared, refused, own := 0, 0, 0
	for i, oc := range extracttest.ReadCorpus(t, c.path(), c.inputs()) {
		ws, pkg, _ := strings.Cut(oc.Input, "\n@@@@\n")
		replies := readAll(t, names, accepttest.File("pnpm-workspace.yaml", ws), accepttest.File("package.json", pkg))
		if e := replies[names[0]].Error; e != nil && oc.Refused == "" && ownPnpm(*e) {
			own++
			continue
		}
		var got [][]string
		misconfigured := map[string]bool{}
		for _, e := range oc.Entries {
			if e[0] == "ref" && e[2] == "misconfiguration" {
				misconfigured[e[1]] = true
			}
		}
		for _, n := range names {
			reply := replies[n]
			switch {
			case reply.Error != nil && oc.Refused == "" && !misconfigured[n]:
				t.Errorf("case %d: pnpm reads %s and the plugin refuses it: %s\n%s", i, n, *reply.Error, oc.Input)
			case reply.Error == nil && (oc.Refused != "" || misconfigured[n]):
				t.Errorf("case %d: pnpm refuses %s (%s) and the plugin reads %q\n%s", i, n, oc.Refused, shown(reply), oc.Input)
			case reply.Error != nil:
				refused++
				got = append(got, []string{"ref", n, "misconfiguration"})
			}
			for _, v := range reply.Values {
				if v.File != "pnpm-workspace.yaml" {
					continue
				}
				name, _, ref := strings.Cut(strings.TrimPrefix(*v.Condition, "catalog "), " of ")
				if ref {
					got = append(got, []string{"ref", n, name, unquoted(v)})
				} else {
					got = append(got, []string{"catalog", name, n, unquoted(v)})
				}
			}
		}
		if oc.Refused != "" {
			continue
		}
		// A package whose read is refused has no values at all, and pnpm
		// names each misconfigured range once a range: so the plugin is held
		// to one refusal of each package pnpm finds misconfigured, and to
		// pnpm's values of every other.
		var want [][]string
		for _, e := range oc.Entries {
			if pkg := e[1+btoi(e[0] == "catalog")]; !misconfigured[pkg] || e[0] == "ref" && e[2] == "misconfiguration" {
				want = append(want, e)
			}
		}
		if g, w := slices.Compact(sorted(got)), slices.Compact(sorted(want)); !slices.Equal(g, w) {
			t.Errorf("case %d: the plugin reads\n\t%s\npnpm\n\t%s\n%s", i, strings.Join(g, "\n\t"), strings.Join(w, "\n\t"), oc.Input)
		}
		compared += len(got)
	}
	t.Logf("%d values and refusals compared, %d refused by both, %d workspace files by the plugin alone", compared, refused, own)
}

// ownPnpm reports whether failed is the plugin's own refusal of a
// workspace file pnpm reads: a key whose text js-yaml types as other than
// a string when plain, which the plugin refuses quoted too (plainKey).
func ownPnpm(failed string) bool {
	return strings.Contains(failed, "the plugin cannot tell a quoted key")
}

// Every bun.lock of the Bun corpus reads as Bun 1.3.4 reads it: each entry
// Bun lists, by its key, with the version it lists, and the plugin refuses
// each file Bun refuses. An entry of a package of the repository's own,
// whose resolution starts workspace:, the plugin passes over by design,
// and it refuses on its own a file Bun reads apart from JSON (ownBun).
// Planted breaks: bunVersion taking version 2; bunShape taking an entry
// with one item fewer.
func TestBunAgreesWithBun(t *testing.T) {
	c := corpora[1]
	names := []string{"zod", "left", "@s/p"}
	compared, refused, own := 0, 0, 0
	for i, oc := range extracttest.ReadCorpus(t, c.path(), c.inputs()) {
		replies := readAll(t, names, accepttest.File("bun.lock", oc.Input))
		got := [][]string{}
		failed := ""
		for _, n := range names {
			if e := replies[n].Error; e != nil {
				failed = *e
			}
			for _, v := range replies[n].Values {
				got = append(got, []string{*v.Key, *v.Text})
			}
		}
		switch {
		case oc.Refused != "" && failed == "":
			t.Errorf("case %d: Bun refuses it (%s) and the plugin reads %q\n%s", i, oc.Refused, got, oc.Input)
			continue
		case oc.Refused == "" && ownBun(failed):
			own++
			continue
		case oc.Refused == "" && failed != "":
			t.Errorf("case %d: Bun reads %q and the plugin refuses it: %s\n%s", i, oc.Entries, failed, oc.Input)
			continue
		case oc.Refused != "":
			refused++
			continue
		}
		want := [][]string{}
		for _, e := range oc.Entries {
			if !local(e[1]) {
				want = append(want, e)
			}
		}
		if g, w := sorted(got), sorted(want); !slices.Equal(g, w) {
			t.Errorf("case %d: the plugin reads %s, Bun %s\n%s", i, g, w, oc.Input)
		}
		compared += len(got)
	}
	t.Logf("%d entries compared, %d files refused by both, %d by the plugin alone", compared, refused, own)
}

// Every project of the Deno corpora reads as Deno resolved it: for each
// package a deno.json imports, the versions the deno.lock Deno wrote gives
// it are those Deno resolved, in lockfile versions 3, 4 and 5; and each
// import's package and range are those Deno 1.46 wrote in the version 3
// lock's workspace dependencies, which keep a range as the import writes
// it (Deno 2 writes ~3.23.0 as 3.23 and no range as *). Planted break: denoSpecifier ending a
// range at its @.
func TestDenoAgreesWithDeno(t *testing.T) {
	names := []string{"zod", "ms", "react-dom", "react", "@std/assert", "@std/path"}
	for _, c := range corpora[2:] {
		compared := 0
		for i, oc := range extracttest.ReadCorpus(t, c.path(), c.inputs()) {
			if oc.Refused != "" || len(oc.Entries) == 0 || oc.Entries[0][0] != "lock" {
				t.Errorf("%s case %d: Deno wrote no lock (%s)", c.name, i, oc.Refused)
				continue
			}
			lock := oc.Entries[0][1]
			resolved := map[string][]string{}
			for _, e := range oc.Entries[1:] {
				resolved[e[0]+" "+e[1]] = append(resolved[e[0]+" "+e[1]], e[2])
			}
			replies := readAll(t, names, accepttest.File("deno.json", oc.Input), accepttest.File("deno.lock", lock))
			var ranges, direct [][]string
			for _, n := range names {
				imported := map[string]bool{}
				var locked []string
				for _, v := range replies[n].Values {
					if v.File == "deno.json" {
						imported[*v.Condition] = true
						ranges = append(ranges, []string{*v.Condition, n, unquoted(v)})
					}
				}
				for _, v := range replies[n].Values {
					if v.File == "deno.lock" && imported[*v.Condition] {
						locked = append(locked, *v.Condition+" "+*v.Text)
					}
				}
				var want []string
				for reg := range imported {
					for _, ver := range resolved[reg+" "+n] {
						want = append(want, reg+" "+ver)
					}
				}
				slices.Sort(locked)
				locked = slices.Compact(locked)
				slices.Sort(want)
				if !slices.Equal(locked, want) {
					t.Errorf("%s case %d: the plugin reads %s at %q in the lock, Deno resolved %q\n%s\n%s", c.name, i, n, locked, want, oc.Input, lock)
				}
				compared += len(locked)
			}
			if !strings.HasPrefix(c.name, "deno-1.") {
				continue
			}
			direct = workspaceDependencies(t, lock)
			if g, w := sorted(ranges), sorted(direct); !slices.Equal(slices.Compact(g), slices.Compact(w)) {
				t.Errorf("%s case %d: the plugin reads the imports %s, Deno %s\n%s", c.name, i, g, w, oc.Input)
			}
		}
		t.Logf("%s: %d versions compared", c.name, compared)
	}
}

// ownBun reports whether failed is one of the plugin's own refusals of a
// bun.lock Bun reads: a \u escape, which Bun keeps as written in a key,
// and a key written twice, where readers differ on which one counts.
func ownBun(failed string) bool {
	return strings.Contains(failed, `a \u escape`) || strings.Contains(failed, "is repeated")
}

// workspaceDependencies is each direct dependency a deno.lock records, as
// [registry, package, range], read with encoding/json and split at the
// last @ that follows the name, the oracle's own reading.
func workspaceDependencies(t *testing.T, lock string) [][]string {
	t.Helper()
	var l struct {
		Workspace struct {
			Dependencies []string `json:"dependencies"`
		} `json:"workspace"`
	}
	if err := json.Unmarshal([]byte(lock), &l); err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, d := range l.Workspace.Dependencies {
		reg, rest, _ := strings.Cut(d, ":")
		at := strings.LastIndexByte(rest, '@')
		if at <= 0 {
			out = append(out, []string{reg, rest, ""})
			continue
		}
		out = append(out, []string{reg, rest[:at], rest[at+1:]})
	}
	return out
}
