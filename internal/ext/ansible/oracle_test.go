package ansible

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is one case of testdata/oracle/inventory.json, which
// testdata/oracle/gen.go wrote and ansible-core 2.21.5 answered
// (testdata/oracle/oracle.py, in a pod).
type oracleCase struct {
	Files     map[string]string `json:"files"`
	Inventory string            `json:"inventory"`
	Playbook  string            `json:"playbook"`
	Queries   []oracleQuery     `json:"queries"`
}

// oracleQuery is one query of a case, and what ansible answered it.
type oracleQuery struct {
	Host     string       `json:"host"`
	Group    string       `json:"group"`
	Variable string       `json:"variable"`
	Answer   oracleAnswer `json:"answer"`
}

// oracleAnswer is what ansible answered a query.
type oracleAnswer struct {
	Refused string                     `json:"refused"`
	NoHost  bool                       `json:"nohost"`
	NoGroup bool                       `json:"nogroup"`
	Unset   bool                       `json:"unset"`
	Hosts   []string                   `json:"hosts"`
	Value   *pyValue                   `json:"value"`
	Values  map[string]json.RawMessage `json:"values"`
}

// pyValue is a value ansible holds: a string, or another type and its
// repr.
type pyValue struct {
	Str  *string `json:"str"`
	Type string  `json:"type"`
	Repr string  `json:"repr"`
}

// text is the text a literal value of v is, as the file of the format
// writes it: Python's repr in an INI inventory, which reads a value with
// ast.literal_eval, and YAML's own words for a boolean and a null in a
// YAML file. ok is false for a value no literal can be, such as a list.
func (v pyValue) text(ini bool) (string, bool) {
	v.Type = strings.TrimPrefix(v.Type, "_AnsibleTagged")
	switch {
	case v.Str != nil:
		return *v.Str, true
	case v.Type == "Int" || v.Type == "Float" || v.Type == "int" || v.Type == "float" || ini && (v.Type == "bool" || v.Type == "NoneType"):
		return v.Repr, true
	case v.Type == "bool":
		return strings.ToLower(v.Repr), true
	case v.Type == "NoneType":
		return "null", true
	}
	return "", false
}

// oracleTally counts what the replay compared.
type oracleTally struct {
	cases, values, notLiteral, unset, hostLists, refusedBoth, refusedErrata int
}

// The plugin reads every query of the corpus as ansible-core 2.21.5 does:
// a literal value is ansible's value as the file writes it, a value marked
// not literal is one ansible sets, no value is no value in ansible, and a
// group's hosts are ansible's; and every inventory ansible refuses the
// plugin refuses. errata may refuse what ansible reads: a JSON file its
// YAML reader refuses, as it refuses \/, or one with a key Ansible's JSON
// decoder reads (220 of the 475), a repeated YAML key (160), a mapping or
// a list (83), an inventory plugin's configuration (12). Every count is
// pinned, so a change that reads less fails here too. Planted breaks:
// addHost setting the port on a host already read; reconcileHost putting
// a host into ungrouped when a group has its name, where ansible puts the
// group; layers reading each group beside both directories before the
// next group; loadFile reading JSON as YAML; decimal taking -0.
func TestEveryQueryAgreesWithAnsible(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle/inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	built := &builds{m: map[string]wire.Built{}}
	shards := make([]oracleTally, oracleShards)
	t.Run("shard", func(t *testing.T) {
		for s := range shards {
			t.Run(strconv.Itoa(s), func(t *testing.T) {
				t.Parallel()
				for n := s; n < len(cases); n += oracleShards {
					replayCase(t, n, cases[n], builtFor(t, built, cases[n]), &shards[s])
				}
			})
		}
	})
	var tally oracleTally
	for _, s := range shards {
		tally.add(s)
	}
	t.Logf("%+v", tally)
	want := oracleTally{cases: 2000, values: 2768, notLiteral: 364, unset: 3409, hostLists: 1683, refusedBoth: 3589, refusedErrata: 475}
	if tally != want {
		t.Errorf("the corpus compares %+v", tally)
	}
}

// oracleShards is how many subtests replay the corpus side by side, each
// every oracleShards'th case: under make cover on a 2 CPU node the replay
// took 274.6 s in one, past go test's timeout on a loaded node.
const oracleShards = 8

// spec is the spec text of q, a query of c.
func (c oracleCase) spec(q oracleQuery) string {
	raw := map[string]any{"group": q.Group, "variable": q.Variable, "host": q.Host}
	for k, v := range raw {
		if v == "" {
			delete(raw, k)
		}
	}
	if q.Variable == "" {
		raw["hosts"] = true
	} else if c.Playbook != "" {
		raw["playbook_dir"] = c.Playbook
	}
	specText, _ := json.Marshal(raw)
	return string(specText)
}

