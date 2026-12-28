package grafana

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// nodeOverview is a dashboard whose panels name their datasource each way
// Grafana reads: an object by uid, the name before Grafana 8.3, a
// datasource variable whose current value is its one option, a constant, a variable of many
// options, a built in, none, a library panel, a collapsed row's panel and a
// query's own datasource.
const nodeOverview = `{
  "uid": "node-overview",
  "title": "Node overview",
  "templating": {"list": [
    {"name": "ds", "type": "datasource", "query": "prometheus", "current": {"text": "Mimir", "value": "mimir"}, "options": [{"text": "Mimir", "value": "mimir"}]},
    {"name": "c", "type": "constant", "query": "loki"},
    {"name": "any", "type": "datasource", "query": "prometheus", "options": []}
  ]},
  "panels": [
    {"id": 1, "title": "CPU", "datasource": {"type": "prometheus", "uid": "mimir"}, "targets": [{"refId": "A", "expr": "rate(x[$__rate_interval])"}]},
    {"id": 2, "title": "Memory", "datasource": "Mimir"},
    {"id": 3, "title": "Disk", "datasource": {"uid": "${ds}"}},
    {"id": 4, "title": "Logs", "datasource": "$c"},
    {"id": 5, "title": "Net", "datasource": {"uid": "$any"}},
    {"id": 6, "title": "Mixed", "datasource": {"uid": "-- Mixed --"}, "targets": [{"refId": "A", "datasource": {"uid": "tempo"}}, {"refId": "B", "datasource": "Loki"}]},
    {"id": 7, "title": "Text", "datasource": null},
    {"id": 8, "title": "Shared", "libraryPanel": {"uid": "lp1", "name": "LP"}, "datasource": {"uid": "mimir"}},
    {"id": 9, "title": "More", "type": "row", "collapsed": true, "panels": [
      {"id": 10, "title": "CPU", "datasource": {"uid": "[[ds]]"}}
    ]}
  ]
}
`

// dashSources provisions the datasources the dashboards of the tests name:
// two of type prometheus and one of type loki.
const dashSources = "apiVersion: 1\ndatasources:\n  - {name: Mimir, type: prometheus, uid: mimir}\n  - {name: Other, type: prometheus, uid: other}\n  - {name: Loki, type: loki, uid: \"0123\"}\n"

// dashProviders loads the dashboards of the tests, those below a directory
// named dashboards, into organization 1.
const dashProviders = "apiVersion: 1\nproviders:\n  - {name: default, type: file, options: {path: /var/lib/grafana/dashboards}}\n"

// readDash is the reply to spec over the dashboard data, as the file name,
// read with dashSources and dashProviders.
func readDash(t *testing.T, spec, name, data string) wire.ExtractReply {
	t.Helper()
	return ext.Extract(t, spec, accepttest.File(name, data), accepttest.File("ds.yaml", dashSources), accepttest.File("prov.yaml", dashProviders))
}

// The datasources the panels name are listed by uid and by name, each
// where it is written: a variable resolves to the value the files give
// it, a variable the file does not decide is not literal, a built in and
// a panel that names none are left out, and a library panel's is not
// literal, since the library sets it. Planted breaks: builtins left out of
// addRef; valueOf resolving a datasource variable of no option; refsOf
// skipping the targets.
func TestThePanelsDatasourcesAreListed(t *testing.T) {
	same(t, readDash(t, `{"names": "panel_datasource_uids"}`, "dashboards/d.json", nodeOverview),
		`dashboards/d.json:10=mimir key uid when dashboard "node-overview", panel "CPU"`,
		`dashboards/d.json:12=mimir key uid when dashboard "node-overview", panel "Disk"`,
		`dashboards/d.json:14=$any (not literal) key uid when dashboard "node-overview", panel "Net"`,
		`dashboards/d.json:15=tempo key uid when dashboard "node-overview", panel "Mixed", targets[0]`,
		`dashboards/d.json:17=lp1 (not literal) key libraryPanel when dashboard "node-overview", panel "Shared", a library panel, whose datasource the library sets`,
		`dashboards/d.json:19=mimir key uid when dashboard "node-overview", panel "CPU"`)
	same(t, readDash(t, `{"names": "panel_datasource_names"}`, "dashboards/d.json", nodeOverview),
		`dashboards/d.json:11=Mimir key datasource when dashboard "node-overview", panel "Memory"`,
		`dashboards/d.json:13=loki key datasource when dashboard "node-overview", panel "Logs"`,
		`dashboards/d.json:15=Loki key datasource when dashboard "node-overview", panel "Mixed", targets[1]`,
		`dashboards/d.json:17=lp1 (not literal) key libraryPanel when dashboard "node-overview", panel "Shared", a library panel, whose datasource the library sets`)
}

