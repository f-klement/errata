package pyframework

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is one case testdata/oracle/oracle.py wrote: a tree of
// settings modules, the setting a framework is asked for, and what the
// framework took for it with the environment empty (Unset) and with every
// variable the tree names set to the text Env gives it (Set).
type oracleCase struct {
	Case      string            `json:"case"`
	Framework string            `json:"framework"`
	Entry     string            `json:"entry"`
	Files     map[string]string `json:"files"`
	Name      string            `json:"name"`
	Path      []any             `json:"path"`
	Class     string            `json:"class"`
	Namespace string            `json:"namespace"`
	Unset     oracleAnswer      `json:"unset"`
	Set       oracleAnswer      `json:"set"`
}

// oracleAnswer is what a framework took for a setting: the text of each
// value the path selects, as oracle.py's text_of writes it; or that the
// tree sets no such setting, so the framework keeps its default; or the
// error the framework raised; or that the path selects nothing in the
// value it took. Default is whether a value Celery took is the one a bare
// app takes.
type oracleAnswer struct {
	Value   []string `json:"value"`
	Default bool     `json:"default"`
	Unset   bool     `json:"unset"`
	Error   string   `json:"error"`
	Path    string   `json:"path"`
}

// spec is the case as a spec of the kind: the setting's path, and every
// file but the entry sent as context.
func (c oracleCase) spec() string {
	p := c.Name
	for _, step := range c.Path {
		switch s := step.(type) {
		case string:
			if s == "*" {
				p += "[*]"
			} else {
				p += "." + s
			}
		case float64:
			p += "[" + strconv.Itoa(int(s)) + "]"
		}
	}
	raw := map[string]any{"framework": c.Framework, "path": p}
	if c.Class != "" {
		raw["class"] = c.Class
	}
	if c.Namespace != "" {
		raw["namespace"] = c.Namespace
	}
	var context []string
	for _, f := range slices.Sorted(maps.Keys(c.Files)) {
		if f != c.Entry {
			context = append(context, f)
		}
	}
	if len(context) > 0 {
		raw["context"] = context
	}
	out, _ := json.Marshal(raw)
	return string(out)
}

// files are the case's files as a request sends them, the entry first.
func (c oracleCase) files() []wire.File {
	out := []wire.File{accepttest.File(c.Entry, c.Files[c.Entry])}
	for _, f := range slices.Sorted(maps.Keys(c.Files)) {
		if f != c.Entry {
			out = append(out, accepttest.File(f, c.Files[f]))
		}
	}
	return out
}