// builds are the build results of the corpus's specs, by spec, which the
// shards share.
type builds struct {
	mu sync.Mutex
	m  map[string]wire.Built
}

// builtFor is the build result of the spec of each query of c, built
// once for every spec of the corpus and kept in built: a build costs more
// than the read it describes, and the corpus has few specs.
func builtFor(t *testing.T, built *builds, c oracleCase) []wire.Built {
	t.Helper()
	built.mu.Lock()
	defer built.mu.Unlock()
	out := make([]wire.Built, len(c.Queries))
	for i, q := range c.Queries {
		specText := c.spec(q)
		b, ok := built.m[specText]
		if !ok {
			b = ext.Build(t, specText)
			if b.Error != nil {
				t.Fatalf("%s: %s", specText, *b.Error)
			}
			built.m[specText] = b
		}
		out[i] = b
	}
	return out
}

// replayCase replays each query of c, case n of the corpus, its build
// results built, into tally.
func replayCase(t *testing.T, n int, c oracleCase, built []wire.Built, tally *oracleTally) {
	t.Helper()
	tally.cases++
	for i, q := range c.Queries {
		got := ext.ExtractBuilt(t, built[i], searched(c, built[i])...)
		if msg := compareQuery(c, q.Answer, got, q.Host, tally); msg != "" {
			t.Errorf("case %d query %d %s: %s\nfiles: %q", n, i, c.spec(q), msg, c.Files)
		}
	}
}

// add adds the counts of o to the tally.
func (tally *oracleTally) add(o oracleTally) {
	tally.cases += o.cases
	tally.values += o.values
	tally.notLiteral += o.notLiteral
	tally.unset += o.unset
	tally.hostLists += o.hostLists
	tally.refusedBoth += o.refusedBoth
	tally.refusedErrata += o.refusedErrata
}

// searched are the files errata sends an entry built as b in case c: the
// inventory, then each file the description's searches find, in the order
// errata sends them.
func searched(c oracleCase, b wire.Built) []wire.File {
	out := []wire.File{accepttest.File(c.Inventory, c.Files[c.Inventory])}
	sentAlready := map[string]bool{c.Inventory: true}
	add := func(p string) {
		if text, ok := c.Files[p]; ok && !sentAlready[p] {
			sentAlready[p] = true
			out = append(out, accepttest.File(p, text))
		}
	}
	for _, s := range b.Description.Searches {
		dir := path.Dir(c.Inventory)
		if s.Dir != nil {
			dir = *s.Dir
		}
		dirs := []string{dir}
		if s.Up {
			dirs = upFrom(dir)
		}
		for _, d := range dirs {
			for _, name := range s.Names {
				add(path.Join(d, name))
			}
			for _, p := range s.Patterns {
				var matched []string
				for name := range c.Files {
					if ok, _ := path.Match(path.Join(d, p), name); ok {
						matched = append(matched, name)
					}
				}
				sort.Strings(matched)
				for _, m := range matched {
					add(m)
				}
			}
		}
	}
	return out
}

// upFrom is dir and each directory above it, to the top.
func upFrom(dir string) []string {
	out := []string{dir}
	for dir != "." {
		dir = path.Dir(dir)
		out = append(out, dir)
	}
	return out
}

// compareQuery is why got disagrees with ansible's answer a, or "".
func compareQuery(c oracleCase, a oracleAnswer, got wire.ExtractReply, host string, tally *oracleTally) string {
	switch {
	case a.Refused != "" && got.Error == nil:
		return "ansible refuses it (" + a.Refused + ") and the plugin reads it: " + accepttest.JSON(got)
	case a.Refused != "":
		tally.refusedBoth++
		return ""
	case got.Error != nil:
		tally.refusedErrata++
		return ""
	case a.Hosts != nil || a.NoGroup && got.NoValue != nil:
		return compareHosts(a, got, tally)
	case a.Values != nil:
		return compareValues(c, a.Values, got, tally)
	}
	return compareValue(c, a, got, host, tally)
}

// compareHosts compares a group's hosts.
func compareHosts(a oracleAnswer, got wire.ExtractReply, tally *oracleTally) string {
	var names []string
	for _, v := range got.Values {
		names = append(names, *v.Text)
	}
	sort.Strings(names)
	if !slices.Equal(names, a.Hosts) && len(names)+len(a.Hosts) > 0 {
		return "the plugin lists " + strings.Join(names, " ") + ", ansible " + strings.Join(a.Hosts, " ")
	}
	tally.hostLists++
	return ""
}

// compareValues compares each host's variable in a group.
func compareValues(c oracleCase, want map[string]json.RawMessage, got wire.ExtractReply, tally *oracleTally) string {
	have := map[string]wire.Value{}
	for _, v := range got.Values {
		have[strings.TrimPrefix(*v.Condition, "host ")] = v
	}
	for h, raw := range want {
		var pv pyValue
		_ = json.Unmarshal(raw, &pv)
		if msg := compareOne(c, pv, have[h], h); msg != "" {
			return msg
		}
		delete(have, h)
		tally.values++
	}
	for h := range have {
		return "the plugin gives host " + h + " a value ansible does not: " + accepttest.JSON(have[h])
	}
	return ""
}

