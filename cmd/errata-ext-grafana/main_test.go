package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "grafana", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds the ready-made rules: every datasource a dashboard's panel
// names by uid is provisioned, and every one it names by a string, the form
// before Grafana 8.3, which Grafana takes as a name or a uid; no two dashboards share a uid; and the dashboards a
// Helm values file holds as strings name datasources the same values file
// provisions, read through the yaml kind's embedded step.
const config = `checks:
  - id: panel-datasources-provisioned
    reason: a panel whose datasource uid is not provisioned shows "datasource not found", and Grafana logs nothing at load
    scope: repo
    extract:
      named: {grafana: {files: ["dashboards/*.json", "provisioning/datasources/*.yaml", "provisioning/dashboards/*.yaml"], names: panel_datasource_uids}}
      provisioned: {grafana: {files: ["provisioning/datasources/*.yaml"], names: datasource_uids}}
    allow_empty: [named]
    assert: subset(named, provisioned)
  - id: panel-datasource-names-provisioned
    reason: a dashboard of the form before Grafana 8.3 names its datasources by a string, which Grafana takes as a name or a uid
    scope: repo
    extract:
      named: {grafana: {files: ["dashboards/*.json", "provisioning/datasources/*.yaml", "provisioning/dashboards/*.yaml"], names: panel_datasource_names}}
      names: {grafana: {files: ["provisioning/datasources/*.yaml"], names: datasource_names}}
      uids: {grafana: {files: ["provisioning/datasources/*.yaml"], names: datasource_uids}}
    allow_empty: [named]
    assert: subset(named, names + uids)
  - id: dashboard-uids-unique
    reason: of two dashboards that share a uid Grafana loads one, and the provider stops writing to the database
    scope: repo
    extract:
      uids: {grafana: {files: ["dashboards/*.json"], names: dashboard_uids}}
    assert: size(uids.distinct()) == size(uids)
  - id: chart-dashboards-use-chart-datasources
    reason: the chart's dashboards name the datasources the chart provisions
    scope: repo
    extract:
      named: {yaml: {file: values.yaml, path: "dashboards.default[*].json", embedded: [{format: grafana, names: panel_datasource_uids}]}}
      provisioned: {grafana: {file: values.yaml, values: datasources, names: datasource_uids}}
    allow_empty: [named]
    assert: subset(named, provisioned)
`

// files are the repository's files, every rule holding.
func files() map[string]string {
	return map[string]string{
		"provisioning/datasources/ds.yaml":     "apiVersion: 1\ndatasources:\n  - name: Mimir\n    type: prometheus\n    uid: mimir\n  - name: Loki\n    type: loki\n    uid: loki\n",
		"provisioning/dashboards/default.yaml": "apiVersion: 1\nproviders:\n  - name: default\n    type: file\n    options:\n      path: /var/lib/grafana/dashboards\n",
		"dashboards/node.json":                 "{\n  \"uid\": \"node\",\n  \"title\": \"Node\",\n  \"panels\": [\n    {\"title\": \"CPU\", \"datasource\": {\"type\": \"prometheus\", \"uid\": \"mimir\"}},\n    {\"title\": \"Logs\", \"datasource\": \"Loki\"},\n    {\"title\": \"Logs by uid\", \"datasource\": \"loki\"},\n    {\"title\": \"Mixed\", \"datasource\": {\"uid\": \"-- Mixed --\"}}\n  ]\n}\n",
		"dashboards/logs.json":                 "{\"uid\": \"logs\", \"title\": \"Logs\", \"panels\": [{\"title\": \"L\", \"datasource\": {\"uid\": \"loki\"}}]}\n",
		"dashboards/var.json":                  "{\"uid\": \"var\", \"title\": \"Var\", \"templating\": {\"list\": [{\"name\": \"ds\", \"type\": \"datasource\", \"query\": \"prometheus\", \"current\": {\"value\": \"mimir\"}, \"options\": [{\"value\": \"mimir\"}]}]}, \"panels\": [{\"title\": \"V\", \"datasource\": {\"uid\": \"$ds\"}}, {\"title\": \"W\", \"datasource\": \"${ds}\"}]}\n",
		"values.yaml":                          "datasources:\n  datasources.yaml:\n    apiVersion: 1\n    datasources:\n      - name: Mimir\n        uid: mimir\ndashboards:\n  default:\n    readiness:\n      json: |\n        {\"title\": \"R\", \"uid\": \"r\", \"panels\": [{\"title\": \"U\", \"datasource\": {\"uid\": \"mimir\"}}]}\n    full:\n      gnetId: 1860\n",
	}
}

// errata runs the built plugin from the lock's pin: with every datasource
// provisioned and the uids apart every rule holds, a legacy string that is
// a uid and a datasource variable the datasource and provider files resolve among them; a panel's uid renamed, a legacy name no datasource has, a uid two dashboards share and a chart
// dashboard naming a datasource the chart does not provision each fail
// their rule, naming the line the value is written on. Planted breaks:
// listRefs reading names for uids; listUID reading the title.
func TestErrataRunsTheReadyMadeRules(t *testing.T) {
	f := files()
	code, out := plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	f["dashboards/node.json"] = strings.Replace(strings.Replace(f["dashboards/node.json"], `"mimir"`, `"prometheus"`, 1), `"Loki"`, `"Logs"`, 1)
	f["dashboards/logs.json"] = strings.Replace(f["dashboards/logs.json"], `"logs"`, `"node"`, 1)
	f["values.yaml"] = strings.Replace(f["values.yaml"], `{"uid": "mimir"}`, `{"uid": "tempo"}`, 1)
	code, out = plug.Check(t, plug.Repo(t, f))
	for _, want := range []string{`"prometheus" at dashboards/node.json:5`, `"Logs" at dashboards/node.json:6`, `"node" at dashboards/logs.json:1`, `"tempo" at values.yaml:10`} {
		if code != cli.ExitErrata || !strings.Contains(out, want) {
			t.Fatalf("exit %d, want 1 naming %s:\n%s", code, want, out)
		}
	}
}

// A dashboard Grafana does not load makes the rule unknown with the
// plugin's message naming the file. Planted break: dashOf skipping the
// title.
func TestADashboardGrafanaDoesNotLoadMakesTheRuleUnknown(t *testing.T) {
	f := files()
	f["dashboards/logs.json"] = "{\"dashboard\": {\"uid\": \"logs\", \"title\": \"Logs\"}}\n"
	code, out := plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "dashboards/logs.json:1: the dashboard has no title") {
		t.Fatalf("exit %d, want 1 with the rule unknown at dashboards/logs.json:1:\n%s", code, out)
	}
}
