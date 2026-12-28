package rustframework

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// tv is a generated value of a Tauri configuration: a scalar written the
// same in JSON, JSON5 and TOML, or in JSON5 alone, a null, a list or a
// table of keys in order.
type tv struct {
	scalar, json5 string // json5 is the JSON5 spelling when it differs
	null          bool
	isList        bool
	list          []tv
	keys          []string
	vals          []tv
	table         bool
}

var (
	tauriScalars = []tv{{scalar: `"a"`}, {scalar: `"com.example.app"`}, {scalar: `"é"`}, {scalar: `""`}, {scalar: "1"}, {scalar: "800"},
		{scalar: "-2"}, {scalar: "1.5"}, {scalar: "true"}, {scalar: "false"},
		{scalar: "16", json5: "0x10"}, {scalar: `"q"`, json5: "'q'"}, {scalar: "5", json5: "+5"}, {scalar: "0.5", json5: ".5"},
		{scalar: "0", json5: "Infinity"}, {scalar: "0", json5: "NaN"}, {scalar: "1", json5: "1e400"}}
	tauriVersions = []string{"1.2.3", "1.2.3-beta.1+b.01", "01.2.3", "v1.2.3", "1.2", "../package.json", "package.json", "1.0.0-0", "1.0.0-01"}
	tauriKeys     = []string{"identifier", "productName", "product-name", "app", "build", "plugins", "x"}
	tauriAppKeys  = []string{"windows", "security", "withGlobalTauri"}
	tauriQueries  = []string{"identifier", "productName", "product-name", "version", "app", "app.windows", "app.windows.0.title",
		"app.windows.0.width", "app.windows.1.title", "app.security.csp", "app.security.freezePrototype", "app.withGlobalTauri",
		"build.devUrl", "plugins.x.y", "x"}
)

// genTauri draws a src-tauri directory: one or two of Tauri's own files,
// some platform files, now and then a package.json a version names, and
// the keys read.
func genTauri(r *rand.Rand) string {
	c := oracleCase{Files: map[string]string{}, Dir: "src-tauri", Keys: tauriQueries}
	// Mostly one of Tauri's own files, now and then two or none.
	for _, name := range tauriFiles {
		if r.IntN(6) == 0 {
			c.Files["src-tauri/"+name] = tauriWrite(r, name, tauriTop(r, true))
		}
	}
	if len(c.Files) == 0 && r.IntN(12) != 0 {
		name := pick(r, tauriFiles)
		c.Files["src-tauri/"+name] = tauriWrite(r, name, tauriTop(r, true))
	}
	for _, p := range []string{"linux", "windows"} {
		for _, name := range tauriPlatformFiles(p) {
			if r.IntN(5) == 0 {
				c.Files["src-tauri/"+name] = tauriWrite(r, name, tauriTop(r, false))
			}
		}
	}
	if r.IntN(2) == 0 {
		c.Files["package.json"] = `{"version": "4.5.6"}`
		c.Files["src-tauri/package.json"] = `{"version": "7.8.9"}`
	}
	return c.String()
}

// tauriTop is a configuration's top table: some of Tauri's keys with
// values of their shape or of another, and a version; a platform file's
// may set a key to null, which removes it.
func tauriTop(r *rand.Rand, base bool) tv {
	t := tv{table: true}
	for range 1 + r.IntN(4) {
		k := pick(r, tauriKeys)
		t.keys, t.vals = append(t.keys, k), append(t.vals, tauriValue(r, k, !base, 0))
	}
	if r.IntN(2) == 0 {
		t.keys, t.vals = append(t.keys, "version"), append(t.vals, tv{scalar: strconv.Quote(pick(r, tauriVersions))})
	}
	return dedupe(t)
}