// A panel is selected by its title, a collapsed row's panels and the
// panels of a dashboard before schema 16 among them, and its keys are
// read as Grafana reads them: a datasource through its variable, a query
// that refers to a variable not literal, and every key of a library panel
// but its own not literal. Planted breaks: panelsOf leaving out rows;
// dashboard.read ignoring lib.
func TestAPanelIsReadByItsTitle(t *testing.T) {
	same(t, readDash(t, `{"dashboard": "node-overview", "panel": "CPU", "key": "datasource.uid"}`, "dashboards/d.json", nodeOverview),
		`dashboards/d.json:10=mimir key uid when dashboard "node-overview", panel "CPU", datasource.uid`,
		`dashboards/d.json:19=mimir key uid when dashboard "node-overview", panel "CPU", datasource.uid`)
	same(t, read(t, `{"panel": "CPU", "key": "targets[0].expr"}`, "d.json", nodeOverview),
		`d.json:10=rate(x[$__rate_interval]) (not literal) key expr when dashboard "node-overview", panel "CPU", targets[0].expr`)
	same(t, read(t, `{"panel": "Shared", "key": "datasource.uid"}`, "d.json", nodeOverview),
		`d.json:17=mimir (not literal) key uid when dashboard "node-overview", panel "Shared", datasource.uid`)
	same(t, read(t, `{"panel": "Shared", "key": "libraryPanel.uid"}`, "d.json", nodeOverview),
		`d.json:17=lp1 key uid when dashboard "node-overview", panel "Shared", libraryPanel.uid`)
	old := `{"uid": "o", "title": "Old", "schemaVersion": 10, "rows": [{"title": "r", "panels": [{"title": "Load", "datasource": "Mimir"}]}]}`
	same(t, read(t, `{"panel": "*", "key": "datasource"}`, "o.json", old), `o.json:1=Mimir key datasource when dashboard "o", panel "Load", datasource`)
	same(t, read(t, `{"dashboard": "other", "panel": "*", "key": "title"}`, "d.json", nodeOverview), `no value: nothing in d.json matches dashboard "other", panel "*", key title`)
}

// A dashboard's own keys and its variables are read by its uid, and a
// variable by its name. Planted break: readVariables matching every name.
func TestADashboardAndItsVariablesAreRead(t *testing.T) {
	same(t, read(t, `{"dashboard": "node-overview", "key": "title"}`, "d.json", nodeOverview), "d.json:3=Node overview key title")
	same(t, read(t, `{"dashboard": "node-overview", "variable": "c", "key": "query"}`, "d.json", nodeOverview),
		`d.json:6=loki key query when dashboard "node-overview", variable "c", query`)
}

// dashboard_uids lists each dashboard's uid, both of two that share one,
// for the rule that none do; one that sets none gets a uid Grafana makes
// up. Planted break: listUID adding nothing.
func TestTheDashboardsUIDsAreListed(t *testing.T) {
	a, b, c := accepttest.File("a.json", `{"uid": "x", "title": "A"}`), accepttest.File("b.json", "{\n  \"title\": \"B\",\n  \"uid\": \"x\"\n}"), accepttest.File("c.json", `{"title": "C"}`)
	same(t, ext.Extract(t, `{"names": "dashboard_uids"}`, a, b, c), "a.json:1=x key uid", "b.json:3=x key uid")
	same(t, ext.Extract(t, `{"names": "dashboard_uids"}`, c), `no value: nothing in c.json matches names "dashboard_uids"; c.json sets no uid, so Grafana makes one up`)
}

