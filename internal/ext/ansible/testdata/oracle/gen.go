//go:build ignore

// Command gen writes the cases the ansible kind's oracle asks ansible-core
// about, and merges its answers into the file the tests replay. From
// internal/ext/ansible/testdata/oracle:
//
//	go run gen.go cases <dir>               # write <dir>/<n>/ with each case's files and case.json
//	python3 -I oracle.py <dir> >answers.txt # in a pod with ansible-core 2.21.5 (oracle.py's header)
//	go run gen.go merge <dir> answers.txt   # write inventory.json here
//
// The cases are seeded, so a run writes the same files. Each case is an
// inventory, INI or YAML, the group_vars and host_vars beside it, and
// sometimes beside a playbook directory, and queries: a host's variable,
// each host's variable in a group, and a group's hosts. The first 1500
// draw from one seed; the 500 after them from another, aimed at what the
// first leave out: a host in several groups whose group_vars set one
// variable beside both directories, and files that are valid JSON.
//
// The ansible.cfg cases are a list of texts, which configparser answers
// as ansible-core reads the file, no Ansible run per text:
//
//	go run gen.go cfgcases cfgcases.json
//	python3 -I cfgoracle.py cfgcases.json >cfg.json  # in the same pod
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// query is one question about a case, and its answer once merged.
type query struct {
	Host     string          `json:"host,omitempty"`
	Group    string          `json:"group,omitempty"`
	Variable string          `json:"variable,omitempty"`
	Answer   json.RawMessage `json:"answer,omitempty"`
}

// tcase is one case: its files by path, the inventory's path, the
// playbook directory or "", and its queries.
type tcase struct {
	Files     map[string]string `json:"files"`
	Inventory string            `json:"inventory"`
	Playbook  string            `json:"playbook,omitempty"`
	Queries   []query           `json:"queries"`
}

// first is how many cases the first seed draws, count how many there are.
const (
	first = 1500
	count = 2000
)

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) == 4 && os.Args[1] == "merge":
		check(merge(os.Args[2], os.Args[3]))
	case len(os.Args) == 3 && os.Args[1] == "cfgcases":
		check(writeCfgCases(os.Args[2]))
	default:
		fmt.Fprintln(os.Stderr, "usage: go run gen.go cases <dir> | merge <dir> <answers> | cfgcases <file>")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// pools of names and values the cases draw from.
var (
	groups    = []string{"web", "db", "app", "edge", "all", "ungrouped", "h1"}
	hostPats  = []string{"h1", "h2", "h3", "web[1:2]", "h[1:3]", "h1:2222", "h2:0022", "db[a:b]", "[10.0.0.1]:22", "h4", "app"}
	hostNames = []string{"h1", "h2", "h3", "h4", "web1", "web2", "dba", "dbb", "10.0.0.1", "app"}
	varNames  = []string{"v", "w", "p", "ansible_port", "ansible_group_priority"}
	iniValues = []string{"1", "2", "'x'", "\"y y\"", "True", "yes", "0x10", "\"{{ v }}\"", "[1, 2]", "1.5", "1.50", "010", "None", "''", "a b", "-3", "07"}
	ymlValues = []string{"1", "2", "x", "'y y'", "true", "yes", "On", "0x10", "'{{ v }}'", "[1, 2]", "{a: 1}", "1.5", "1.10", "010", "0o10", "1_000", "1e3", "1.0e+3", "null", "~", "", "!unsafe 'u'", "2001-12-14", "1:20", "-3", "'7'", "\"q\""}
	prios     = []string{"1", "2", "5", "10", "-1", "3"}
)