// tauriValue is a value for key k at depth d.
func tauriValue(r *rand.Rand, k string, nulls bool, d int) tv {
	if nulls && r.IntN(6) == 0 {
		return tv{null: true}
	}
	if d > 2 || r.IntN(5) == 0 {
		return pick(r, tauriScalars)
	}
	switch k {
	case "app":
		t := tv{table: true}
		for range r.IntN(3) {
			ak := pick(r, tauriAppKeys)
			t.keys, t.vals = append(t.keys, ak), append(t.vals, tauriValue(r, ak, nulls, d+1))
		}
		return dedupe(t)
	case "windows":
		l := tv{isList: true}
		for range r.IntN(3) {
			l.list = append(l.list, tauriTable(r, []string{"title", "width"}, nulls, d+1))
		}
		return l
	case "security":
		return tauriTable(r, []string{"csp", "freezePrototype"}, nulls, d+1)
	case "build":
		return tauriTable(r, []string{"devUrl"}, nulls, d+1)
	case "plugins", "x":
		return tauriTable(r, []string{"x", "y"}, nulls, d+1)
	}
	return pick(r, tauriScalars)
}

func tauriTable(r *rand.Rand, keys []string, nulls bool, d int) tv {
	t := tv{table: true}
	for range r.IntN(3) {
		k := pick(r, keys)
		t.keys, t.vals = append(t.keys, k), append(t.vals, tauriValue(r, k, nulls, d))
	}
	return dedupe(t)
}

// dedupe keeps the first of each key, so no generated file repeats one.
func dedupe(t tv) tv {
	out := tv{table: true}
	for i, k := range t.keys {
		if !slices.Contains(out.keys, k) {
			out.keys, out.vals = append(out.keys, k), append(out.vals, t.vals[i])
		}
	}
	return out
}

// tauriWrite is t written in the format of name: JSON, JSON5 with its
// comments, trailing commas and spellings, or TOML with inline tables and
// no null, which TOML cannot write.
func tauriWrite(r *rand.Rand, name string, t tv) string {
	switch formatOf(name) {
	case formatTOML:
		var b strings.Builder
		for i, k := range t.keys {
			if !t.vals[i].null {
				b.WriteString(tomlKey(k) + " = " + writeTOML(t.vals[i]) + "\n")
			}
		}
		return b.String()
	case formatJSON5:
		if r.IntN(2) == 0 {
			return "// generated\n" + writeJSON(t, true, r) + "\n"
		}
	case formatJSON, formatYAML:
	}
	return writeJSON(t, false, r) + "\n"
}

func tomlKey(k string) string {
	if strings.Contains(k, "-") || strings.ContainsAny(k, ".\"") {
		return strconv.Quote(k)
	}
	return k
}

