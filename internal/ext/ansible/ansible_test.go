package ansible

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// tb is what the helpers need of a test, which a rapid.T has too.
type tb interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

// cells is a reply written out: each value as file:line=text, with
// " (not literal)" and " [condition]" when they apply, or the error or the
// reason for no value.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += " (not literal)"
		}
		if v.Condition != nil {
			c += " [" + *v.Condition + "]"
		}
		out = append(out, c)
	}
	return out
}

// read is the cells of spec over files.
func read(t tb, spec string, files ...wire.File) string {
	t.Helper()
	return strings.Join(cells(ext.Extract(t, spec, files...)), "\n")
}

// expectCells fails the test unless spec over files reads want, or, for a
// want that starts with "error: " or "no value: ", a reply that starts so
// and holds the rest.
func expectCells(t *testing.T, spec, want string, files ...wire.File) {
	t.Helper()
	got := read(t, spec, files...)
	for _, prefix := range []string{"error: ", "no value: "} {
		if rest, ok := strings.CutPrefix(want, prefix); ok {
			if !strings.HasPrefix(got, prefix) || !strings.Contains(got, rest) {
				t.Errorf("%s\ngot  %q\nwant %q", spec, got, want)
			}
			return
		}
	}
	if got != want {
		t.Errorf("%s\ngot  %q\nwant %q", spec, got, want)
	}
}

// f is a file of a test.
var f = accepttest.File

// describe offers protocol 3 alone, and the plugin names its fields and
// reads one file. Planted break: served speaking protocol 2.
func TestDescribeSpeaksProtocol3(t *testing.T) {
	var reply wire.DescribeReply
	if err := json.Unmarshal(ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3}}), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Protocol != 3 || reply.Name != "ansible" || reply.Where != wire.WhereFile || len(reply.Fields) != 8 {
		t.Fatalf("describe: %+v", reply)
	}
}