// readCorpus reads the cases of a corpus oracle.py wrote.
func readCorpus(t *testing.T, path string) []oracleCase {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []oracleCase
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var c oracleCase
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// claim is what a reply says the framework takes in one environment: the
// texts of its values, when every value that holds there is literal;
// unset, for a no_value; and known false when the reply leaves the value
// unknown, by an error or a value not literal.
type claim struct {
	known  bool
	unset  bool
	values []string
}

// claimed is what reply r says the framework takes with the environment
// empty (empty true) or with every variable set: the values whose
// condition names no variable set, or, with every variable set, those
// with no condition at all, since errata names only the variables it
// reads and a value with a condition may not hold.
func claimed(r wire.ExtractReply, empty bool) claim {
	switch {
	case r.Error != nil:
		return claim{}
	case r.NoValue != nil:
		return claim{known: true, unset: true}
	}
	c := claim{known: true, values: []string{}}
	for _, v := range r.Values {
		cond := ""
		if v.Condition != nil {
			cond = *v.Condition
		}
		holds := cond == ""
		if empty && !strings.Contains(cond, "the environment sets ") && !strings.Contains(cond, " sets it") {
			holds = true
		}
		if !holds {
			if !empty {
				return claim{}
			}
			continue
		}
		if v.NotLiteral {
			return claim{}
		}
		c.values = append(c.values, *v.Text)
	}
	if len(c.values) == 0 && len(r.Values) > 0 {
		return claim{} // every value holds only while a variable is set
	}
	return c
}

// agrees reports whether the claim is the framework's answer for the case:
// no value where the framework keeps its default, under a namespace
// Django's own for the setting Celery falls back to, as TIME_ZONE; no
// values where the path selects nothing; else the same values.
func (c claim) agrees(oc oracleCase, a oracleAnswer) bool {
	switch {
	case c.unset:
		return a.Unset || a.Default || oc.Namespace != "" && djangoDefaults[oc.Name] == strings.Join(a.Value, "")
	case len(c.values) == 0 && a.Path != "":
		return true
	}
	return a.Value != nil && slices.Equal(c.values, a.Value)
}

// djangoDefaults are the values django.conf.global_settings gives the
// Django settings Celery falls back to under a namespace.
var djangoDefaults = map[string]string{"timezone": "America/Chicago"}

// Every case the oracle recorded, sent to the plugin as errata sends it:
// errata reads one setting, so a reading in which the framework stopped
// with an error that does not name the setting, as a NameError at another
// statement, says nothing of it; elsewhere, where the plugin claims a literal value, or no value, with the
// environment empty or with every variable the tree names set, the
// framework took that value, or no value; every value lies at a line of
// a file the request sent; and the plugin claims a value in at least the
// share of cases each framework's floor holds, so that a change that
// makes every value unknown fails too. Planted breaks: brought keeping a
// name a later statement changed, which claimed the star import's value;
// celeryRules without broker_url's environment variable, which claimed
// the module's broker_url while CELERY_BROKER_URL was set; and
// dotenvValue reading an env file's value as literal for any field, which
// claimed true where pydantic took True.
func TestTheFrameworksTakeWhatThePluginClaims(t *testing.T) {
	cases := readCorpus(t, "testdata/oracle/corpus.jsonl")
	type tally struct{ cases, claims, mismatches, stopped int }
	tallies := map[string]*tally{}
	for _, c := range cases {
		tl := tallies[c.Framework]
		if tl == nil {
			tl = &tally{}
			tallies[c.Framework] = tl
		}
		tl.cases++
		r := ext.Extract(t, c.spec(), c.files()...)
		lines := map[string]int{}
		for f, text := range c.Files {
			lines[f] = strings.Count(text, "\n") + 1
		}
		for _, v := range r.Values {
			if n, ok := lines[v.File]; !ok || v.Line < 1 || v.Line > n {
				t.Errorf("%s: a value at %s:%d, which is no line of a file the request sent", c.Case, v.File, v.Line)
			}
		}
		counted := false
		for _, reading := range []struct {
			empty  bool
			answer oracleAnswer
		}{{true, c.Unset}, {false, c.Set}} {
			cl := claimed(r, reading.empty)
			if !cl.known {
				continue
			}
			if reading.answer.Error != "" && !refuses(reading.answer.Error, c.Name) {
				tl.stopped++
				continue
			}
			if !counted {
				tl.claims++
				counted = true
			}
			if !cl.agrees(c, reading.answer) {
				tl.mismatches++
				env := "with every variable set"
				if reading.empty {
					env = "with the environment empty"
				}
				t.Errorf("%s: %s, the plugin claims %s, and %s took %s\nspec %s\nreply %q\n%s", c.Case, env, cl, c.Framework, reading.answer, c.spec(), shown(r), c.Files[c.Entry])
			}
		}
	}
	for _, fw := range slices.Sorted(maps.Keys(tallies)) {
		tl := tallies[fw]
		t.Logf("%s: %d cases, the plugin claims a value in %d, %d disagree, %d readings stop at another statement", fw, tl.cases, tl.claims, tl.mismatches, tl.stopped)
		if floor := claimFloors[fw]; tl.claims*100 < floor*tl.cases {
			t.Errorf("%s: the plugin claims a value in %d of %d cases, under the floor of %d%%", fw, tl.claims, tl.cases, floor)
		}
	}
}

// refuses reports whether a framework's error is about the setting: a
// pydantic ValidationError lists its fields each on a line of its own, and
// any other error names the setting as a word.
func refuses(text, name string) bool {
	if rest, ok := strings.CutPrefix(text, "ValidationError: "); ok {
		for _, l := range strings.Split(rest, "\n")[1:] {
			if l == name {
				return true
			}
		}
		return false
	}
	return namesWord(text, name)
}

// namesWord reports whether the error text names the setting, in any
// case, as a word of its own.
func namesWord(text, name string) bool {
	text, name = strings.ToLower(text), strings.ToLower(name)
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		at, end := i+j, i+j+len(name)
		if (at == 0 || !nameByte(text[at-1])) && (end == len(text) || !nameByte(text[end])) {
			return true
		}
		i = at + 1
	}
}

// claimFloors are the share of each framework's cases, in percent, in
// which the plugin claims a value, a little under what it claims in the
// corpus of seed 73: django 65, flask 64, pydantic 30, celery 66.
var claimFloors = map[string]int{django: 60, flask: 58, pydantic: 25, celery: 60}

func (c claim) String() string {
	if c.unset {
		return "no value"
	}
	return fmt.Sprintf("%q", c.values)
}

func (a oracleAnswer) String() string {
	switch {
	case a.Unset:
		return "no value"
	case a.Error != "":
		return "an error, " + a.Error
	case a.Path != "":
		return "nothing at the path, " + a.Path
	}
	return fmt.Sprintf("%q", a.Value)
}

// The names celerynames.go maps are the ones Celery's own table holds: its
// every new setting name with the old name it reads it by, as oracle.py
// tables printed them from celery.app.defaults. Planted break: a row
// dropped from celeryOld, which read broker_url's old name as no setting.
func TestCeleryNamesAreCelerys(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle/celery-names.json")
	if err != nil {
		t.Fatal(err)
	}
	var tables struct {
		New   []string          `json:"new"`
		ToOld map[string]string `json:"to_old"`
	}
	if err := json.Unmarshal(data, &tables); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(celeryOld)); !slices.Equal(got, tables.New) {
		t.Errorf("celeryOld names %d settings, and Celery %d", len(got), len(tables.New))
	}
	for name, old := range tables.ToOld {
		if celeryOld[name] != old {
			t.Errorf("%s: celeryOld has %q, and Celery reads it by %q", name, celeryOld[name], old)
		}
	}
}