// compareValue compares a host's variable.
func compareValue(c oracleCase, a oracleAnswer, got wire.ExtractReply, host string, tally *oracleTally) string {
	switch {
	case (a.NoHost || a.Unset) && got.NoValue == nil:
		return "ansible sets nothing and the plugin reads " + accepttest.JSON(got)
	case a.NoHost || a.Unset:
		tally.unset++
		return ""
	case len(got.Values) != 1:
		return "ansible sets " + accepttest.JSON(a.Value) + " and the plugin reads " + accepttest.JSON(got)
	}
	if got.Values[0].NotLiteral {
		tally.notLiteral++
	} else {
		tally.values++
	}
	return compareOne(c, *a.Value, got.Values[0], host)
}

// compareOne compares one value the plugin read, v, with ansible's, want.
func compareOne(c oracleCase, want pyValue, v wire.Value, host string) string {
	if v.Text == nil {
		return "ansible gives host " + host + " " + accepttest.JSON(want) + " and the plugin nothing"
	}
	if v.NotLiteral {
		return ""
	}
	text, ok := want.text(iniFile(c, v.File))
	if !ok || text != *v.Text {
		return "host " + host + ": the plugin reads " + accepttest.JSON(v) + " as literal, ansible holds " + accepttest.JSON(want)
	}
	return ""
}

// iniFile reports whether file is c's inventory, read as INI.
func iniFile(c oracleCase, file string) bool {
	if file != c.Inventory {
		return false
	}
	_, err := yamlSource(wire.File{Path: file, Data: []byte(c.Files[file])})
	return errors.Is(err, errNotYAMLInventory)
}

// cfgOracleCase is one case of testdata/oracle/cfg.json: an ansible.cfg
// text gen.go drew, and what configparser read of it as ansible-core
// 2.21.5 reads its config file (cfgoracle.py).
type cfgOracleCase struct {
	Text   string `json:"text"`
	Answer struct {
		Error    string              `json:"error"`
		Sections []string            `json:"sections"`
		Options  map[string][]string `json:"options"`
	} `json:"answer"`
}

// set are the settings of cfgKeys the file sets, as ansible finds them:
// a section whose keys are all of cfgKeys by its header, any other by
// section.key, a DEFAULT key among the keys of each section there is.
func (c cfgOracleCase) set() map[string]bool {
	out := map[string]bool{}
	for _, s := range c.Answer.Sections {
		keys, ok := cfgKeys[s]
		if ok && keys == nil {
			out["["+s+"]"] = true
		}
		for _, k := range c.Answer.Options[s] {
			if slices.Contains(keys, k) {
				out[s+"."+k] = true
			}
		}
	}
	return out
}

// The plugin reads every ansible.cfg of the corpus as configparser does
// with ansible's options: a text configparser refuses, on which ansible
// stops, is a fault; one that sets a setting of cfgKeys names one it
// sets; any other sets nothing. Every count is pinned. Planted breaks:
// cfgHeader taking a header only when the line ends in ]; line taking no
// continuation.
func TestEveryCfgAgreesWithConfigparser(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle/cfg.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []cfgOracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var faults, settings, clean int
	for n, c := range cases {
		_, key, fault := cfgSetting([]byte(c.Text))
		set := c.set()
		named := set[key]
		if rest, ok := strings.CutPrefix(key, cfgDefault+"."); ok {
			for s := range set {
				named = named || strings.HasSuffix(s, "."+rest)
			}
		}
		switch {
		case c.Answer.Error != "" && fault == "":
			t.Errorf("case %d %q: configparser refuses it (%s) and the plugin reads it, setting %q", n, c.Text, c.Answer.Error, key)
		case c.Answer.Error != "":
			faults++
		case fault != "":
			t.Errorf("case %d %q: the plugin refuses it (%s) and configparser reads it", n, c.Text, fault)
		case len(set) > 0 && !named:
			t.Errorf("case %d %q: the file sets %v and the plugin names %q", n, c.Text, slices.Sorted(maps.Keys(set)), key)
		case len(set) > 0:
			settings++
		case key != "":
			t.Errorf("case %d %q: the file sets nothing of cfgKeys and the plugin names %q", n, c.Text, key)
		default:
			clean++
		}
	}
	t.Logf("faults %d, settings %d, clean %d", faults, settings, clean)
	if faults != 563 || settings != 395 || clean != 542 {
		t.Errorf("the corpus compares %d faults, %d settings, %d clean", faults, settings, clean)
	}
}