// A file Grafana does not load as a dashboard makes the rule unknown,
// naming it: JSON it does not read, no title, as for the API's or
// Kubernetes' wrapping of a dashboard, a uid that is no string, a key
// written twice, a panel that is no object and a datasource of no shape
// Grafana reads. Planted breaks: dashOf skipping the title; parseJSON
// keeping the last of a key written twice.
func TestAFileGrafanaDoesNotLoadIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"uid: x\n":                  "d.json: is not JSON, which Grafana reads a dashboard file as",
		`{"uid": "e", "title": ""}`: "d.json:1: the dashboard has no title",
		`{"dashboard": {"uid": "w", "title": "W"}}`:            "d.json:1: the dashboard has no title",
		`{"kind": "Dashboard", "spec": {"title": "K"}}`:        "d.json:1: the dashboard has no title",
		`{"title": "N", "uid": 12345}`:                         `d.json:1: the uid is "12345", where Grafana reads a string`,
		"{\"title\": \"D\",\n\"uid\": \"a\",\n\"uid\": \"b\"}": `d.json:3: the key "uid" is repeated in one object; Grafana keeps the last`,
		`{"title": "P", "panels": [1]}`:                        "d.json:1: a panel is a scalar, where Grafana reads an object",
		`{"title": "P", "panels": [{"datasource": [1]}]}`:      `d.json:1: dashboard with no uid, panel at line 1, datasource is a list`,
		`[1]`: "d.json:1: the dashboard is a list, where Grafana reads an object",
	} {
		failsWith(t, read(t, `{"names": "panel_datasource_names"}`, "d.json", data), want)
	}
}

// variableForms is a dashboard whose datasource variables the file decides
// one way each: current agreeing with the one option, current naming
// another datasource than the stored option, an option and no current,
// a current and no option, and a constant that is empty.
const variableForms = `{
  "uid": "v",
  "title": "V",
  "templating": {"list": [
    {"name": "agree", "type": "datasource", "query": "prometheus", "current": {"value": "mimir"}, "options": [{"value": "mimir"}]},
    {"name": "stale", "type": "datasource", "query": "prometheus", "current": {"text": "Other", "value": "other"}, "options": [{"text": "Mimir", "value": "mimir"}]},
    {"name": "nocur", "type": "datasource", "query": "prometheus", "options": [{"value": "mimir"}]},
    {"name": "noopt", "type": "datasource", "query": "prometheus", "current": {"value": "mimir"}, "options": []},
    {"name": "blank", "type": "constant", "query": ""}
  ]},
  "panels": [
    {"title": "A", "datasource": {"uid": "$agree"}},
    {"title": "S", "datasource": {"uid": "$stale"}},
    {"title": "N", "datasource": {"uid": "$nocur"}},
    {"title": "O", "datasource": {"uid": "$noopt"}},
    {"title": "E", "datasource": {"uid": "$blank"}},
    {"title": "L", "datasource": "$stale"}
  ]
}
`

// A datasource variable is its current value when that is the one option
// it lists, and is not literal otherwise: Grafana 12.3.1 drops the stored
// options when it loads a dashboard and keeps the current value, which the
// page keeps when a datasource of the variable's type has it
// (testdata/oracle). Planted break: currentOption skipping the current
// value.
func TestADatasourceVariableIsItsCurrentOption(t *testing.T) {
	same(t, readDash(t, `{"names": "panel_datasource_uids"}`, "dashboards/v.json", variableForms),
		`dashboards/v.json:12=mimir key uid when dashboard "v", panel "A"`,
		`dashboards/v.json:13=$stale (not literal) key uid when dashboard "v", panel "S"`,
		`dashboards/v.json:14=$nocur (not literal) key uid when dashboard "v", panel "N"`,
		`dashboards/v.json:15=$noopt (not literal) key uid when dashboard "v", panel "O"`)
	same(t, readDash(t, `{"names": "panel_datasource_names"}`, "dashboards/v.json", variableForms),
		`dashboards/v.json:17=$stale (not literal) key datasource when dashboard "v", panel "L"`)
}

