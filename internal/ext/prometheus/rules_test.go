package prometheus

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// rulesYML is a rule file of two groups.
const rulesYML = `groups:
  - name: api
    interval: 30s
    rules:
      - alert: HighErrorRate
        expr: sum(rate(http_errors_total[5m])) > 1
        for: 10m
        labels:
          severity: critical
          team: "{{ $labels.team }}"
        annotations:
          summary: Errors on {{ $labels.instance }}
          runbook_url: https://runbooks.example.com/high-error-rate
      - record: job:http_errors:rate5m
        expr: sum by (job) (rate(http_errors_total[5m]))
  - name: node
    rules:
      - alert: NodeDown
        expr: up{job="node"} == 0
        for: 5m
`

// prometheusRule is the same api group as rulesYML's, as the spec of a
// PrometheusRule object in a manifest beside an object of another kind,
// whose spec has groups too.
const prometheusRule = `apiVersion: v1
kind: ConfigMap
metadata: {name: other}
spec:
  groups: [{name: api, rules: [{alert: HighErrorRate, for: 1m}]}]
---
apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata:
  name: api-rules
spec:
  groups:
    - name: api
      interval: 30s
      rules:
        - alert: HighErrorRate
          expr: sum(rate(http_errors_total[5m])) > 1
          for: 10m
          labels:
            severity: critical
            team: "{{ $labels.team }}"
          annotations:
            summary: Errors on {{ $labels.instance }}
            runbook_url: https://runbooks.example.com/high-error-rate
`

// A rule's values come at their lines: an expr whole, as its text, and a
// label or an annotation with {{ marked not literal, since Prometheus
// fills it per alert. Planted breaks: scalar marking no {{;
// readGroup reading every rule for a name.
func TestARulesValuesComeAtTheirLines(t *testing.T) {
	f := accepttest.File("rules/api.yml", rulesYML)
	same(t, prom.ext().Extract(t, `{"alert": "HighErrorRate", "key": "for"}`, f), "rules/api.yml:7=10m key for")
	same(t, prom.ext().Extract(t, `{"alert": "HighErrorRate", "key": "expr"}`, f), "rules/api.yml:6=sum(rate(http_errors_total[5m])) > 1 key expr")
	same(t, prom.ext().Extract(t, `{"alert": "HighErrorRate", "key": "labels[*]"}`, f),
		`rules/api.yml:9=critical key severity when group "api", alert "HighErrorRate", labels.severity`,
		`rules/api.yml:10={{ $labels.team }} (not literal) key team when group "api", alert "HighErrorRate", labels.team`)
	same(t, prom.ext().Extract(t, `{"alert": "HighErrorRate", "key": "annotations.summary"}`, f), "rules/api.yml:12=Errors on {{ $labels.instance }} (not literal) key summary")
	same(t, prom.ext().Extract(t, `{"record": "*", "key": "expr"}`, f), `rules/api.yml:15=sum by (job) (rate(http_errors_total[5m])) key expr when group "api", record "job:http_errors:rate5m", expr`)
	same(t, prom.ext().Extract(t, `{"group": "node", "alert": "*", "key": "for"}`, f), `rules/api.yml:20=5m key for when group "node", alert "NodeDown", for`)
	same(t, prom.ext().Extract(t, `{"group": "*", "key": "interval"}`, f),
		`rules/api.yml:3=30s key interval when group "api", interval`)
	same(t, prom.ext().Extract(t, `{"group": "node", "key": "interval"}`, f),
		`no value: nothing in rules/api.yml matches group "node", key interval; group "node" sets no interval, so Prometheus evaluates it at the evaluation_interval of its configuration's global`)
}

// One reader reads a rule file and the spec of a PrometheusRule object,
// so the same group gives the same values, at the object's lines, with the
// object named in each value's place; a manifest's other objects hold no
// rules, nor does one whose kind is not literal. Planted breaks: ruleSets
// reading every object's groups; reading a PrometheusRule's top in place
// of its spec; ruleSets taking a kind that is not literal.
func TestAPrometheusRuleIsReadAsARuleFile(t *testing.T) {
	rf, pr := accepttest.File("rules.yml", rulesYML), accepttest.File("rule.yaml", prometheusRule)
	for _, c := range []struct{ spec, rule, object string }{
		{`{"group": "api", "alert": "*", "key": "for"}`, `rules.yml:7=10m key for when group "api", alert "HighErrorRate", for`, `rule.yaml:18=10m key for when PrometheusRule "api-rules", group "api", alert "HighErrorRate", for`},
		{`{"alert": "HighErrorRate", "key": "labels.team"}`, "rules.yml:10={{ $labels.team }} (not literal) key team", "rule.yaml:21={{ $labels.team }} (not literal) key team"},
		{`{"names": "alerts", "annotation": "runbook_url"}`, "rules.yml:5=HighErrorRate key alert", "rule.yaml:16=HighErrorRate key alert"},
	} {
		same(t, prom.ext().Extract(t, c.spec, rf, pr), c.rule, c.object)
	}
	tagged := accepttest.File("tagged.yaml", strings.Replace(prometheusRule, "kind: PrometheusRule", "kind: !custom PrometheusRule", 1))
	same(t, prom.ext().Extract(t, `{"names": "alerts"}`, tagged), `no value: nothing in tagged.yaml matches names "alerts"`)
}

