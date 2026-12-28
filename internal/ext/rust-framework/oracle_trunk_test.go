package rustframework

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// trunkSetting is one setting the trunk corpus reads: its key, the field
// `trunk config show` prints it under (its section's and its own name), the
// value Trunk takes when no file sets it, as Debug prints it, and the
// values a file may set it to, each as TOML, YAML and JSON write it and as
// Debug prints it.
type trunkSetting struct {
	key, section, field, unset string
	values                     []trunkValue
}

type trunkValue struct{ toml, yaml, json, debug string }

func str(s string) trunkValue {
	q := strconv.Quote(s)
	return trunkValue{q, q, q, q}
}

func plain(s string) trunkValue { return trunkValue{s, s, s, s} }

var trunkSettings = []trunkSetting{
	{"dist", "core", "dist", "None", []trunkValue{someStr("out"), someStr("dist/x")}},
	{"clean.dist", "clean", "dist", "None", []trunkValue{someStr("old")}},
	{"clean.cargo", "clean", "cargo", "false", []trunkValue{plain("true")}},
	{"build.target", "build", "target", `"index.html"`, []trunkValue{str("app.html"), str("web/é.html")}},
	{"build.release", "build", "release", "false", []trunkValue{plain("true")}},
	{"build.filehash", "build", "filehash", "true", []trunkValue{plain("false")}},
	{"serve.port", "serve", "port", "8080", []trunkValue{plain("9000"), {"1_234", "1234", "1234", "1234"}}},
	{"serve.open", "serve", "open", "false", []trunkValue{plain("true")}},
	{"serve.address", "serve", "address", "None", []trunkValue{someIP("0.0.0.0")}},
	{"serve.addresses", "serve", "addresses", "[]", []trunkValue{ips("127.0.0.1"), ips("127.0.0.1", "::1"), ips()}},
}

func someStr(s string) trunkValue {
	v := str(s)
	v.debug = "Some(" + v.debug + ")"
	return v
}

func someIP(s string) trunkValue {
	q := strconv.Quote(s)
	return trunkValue{q, q, q, "Some(" + s + ")"}
}

func ips(addrs ...string) trunkValue {
	q := make([]string, len(addrs))
	for i, a := range addrs {
		q[i] = strconv.Quote(a)
	}
	l := "[" + strings.Join(q, ", ") + "]"
	return trunkValue{l, l, l, "[" + strings.Join(addrs, ", ") + "]"}
}

var trunkSections = []string{"core", "build", "serve", "clean"}

// genTrunk draws a web directory holding some of Trunk's files and a
// Cargo.toml, each setting some of the settings, and now and then a file
// Trunk refuses.
func genTrunk(r *rand.Rand) string {
	c := oracleCase{Files: map[string]string{}, Dir: "web"}
	for _, s := range trunkSettings {
		c.Keys = append(c.Keys, s.key)
	}
	for _, name := range trunkFiles {
		if r.IntN(5) == 0 {
			c.Files["web/"+name] = trunkWrite(r, name, trunkPicks(r))
		}
	}
	if r.IntN(2) == 0 {
		c.Files["web/src/main.rs"] = "fn main() {}\n"
		if r.IntN(10) == 0 {
			c.Files["web/Cargo.toml"] = "[workspace]\nmembers = []\n"
		} else {
			c.Files["web/Cargo.toml"] = "[package]\nname = \"web\"\nversion = \"0.1.0\"\nedition = \"2021\"\n" + trunkCargo(r, trunkPicks(r))
		}
	}
	return c.String()
}

// trunkPicks is a value for some of the settings, by setting.
func trunkPicks(r *rand.Rand) map[int]trunkValue {
	out := map[int]trunkValue{}
	for range r.IntN(5) {
		i := r.IntN(len(trunkSettings))
		out[i] = pick(r, trunkSettings[i].values)
	}
	return out
}

// bySection is picks grouped by section, in the order of trunkSettings.
func bySection(picks map[int]trunkValue) map[string][]int {
	out := map[string][]int{}
	for i := range trunkSettings {
		if _, ok := picks[i]; ok {
			s := trunkSettings[i].section
			out[s] = append(out[s], i)
		}
	}
	return out
}

// trunkWrite is picks written as name's format, or now and then a file
// that does not parse.
func trunkWrite(r *rand.Rand, name string, picks map[int]trunkValue) string {
	if r.IntN(12) == 0 {
		return pick(r, []string{"[serve\n", "serve: [\n", "{\"serve\": }", "---\na: 1\n---\nb: 2\n", "a: &x {port: 1}\nserve:\n  <<: *x\n"})
	}
	groups := bySection(picks)
	var b strings.Builder
	switch formatOf(name) {
	case formatYAML:
		for _, sec := range trunkSections {
			for _, i := range groups[sec] {
				if sec == "core" {
					b.WriteString(trunkSettings[i].field + ": " + picks[i].yaml + "\n")
				}
			}
		}
		for _, sec := range trunkSections[1:] {
			if len(groups[sec]) > 0 {
				b.WriteString(sec + ":\n")
				for _, i := range groups[sec] {
					b.WriteString("  " + trunkSettings[i].field + ": " + picks[i].yaml + "\n")
				}
			}
		}
		if b.Len() == 0 {
			b.WriteString("{}\n")
		}
	case formatJSON:
		var parts []string
		for _, i := range groups["core"] {
			parts = append(parts, strconv.Quote(trunkSettings[i].field)+": "+picks[i].json)
		}
		for _, sec := range trunkSections[1:] {
			if len(groups[sec]) > 0 {
				var in []string
				for _, i := range groups[sec] {
					in = append(in, strconv.Quote(trunkSettings[i].field)+": "+picks[i].json)
				}
				parts = append(parts, strconv.Quote(sec)+": {"+strings.Join(in, ", ")+"}")
			}
		}
		b.WriteString("{" + strings.Join(parts, ",\n") + "}\n")
	default:
		b.WriteString(trunkTOML(groups, picks, ""))
	}
	return b.String()
}