// An empty datasource, as a string or as the uid of an object, is the
// default datasource: Grafana 12.3.1 loads "" as no datasource at all
// (testdata/oracle), so it is no reference to list. Planted break: addRef
// listing "".
func TestAnEmptyDatasourceIsTheDefault(t *testing.T) {
	d := `{"uid": "e", "title": "E", "panels": [{"title": "S", "datasource": ""}, {"title": "U", "datasource": {"type": "prometheus", "uid": ""}}, {"title": "M", "datasource": "Mimir"}]}`
	same(t, read(t, `{"names": "panel_datasource_names"}`, "e.json", d), `e.json:1=Mimir key datasource when dashboard "e", panel "M"`)
	same(t, read(t, `{"names": "panel_datasource_uids"}`, "e.json", d), `no value: nothing in e.json matches names "panel_datasource_uids"`)
}

// varDash is a dashboard of one datasource variable ds of type datasource,
// whose one option and current value are current, of extra members besides
// its type, and of a panel whose datasource is ref.
func varDash(current, extra, ref string) string {
	query := `, "query": "prometheus"`
	if strings.Contains(extra, `"query"`) {
		query = ""
	}
	v := fmt.Sprintf(`{"name": "ds", "type": "datasource"%s%s, "options": [{"text": "o", "value": %q}], "current": {"text": "o", "value": %q}}`, query, extra, current, current)
	return `{"uid": "p", "title": "P", "templating": {"list": [` + v + `]}, "panels": [{"title": "P", "datasource": ` + ref + `}]}`
}

// promIn provisions the prometheus datasource Prom of uid promx with the
// orgId org, none when org is "".
func promIn(org string) string {
	if org != "" {
		org = ", orgId: " + org
	}
	return "apiVersion: 1\ndatasources:\n  - {name: Prom, type: prometheus, uid: promx" + org + "}\n"
}

// providerOf is a file of the dashboard providers, each a provider of
// options and members besides its name and options.
func providerOf(members ...string) string {
	var b strings.Builder
	b.WriteString("apiVersion: 1\nproviders:\n")
	for i := 0; i < len(members); i += 2 {
		fmt.Fprintf(&b, "  - {name: p%d%s, options: {%s}}\n", i, members[i+1], members[i])
	}
	return b.String()
}