func writeCases(dir string) error {
	r := rand.New(rand.NewSource(316))
	extra := rand.New(rand.NewSource(3162))
	for n := range count {
		c := makeCase(r)
		if n >= first {
			c = makeExtraCase(extra)
		}
		d := filepath.Join(dir, strconv.Itoa(n))
		for name, text := range c.Files {
			p := filepath.Join(d, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				return err
			}
		}
		out, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(d, "case.json"), out, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func pick(r *rand.Rand, from []string) string { return from[r.Intn(len(from))] }

// makeCase draws one case.
func makeCase(r *rand.Rand) tcase {
	c := tcase{Files: map[string]string{}}
	invDir := pick(r, []string{".", "inv", "inventories/prod"})
	if r.Intn(2) == 0 {
		c.Inventory = filepath.Join(invDir, pick(r, []string{"hosts", "hosts.ini", "inventory"}))
		c.Files[c.Inventory] = iniInventory(r)
	} else {
		c.Inventory = filepath.Join(invDir, pick(r, []string{"hosts.yml", "hosts.yaml", "hosts", "inv.json"}))
		c.Files[c.Inventory] = yamlInventory(r)
	}
	varsFiles(r, c.Files, invDir)
	if r.Intn(3) == 0 {
		c.Playbook = pick(r, []string{"pb", "playbooks"})
		varsFiles(r, c.Files, c.Playbook)
	}
	for range 4 {
		c.Queries = append(c.Queries, query{Host: pick(r, hostNames), Variable: pick(r, varNames)})
	}
	c.Queries = append(c.Queries, query{Group: pick(r, groups)}, query{Group: pick(r, groups), Variable: pick(r, varNames[:3])})
	return c
}

// iniInventory draws an INI inventory.
func iniInventory(r *rand.Rand) string {
	var b strings.Builder
	tag := ""
	for range 3 + r.Intn(10) {
		switch k := r.Intn(10); {
		case k < 3:
			tag = pick(r, []string{"", "", ":vars", ":children", ":hosts"})
			fmt.Fprintf(&b, "[%s%s]\n", pick(r, groups), tag)
		case tag == ":vars":
			key := pick(r, varNames)
			v := pick(r, iniValues)
			if key == "ansible_group_priority" {
				v = pick(r, prios)
			}
			fmt.Fprintf(&b, "%s=%s\n", key, v)
		case tag == ":children":
			fmt.Fprintf(&b, "%s\n", pick(r, groups[:4]))
		default:
			b.WriteString(pick(r, hostPats))
			for range r.Intn(3) {
				fmt.Fprintf(&b, " %s=%s", pick(r, varNames[:4]), strings.ReplaceAll(pick(r, iniValues), " ", ""))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// yamlInventory draws a YAML inventory: a mapping of groups, each with
// vars, children and hosts, children nested a level or two.
func yamlInventory(r *rand.Rand) string {
	var b strings.Builder
	if r.Intn(40) == 0 {
		return pick(r, []string{"plugin: constructed\n", "[web]\nh1 v=1\n", "h1 v=1\n", "", "{}\n", "web:\n  hosts:\n    h1:\n---\n"})
	}
	keys := newKeys(r)
	for range 1 + r.Intn(3) {
		yamlGroup(r, &b, keys.pick(groups), 0)
	}
	return b.String()
}

// yamlGroup writes the group name at depth.
func yamlGroup(r *rand.Rand, b *strings.Builder, name string, depth int) {
	ind := strings.Repeat("    ", depth)
	if r.Intn(10) == 0 {
		fmt.Fprintf(b, "%s%s:\n", ind, name)
		return
	}
	fmt.Fprintf(b, "%s%s:\n", ind, name)
	for _, section := range r.Perm(3) {
		switch section {
		case 0:
			if r.Intn(2) == 0 {
				continue
			}
			fmt.Fprintf(b, "%s  vars:\n", ind)
			keys := newKeys(r)
			for range 1 + r.Intn(3) {
				key := keys.pick(varNames)
				v := pick(r, ymlValues)
				if key == "ansible_group_priority" {
					v = pick(r, prios)
				}
				fmt.Fprintf(b, "%s    %s: %s\n", ind, key, v)
			}
		case 1:
			if depth > 1 || r.Intn(2) == 0 {
				continue
			}
			fmt.Fprintf(b, "%s  children:\n", ind)
			keys := newKeys(r)
			for range 1 + r.Intn(2) {
				yamlGroup(r, b, keys.pick(groups[:4]), depth+1)
			}
		case 2:
			if r.Intn(4) == 0 {
				continue
			}
			if r.Intn(8) == 0 {
				fmt.Fprintf(b, "%s  hosts: %s\n", ind, pick(r, hostNames))
				continue
			}
			fmt.Fprintf(b, "%s  hosts:\n", ind)
			keys := newKeys(r)
			for range 1 + r.Intn(3) {
				fmt.Fprintf(b, "%s    %s:", ind, yamlKey(keys.pick(hostPats)))
				if r.Intn(2) == 0 {
					b.WriteString("\n")
					continue
				}
				b.WriteString("\n")
				vk := newKeys(r)
				for range 1 + r.Intn(2) {
					fmt.Fprintf(b, "%s      %s: %s\n", ind, vk.pick(varNames[:4]), pick(r, ymlValues))
				}
			}
		}
	}
}

// keys draws the keys of one YAML mapping: each once, but for one
// mapping in twenty, which may repeat a key, as a hand-written file
// sometimes does.
type keys struct {
	r      *rand.Rand
	repeat bool
	seen   map[string]bool
}

func newKeys(r *rand.Rand) *keys {
	return &keys{r: r, repeat: r.Intn(20) == 0, seen: map[string]bool{}}
}

// pick draws a key from pool, one not drawn before unless k may repeat or
// every key of pool is drawn.
func (k *keys) pick(pool []string) string {
	for range 20 {
		p := pick(k.r, pool)
		if k.repeat || !k.seen[p] {
			k.seen[p] = true
			return p
		}
	}
	return pick(k.r, pool)
}

// yamlKey is a host pattern written as a YAML key: quoted when it starts
// with [, which YAML reads as a list.
func yamlKey(p string) string {
	if strings.HasPrefix(p, "[") {
		return "'" + p + "'"
	}
	return p
}

// varsFiles draws the group_vars and host_vars of dir.
func varsFiles(r *rand.Rand, files map[string]string, dir string) {
	for range r.Intn(5) {
		sub, name := "group_vars", pick(r, groups[:6])
		if r.Intn(3) == 0 {
			sub, name = "host_vars", pick(r, hostNames)
		}
		files[filepath.Join(dir, sub, name+pick(r, []string{"", ".yml", ".yaml", ".json", ".yml", ".txt"}))] = varsText(r)
	}
}

// varsText draws a vars file.
func varsText(r *rand.Rand) string {
	switch r.Intn(25) {
	case 0:
		return ""
	case 1:
		return "- a\n"
	case 2:
		return "---\n"
	case 3:
		return "[]\n"
	case 4:
		return "v: 1\nv: 2\n"
	}
	var b strings.Builder
	keys := map[string]bool{}
	for range 1 + r.Intn(3) {
		k := pick(r, varNames)
		if keys[k] {
			continue
		}
		keys[k] = true
		fmt.Fprintf(&b, "%s: %s\n", k, pick(r, ymlValues))
	}
	return b.String()
}

// splitGroups are the groups of a split case.
var splitGroups = []string{"a", "b", "c", "web"}

// jsonValues are the values a JSON file draws: numbers Python's json
// module types otherwise than YAML 1.1, its constants, strings, and a
// list and a mapping.
var jsonValues = []string{
	"1e3", "1.5E+2", "2.5e-3", "1E400", "-0", "0", "10", "-7", "0.25", "1.50", "0.1", "100.0", "-0.0", "1.0", "12345678901234567890",
	"NaN", "Infinity", "-Infinity", "true", "false", "null",
	`"x"`, `"1e3"`, `"yes"`, `"{{ v }}"`, `"a\/b"`, `"\u00e9"`, `""`, "[1, 2]", `{"a": 1}`,
}

// makeExtraCase draws one case of the second seed: a split case or a
// JSON case.
func makeExtraCase(r *rand.Rand) tcase {
	if r.Intn(2) == 0 {
		return splitCase(r)
	}
	return jsonCase(r)
}

// splitCase draws hosts in several groups of one depth or two, with
// group_vars of one variable beside the inventory and beside the
// playbook, so the order of the two directories decides.
func splitCase(r *rand.Rand) tcase {
	c := tcase{Files: map[string]string{}}
	invDir := pick(r, []string{"inv", "inv", "."})
	c.Playbook = pick(r, []string{"pb", "pb", "."})
	c.Inventory = filepath.Join(invDir, "hosts")
	var b strings.Builder
	for _, g := range splitGroups {
		if r.Intn(4) == 0 {
			continue
		}
		fmt.Fprintf(&b, "[%s]\n", g)
		for _, h := range []string{"h1", "h2", "h3"} {
			if r.Intn(2) == 0 {
				b.WriteString(h + "\n")
			}
		}
		if r.Intn(4) == 0 {
			fmt.Fprintf(&b, "[%s:vars]\nansible_group_priority=%s\n", g, pick(r, prios))
		}
	}
	if r.Intn(3) == 0 {
		fmt.Fprintf(&b, "[top:children]\n%s\n", pick(r, splitGroups))
	}
	c.Files[c.Inventory] = b.String()
	for _, dir := range []string{invDir, c.Playbook} {
		tag := "inv"
		if dir == c.Playbook {
			tag = "pb"
		}
		for _, g := range append([]string{"all", "top"}, splitGroups...) {
			if r.Intn(2) == 0 {
				continue
			}
			name := filepath.Join(dir, "group_vars", g+pick(r, []string{"", ".yml", ".json"}))
			text := fmt.Sprintf("v: %s_%s\n", tag, g)
			if strings.HasSuffix(name, ".json") {
				text = fmt.Sprintf("{\"v\": \"%s_%s\"}\n", tag, g)
			}
			c.Files[name] = text
		}
		if r.Intn(4) == 0 {
			c.Files[filepath.Join(dir, "host_vars", "h1.yml")] = "v: " + tag + "_h1\n"
		}
	}
	for _, h := range []string{"h1", "h2", "h3"} {
		c.Queries = append(c.Queries, query{Host: h, Variable: "v"})
	}
	c.Queries = append(c.Queries, query{Group: pick(r, splitGroups), Variable: "v"}, query{Group: "all", Variable: "v"})
	return c
}

// jsonCase draws an inventory, JSON or not, and vars files of which most
// are valid JSON, under every name ansible tries.
func jsonCase(r *rand.Rand) tcase {
	c := tcase{Files: map[string]string{}}
	invDir := pick(r, []string{".", "inv"})
	if r.Intn(2) == 0 {
		c.Inventory = filepath.Join(invDir, pick(r, []string{"hosts", "hosts.json", "inv.json", "hosts.yml"}))
		c.Files[c.Inventory] = jsonInventory(r)
	} else {
		c.Inventory = filepath.Join(invDir, "hosts")
		c.Files[c.Inventory] = "[web]\nh1\nh2\n[db]\nh2\n"
	}
	if r.Intn(3) == 0 {
		c.Playbook = "pb"
	}
	for _, dir := range []string{invDir, c.Playbook} {
		if dir == "" {
			continue
		}
		for range 1 + r.Intn(3) {
			sub, name := "group_vars", pick(r, []string{"all", "web", "db"})
			if r.Intn(3) == 0 {
				sub, name = "host_vars", pick(r, []string{"h1", "h2"})
			}
			c.Files[filepath.Join(dir, sub, name+pick(r, []string{".json", ".json", "", ".yml"}))] = jsonVars(r)
		}
	}
	for range 4 {
		c.Queries = append(c.Queries, query{Host: pick(r, []string{"h1", "h2"}), Variable: pick(r, []string{"v", "w", "p"})})
	}
	c.Queries = append(c.Queries, query{Group: pick(r, []string{"web", "db", "all"})}, query{Group: pick(r, []string{"web", "db", "all"}), Variable: "v"})
	return c
}

// jsonSpace draws the white space JSON allows between two tokens.
func jsonSpace(r *rand.Rand) string {
	return pick(r, []string{"", " ", " ", "\n  ", "\t"})
}

// jsonObject writes a JSON object of the keys and values given, spaced
// as jsonSpace draws; a key may come twice, as Python's json takes it.
func jsonObject(r *rand.Rand, keys, values []string) string {
	var b strings.Builder
	b.WriteString("{" + jsonSpace(r))
	for i, k := range keys {
		if i > 0 {
			b.WriteString("," + jsonSpace(r))
		}
		fmt.Fprintf(&b, "%q:%s%s", k, jsonSpace(r), values[i])
	}
	b.WriteString(jsonSpace(r) + "}")
	return b.String()
}

// jsonVars draws a vars file: a JSON object of variables, now and then
// one with a repeated key, a key Ansible's decoder reads, or YAML that is
// no JSON.
func jsonVars(r *rand.Rand) string {
	switch r.Intn(30) {
	case 0:
		return `{"v": 1, "v": 2}` + "\n"
	case 1:
		return `{"v": {"__ansible_unsafe": "u"}}` + "\n"
	case 2:
		return "v: 1e3\nw: -0\n"
	case 3:
		return "[]\n"
	}
	var keys, values []string
	for _, k := range []string{"v", "w", "p"} {
		if r.Intn(3) != 0 {
			keys = append(keys, k)
			values = append(values, pick(r, jsonValues))
		}
	}
	return jsonObject(r, keys, values) + "\n"
}

// jsonInventory draws a JSON inventory: groups web and db, their hosts
// with variables, and the vars of a group.
func jsonInventory(r *rand.Rand) string {
	var groups, bodies []string
	for _, g := range []string{"web", "db"} {
		if r.Intn(3) == 0 {
			continue
		}
		var hk, hv []string
		for _, h := range []string{"h1", "h2"} {
			if r.Intn(3) == 0 {
				continue
			}
			hk = append(hk, h)
			if r.Intn(3) == 0 {
				hv = append(hv, "null")
				continue
			}
			hv = append(hv, jsonObject(r, []string{pick(r, []string{"v", "w", "p"})}, []string{pick(r, jsonValues)}))
		}
		sk, sv := []string{"hosts"}, []string{jsonObject(r, hk, hv)}
		if r.Intn(2) == 0 {
			sk, sv = append(sk, "vars"), append(sv, jsonObject(r, []string{"v"}, []string{pick(r, jsonValues)}))
		}
		groups, bodies = append(groups, g), append(bodies, jsonObject(r, sk, sv))
	}
	if len(groups) == 0 {
		return "{}\n"
	}
	return jsonObject(r, groups, bodies) + "\n"
}

// cfgHeaders, cfgLines and cfgBad are the lines an ansible.cfg case
// draws: section headers with and without comments after them; keys of
// cfgKeys and others in every case, ; and # comments, indented lines and
// blanks; and lines configparser refuses, drawn seldom so that most texts
// read.
var (
	cfgHeaders = []string{
		"[defaults]", "[defaults] # tuned", "[defaults] ; tuned", "[defaults];x", "  [defaults]", "[Defaults]", "[DEFAULT]",
		"[inventory]", "[inventory] # x ]", "[inventory_plugin_yaml]", "[vars_host_group_vars]", "[other]", "[defaults]]",
		"[ defaults ]", "\t[inventory]", "[defaults] [x]",
	}
	cfgLines = []string{
		"precedence = all_inventory", "PRECEDENCE=all_inventory", "precedence: all_inventory", "  precedence = all_inventory",
		"precedence = all_inventory ; c", "#precedence = x", ";precedence = x", " # precedence = x", "\tprecedence = x",
		"forks = 5", "precedence =", "Vars_Plugins = ./vp", "playbook_dir: pb", "enable_plugins = yaml",
		"ignore_patterns: x", "host_pattern_mismatch = ignore", "x = 1", "yaml_valid_extensions = .yml", "stage = task",
		"precedence;x = y", "precedence #x = y", "  forks = 6", "", "", "# comment", "; comment",
	}
	cfgBad = []string{"forks", "=x", "[defaults", "[]", "x = 1", "forks = 5"}
)

// writeCfgCases writes the ansible.cfg texts, each a header and one to
// seven lines after it, a line now and then a header of its own; a text
// in twenty starts with no header, and one line in fifteen is one of
// cfgBad, which may repeat a key.
func writeCfgCases(file string) error {
	r := rand.New(rand.NewSource(3163))
	texts := make([]string, 0, 1500)
	for range 1500 {
		var b strings.Builder
		if r.Intn(20) != 0 {
			b.WriteString(pick(r, cfgHeaders) + "\n")
		}
		used := map[string]bool{}
		for range 1 + r.Intn(7) {
			line := pick(r, cfgLines)
			switch {
			case r.Intn(15) == 0:
				line = pick(r, cfgBad)
			case r.Intn(5) == 0:
				line, used = pick(r, cfgHeaders), map[string]bool{}
			case used[line] && strings.TrimSpace(line) != "":
				continue
			}
			used[line] = true
			b.WriteString(line + "\n")
		}
		texts = append(texts, b.String())
	}
	out, err := json.Marshal(texts)
	if err != nil {
		return err
	}
	return os.WriteFile(file, out, 0o644)
}

// merge reads the answers and writes inventory.json: every case with its
// files, and each query's answer.
func merge(dir, answers string) error {
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	got := map[string]json.RawMessage{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		key, ans, ok := strings.Cut(sc.Text(), " ")
		if ok {
			got[key] = json.RawMessage(ans)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	var cases []tcase
	for n := range count {
		data, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(n), "case.json"))
		if err != nil {
			return err
		}
		var c tcase
		if err := json.Unmarshal(data, &c); err != nil {
			return err
		}
		for i := range c.Queries {
			a, ok := got[strconv.Itoa(n)+"/"+strconv.Itoa(i)]
			if !ok {
				return fmt.Errorf("no answer for case %d query %d", n, i)
			}
			c.Queries[i].Answer = a
		}
		cases = append(cases, c)
	}
	var b strings.Builder
	b.WriteString("[\n")
	for i, c := range cases {
		line, err := json.Marshal(c)
		if err != nil {
			return err
		}
		b.Write(line)
		if i < len(cases)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return os.WriteFile("inventory.json", []byte(b.String()), 0o644)
}