// trunkTOML is picks as TOML tables under prefix.
func trunkTOML(groups map[string][]int, picks map[int]trunkValue, prefix string) string {
	var b strings.Builder
	if prefix != "" && len(groups) > 0 {
		b.WriteString("[" + strings.TrimSuffix(prefix, ".") + "]\n")
	}
	for _, i := range groups["core"] {
		b.WriteString(trunkSettings[i].field + " = " + picks[i].toml + "\n")
	}
	for _, sec := range trunkSections[1:] {
		if len(groups[sec]) > 0 {
			b.WriteString("[" + prefix + sec + "]\n")
			for _, i := range groups[sec] {
				b.WriteString(trunkSettings[i].field + " = " + picks[i].toml + "\n")
			}
		}
	}
	return b.String()
}

// trunkCargo is picks under [package.metadata.trunk], or nothing.
func trunkCargo(r *rand.Rand, picks map[int]trunkValue) string {
	if r.IntN(4) == 0 {
		return ""
	}
	return trunkTOML(bySection(picks), picks, "package.metadata.trunk.")
}

// Trunk reads every tree of its corpus as `trunk config show` prints it:
// each key the plugin reads a value of is the value Trunk shows, each key
// it reads none of is Trunk's default, and a tree Trunk refuses is
// refused. A refusal of the plugin's own is a YAML file with a merge key
// <<, which serde_yaml reads as a key and errata's reader as a merge. Planted
// breaks: trunkFiles' order turned round; migrateTrunk putting
// serve.address first; the Cargo.toml fallback reading the package's
// table for its metadata's.
func TestTrunkAgreesWithItsLoader(t *testing.T) {
	cases, trees := readCorpus(t, corpora[2])
	var n tally
	for i, oc := range cases {
		c := trees[i]
		files := c.wireFiles()
		var debug map[string]string
		if oc.Refused == "" {
			debug = trunkDebug(oc.Entries[0][1])
		}
		for j, k := range c.Keys {
			got := direct(t, `{"framework": "trunk", "dir": "web", "key": "`+k+`"}`, files)
			s := trunkSettings[j]
			want := debug[s.section+"."+s.field]
			switch {
			case oc.Refused != "":
				if got.Error == nil && (got.NoValue == nil || !strings.Contains(*got.NoValue, "refuses to run")) {
					t.Errorf("case %d %s: Trunk refuses it (%s) and the plugin reads %s: %s", i, c, oc.Refused, k, shown(got))
				}
				n.refused++
			case got.Error != nil && strings.Contains(*got.Error, "a merge key <<"):
				n.own++
			case got.Error != nil:
				t.Errorf("case %d %s: Trunk shows %s as %s and the plugin refuses it: %s", i, c, k, want, *got.Error)
			case got.NoValue != nil:
				if want != s.unset {
					t.Errorf("case %d %s: Trunk shows %s as %s and the plugin reads no value: %s", i, c, k, want, *got.NoValue)
				}
				n.unset++
			case trunkShown(s, got.Values) != want:
				t.Errorf("case %d %s: Trunk shows %s as %s and the plugin reads %s", i, c, k, want, shown(got))
			default:
				n.compared++
			}
			if oc.Refused != "" {
				break
			}
		}
	}
	checkTally(t, n)
}

// trunkShown is values as Debug prints the setting s.
func trunkShown(s trunkSetting, values []wire.Value) string {
	texts := make([]string, len(values))
	for i, v := range values {
		texts[i] = *v.Text
	}
	switch s.field {
	case "addresses":
		return "[" + strings.Join(texts, ", ") + "]"
	case "address":
		return "Some(" + strings.Join(texts, "") + ")"
	}
	if len(texts) != 1 {
		return strings.Join(texts, "|")
	}
	text := texts[0]
	switch s.field {
	case "dist":
		return "Some(" + strconv.Quote(text) + ")"
	case "target":
		return strconv.Quote(text)
	case "port":
		if p, err := strconv.ParseInt(text, 0, 64); err == nil {
			return strconv.FormatInt(p, 10)
		}
	}
	return text
}

// trunkDebug is the settings of `trunk config show`'s Debug output by
// section and field, each on one line: {:#?} prints each struct field on
// its own line, indented four spaces a level, and the items of a list or
// the value of a Some one a line below it, up to the line that closes it.
func trunkDebug(text string) map[string]string {
	out := map[string]string{}
	var section, open, close string
	var items []string
	for line := range strings.SplitSeq(text, "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		l := strings.TrimSuffix(strings.TrimSpace(line), ",")
		switch {
		case open != "":
			if indent == 8 && l == close {
				if close == ")" {
					out[section+"."+open] = "Some(" + strings.Join(items, ", ") + ")"
				} else {
					out[section+"."+open] = "[" + strings.Join(items, ", ") + "]"
				}
				open, items = "", nil
			} else {
				items = append(items, l)
			}
		case indent == 4 && strings.HasSuffix(l, "{"):
			section = strings.SplitN(l, ":", 2)[0]
		case indent == 8:
			name, value, _ := strings.Cut(l, ": ")
			switch value {
			case "[":
				open, close = name, "]"
				continue
			case "Some(":
				open, close = name, ")"
				continue
			}
			out[section+"."+name] = value
		}
	}
	return out
}