// A spec asks one question: a host's variable, each host's variable in a
// group, a group's hosts, or a key of a collection or a role; anything
// else is refused when the entry is built. Planted break: checkInventory
// taking a group with both variable and hosts.
func TestSpecRefusesWhatItCannotAnswer(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`: "one of host and group",
		`{"host":"h","group":"g","variable":"v"}`: "one of host and group",
		`{"host":"h"}`:  "variable",
		`{"group":"g"}`: "variable",
		`{"group":"g","variable":"v","hosts":true}`:      "variable",
		`{"host":"h","hosts":true,"variable":"v"}`:       "hosts",
		`{"host":"a/b","variable":"v"}`:                  "/",
		`{"host":"h","variable":"v","key":"version"}`:    "key",
		`{"collection":"a.b"}`:                           "key",
		`{"collection":"a.b","key":"colour"}`:            "colour",
		`{"role":"r","key":"type"}`:                      "type",
		`{"role":"r","collection":"c","key":"name"}`:     "collection",
		`{"role":"r","key":"src","host":"h"}`:            "leave out host",
		`{"group":"g","hosts":true,"playbook_dir":"pb"}`: "playbook_dir",
		`{"host":"h","variable":"hostvars"}`:             "hostvars",
		`{"host":"h","variable":"v","colour":1}`:         "colour",
	} {
		got := ext.Refusal(t, spec)
		if !strings.Contains(got, want) {
			t.Errorf("%s: refused %q, want it to name %q", spec, got, want)
		}
	}
}

// The searches errata runs for a host's variable: ansible.cfg up from the
// inventory, the host's host_vars by each name ansible tries, every
// group_vars file; and the same beside a playbook directory, with its
// vars_plugins, a directory that refuses the entry. A requirement
// searches nothing. Planted breaks: varsSearch leaving out .json;
// searches leaving out vars_plugins.
func TestSearchesFindTheFilesAnsibleReads(t *testing.T) {
	got := accepttest.JSON(ext.Build(t, `{"host":"h1","variable":"v","playbook_dir":"pb"}`).Description.Searches)
	for _, want := range []string{`"names":["ansible.cfg"],"up":true`, `"dir":"pb"`, `"host_vars/h1.json"`, `"host_vars/h1"`, `"patterns":["group_vars/*"]`, `{"dir":"pb","names":["vars_plugins"]}`} {
		if !strings.Contains(got, want) {
			t.Errorf("searches %s lack %s", got, want)
		}
	}
	if s := ext.Build(t, `{"role":"r","key":"src"}`).Description.Searches; len(s) != 0 {
		t.Errorf("a requirement searches %s", accepttest.JSON(s))
	}
}

// Each level errata sees, lowest first, as ansible 2.21's default
// precedence merges them; each test sets the variable at two levels and
// the higher wins. Planted breaks: layers putting group_vars/all above a
// group's group_vars; layers reading every group beside the playbook
// before the groups beside the inventory.
func TestPrecedenceFollowsAnsible(t *testing.T) {
	inv := f("inv/hosts", "[all:vars]\nv=all_inventory\n[web]\nh1\n[web:vars]\nv=groups_inventory\n")
	gvAll := f("inv/group_vars/all.yml", "v: all_plugins_inventory\n")
	pbAll := f("pb/group_vars/all.yml", "v: all_plugins_play\n")
	gvWeb := f("inv/group_vars/web.yml", "v: groups_plugins_inventory\n")
	pbWeb := f("pb/group_vars/web.yml", "v: groups_plugins_play\n")
	hvInv := f("inv/host_vars/h1.yml", "v: host_vars_inventory\n")
	hvPb := f("pb/host_vars/h1.yml", "v: host_vars_play\n")
	spec := `{"host":"h1","variable":"v","playbook_dir":"pb"}`
	steps := [][]wire.File{{inv}, {inv, gvAll}, {inv, gvAll, pbAll}, {inv, pbAll, gvWeb}, {inv, gvWeb, pbWeb}, {inv, pbWeb, hvInv}, {inv, hvInv, hvPb}}
	wants := []string{"inv/hosts:6=groups_inventory", "inv/group_vars/all.yml:1=all_plugins_inventory", "pb/group_vars/all.yml:1=all_plugins_play", "inv/group_vars/web.yml:1=groups_plugins_inventory", "pb/group_vars/web.yml:1=groups_plugins_play", "inv/host_vars/h1.yml:1=host_vars_inventory", "pb/host_vars/h1.yml:1=host_vars_play"}
	for i, files := range steps {
		expectCells(t, spec, wants[i]+" [host h1]", files...)
	}
	// The inventory's own host variable sits above every group level and
	// below host_vars.
	expectCells(t, spec, "inv/hosts:1=host [host h1]", f("inv/hosts", "h1 v=host\n[web]\nh1\n"), pbWeb)
	expectCells(t, spec, "inv/host_vars/h1.yml:1=host_vars_inventory [host h1]", f("inv/hosts", "h1 v=host\n"), hvInv)
	// Every group beside the inventory sits below every group beside the
	// playbook: the low group a beside the playbook wins over the high
	// group b beside the inventory (ansible-inventory --playbook-dir,
	// measured).
	two := f("inv/hosts", "[a]\nh1\n[b]\nh1\n")
	expectCells(t, spec, "pb/group_vars/a.yml:1=pb_a [host h1]", two, f("inv/group_vars/b.yml", "v: inv_b\n"), f("pb/group_vars/a.yml", "v: pb_a\n"))
	expectCells(t, spec, "pb/group_vars/b.yml:1=pb_b [host h1]", two, f("inv/group_vars/a.yml", "v: inv_a\n"), f("pb/group_vars/b.yml", "v: pb_b\n"))
}

// Groups merge by depth, then ansible_group_priority, then name; a child
// sits deeper than its parent. Planted break: sortedGroups ignoring the
// priority.
func TestGroupsMergeByDepthPriorityAndName(t *testing.T) {
	spec := `{"host":"h1","variable":"v"}`
	expectCells(t, spec, "hosts:6=b [host h1]", f("hosts", "[a]\nh1\n[b]\nh1\n[b:vars]\nv=b\n[a:vars]\nv=a\n"))
	expectCells(t, spec, "hosts:6=a [host h1]", f("hosts", "[a]\nh1\n[b]\nh1\n[a:vars]\nv=a\nansible_group_priority=2\n[b:vars]\nv=b\n"))
	expectCells(t, spec, "hosts:4=child [host h1]", f("hosts", "[z]\nh1\n[z:vars]\nv=child\n[a:children]\nz\n[a:vars]\nv=parent\n"))
	// A priority from a group_vars file is a plain variable.
	expectCells(t, spec, "hosts:6=b [host h1]", f("hosts", "[a]\nh1\n[b]\nh1\n[b:vars]\nv=b\n[a:vars]\nv=a\n"), f("group_vars/a.yml", "ansible_group_priority: 9\n"))
}

// INI values are what ansible's literal_eval reads: a quoted string is the
// text inside, a number or True is typed and literal, a template is not
// literal. YAML values follow YAML 1.1 as PyYAML reads it: -0 is the int
// 0, -0.0 the float of that repr (measured). Planted breaks: plainLiteral
// taking yes as a literal; decimal taking -0.
func TestValuesAreLiteralOnlyWhenAnsibleReadsTheText(t *testing.T) {
	spec := `{"host":"h1","variable":"v"}`
	for text, want := range map[string]string{
		"v=1":           "1",
		"v='a b'":       "a b",
		"v=True":        "True",
		"v=\"{{ x }}\"": "{{ x }} (not literal)",
		"v=0x10":        "0x10 (not literal)",
		"v=[1,2]":       "[1,2] (not literal)",
	} {
		value, notLiteral := strings.CutSuffix(want, " (not literal)")
		cell := "hosts:1=" + value
		if notLiteral {
			cell += " (not literal)"
		}
		expectCells(t, spec, cell+" [host h1]", f("hosts", "h1 "+text+"\n"))
	}
	for text, want := range map[string]string{
		"v: 1":           "hosts.yml:4=1 [host h1]",
		"v: true":        "hosts.yml:4=true [host h1]",
		"v: yes":         "hosts.yml:4=yes (not literal) [host h1]",
		"v: '7'":         "hosts.yml:4=7 [host h1]",
		"v: 1.10":        "hosts.yml:4=1.10 (not literal) [host h1]",
		"v: -0":          "hosts.yml:4=-0 (not literal) [host h1]",
		"v: -0.0":        "hosts.yml:4=-0.0 [host h1]",
		"v: !unsafe 'u'": "hosts.yml:4=u (not literal) [host h1]",
		"v: '{{ x }}'":   "hosts.yml:4={{ x }} (not literal) [host h1]",
		"v: 2001-12-14":  "hosts.yml:4=2001-12-14 (not literal) [host h1]",
		"v: null":        "hosts.yml:4=null [host h1]",
	} {
		expectCells(t, spec, want, f("hosts.yml", "all:\n  hosts:\n    h1:\n"+"      "+text+"\n"))
	}
}

// A host's port comes with the host the first time it is read, not after.
// Planted break: addHost setting the port on a host already read.
func TestPortComesWithTheHost(t *testing.T) {
	spec := `{"host":"h1","variable":"ansible_port"}`
	expectCells(t, spec, "hosts:1=2222 [host h1]", f("hosts", "h1:2222\nh1:3333\n"))
	expectCells(t, spec, "no value: ansible_port", f("hosts", "h1\nh1:2222\n"))
	expectCells(t, spec, "hosts:1=22 (not literal) [host h1]", f("hosts", "h1:022\n"))
}

// A child the yaml plugin passes over as no group, such as web: 5, is the
// group of that name when there is one, else the host, else refused, as
// ansible-core 2.21.5 answers (measured). Planted break: addChild
// refusing a host of the child's name.
func TestAPassedOverChildIsTheGroupOrHostOfItsName(t *testing.T) {
	hosts := `{"group":"g","hosts":true}`
	expectCells(t, hosts, "error: \"web\" is not a known host nor group", f("hosts.yml", "all:\n  children:\n    web: 5\n"))
	expectCells(t, hosts, "error: \"h1\" is not a known host nor group", f("hosts.yml", "g:\n  children:\n    h1: 5\nall:\n  hosts:\n    h1:\n"))
	expectCells(t, hosts, "hosts.yml:6=h1", f("hosts.yml", "all:\n  hosts:\n    h1:\ng:\n  children:\n    h1: 5\n"))
	expectCells(t, hosts, "hosts.yml:3=w1", f("hosts.yml", "web:\n  hosts:\n    w1:\ng:\n  children:\n    web: 5\n"))
}

// A group's hosts are its own and its children's, each once; a group's
// variable is answered for each of them. Planted break: groupHosts
// listing only the group's own hosts.
func TestGroupAnswersForEachHost(t *testing.T) {
	inv := f("hosts", "[web]\nw[1:2]\n[db]\nd1\nw1\n[prod:children]\nweb\ndb\n[prod:vars]\nv=p\n")
	expectCells(t, `{"group":"prod","hosts":true}`, "hosts:2=w1\nhosts:2=w2\nhosts:4=d1", inv)
	expectCells(t, `{"group":"prod","variable":"v"}`, "hosts:10=p [host w1]\nhosts:10=p [host w2]\nhosts:10=p [host d1]", inv)
	expectCells(t, `{"group":"ungrouped","hosts":true}`, "no value: has no host", inv)
	expectCells(t, `{"group":"nope","hosts":true}`, "no value: no group", inv)
	expectCells(t, `{"group":"ungrouped","hosts":true}`, "hosts:1=lone", f("hosts", "lone\n[web]\nw1\n"))
}

// What ansible decides when it runs, or what errata cannot read, makes
// the entry unknown: a vault, a script, a TOML or plugin inventory, a
// repeated YAML key, a mapping, an ansible.cfg setting that changes the
// read, a vaulted vars file a lookup reaches. Planted breaks: readSource
// reading a #! file as INI; checkConfigs skipping the directories above
// the inventory; cfgHeader taking a header only when the line ends in ].
func TestUnknownWhenAnsibleDecides(t *testing.T) {
	spec := `{"host":"h1","variable":"v"}`
	expectCells(t, spec, "error: vault", f("hosts", "$ANSIBLE_VAULT;1.1;AES256\n3132\n"))
	expectCells(t, spec, "error: #!", f("hosts", "#!/bin/sh\necho {}\n"))
	expectCells(t, spec, "error: TOML", f("hosts.toml", "[web.hosts.h1]\n"))
	expectCells(t, spec, "error: inventory plugin", f("aws_ec2.yml", "plugin: amazon.aws.aws_ec2\n"))
	expectCells(t, spec, "error: repeated", f("hosts.yml", "all:\n  hosts:\n    h1:\n      v: 1\n      v: 2\n"))
	expectCells(t, spec, "error: a mapping or a list", f("hosts", "h1\n"), f("host_vars/h1.yml", "v: {a: 1}\n"))
	expectCells(t, spec, "error: vault", f("hosts", "h1\n"), f("group_vars/all.yml", "$ANSIBLE_VAULT;1.1;AES256\n3132\n"))
	expectCells(t, spec, "hosts:1=1 [host h1]", f("hosts", "h1 v=1\n"), f("group_vars/all.yml", "$ANSIBLE_VAULT;1.1;AES256\n3132\n"), f("host_vars/h1.yml", "w: 1\n"))
	expectCells(t, spec, "error: precedence", f("inv/hosts", "h1 v=1\n"), f("ansible.cfg", "[defaults]\nPrecedence = all_inventory\n"))
	expectCells(t, spec, "error: [vars_host_group_vars]", f("inv/hosts", "h1 v=1\n"), f("inv/ansible.cfg", "[vars_host_group_vars]\nstage = task\n"))
	expectCells(t, spec, "hosts:1=1 [host h1]", f("hosts", "h1 v=1\n"), f("ansible.cfg", "[defaults]\nforks = 5\n# precedence = x\n"))
	expectCells(t, spec, "error: ansible.cfg:2: sets defaults.precedence", f("hosts", "h1 v=1\n"), f("ansible.cfg", "[defaults] # tuned\nprecedence = all_inventory\n"))
	expectCells(t, spec, "error: does not declare", f("hosts", "[web:children]\nnope\n"))
	// A key YAML 1.1 may read as another type: a group's, a host's or a
	// group's name.
	typed := f("hosts.yml", "all:\n  vars:\n    yes: 1\n  hosts:\n    h1:\n      1: x\n")
	expectCells(t, `{"host":"h1","variable":"yes"}`, "error: hosts.yml:3: the inventory's vars of group all writes the key \"yes\"", typed)
	expectCells(t, `{"host":"h1","variable":"1"}`, "error: hosts.yml:6: the inventory's variables of host \"h1\" writes the key \"1\"", typed)
	expectCells(t, spec, "error: the group \"true\" may be a key of another type", f("hosts.yml", "true:\n  hosts:\n    h1:\n"))
}

// A file with a tag Ansible's loader has no constructor for is refused
// whole, as ansible-core 2.21.5 refuses it, wherever the tag is: on a
// value, a key or a node inside a list, and by the tag a %TAG handle
// resolves to. An inventory so refused is no file for the ini plugin. The
// tags the loader takes leave the file read. A YAML inventory errata's
// reader refuses for a reason PyYAML does not share, such as !!bool yes,
// is refused too, not read as INI. Planted breaks: foreignTag taking
// every tag; foreignTag walking no key; inventoryTag without !unsafe;
// yamlSource handing a tag's refusal to the ini plugin; unparsed taking
// every refusal.
func TestTagsAsAnsiblesLoaderTakesThem(t *testing.T) {
	spec := `{"host":"y1","variable":"y"}`
	inv := f("hosts", "[web]\ny1\n")
	for text, want := range map[string]string{
		"x: !foo 1\ny: 2\n":                                      "error: group_vars/all.yml: line 1: the tag !foo, which Ansible's loader has no constructor for",
		"x: !!python/str a\ny: 2\n":                              "error: line 1: the tag !!python/str",
		"x: !ansible.builtin.unsafe a\ny: 3\n":                   "error: line 1: the tag !ansible.builtin.unsafe",
		"%TAG ! tag:example.com,2000:\n---\nx: !foo a\ny: 3\n":   "error: line 3: the tag tag:example.com,2000:foo",
		"x: !!value a\ny: 3\n":                                   "error: line 1: the tag !!value",
		"x: !!merge a\ny: 3\n":                                   "error: line 1: the tag !!merge",
		"!foo x: 1\ny: 3\n":                                      "error: line 1: the tag !foo",
		"x: [!foo a]\ny: 3\n":                                    "error: line 1: the tag !foo",
		"x: !unsafe a\ny: 3\n":                                   "group_vars/all.yml:2=3 [host y1]",
		"x: !<!unsafe> a\ny: 3\n":                                "group_vars/all.yml:2=3 [host y1]",
		"x: !vault |\n  $ANSIBLE_VAULT;1.1;AES256\n  61\ny: 3\n": "group_vars/all.yml:4=3 [host y1]",
		"x: !vault-encrypted a\ny: 3\n":                          "group_vars/all.yml:2=3 [host y1]",
		"x: !<tag:yaml.org,2002:int> 7\ny: 3\n":                  "group_vars/all.yml:2=3 [host y1]",
		"%TAG !a! tag:yaml.org,2002:\n---\nx: !a!str 1\ny: 3\n":  "group_vars/all.yml:4=3 [host y1]",
		"x: !!set {a}\nz: !!omap [a: 1]\nw: !!pairs [a: 1]\nb: !!binary YQ==\ny: 3\n": "group_vars/all.yml:5=3 [host y1]",
		"x: ! 010\ny: 3\n": "group_vars/all.yml:2=3 [host y1]",
	} {
		expectCells(t, spec, want, inv, f("group_vars/all.yml", text))
	}
	expectCells(t, spec, "error: hosts.yml: line 4: the tag !foo", f("hosts.yml", "web:\n  hosts:\n    y1:\n      x: !foo 1\n      y: 2\n"))
	expectCells(t, spec, "error: hosts.yml: line 3: \"yes\" is not a valid !!bool", f("hosts.yml", "web:\n  vars:\n    y: !!bool yes\n  hosts:\n    y1:\n"))
	expectCells(t, spec, "hosts.yml:5=2 [host y1]", f("hosts.yml", "web:\n  hosts:\n    y1:\n      x: !unsafe 1\n      y: 2\n"))
}

// ansible.cfg is read as configparser reads it with ansible's options: a
// ; comment after white space is cut off, DEFAULT's keys are in every
// section the file has, a line deeper than the option before it, blank
// lines between them, continues its value, and a file configparser
// refuses stops ansible. Planted breaks: cfgClean leaving the inline
// comment on; sectionSetting ignoring DEFAULT; line taking no
// continuation; setOption taking a key twice; line taking an option
// before any header; cfgKeys without vars_plugins and playbook_dir.
func TestAnsibleCfgAsConfigparserReadsIt(t *testing.T) {
	spec := `{"host":"h1","variable":"v"}`
	inv := f("hosts", "h1 v=1\n")
	for text, want := range map[string]string{
		"[defaults] ; tuned ]\nprecedence = all_inventory\n":                      "error: ansible.cfg:2: sets defaults.precedence",
		"[DEFAULT]\nprecedence = all_inventory\n[defaults]\n":                     "error: ansible.cfg:2: sets DEFAULT.precedence",
		"[defaults]\nvars_plugins = ./vp\n":                                       "error: ansible.cfg:2: sets defaults.vars_plugins",
		"[defaults]\nplaybook_dir = pb\n":                                         "error: ansible.cfg:2: sets defaults.playbook_dir",
		"[DEFAULT]\nprecedence = all_inventory\n":                                 "hosts:1=1 [host h1]",
		"[defaults]\nforks = 5\n\n  precedence = all_inventory\n":                 "hosts:1=1 [host h1]",
		"[defaults]\nforks = 5\n  [inventory]\nenable_plugins: ini\n":             "hosts:1=1 [host h1]",
		"[defaults]\nforks = 5\nforks\n":                                          "error: ansible.cfg:3: the line is neither a [section] nor key = value",
		"forks = 5\n":                                                             "error: ansible.cfg:1: the line comes before any [section]",
		"[defaults]\nforks = 5\nFORKS = 6\n":                                      "error: ansible.cfg:3: the key forks is given twice",
		"[a]\n[b]\n[a]\n":                                                         "error: ansible.cfg:3: the section [a] is given twice",
		"[defaults];x\nprecedence=all_inventory;x\n":                              "error: ansible.cfg:2: sets defaults.precedence",
		"[Defaults]\nprecedence = all_inventory\n[inventory]\nIGNORE_PATTERNS:\n": "error: ansible.cfg:4: sets inventory.ignore_patterns",
	} {
		expectCells(t, spec, want, inv, f("ansible.cfg", text))
	}
}

// A vars file or an inventory that Python's json.loads takes is JSON to
// Ansible, whatever its name: 1e3 is the float 1000.0 and -0 the int 0,
// where YAML 1.1 reads 1e3 as a string (measured). A JSON file errata's
// YAML reader refuses, or one that writes a key Ansible's decoder turns
// into a value of its own, refuses the entry rather than going to the ini
// plugin. Planted breaks: loadFile reading JSON as YAML; jsonLiteral
// taking an exponent; pyJSON taking no NaN; yamlSource sending a JSON
// file it cannot read to the ini plugin; ansibleTagged taking no
// __ansible_unsafe.
func TestJSONFilesAsJSONLoadsTypesThem(t *testing.T) {
	spec := `{"host":"h1","variable":"v"}`
	hosts := f("hosts.yml", "all:\n  hosts:\n    h1:\n")
	for text, want := range map[string]string{
		`{"v": 1e3}`:          "1e3 (not literal)",
		`{"v": 1.5E+2}`:       "1.5E+2 (not literal)",
		`{"v": -0}`:           "-0 (not literal)",
		`{"v": NaN}`:          "NaN (not literal)",
		`{"v": -Infinity}`:    "-Infinity (not literal)",
		`{"v": 10}`:           "10",
		`{"v": 0.25}`:         "0.25",
		`{"v": 1.50}`:         "1.50 (not literal)",
		`{"v": "1e3"}`:        "1e3",
		`{"v": "yes"}`:        "yes",
		`{"v": true}`:         "true",
		`{"v": null}`:         "null",
		"{\"v\":1e3,\"w\":2}": "1e3 (not literal)",
	} {
		value, notLiteral := strings.CutSuffix(want, " (not literal)")
		cell := "group_vars/all.json:1=" + value
		if notLiteral {
			cell += " (not literal)"
		}
		expectCells(t, spec, cell+" [host h1]", hosts, f("group_vars/all.json", text+"\n"))
	}
	// YAML that is no JSON keeps YAML 1.1's typing.
	expectCells(t, spec, "group_vars/all.json:1=1e3 [host h1]", hosts, f("group_vars/all.json", "v: 1e3\n"))
	expectCells(t, spec, "group_vars/all.json:1=1e3 [host h1]", hosts, f("group_vars/all.json", "{v: 1e3}\n"))
	// An inventory of any name.
	expectCells(t, spec, "hosts:1=1e3 (not literal) [host h1]", f("hosts", `{"web": {"hosts": {"h1": {"v": 1e3}}}}`+"\n"))
	expectCells(t, spec, "error: is JSON", f("hosts", `{"web": {"hosts": {"h1": {"v": "a\/b"}}}}`+"\n"))
	expectCells(t, spec, "error: __ansible_unsafe", hosts, f("group_vars/all.json", `{"v": {"__ansible_unsafe": "x"}}`+"\n"))
}

// Group_vars and host_vars files are found by the first name ansible
// tries: none, then .yml, .yaml, .json. Planted break: varsExts trying
// .yml before the bare name.
func TestVarsFilesByTheFirstName(t *testing.T) {
	spec := `{"host":"h1","variable":"v"}`
	expectCells(t, spec, "host_vars/h1:1=bare [host h1]", f("hosts", "h1\n"), f("host_vars/h1", "v: bare\n"), f("host_vars/h1.yml", "v: yml\n"))
	expectCells(t, spec, "host_vars/h1.yml:1=yml [host h1]", f("hosts", "h1\n"), f("host_vars/h1.json", "{\"v\": \"json\"}\n"), f("host_vars/h1.yml", "v: yml\n"))
	expectCells(t, spec, "no value: v", f("hosts", "h1\n"), f("host_vars/h1.txt", "v: txt\n"))
	expectCells(t, spec, "no value: v", f("hosts", "h1\n"), f("host_vars/h1.yml", ""))
}

// A requirements file answers a collection's or a role's key as
// ansible-galaxy reads it, a role's derived name, src and scm included;
// planted breaks: roleName keeping .git; fromSrc skipping the rewrite of a
// GitHub URL over http to git+.
func TestRequirementsAsGalaxyReadsThem(t *testing.T) {
	req := f("requirements.yml", `collections:
  - community.general
  - name: ansible.posix
    version: ">=1.5.0"
    source: https://galaxy.ansible.com
  - name: a.b
    version: 1.10
roles:
  - geerlingguy.java
  - src: https://github.com/bennojoy/nginx
    version: v2
  - name: myrole
    src: git+https://git.example.com/repos/myrole.git
    version: v1.0
  - src: git+https://git.example.com/repos/x.git,v2,named
  - git+https://git.example.com/repos/y.git,v3
  - role: oldstyle
    version: "1.0"
`)
	for spec, want := range map[string]string{
		`{"collection":"ansible.posix","key":"version"}`:     "requirements.yml:4=>=1.5.0",
		`{"collection":"a.b","key":"version"}`:               "requirements.yml:7=1.10 (not literal)",
		`{"collection":"community.general","key":"version"}`: "no value: sets no version",
		`{"collection":"nope","key":"version"}`:              "no value: names no collection",
		`{"role":"geerlingguy.java","key":"src"}`:            "requirements.yml:9=geerlingguy.java",
		`{"role":"nginx","key":"scm"}`:                       "requirements.yml:10=git",
		`{"role":"nginx","key":"version"}`:                   "requirements.yml:11=v2",
		`{"role":"myrole","key":"src"}`:                      "requirements.yml:13=https://git.example.com/repos/myrole.git",
		`{"role":"x.git","key":"src"}`:                       "requirements.yml:15=https://git.example.com/repos/x.git,v2,named",
		`{"role":"y","key":"version"}`:                       "requirements.yml:16=v3",
		`{"role":"y","key":"src"}`:                           "requirements.yml:16=https://git.example.com/repos/y.git",
		`{"role":"oldstyle","key":"version"}`:                "requirements.yml:18=1.0",
	} {
		expectCells(t, spec, want, req)
	}
	// ansible-galaxy loads the file with PyYAML's safe loader, which
	// refuses every tag outside YAML's own: Ansible's !unsafe and !vault
	// too (measured on ansible-galaxy 2.21.5). Planted break: readRequirements
	// taking the tags Ansible's DataLoader takes.
	expectCells(t, `{"role":"foo","key":"version"}`, "error: requirements.yml: line 2: the tag !unsafe, which ansible-galaxy's safe loader has no constructor for", f("requirements.yml", "roles:\n  - src: !unsafe foo\n    version: '1.0'\n"))
	expectCells(t, `{"role":"foo","key":"version"}`, "error: line 3: the tag !foo", f("requirements.yml", "roles:\n  - src: foo\n    version: !foo '1.0'\n"))
	expectCells(t, `{"collection":"a.b","key":"version"}`, "error: line 2: the tag !unsafe", f("requirements.yml", "collections:\n  - name: !unsafe a.b\n    version: 1.0.0\n"))
	expectCells(t, `{"collection":"a.b","key":"version"}`, "error: line 2: the tag !vault", f("requirements.yml", "collections:\n  - name: !vault a.b\n"))
	expectCells(t, `{"collection":"a.b","key":"version"}`, "requirements.yml:3=1.10", f("requirements.yml", "collections:\n  - name: a.b\n    version: !!str 1.10\n"))
	expectCells(t, `{"role":"a","key":"src"}`, "requirements.yml:1=a", f("requirements.yml", "- a\n- b\n"))
	expectCells(t, `{"role":"a","key":"src"}`, "error: include", f("requirements.yml", "- include: other.yml\n"))
	expectCells(t, `{"role":"a","key":"src"}`, "error: more than one +", f("requirements.yml", "roles:\n  - src: git+a+b\n    name: a\n"))
	expectCells(t, `{"role":"a","key":"src"}`, "error: only roles and collections", f("requirements.yml", "plays: []\n"))
	// The file's shapes: a list holds roles alone, a scalar is refused, a
	// section must be a list, and an empty one holds nothing.
	expectCells(t, `{"collection":"a","key":"version"}`, "no value: names no collection", f("requirements.yml", "- a\n"))
	expectCells(t, `{"collection":"a","key":"version"}`, "error: neither a list nor a mapping", f("requirements.yml", "x\n"))
	expectCells(t, `{"collection":"a","key":"version"}`, "error: is no list", f("requirements.yml", "collections: x\n"))
	expectCells(t, `{"collection":"a","key":"version"}`, "no value: names no collection", f("requirements.yml", "collections:\nroles: [a]\n"))
	expectCells(t, `{"collection":"a","key":"version"}`, "no value: names no collection", f("requirements.yml", ""))
}