func writeTOML(v tv) string {
	switch {
	case v.table:
		parts := []string{}
		for i, k := range v.keys {
			if !v.vals[i].null {
				parts = append(parts, tomlKey(k)+" = "+writeTOML(v.vals[i]))
			}
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case v.null:
		return `""`
	case v.isList:
		parts := make([]string, len(v.list))
		for i, item := range v.list {
			parts[i] = writeTOML(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return v.scalar
}

func writeJSON(v tv, five bool, r *rand.Rand) string {
	switch {
	case v.table:
		parts := make([]string, len(v.keys))
		for i, k := range v.keys {
			key := strconv.Quote(k)
			if five && r.IntN(2) == 0 && !strings.Contains(k, "-") {
				key = k
			}
			parts[i] = "\n" + key + ": " + writeJSON(v.vals[i], five, r)
		}
		end := "\n}"
		if five && len(parts) > 0 && r.IntN(2) == 0 {
			end = ",\n}"
		}
		return "{" + strings.Join(parts, ",") + end
	case v.null:
		return "null"
	case v.isList:
		parts := make([]string, len(v.list))
		for i, item := range v.list {
			parts[i] = writeJSON(item, five, r)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	if five && v.json5 != "" {
		return v.json5
	}
	return v.scalar
}

// Tauri reads every tree of its corpus as read_from does for each
// platform: an entry that names a platform gets that platform's merged
// value, and one that names none gets the value every platform agrees on,
// or an error when a platform's file is there. A file read_from refuses is
// refused, and a version the plugin reads as literal is what Tauri's Config
// resolves it to. A refusal of the plugin's own is a key set under both
// its camelCase and its kebab-case spelling, or a date merged with a
// table, which the merge patch merges key by key. Planted breaks: patched
// keeping a key a null removes; tauriFiles' order turned round; semver
// taking a leading zero.
func TestTauriAgreesWithItsLoader(t *testing.T) {
	cases, trees := readCorpus(t, corpora[1])
	var n tally
	for i, oc := range cases {
		c := trees[i]
		files := c.wireFiles()
		got := tauriOracle(oc.Entries)
		for _, p := range append([]string{""}, platforms...) {
			spec := `{"framework": "tauri", "dir": "src-tauri"`
			if p != "" {
				spec += `, "platform": "` + p + `"`
			}
			for _, k := range c.Keys {
				reply := direct(t, spec+`, "key": "`+k+`"}`, files)
				if reply.Error != nil && (strings.Contains(*reply.Error, "under both of its spellings") || strings.Contains(*reply.Error, "merge a date with a table")) {
					n.own++
					continue
				}
				n.add(t, i, c, p, k, got, shown(reply), func(want string) (bool, bool) { return agrees(want, reply) }, reply.Error != nil, reply.NoValue != nil)
				if k == "version" {
					checkResolved(t, i, c, p, got, reply)
				}
			}
		}
	}
	checkTally(t, n)
}

// checkResolved fails a version the plugin reads as literal that Tauri's
// Config does not resolve to the same text, for the platform or for every
// platform when the entry names none.
func checkResolved(t *testing.T, i int, c oracleCase, p string, got map[string]*tauriRead, reply wire.ExtractReply) {
	t.Helper()
	if len(reply.Values) != 1 || reply.Values[0].NotLiteral {
		return
	}
	for name, r := range got {
		if (p == "" || p == name) && r.err == "" && (!r.resolved || r.version != *reply.Values[0].Text) {
			t.Errorf("case %d %s: the plugin reads the version %s as literal, and Tauri resolves it for %s to %q (resolved %v)", i, c, *reply.Values[0].Text, name, r.version, r.resolved)
		}
	}
}

// tauriRead is what the oracle read for one platform: its error, or each
// key's value as JSON with whether it is there, and the version Tauri
// resolves, with whether it resolves.
type tauriRead struct {
	err      string
	values   map[string]string
	set      map[string]bool
	version  string
	resolved bool
}

func tauriOracle(entries [][]string) map[string]*tauriRead {
	out := map[string]*tauriRead{}
	for _, e := range entries {
		r := out[e[0]]
		if r == nil {
			r = &tauriRead{values: map[string]string{}, set: map[string]bool{}}
			out[e[0]] = r
		}
		switch {
		case e[1] == "error":
			r.err = e[2]
		case e[1] == "version-resolved":
			r.version, r.resolved = e[2], true
		case len(e) == 3:
			r.values[e[1]], r.set[e[1]] = e[2], true
		}
	}
	return out
}

// add compares the plugin's reply to an entry of platform p (or of none,
// "") for key k with what the oracle read.
func (n *tally) add(t *testing.T, i int, c oracleCase, p, k string, got map[string]*tauriRead, shown string, agree func(string) (bool, bool), failed, none bool) {
	t.Helper()
	reads := []*tauriRead{got[p]}
	if p == "" {
		reads = []*tauriRead{got["linux"], got["macos"], got["windows"], got["android"], got["ios"]}
		if c.hasPlatformFile() && !strings.Contains(shown, "refuses to run") {
			if !failed {
				t.Errorf("case %d %s: a platform's file is there, and the plugin reads %s with no platform: %s", i, c, k, shown)
			}
			n.own++
			return
		}
	}
	for _, r := range reads {
		switch {
		case r.err != "":
			if !failed && !strings.Contains(shown, "refuses to run") {
				t.Errorf("case %d %s: Tauri refuses it for %s (%s) and the plugin reads %s: %s", i, c, p, r.err, k, shown)
			}
			n.refused++
		case !r.set[k]:
			if !none {
				t.Errorf("case %d %s: Tauri sets no %s for %s and the plugin reads %s", i, c, k, p, shown)
			}
			n.unset++
		default:
			ok, notLiteral := agree(r.values[k])
			switch {
			case !ok:
				t.Errorf("case %d %s: Tauri reads %s for %s as %s and the plugin %s", i, c, k, p, r.values[k], shown)
			case notLiteral:
				n.notLiteral++
			default:
				n.compared++
			}
		}
	}
}

func (c oracleCase) hasPlatformFile() bool {
	for name := range c.Files {
		for _, p := range platforms {
			if slices.Contains(tauriPlatformFiles(p), strings.TrimPrefix(name, "src-tauri/")) {
				return true
			}
		}
	}
	return false
}