// names lists the alerts of every group, or with annotation only those
// that set it, which the ready-made rule compares; and the records. A
// rule file of several documents, and two groups of one name, are errors,
// as Prometheus reads the first document alone and refuses the second
// group. Planted breaks: ruleNames ignoring annotation; groupsOf passing
// a repeated name.
func TestNamesListsTheAlertsAndRecords(t *testing.T) {
	f := accepttest.File("rules/api.yml", rulesYML)
	same(t, prom.ext().Extract(t, `{"names": "alerts"}`, f), "rules/api.yml:5=HighErrorRate key alert", "rules/api.yml:18=NodeDown key alert")
	same(t, prom.ext().Extract(t, `{"names": "alerts", "annotation": "runbook_url"}`, f), "rules/api.yml:5=HighErrorRate key alert")
	same(t, prom.ext().Extract(t, `{"names": "records"}`, f), "rules/api.yml:14=job:http_errors:rate5m key record")
	for data, want := range map[string]string{
		"groups: []\n---\ngroups: []\n":   "r.yml:1: a document with no kind in a file of several",
		"groups:\n- name: a\n- name: a\n": `r.yml:3: two rule groups are named "a"`,
		"groups:\n- rules: []\n":          "r.yml:2: a rule group has no name",
		"groups:\n- name: {a: 1}\n":       "r.yml:2: a rule group has no name",
		"- a\n":                           "r.yml:1: the document is no mapping of keys",
	} {
		failsWith(t, prom.ext().Extract(t, `{"names": "alerts"}`, accepttest.File("r.yml", data)), want)
	}
	same(t, prom.ext().Extract(t, `{"names": "alerts"}`, accepttest.File("r.yml", "kind: Deployment\n---\nkind: PrometheusRule\nmetadata: {}\nspec: {}\n")), `no value: nothing in r.yml matches names "alerts"`)
}

// unmatched_rule_files lists each pattern of rule_files that matches none
// of the entry's other files, read from the configuration's directory as
// Prometheus reads it, a * never crossing a /. A pattern of an absolute
// path names a path where Prometheus runs, and is not literal. Planted
// breaks: matchesAny reading a pattern from the root; unmatchedRuleFiles
// marking an absolute pattern literal.
func TestUnmatchedRuleFilesListsThePatternsThatMatchNothing(t *testing.T) {
	cfg := accepttest.File("monitoring/prometheus.yml", "rule_files:\n  - rules/*.yml\n  - alerts.yml\n  - rules/*.yaml\n  - /etc/prometheus/extra.yml\n  - ../shared/*.yml\n")
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, cfg, accepttest.File("monitoring/rules/a.yml", ""), accepttest.File("monitoring/rules/deep/b.yaml", ""), accepttest.File("shared/c.yml", "")),
		"monitoring/prometheus.yml:3=alerts.yml key rule_files",
		"monitoring/prometheus.yml:4=rules/*.yaml key rule_files",
		"monitoring/prometheus.yml:5=/etc/prometheus/extra.yml (not literal) key rule_files")
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, cfg, accepttest.File("monitoring/rules/a.yml", ""), accepttest.File("monitoring/alerts.yml", ""), accepttest.File("monitoring/rules/b.yaml", ""), accepttest.File("shared/c.yml", "")),
		"monitoring/prometheus.yml:5=/etc/prometheus/extra.yml (not literal) key rule_files")
	failsWith(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, accepttest.File("p.yml", "rule_files: ['[a']\n")), `p.yml:1: the rule_files pattern "[a" does not parse`)
	failsWith(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, accepttest.File("p.yml", "rule_files: [[a]]\n")), "p.yml:1: an item of rule_files is no path")
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, accepttest.File("p.yml", "")), `no value: nothing in p.yml matches names "unmatched_rule_files"; no file of the entry sets rule_files, which a Prometheus configuration that loads rules sets`)
}

