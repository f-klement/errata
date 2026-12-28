package rustframework

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// The pieces of generated Rocket.toml files: profile names in several
// cases, Rocket's settings and keys of no setting, and TOML values of each
// kind, in each of the syntaxes TOML writes them.
var (
	rocketProfileNames = []string{"default", "debug", "release", "global", "staging", "Default", "RELEASE", "Global"}
	rocketKeys         = []string{"port", "address", "workers", "ident", "log_level", "limits", "limits.json", "limits.form", "tls.certs", `"a.b"`, "x"}
	rocketValues       = []string{"1", "80", "8000", "1_000", "0x1F", "-3", "+7", "1.5", "1e3", `"a"`, `'b'`, `"1 MiB"`, `""`, `"é"`, `"""x"""`,
		"true", "false", "[1, 2]", `["a", "b"]`, "[]", "[{ x = 1 }]", "[[1], [2]]", `{ json = "1 MiB" }`, "{}", "{ x = { y = 1 } }", "1979-05-27"}
	rocketQueries = []string{"port", "address", "workers", "ident", "ident.0", "ident.1", "log_level", "limits", "limits.json", "limits.form", "tls",
		"tls.certs", "x", "x.y", "a.b"}
	rocketSelect = []string{"debug", "release", "Release", "staging", "default", "global", "other"}
	rocketDirs   = []string{"", "a", "a/b", "c"}
)

// genRocket draws a tree of Rocket.toml files at some of the root, a and
// a/b, a directory Rocket runs in, a profile and the keys read.
func genRocket(r *rand.Rand) string {
	c := oracleCase{Files: map[string]string{}, Dir: pick(r, rocketDirs), Profile: pick(r, rocketSelect), Keys: rocketQueries}
	for _, d := range []string{"", "a/", "a/b/"} {
		if r.IntN(2) == 0 {
			c.Files[d+"Rocket.toml"] = genRocketFile(r)
		}
	}
	return c.String()
}

// genRocketFile is a Rocket.toml: mostly profile tables, each written once
// with a header, a header and a sub-table header, or an inline table, its
// keys each once; and now and then a profile in a second case, a top-level
// key, an array of tables or a line that does not parse.
func genRocketFile(r *rand.Rand) string {
	var b strings.Builder
	seen := map[string]bool{}
	for range 1 + r.IntN(4) {
		p := pick(r, rocketProfileNames)
		if seen[strings.ToLower(p)] && r.IntN(10) != 0 {
			continue
		}
		seen[strings.ToLower(p)] = true
		switch r.IntN(40) {
		case 0:
			b.WriteString(pick(r, rocketKeys) + " = " + pick(r, rocketValues) + "\n")
			continue
		case 1:
			b.WriteString("[[" + p + "]]\nport = 1\n")
			continue
		case 2:
			b.WriteString(pick(r, []string{"[" + p + "\n", "port = \n", "[" + p + "]\na = 1\na = 2\n"}))
			continue
		}
		keys := map[string]bool{}
		var lines []string
		for range r.IntN(5) {
			k := pick(r, rocketKeys)
			clash := strings.HasPrefix(k, "limits.") && keys["limits"] || k == "limits" && (keys["limits.json"] || keys["limits.form"])
			if !keys[k] && !clash {
				keys[k] = true
				lines = append(lines, k+" = "+pick(r, rocketValues))
			}
		}
		switch r.IntN(4) {
		case 0:
			b.WriteString(p + " = { " + strings.Join(lines, ", ") + " }\n")
		case 1:
			b.WriteString("[" + p + "]\n" + strings.Join(append(lines, ""), "\n"))
			if !keys["limits"] && !keys["limits.json"] && !keys["limits.form"] {
				b.WriteString("[" + p + ".limits]\njson = " + pick(r, rocketValues) + "\n")
			}
		default:
			b.WriteString("[" + p + "]\n" + strings.Join(append(lines, ""), "\n"))
		}
	}
	return b.String()
}

// Rocket reads every tree of its corpus as Config::figment() reads it:
// each key the file sets has the loader's value, each key it does not set
// has no value, and a file the loader refuses is refused. A refusal of the
// plugin's own is a profile written twice in different cases, which figment
// reads in an order errata does not follow, a top-level date, which
// figment reads as a profile, or a date merged with a table, which figment
// merges key by key. Planted breaks: merged keeping
// a's leaf over b's; rocketProfiles keeping each name's case; nearest
// reading the root's file first.
func TestRocketAgreesWithItsLoader(t *testing.T) {
	cases, trees := readCorpus(t, corpora[0])
	var n tally
	for i, oc := range cases {
		c := trees[i]
		files := c.wireFiles()
		for j, k := range c.Keys {
			got := direct(t, `{"framework": "rocket", "dir": "`+dirOf(c.Dir)+`", "profile": "`+c.Profile+`", "key": "`+k+`"}`, files)
			switch {
			case oc.Refused != "":
				if got.Error == nil {
					t.Errorf("case %d %s: Rocket refuses the file (%s) and the plugin reads %s: %s", i, c, oc.Refused, k, shown(got))
				}
				n.refused++
			case got.Error != nil && (strings.Contains(*got.Error, "both name the profile") || strings.Contains(*got.Error, "is a date, which the toml crate") || strings.Contains(*got.Error, "merge a date with a table")):
				n.own++
			case len(oc.Entries[j]) == 1:
				if got.NoValue == nil {
					t.Errorf("case %d %s: Rocket's file sets no %s and the plugin reads %s", i, c, k, shown(got))
				}
				n.unset++
			default:
				ok, notLiteral := agrees(oc.Entries[j][1], got)
				switch {
				case !ok:
					t.Errorf("case %d %s: Rocket reads %s as %s and the plugin %s", i, c, k, oc.Entries[j][1], shown(got))
				case notLiteral:
					n.notLiteral++
				default:
					n.compared++
				}
			}
			if oc.Refused != "" {
				break
			}
		}
	}
	checkTally(t, n)
}

// dirOf is a case's dir as an entry writes it.
func dirOf(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

// checkTally fails a corpus that compares little: too few values, or too
// few of each other outcome.
func checkTally(t *testing.T, n tally) {
	t.Helper()
	if n.compared < 800 || n.unset < 400 || n.refused < 40 {
		t.Errorf("the corpus compares too little: %s", n)
	}
	if testing.Verbose() {
		t.Log(n)
	}
}