// pagePicks are datasource variables whose current value is their one
// option, but whose datasource the page picks, not the files, as the oracle
// drew them (testdata/oracle, cases 65, 70, 74 and 79: a uid of the loki
// datasource or one that is gone, in a variable of type prometheus), and
// forms that agree save for one condition: a regex, another query, a uid
// YAML reads as no string, no datasource file at all, a type the page does
// not list, a datasource of another organization than the dashboard's, and
// providers that do not decide the dashboard's organization. Each is
// varDash of current, extra and ref, read at dashboards/p.json with the
// provisioning files files, dashSources and dashProviders when nil.
var pagePicks = []struct {
	name, current, extra, ref string
	files                     []string
}{
	{"case 65 P2", "0123", "", `{"type": "prometheus", "uid": "${ds}"}`, nil},
	{"case 70 P1", "0123", "", `{"type": "prometheus", "uid": "$ds"}`, nil},
	{"case 70 P4", "0123", "", `{"type": "prometheus", "uid": "${ds}"}`, nil},
	{"case 74 P3", "gone", "", `{"type": "prometheus", "uid": "$ds"}`, nil},
	{"case 74 P4", "gone", "", `"$ds"`, nil},
	{"case 79 P4", "0123", "", `{"type": "prometheus", "uid": "[[ds]]"}`, nil},
	{"a regex", "mimir", `, "regex": "/^Other$/"`, `"$ds"`, nil},
	{"another query", "mimir", `, "query": "loki"`, `"$ds"`, nil},
	{"a uid that is no string", "123", "", `"$ds"`, []string{"apiVersion: 1\ndatasources:\n  - {name: N, type: prometheus, uid: 123}\n", dashProviders}},
	{"no datasource file", "mimir", "", `"$ds"`, []string{dashProviders}},
	{"an alertmanager datasource", "amx", `, "query": "alertmanager"`, `"$ds"`, []string{"apiVersion: 1\ndatasources:\n  - {name: AM, type: alertmanager, uid: amx}\n", dashProviders}},
	{"a plugin not installed", "extx", `, "query": "foo-bar-datasource"`, `"$ds"`, []string{"apiVersion: 1\ndatasources:\n  - {name: Ext, type: foo-bar-datasource, uid: extx}\n", dashProviders}},
	{"azuremonitor, a directory and no plugin id", "azx", `, "query": "azuremonitor"`, `"$ds"`, []string{"apiVersion: 1\ndatasources:\n  - {name: Az, type: azuremonitor, uid: azx}\n", dashProviders}},
	{"cloud-monitoring, a directory and no plugin id", "cmx", `, "query": "cloud-monitoring"`, `"$ds"`, []string{"apiVersion: 1\ndatasources:\n  - {name: CM, type: cloud-monitoring, uid: cmx}\n", dashProviders}},
	{"a datasource of org 2 for a dashboard of org 1", "promx", "", `"$ds"`, []string{promIn("2"), dashProviders}},
	{"a datasource of org 1 for a dashboard of org 2", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: /d/dashboards", ", orgId: 2")}},
	{"no provider file", "promx", "", `"$ds"`, []string{promIn("")}},
	{"a provider of another directory", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: /d/other", "")}},
	{"providers of two organizations", "promx", "", `"$ds"`, []string{promIn("1"), "apiVersion: 1\ndatasources:\n  - {name: P2, type: prometheus, uid: promx, orgId: 2}\n", providerOf("path: /d/dashboards", "", "path: /e/dashboards", ", orgId: 2")}},
	{"a provider's orgId the file does not decide", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: /d/dashboards", `, orgId: "1"`, "path: /e/dashboards", "")}},
	{"a provider's path the expansion decides", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: $DIR", "")}},
	{"a provider of the expanded path and another org", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: /d/dashboards", "", "path: $DIR", ", orgId: 2")}},
	{"a provider of another type", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: /d/dashboards", ", type: url")}},
	{"a provider of another type beside a file provider", "promx", "", `"$ds"`, []string{promIn(""), providerOf("path: /d/dashboards", "", "path: /d/dashboards", ", type: url")}},
}

// A datasource variable whose current value is its one option is still
// not literal when the files do not show that the page keeps it: when no
// datasource the entry's files provision has that uid and the variable's
// type in the dashboard's organization, when the type is none the page
// lists (azuremonitor and cloud-monitoring name plugin directories, not
// plugin ids, and Grafana 12.3.1 lists neither, pod run P of the verify
// seat), when the variable sets a regex, when the entry reads no datasource
// file, and when the providers among the entry's files do not decide the
// dashboard's organization. The page then picks another datasource, which
// no file shows. Planted breaks: typed skipping the datasource's type, the
// organization, and the types the page lists; unfiltered skipping the
// regex; orgFor skipping a second organization, a provider's undecided
// orgId, and requiring a provider that surely loads the file; loads
// ignoring the path.
func TestADatasourceVariableThePagePicksIsNotLiteral(t *testing.T) {
	for _, c := range pagePicks {
		files := []wire.File{accepttest.File("dashboards/p.json", varDash(c.current, c.extra, c.ref))}
		extra := c.files
		if extra == nil {
			extra = []string{dashSources, dashProviders}
		}
		for i, f := range extra {
			files = append(files, accepttest.File(fmt.Sprintf("p%d.yaml", i), f))
		}
		for _, spec := range []string{`{"names": "panel_datasource_uids"}`, `{"names": "panel_datasource_names"}`} {
			r := ext.Extract(t, spec, files...)
			if r.Error != nil {
				t.Errorf("%s: %s: %s", c.name, spec, *r.Error)
			}
			for _, got := range r.Values {
				if !got.NotLiteral {
					t.Errorf("%s: %s gives %q as literal; the page picks the datasource", c.name, spec, *got.Text)
				}
			}
		}
	}
}

// A datasource variable resolves against the datasources of the
// organization its dashboard's provider loads it into, as Grafana 12.3.1
// lists them to the page in its frontend settings (pod runs E, G, H and N
// of the fix seat): a datasource and a provider of orgId 2, a provider of
// no type, one whose options name the directory by folder, an orgId 0,
// which is 1, and a dashboard in a directory below the provider's. A file
// that is no .json no provider loads. Providers of two organizations,
// one whose path holds the other's, as in pod run Q of the verify seat, load
// the dashboard into both, so it is not literal in whichever layout the
// entry has. Planted breaks: orgFor taking no organization, or checking
// the organization of only the providers that load the file; orgOf reading 0 as 0; pathOf skipping folder; providersOf
// requiring a type; loads skipping the .json. Grafana 12.3.1 skips a
// hidden directory below a provider's path, and the path's own last element
// when hidden, but not a hidden file or a hidden directory above the path
// (pod run R of the verify seat). Planted breaks: loads skipping the hidden
// check; loads checking only the directories below the match.
func TestADatasourceVariableResolvesInItsDashboardsOrganization(t *testing.T) {
	d := varDash("promx", "", `"$ds"`)
	for _, c := range []struct {
		name, file string
		files      []string
		want       string
	}{
		{"orgId 2", "dashboards/p.json", []string{"apiVersion: 1\ndatasources:\n  - {name: Prom, type: prometheus, uid: promx, orgId: 2}\n  - {name: Other, type: prometheus, uid: other}\n", providerOf("path: /d/dashboards", ", type: file, orgId: 2")}, "promx"},
		{"no type", "dashboards/p.json", []string{promIn(""), providerOf("path: /d/dashboards", "")}, "promx"},
		{"folder", "dashboards/p.json", []string{promIn(""), providerOf("folder: /d/dashboards", ", type: file")}, "promx"},
		{"a datasource of orgId 0", "dashboards/p.json", []string{promIn("0"), providerOf("path: /d/dashboards", "")}, "promx"},
		{"a provider of orgId 0", "dashboards/p.json", []string{promIn(""), providerOf("path: /d/dashboards", ", orgId: 0")}, "promx"},
		{"below", "grafana/dashboards/team/p.json", []string{promIn(""), providerOf("path: /var/lib/grafana/dashboards/", "")}, "promx"},
		{"no .json", "dashboards/p.txt", []string{promIn(""), providerOf("path: /d/dashboards", "")}, "$ds (not literal)"},
		{"run Q at team", "team/p.json", runQ("", ", orgId: 2"), "$ds (not literal)"},
		{"run Q below grafana", "grafana/team/p.json", runQ("", ", orgId: 2"), "$ds (not literal)"},
		{"run Q of the orgs swapped", "team/p.json", runQ(", orgId: 2", ""), "$ds (not literal)"},
		{"run R below a hidden directory", "dashboards/.hidden/p.json", []string{promIn(""), providerOf("path: /var/lib/grafana/dashboards", "")}, "$ds (not literal)"},
		{"run R of a hidden provider directory", ".dash/p.json", []string{promIn(""), providerOf("path: /var/lib/grafana/.dash", "")}, "$ds (not literal)"},
		{"run R of a hidden file", "dashboards/.p.json", []string{promIn(""), providerOf("path: /var/lib/grafana/dashboards", "")}, "promx"},
		{"run R of a hidden directory above the path", ".git/dashboards/p.json", []string{promIn(""), providerOf("path: /var/lib/grafana/dashboards", "")}, "promx"},
		{"a hidden directory above the last match", "dashboards/.x/dashboards/p.json", []string{promIn(""), providerOf("path: /var/lib/grafana/dashboards", "")}, "promx"},
	} {
		files := []wire.File{accepttest.File(c.file, d)}
		for i, f := range c.files {
			files = append(files, accepttest.File(fmt.Sprintf("p%d.yaml", i), f))
		}
		r := ext.Extract(t, `{"names": "panel_datasource_names"}`, files...)
		same(t, r, c.file+":1="+c.want+` key datasource when dashboard "p", panel "P"`)
	}
}

// runQ are the provisioning files of pod run Q of the verify seat: the
// provider outer of /d/dashboards and inner of /d/dashboards/team, of the
// orgId members outer and inner, and the datasource promx in org 2 and
// other in org 1. Grafana 12.3.1 loads team/p.json into both
// organizations, and the page in org 1 picks other.
func runQ(outer, inner string) []string {
	return []string{
		"apiVersion: 1\ndatasources:\n  - {name: Prom, type: prometheus, uid: promx, orgId: 2}\n  - {name: Other, type: prometheus, uid: other}\n",
		"apiVersion: 1\nproviders:\n  - {name: outer, type: file" + outer + ", options: {path: /d/dashboards}}\n  - {name: inner, type: file" + inner + ", options: {path: /d/dashboards/team}}\n",
	}
}

// A datasource variable of the plugin ids of Azure Monitor and Google Cloud
// Monitoring resolves: Grafana 12.3.1 lists both to the page with metrics
// (pod run P of the verify seat). Planted break: listed without
// grafana-azure-monitor-datasource.
func TestADatasourceVariableOfAPluginIDResolves(t *testing.T) {
	for _, c := range []struct{ typ, uid string }{{"grafana-azure-monitor-datasource", "azx"}, {"stackdriver", "cmx"}} {
		d := varDash(c.uid, `, "query": "`+c.typ+`"`, `"$ds"`)
		ds := "apiVersion: 1\ndatasources:\n  - {name: D, type: " + c.typ + ", uid: " + c.uid + "}\n"
		r := ext.Extract(t, `{"names": "panel_datasource_names"}`, accepttest.File("dashboards/p.json", d), accepttest.File("ds.yaml", ds), accepttest.File("prov.yaml", dashProviders))
		same(t, r, "dashboards/p.json:1="+c.uid+` key datasource when dashboard "p", panel "P"`)
	}
}

// A provisioning file of datasources among the dashboards gives no value
// of its own and is held to apiVersion 1 as any provisioning file; a file
// that does not open with { and holds no datasources, one that opens with
// { and holds them, and an empty file or one of white space alone are still
// read as dashboards. Planted breaks: provisioningFile taking every YAML
// file, a file that opens with {, and reading t[0] of an empty file;
// readDashboards skipping the apiVersion.
func TestADatasourceFileAmongTheDashboardsGivesNoValue(t *testing.T) {
	d := accepttest.File("d.json", nodeOverview)
	same(t, ext.Extract(t, `{"dashboard": "*", "key": "title"}`, d, accepttest.File("ds.yaml", dashSources)), `d.json:3=Node overview key title when dashboard "node-overview", title`)
	failsWith(t, ext.Extract(t, `{"names": "dashboard_uids"}`, d, accepttest.File("ds.yaml", "datasources: []\n")), "ds.yaml:1: sets no apiVersion")
	failsWith(t, ext.Extract(t, `{"names": "dashboard_uids"}`, d, accepttest.File("x.yaml", "apiVersion: 1\ncontactPoints: []\n")), "x.yaml: is not JSON")
	for _, blank := range []string{"", " \n\t"} {
		failsWith(t, ext.Extract(t, `{"names": "dashboard_uids"}`, d, accepttest.File("e.json", blank)), "e.json: is not JSON")
	}
	same(t, ext.Extract(t, `{"names": "dashboard_uids"}`, accepttest.File("j.json", `{"uid": "j", "title": "J", "datasources": []}`)), "j.json:1=j key uid")
}