// The configuration is the file whose top sets rule_files, wherever it
// stands among the entry's files, so the configuration first, a rule file
// first, and one glob's matches in either order give the same values, and
// a configuration of several documents is refused as any is. Planted
// break: unmatchedRuleFiles reading the entry's first file as the
// configuration.
func TestUnmatchedRuleFilesFindsTheConfigurationByItsContent(t *testing.T) {
	cfg := accepttest.File("mon/prometheus.yml", "rule_files:\n  - alerts/*.yml\n  - missing/*.yml\n")
	rule := accepttest.File("mon/alerts/a.yml", rulesYML)
	want := "mon/prometheus.yml:3=missing/*.yml key rule_files"
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, cfg, rule), want)
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, rule, cfg), want)
	other := accepttest.File("other/prometheus.yml", "rule_files: [rules/*.yml]\n")
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, rule, other, cfg),
		"other/prometheus.yml:1=rules/*.yml key rule_files", want)
	failsWith(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, rule, accepttest.File("p.yml", "rule_files: []\n---\na: 1\n")), "p.yml: holds more than one YAML document")
}

// A rule_files pattern with a * before its last / is refused, as
// Prometheus's config.go refuses it with patRulePath, though Go's matcher
// would match it; a * in the last part is read. Planted break: matchesAny
// passing every pattern patRulePath refuses.
func TestARuleFilesPatternPrometheusRefusesIsAnError(t *testing.T) {
	rule := accepttest.File("rules/a/x.yml", rulesYML)
	for _, p := range []string{"rules/*/x.yml", "rules/**/x.yml", "/etc/*/x.yml"} {
		failsWith(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, accepttest.File("p.yml", "rule_files: ['"+p+"']\n"), rule),
			"p.yml:1: the rule_files pattern "+strconv.Quote(p)+" has a * before its last /, which Prometheus refuses as an invalid rule file path")
	}
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, accepttest.File("p.yml", "rule_files: ['rules/a/*.y*', 'rules/a/x.yml']\n"), rule),
		`no value: nothing in the 2 files matches names "unmatched_rule_files"`)
}

// A Helm chart's template that parses as YAML gives its values, and each
// scalar that holds {{ is not literal wherever it stands, since only the
// chart's render gives its value: a rule's name, expr and for, a job's
// name and targets, and a pattern of rule_files. Planted break: scalar
// marking no {{ outside labels, annotations and receivers.
func TestAHelmTemplateThatParsesIsNotLiteral(t *testing.T) {
	rules := accepttest.File("templates/rules.yml", "groups:\n- name: g\n  rules:\n  - alert: \"{{ .Values.prefix }}Down\"\n    expr: up{job=\"{{ .Values.job }}\"} == 0\n    for: \"{{ .Values.for }}\"\n")
	same(t, prom.ext().Extract(t, `{"names": "alerts"}`, rules), "templates/rules.yml:4={{ .Values.prefix }}Down (not literal) key alert")
	same(t, prom.ext().Extract(t, `{"alert": "*", "key": "expr"}`, rules),
		`templates/rules.yml:5=up{job="{{ .Values.job }}"} == 0 (not literal) key expr when group "g", alert "{{ .Values.prefix }}Down", expr`)
	same(t, prom.ext().Extract(t, `{"alert": "*", "key": "for"}`, rules),
		`templates/rules.yml:6={{ .Values.for }} (not literal) key for when group "g", alert "{{ .Values.prefix }}Down", for`)
	cfg := accepttest.File("templates/prometheus.yml", "rule_files: ['{{ .Values.rules }}']\nscrape_configs:\n- job_name: node-{{ .Release.Name }}\n  static_configs:\n  - targets: [\"{{ .Values.host }}:9100\"]\n")
	same(t, prom.ext().Extract(t, `{"names": "jobs"}`, cfg), "templates/prometheus.yml:3=node-{{ .Release.Name }} (not literal) key job_name")
	same(t, prom.ext().Extract(t, `{"job": "*", "key": "static_configs[0].targets[0]"}`, cfg),
		`templates/prometheus.yml:5={{ .Values.host }}:9100 (not literal) key targets when job "node-{{ .Release.Name }}", static_configs[0].targets[0]`)
	same(t, prom.ext().Extract(t, `{"names": "unmatched_rule_files"}`, cfg), "templates/prometheus.yml:1={{ .Values.rules }} (not literal) key rule_files")
	same(t, am.ext().Extract(t, `{"key": "global.slack_api_url"}`, accepttest.File("a.yml", "global:\n  slack_api_url: '{{ .Values.slack }}'\n")), "a.yml:2={{ .Values.slack }} (not literal) key slack_api_url")
}

// Every value a rule file gives lies inside it, and the reply for a file
// of no rules is no value, so allow_empty decides.
func TestAFileOfNoRulesGivesNoValue(t *testing.T) {
	r := prom.ext().Extract(t, `{"alert": "*", "key": "for"}`, accepttest.File("r.yml", "# no rules yet\n"))
	if r.NoValue == nil || !strings.Contains(*r.NoValue, `alert "*", key for`) {
		t.Fatalf("got %q", shown(r))
	}
}
