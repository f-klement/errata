package prometheus

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A file the tools would not read as the plugin does, or that does not
// parse, is an error naming the file and the line. Planted breaks:
// checkKey passing a repeated key; convert following an alias; parseFile
// passing NEL.
func TestAFileThatDoesNotParseIsAnError(t *testing.T) {
	for data, want := range map[string]string{
		"a: 1\na: 2\n":                  `p.yml:2: the key "a" is repeated in one mapping, which the tool refuses`,
		"a: &x 1\nb: *x\n":              "p.yml:2: alias *x: the plugin reads no YAML alias",
		"a: {b: 1}\nc:\n  <<: {b: 2}\n": "p.yml:3: a merge key (<<)",
		"? [a]\n: 1\n":                  "p.yml:1: a key is a mapping, a list or an alias",
		"!!str a: 1\n":                  `p.yml:1: the key "a" carries the tag !!str`,
		"a: [1\n":                       "p.yml: ",
		"a: \"x\u0085y\"\n":             `p.yml:1: holds "\u0085", which YAML reads as a line end and errata does not`,
		"a: 1\n\xff\n":                  "p.yml: is not UTF-8",
		"just text\n":                   "p.yml:1: the document is no mapping of keys",
		"a: " + strings.Repeat("[", 1002) + strings.Repeat("]", 1002): "p.yml:1: nested more than 1000 levels deep, the limit",
	} {
		failsWith(t, prom.ext().Extract(t, `{"key": "a"}`, accepttest.File("p.yml", data)), want)
	}
}

// A file denser than max_bytes allows is refused before it is parsed, by
// the bound the yaml kind uses: one node for every 7 bytes. Planted
// break: parseFile not counting.
func TestADenseFileIsRefusedBeforeItIsParsed(t *testing.T) {
	data := "a: [" + strings.Repeat("1,", 100) + "1]\n"
	failsWith(t, prom.ext().Within(nodeCount([]byte(data))*7-1).Extract(t, `{"key": "a[0]"}`, accepttest.File("p.yml", data)), "p.yml: may hold 210 nodes, past the limit of 209, one for every 7 bytes of max_bytes; raise max_bytes to read a file this dense")
	same(t, prom.ext().Within(nodeCount([]byte(data))*7).Extract(t, `{"key": "a[0]"}`, accepttest.File("p.yml", data)), "p.yml:1=1 key a")
}

// A plain scalar is literal unless YAML 1.1, which the tools' loader
// reads, types it as a boolean or a number written another way than its
// text, or reads it as null, which adds no value; a quoted scalar and one
// tagged !!str are their text, and one under another tag is not literal.
// Planted breaks: scalar reading a quoted yes as typed; yaml11Number
// passing 0x1F.
func TestWhichScalarsAreLiteral(t *testing.T) {
	data := `a:
  - 15s
  - 3.10
  - yes
  - "yes"
  - 'on'
  - 0x1F
  - 010
  - 1_000
  - 1e3
  - .inf
  - !!str 010
  - !!int 10
  - !custom x
  - ~
  - null
  -
  - true
  - 42
  - "~"
  - |
    block
`
	same(t, prom.ext().Extract(t, `{"key": "a[*]"}`, accepttest.File("p.yml", data)),
		"p.yml:2=15s key a when a[0]",
		"p.yml:3=3.10 key a when a[1]",
		"p.yml:4=yes (not literal) key a when a[2]",
		"p.yml:5=yes key a when a[3]",
		"p.yml:6=on key a when a[4]",
		"p.yml:7=0x1F (not literal) key a when a[5]",
		"p.yml:8=010 (not literal) key a when a[6]",
		"p.yml:9=1_000 (not literal) key a when a[7]",
		"p.yml:10=1e3 (not literal) key a when a[8]",
		"p.yml:11=.inf (not literal) key a when a[9]",
		"p.yml:12=010 key a when a[10]",
		"p.yml:13=10 (not literal) key a when a[11]",
		"p.yml:14=x (not literal) key a when a[12]",
		"p.yml:18=true key a when a[16]",
		"p.yml:19=42 key a when a[17]",
		"p.yml:20=~ key a when a[18]",
		"p.yml:21=block\n key a when a[19]")
}

// An empty file, or one of comments, is an empty configuration, as the
// tools read one. Planted break: document refusing an empty document.
func TestAnEmptyFileIsAnEmptyConfiguration(t *testing.T) {
	for _, data := range []string{"", "# nothing yet\n", "---\n"} {
		same(t, am.ext().Extract(t, `{"key": "global.resolve_timeout"}`, accepttest.File("a.yml", data)), "no value: nothing in a.yml matches key global.resolve_timeout")
	}
}

