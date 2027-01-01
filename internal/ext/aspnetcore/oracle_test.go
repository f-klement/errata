package aspnetcore

import (
	"bufio"
	"encoding/json"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what ASP.NET
// Core 10.0.15 and dotnet run of the SDK 10.0.404 made of it
// (testdata/oracle/Program.cs): every key the configuration lists with its
// value, null for a section, and each connection string's pairs; or the
// exception WebApplication.CreateBuilder threw; or, in norun, what dotnet
// run printed when it never started the application, and in run what else
// it said.
type oracleCase struct {
	ID          string            `json:"id"`
	Mode        string            `json:"mode"`
	Environment string            `json:"environment"`
	Profile     *string           `json:"profile"`
	Files       map[string]string `json:"files"`
	Files64     map[string][]byte `json:"files64"`
	Run         []string          `json:"run"`
	NoRun       string            `json:"norun"`
	Answer      *struct {
		Keys  [][]*string                `json:"keys"`
		Conns map[string]json.RawMessage `json:"conns"`
		Error string                     `json:"error"`
		Inner string                     `json:"inner"`
	} `json:"answer"`
}

// loadCorpus reads the oracle's cases.
func loadCorpus(t *testing.T) []oracleCase {
	t.Helper()
	f, err := os.Open(path.Join("testdata", "oracle", "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []oracleCase
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		var c oracleCase
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		for n, b := range c.Files64 {
			c.Files[n] = string(b)
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// ambient are the keys of the run's own environment and of the host, which
// no file of a case sets: each key of the baseline cases, which hold no
// file but the empty profile, and the keys the host sets from
// WebApplicationOptions and dotnet run from the profile's name.
func ambient(cases []oracleCase) map[string]bool {
	out := map[string]bool{"ENVIRONMENT": true, "CONTENTROOT": true, "APPLICATIONNAME": true, "LAUNCH_PROFILE": true, "DOTNET_LAUNCH_PROFILE": true}
	for _, c := range cases {
		if strings.HasPrefix(c.ID, "a-base-") {
			for _, kv := range c.Answer.Keys {
				out[fold(*kv[0])] = true
			}
		}
	}
	return out
}

// sentFiles are the files errata sends for spec s from the case's files:
// appsettings.json, the entry's file, then what each of the description's
// searches names, by its name or by its pattern, in its own bytes.
func sentFiles(s spec, files map[string]string) []wire.File {
	out := []wire.File{{Path: appsettingsName, Data: []byte(files[appsettingsName])}}
	var names []string
	for _, sr := range describe(s).Searches {
		for _, n := range sr.Names {
			if _, ok := files[n]; ok {
				names = append(names, n)
			}
		}
		for _, pat := range sr.Patterns {
			for n := range files {
				if ok, _ := path.Match(pat, n); ok && n != appsettingsName && !slices.Contains(names, n) {
					names = append(names, n)
				}
			}
		}
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, wire.File{Path: n, Data: []byte(files[n])})
	}
	return out
}

// tally counts how the kind's answers compare with ASP.NET Core's.
type tally struct {
	agree, refusedBoth, notLiteral, skipped int
	unknown, wrong                          []string
}

// replay is what the kind reads for case c, compared with the oracle's
// answer, key by key in any case. A value not literal is counted and not
// compared; an ambient key the kind does not read is passed over.
func replay(t *testing.T, c oracleCase, amb map[string]bool, tl *tally) {
	t.Helper()
	raw := map[string]any{}
	switch {
	case c.Mode == "profile" && *c.Profile == "", c.Mode == "env" && c.Environment == "", c.Files[appsettingsName] == "" && !hasFile(c, appsettingsName):
		// The profile dotnet run takes by default, an empty environment and
		// a content root without appsettings.json are no entry of the kind.
		tl.skipped++
		return
	case c.Mode == "profile":
		raw["profile"] = *c.Profile
	default:
		raw["environment"] = c.Environment
	}
	specJSON, _ := json.Marshal(raw)
	s, err := parseSpec(specJSON)
	if err != nil {
		t.Fatalf("%s: %v", c.ID, err)
	}
	got := ext.Extract(t, string(specJSON), sentFiles(s, c.Files)...)
	refused := c.NoRun != "" || c.Answer.Error != "" || slices.ContainsFunc(c.Run, func(m string) bool { return strings.Contains(m, "could not be applied") })
	switch {
	case refused && got.Error != nil:
		tl.refusedBoth++
		return
	case refused:
		tl.wrong = append(tl.wrong, c.ID+": ASP.NET Core refuses or does not apply it, and the kind reads values")
		return
	case got.Error != nil:
		tl.unknown = append(tl.unknown, c.ID+": "+*got.Error)
		return
	}
	want := map[string]string{}
	for _, kv := range c.Answer.Keys {
		if kv[1] != nil {
			want[fold(*kv[0])] = *kv[1]
		}
	}
	seen := map[string]bool{}
	for _, v := range got.Values {
		k := fold(*v.Key)
		seen[k] = true
		w, ok := want[k]
		switch {
		case v.NotLiteral:
			tl.notLiteral++
		case !ok:
			tl.wrong = append(tl.wrong, c.ID+": the kind reads "+*v.Key+"="+*v.Text+", which ASP.NET Core does not hold")
		case w != *v.Text:
			tl.wrong = append(tl.wrong, c.ID+": "+*v.Key+" is "+*v.Text+", and ASP.NET Core holds "+w)
		default:
			tl.agree++
		}
	}
	for k, w := range want {
		if !seen[k] && !amb[k] {
			tl.wrong = append(tl.wrong, c.ID+": ASP.NET Core holds "+k+"="+w+", which the kind does not read")
		}
	}
}

// hasFile reports whether the case holds the file name.
func hasFile(c oracleCase, name string) bool {
	_, ok := c.Files[name]
	return ok
}

// The kind reads each case of the corpus as ASP.NET Core 10.0.15 does:
// every key the configuration holds, from appsettings.json and the
// environment's file in an environment, and from a launch profile's
// variables as dotnet run starts the application with them. It refuses
// what ASP.NET Core refuses, and a profile dotnet run does not apply; it
// leaves unknown only a file that is not UTF-8, which .NET reads with each
// bad byte as U+FFFD, and a profile whose environment dotnet run expands
// from %NAME%, which names files errata cannot choose between. Planted breaks: fold keeping ı and I one key, which
// read b-syntax-0091 wrong; flatten setting an empty array null, which
// read b-syntax-0098 wrong; envLayer putting the DOTNET_ variables below
// the ASPNETCORE_ ones, which read f-profile-0010 wrong.
func TestTheKindReadsEachCaseAsASPNETCoreDoes(t *testing.T) {
	cases := loadCorpus(t)
	amb := ambient(cases)
	var tl tally
	for _, c := range cases {
		if strings.HasPrefix(c.ID, "a-base-") {
			continue
		}
		replay(t, c, amb, &tl)
	}
	t.Logf("agree %d, refused by both %d, not literal %d, skipped %d, unknown %d", tl.agree, tl.refusedBoth, tl.notLiteral, tl.skipped, len(tl.unknown))
	for _, u := range tl.unknown {
		if !strings.Contains(u, "not UTF-8") && !strings.Contains(u, "errata does not see") {
			t.Errorf("unknown where ASP.NET Core reads it: %s", u)
		}
	}
	for _, w := range tl.wrong {
		t.Error(w)
	}
}

// parseConnection reads every connection string of the corpus as .NET's
// DbConnectionStringBuilder does: the same keywords in the same order with
// the same values, and a refusal where it refuses. Planted breaks: keyName
// keeping the keyword's case; keyName lowering İ, which read g-more-0016
// wrong; finish taking an unquoted value that ends in a quote.
func TestParseConnectionReadsAsDbConnectionStringBuilder(t *testing.T) {
	n := 0
	for _, c := range loadCorpus(t) {
		if c.Mode != "env" || len(c.Files) != 1 || c.Answer == nil {
			// Elsewhere a connection string may come from another layer.
			continue
		}
		var src struct{ ConnectionStrings map[string]string }
		if err := json.Unmarshal([]byte(c.Files[appsettingsName]), &src); err != nil {
			continue
		}
		for name, ans := range c.Answer.Conns {
			n++
			got, err := parseConnection(src.ConnectionStrings[name])
			var want [][2]string
			if json.Unmarshal(ans, &want) != nil {
				if err == nil {
					t.Errorf("%s %s: %q reads as %q, and .NET refuses it: %s", c.ID, name, src.ConnectionStrings[name], got, ans)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s %s: %q is refused, and .NET reads %s: %v", c.ID, name, src.ConnectionStrings[name], ans, err)
				continue
			}
			var gp [][2]string
			for _, p := range got {
				gp = append(gp, [2]string{p.key, p.value})
			}
			if !slices.Equal(gp, want) {
				t.Errorf("%s %s: %q reads as %q, and .NET reads %q", c.ID, name, src.ConnectionStrings[name], gp, want)
			}
		}
	}
	if n < 250 {
		t.Fatalf("the corpus holds %d connection strings, fewer than the 250 it was written with", n)
	}
	t.Logf("%d connection strings", n)
}

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}