// A key the tools load into a typed field, written in another shape, is
// an error naming its line, never a key left out: both tools refuse the
// file, and read as absent it would make a route match every alert, or
// leave a ready-made rule holding under allow_empty. A step of a key that
// the value's shape cannot take is refused the same way. Planted breaks:
// the old reads, which gave nil for a wrong shape, at routeMatchers'
// matchers and match, newRoute's routes, unmatchedIn's rule_files,
// groupsOf's groups and jobs' scrape_configs; takes passing every step;
// ruleNames taking an annotation of any shape.
func TestAKeyOfTheWrongShapeIsRefused(t *testing.T) {
	route := `{"route": [{"key": "severity", "value": "warning"}], "key": "receiver"}`
	for _, c := range []struct {
		k          kind
		spec, data string
		want       string
	}{
		{am, route, "route:\n  receiver: default\n  routes:\n    - matchers: severity=\"critical\"\n      receiver: pager\n", `a.yml:4: matchers is a scalar, where the tool reads a list`},
		{am, route, "route:\n  receiver: default\n  routes:\n    - match: [severity]\n      receiver: pager\n", `a.yml:4: match is a list, where the tool reads a mapping`},
		{am, route, "route:\n  receiver: default\n  routes:\n    - match_re: x\n      receiver: pager\n", `a.yml:4: match_re is a scalar, where the tool reads a mapping`},
		{am, `{"names": "route_receivers"}`, "route:\n  receiver: default\n  routes:\n    receiver: ghost\n", `a.yml:4: routes is a mapping, where the tool reads a list`},
		{am, route, "route: [receiver: x]\n", `a.yml:1: route is a list, where the tool reads a mapping`},
		{am, route, "route:\n  receiver: x\n  continue: [true]\n", `a.yml:3: continue is a list, which the tool does not read as a boolean`},
		{am, `{"names": "receivers"}`, "receivers:\n  name: x\n", `a.yml:2: receivers is a mapping, where the tool reads a list`},
		{prom, `{"names": "unmatched_rule_files"}`, "rule_files: rules/*.yml\n", `a.yml:1: rule_files is a scalar, where the tool reads a list`},
		{prom, `{"names": "alerts"}`, "groups:\n  name: alerts\n", `a.yml:2: groups is a mapping, where the tool reads a list`},
		{prom, `{"names": "alerts"}`, "groups:\n- name: g\n  rules: {alert: A}\n", `a.yml:3: rules is a mapping, where the tool reads a list`},
		{prom, `{"alert": "*", "key": "for"}`, "groups:\n- name: g\n  rules:\n  - A\n", `a.yml:4: a rule of group "g" is a scalar, where Prometheus reads a mapping`},
		{prom, `{"names": "alerts", "annotation": "runbook_url"}`, "groups:\n- name: g\n  rules:\n  - alert: A\n    annotations: [runbook_url]\n", `a.yml:5: annotations is a list, where the tool reads a mapping`},
		{prom, `{"names": "alerts", "annotation": "runbook"}`, "groups:\n- name: g\n  rules:\n  - alert: A\n    annotations:\n      runbook: {a: b}\n", `a.yml:6: annotation "runbook" is a mapping, where Prometheus reads a string`},
		{prom, `{"names": "alerts"}`, "kind: PrometheusRule\nspec:\n- groups: []\n", `a.yml:3: spec is a list, where the tool reads a mapping`},
		{prom, `{"names": "jobs"}`, "scrape_configs:\n  job_name: node\n", `a.yml:2: scrape_configs is a mapping, where the tool reads a list`},
		{prom, `{"job": "a", "key": "scrape_interval"}`, "global: [scrape_interval: 1m]\nscrape_configs:\n- job_name: a\n", `a.yml:1: global is a list, where the tool reads a mapping`},
		{prom, `{"job": "a", "key": "static_configs[*].targets[*]"}`, "scrape_configs:\n- job_name: a\n  static_configs:\n    targets: [x:1]\n", `a.yml:4: job "a", static_configs.targets is a list, which has no key targets`},
		{prom, `{"job": "a", "key": "static_configs[0].targets[*]"}`, "scrape_configs:\n- job_name: a\n  static_configs:\n    targets: [x:1]\n", `a.yml:4: job "a", static_configs is a mapping, which has no item [0]`},
		{prom, `{"job": "a", "key": "static_configs[0].targets[*]"}`, "scrape_configs:\n- job_name: a\n  static_configs:\n  - targets: x:1\n", `a.yml:4: job "a", static_configs[0].targets is a scalar, which has no items for [*]`},
		{prom, `{"key": "[0]"}`, "a: 1\n", `a.yml:1: the top is a mapping, which has no item [0]`},
	} {
		failsWith(t, c.k.ext().Extract(t, c.spec, accepttest.File("a.yml", c.data)), c.want)
	}
	same(t, prom.ext().Extract(t, `{"key": "a[0].b"}`, accepttest.File("a.yml", "a: [~]\n")), "no value: nothing in a.yml matches key a[0].b")
}
