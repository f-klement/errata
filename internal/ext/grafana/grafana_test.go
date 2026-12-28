package grafana

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: respond}

// shown is each value of an extract reply as file:line=text, with
// " (not literal)" when it is marked so, the key as " key k" and the
// condition as " when c"; or the reply's error or no_value as error: and
// no value:.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			s += " (not literal)"
		}
		if v.Key != nil {
			s += " key " + *v.Key
		}
		if v.Condition != nil {
			s += " when " + *v.Condition
		}
		out = append(out, s)
	}
	return out
}

// same fails the test unless got shows as want.
func same(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	g := shown(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// failsWith fails the test unless got is an error reply that holds want.
func failsWith(t *testing.T, got wire.ExtractReply, want string) {
	t.Helper()
	if got.Error == nil || !strings.Contains(*got.Error, want) {
		t.Fatalf("got %q, want an error with %q", shown(got), want)
	}
}

// read extracts spec from one file, name holding data.
func read(t *testing.T, spec, name, data string) wire.ExtractReply {
	t.Helper()
	return ext.Extract(t, spec, accepttest.File(name, data))
}

// The plugin describes itself as grafana at its release, with its fields
// in order, speaking protocol 1 over a set of files. Planted break: the
// fields' order with key first.
func TestThePluginDescribesItself(t *testing.T) {
	d := ext.Describe(t)
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name)
	}
	if d.Protocol != 1 || d.Name != "grafana" || d.Version != Version || d.Where != wire.WhereFiles || strings.Join(names, " ") != "datasource provider contact_point group dashboard panel variable values key names" {
		t.Fatalf("describe %s", accepttest.JSON(d))
	}
}

// A spec that does not say one thing to read is refused at build, with
// what to write instead. Planted breaks: check letting two provisioning
// selectors through; checkList letting a key beside names through.
func TestASpecThatSaysNoOneThingIsRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{"datasource": "M"}`:                                 "key is required",
		`{"datasource": "M", "provider": "p", "key": "a"}`:    "datasource and provider are both set",
		`{"datasource": "M", "panel": "p", "key": "a"}`:       "datasource selects in a provisioning file and panel in a dashboard",
		`{"panel": "p", "variable": "v", "key": "a"}`:         "panel and variable are both set",
		`{"values": "dashboards", "key": "a"}`:                `values is "dashboards"; name the key`,
		`{"values": "datasources", "panel": "*", "key": "a"}`: "dashboards are not among them",
		`{"names": "datasource_uids", "key": "a"}`:            "names takes no selector and no key",
		`{"names": "uids"}`:                                   `names is "uids"; name one of datasource_names, datasource_uids, dashboard_uids, panel_datasource_uids, panel_datasource_names`,
		`{"group": "", "key": "a"}`:                           `group is ""`,
		`{"dashboard": "a\nb", "key": "a"}`:                   "holds a control character",
		`{"key": "a..b"}`:                                     "key",
		`{"names": "datasource_uids", "datasource": "x"}`:     "names takes no selector",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
	if got := ext.Refusal(t, `{"values": "alerting", "names": "datasource_uids"}`); got != "" {
		t.Errorf("values with names refused: %s", got)
	}
}

// The build writes a key one way, so two entries that read one place are
// one place.
func TestTheBuildWritesTheKeyOneWay(t *testing.T) {
	b := ext.Build(t, `{"datasource": "M", "key": "jsonData[\"timeInterval\"]"}`)
	if string(b.Spec) != `{"datasource":"M","key":"jsonData.timeInterval"}` {
		t.Fatalf("spec %s", b.Spec)
	}
}

// dsFile is a datasource provisioning file in the shape of an observability
// stack's: Mimir, Loki with a derived field whose $$ is a $ to Grafana, and
// Tempo, whose url comes from the environment.
const dsFile = `apiVersion: 1
datasources:
  - name: Mimir
    type: prometheus
    uid: mimir
    url: http://mimir.observability.svc:8080/prometheus
    isDefault: true
    jsonData:
      timeInterval: 15s
      scale: 010
      mode: on
  - name: Loki
    type: loki
    uid: loki
    url: http://loki:3100
    jsonData:
      derivedFields:
        - name: TraceID
          url: "$${__value.raw}"
          datasourceUid: tempo
    secureJsonData:
      httpHeaderValue1: plain
  - name: Tempo
    type: tempo
    uid: ${TEMPO_UID}
    url: $TEMPO_URL/x$
`

// A datasource's keys are the ones Grafana keeps: $$ is a $, and $ before
// no name is kept; a string the environment decides, a number written
// another way than Grafana writes it back and a secret are not literal,
// while a plain on is the string yaml.v3 reads it as. Each is checked
// against grafana/grafana 12.3.1 in testdata/oracle. Planted breaks: expand
// keeping $$; the secret mode dropped; canonical letting 010 through.
func TestADatasourceIsReadAsGrafanaKeepsIt(t *testing.T) {
	same(t, read(t, `{"datasource": "Mimir", "key": "uid"}`, "ds.yaml", dsFile), "ds.yaml:5=mimir key uid")
	same(t, read(t, `{"datasource": "*", "key": "url"}`, "ds.yaml", dsFile),
		`ds.yaml:6=http://mimir.observability.svc:8080/prometheus key url when datasource "Mimir", url`,
		`ds.yaml:15=http://loki:3100 key url when datasource "Loki", url`,
		`ds.yaml:26=$TEMPO_URL/x$ (not literal) key url when datasource "Tempo", url`)
	same(t, read(t, `{"datasource": "Mimir", "key": "jsonData[*]"}`, "ds.yaml", dsFile),
		`ds.yaml:9=15s key timeInterval when datasource "Mimir", jsonData.timeInterval`,
		`ds.yaml:10=010 (not literal) key scale when datasource "Mimir", jsonData.scale`,
		`ds.yaml:11=on key mode when datasource "Mimir", jsonData.mode`)
	same(t, read(t, `{"datasource": "Loki", "key": "jsonData.derivedFields[0].url"}`, "ds.yaml", dsFile), "ds.yaml:19=${__value.raw} key url")
	same(t, read(t, `{"datasource": "Loki", "key": "secureJsonData.httpHeaderValue1"}`, "ds.yaml", dsFile), "ds.yaml:22=plain (not literal) key httpHeaderValue1")
	same(t, read(t, `{"datasource": "Mimir", "key": "isDefault"}`, "ds.yaml", dsFile), "ds.yaml:7=true key isDefault")
}

// The names list every datasource's name and uid; a datasource that sets
// no uid gets one Grafana makes up, which no file holds, and the reply
// says so when that leaves nothing. Planted break: listProvisioned
// reading name for both.
func TestNamesListTheDatasources(t *testing.T) {
	same(t, read(t, `{"names": "datasource_uids"}`, "ds.yaml", dsFile),
		"ds.yaml:5=mimir key uid", "ds.yaml:14=loki key uid", "ds.yaml:25=${TEMPO_UID} (not literal) key uid")
	same(t, read(t, `{"names": "datasource_names"}`, "ds.yaml", dsFile),
		"ds.yaml:3=Mimir key name", "ds.yaml:12=Loki key name", "ds.yaml:23=Tempo key name")
	same(t, read(t, `{"names": "datasource_uids"}`, "ds.yaml", "apiVersion: 1\ndatasources:\n  - name: A\n"),
		`no value: nothing in ds.yaml matches names "datasource_uids"; the datasource "A" sets no uid, so Grafana makes one up, which no file holds`)
}

// A file the entry cannot read as Grafana does makes the rule unknown,
// naming the file and the line: a schema other than apiVersion 1, two
// datasources of one name, a name the environment decides where the entry
// names one, an item with no name, and YAML the plugin does not read.
// Planted breaks: checkVersion accepting a quoted "1"; itemsOf keeping the
// second of two names.
func TestAFileReadApartIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"datasources: []\n":                                       "ds.yaml:1: sets no apiVersion",
		"apiVersion: \"1\"\ndatasources: []\n":                    `ds.yaml:1: apiVersion is "1"; the plugin reads apiVersion 1, written as the number 1`,
		"apiVersion: 2\n":                                         `apiVersion is "2"`,
		"apiVersion: 1\ndatasources:\n  - name: A\n  - name: A\n": `ds.yaml:4: a second datasource is named "A"`,
		"apiVersion: 1\ndatasources:\n  - name: $X\n":             `ds.yaml:3: the name of a datasource is "$X", which Grafana expands from its environment, so the entry cannot tell whether it is "A"`,
		"apiVersion: 1\ndatasources:\n  - type: x\n":              "ds.yaml:3: a datasource has no name, which Grafana requires",
		"apiVersion: 1\ndatasources:\n  - x\n":                    "ds.yaml:3: a datasource is a scalar, where Grafana reads a mapping",
		"apiVersion: 1\ndatasources: {}\n":                        "ds.yaml:2: datasources is a mapping, where Grafana reads a list",
		"apiVersion: 1\na: &x 1\nb: *x\n":                         "alias *x",
		"apiVersion: 1\na: 1\na: 2\n":                             `the key "a" is repeated`,
		"apiVersion: 1\n---\napiVersion: 1\n":                     "holds more than one YAML document",
		"- 1\n":                                                   "the document is no mapping",
		"apiVersion: 1\na: \"\u2028\"\n":                          "holds \"\\u2028\"",
	} {
		failsWith(t, read(t, `{"datasource": "A", "key": "uid"}`, "ds.yaml", data), want)
	}
}

// alerting is an alerting provisioning file in the shape of a small
// cluster's: a contact point whose token comes from the environment, a policy, and a
// rule group whose annotations hold Go templates.
const alerting = `apiVersion: 1
contactPoints:
  - orgId: 1
    name: telegram
    receivers:
      - uid: telegram_1
        type: telegram
        settings:
          bottoken: "$__env{TELEGRAM_BOT_TOKEN}"
          chatid: "12$$3"
          message: "{{ .x }}"
policies:
  - orgId: 1
    receiver: telegram
    group_by: [alertname]
    matchers: ["a=$$b"]
groups:
  - orgId: 1
    name: health$$
    folder: Alerts
    interval: 1m
    rules:
      - uid: crashloop
        title: Container restarting
        labels: {severity: "$SEV"}
        annotations:
          summary: "{{ $labels.pod }} $$x"
        data:
          - refId: A
            datasourceUid: mimir
            model: {expr: 'up{a="$b"}'}
`

// Alerting provisioning is read by contact point, by group and from the
// top, each string as Grafana 12.3.1 keeps it: a contact point's settings
// and a group's name are expanded, a rule's annotations and query models
// are kept as written, and a {{ is a template Grafana fills per alert. A
// place the oracle has not shown, such as a policy's matchers, is not
// literal when it holds a $, even an escaped one. Planted breaks:
// groupMode expanding the annotations; provisionMode reading matchers as
// expanded.
func TestAlertingIsReadAsGrafanaKeepsIt(t *testing.T) {
	same(t, read(t, `{"contact_point": "telegram", "key": "receivers[0].settings[*]"}`, "a.yaml", alerting),
		`a.yaml:9=$__env{TELEGRAM_BOT_TOKEN} (not literal) key bottoken when contact_point "telegram", receivers[0].settings.bottoken`,
		`a.yaml:10=12$3 key chatid when contact_point "telegram", receivers[0].settings.chatid`,
		`a.yaml:11={{ .x }} (not literal) key message when contact_point "telegram", receivers[0].settings.message`)
	same(t, read(t, `{"key": "policies[0].receiver"}`, "a.yaml", alerting), "a.yaml:14=telegram key receiver")
	same(t, read(t, `{"key": "policies[0].matchers[0]"}`, "a.yaml", alerting), "a.yaml:16=a=$$b (not literal) key matchers")
	same(t, read(t, `{"group": "health$", "key": "rules[0].labels.severity"}`, "a.yaml", alerting), "a.yaml:25=$SEV (not literal) key severity")
	same(t, read(t, `{"group": "*", "key": "rules[0].annotations.summary"}`, "a.yaml", alerting),
		`a.yaml:27={{ $labels.pod }} $$x (not literal) key summary when group "health$", rules[0].annotations.summary`)
	same(t, read(t, `{"group": "health$", "key": "rules[0].data[0].model.expr"}`, "a.yaml", alerting), `a.yaml:31=up{a="$b"} key expr`)
	same(t, read(t, `{"group": "health$", "key": "rules[0].data[0].datasourceUid"}`, "a.yaml", alerting), `a.yaml:30=mimir key datasourceUid`)
}

// Grafana tells rule groups apart by org, folder and name, so two groups of
// one name in two folders are both read, each value naming its folder, and
// two of one name in one folder of one org are refused. Planted break:
// item.id leaving out the folder.
func TestTwoGroupsOfOneNameInTwoFoldersAreRead(t *testing.T) {
	two := "apiVersion: 1\ngroups:\n  - name: same\n    folder: A\n    interval: 1m\n  - name: same\n    folder: B\n    interval: 2m\n  - orgId: 2\n    name: same\n    folder: B\n    interval: 3m\n"
	same(t, read(t, `{"group": "same", "key": "interval"}`, "a.yaml", two),
		`a.yaml:5=1m key interval when group "same", folder "A", interval`,
		`a.yaml:8=2m key interval when group "same", folder "B", orgId 1, interval`,
		`a.yaml:12=3m key interval when group "same", folder "B", orgId 2, interval`)
	failsWith(t, read(t, `{"group": "*", "key": "interval"}`, "a.yaml", "apiVersion: 1\ngroups:\n  - name: same\n    folder: A\n  - orgId: 1\n    name: same\n    folder: A\n"),
		`a.yaml:5: a second group is named "same" in the folder "A"`)
}

// A dashboard provider's options.path is the directory it loads, at its
// line. Planted break: sections naming provider by "provider".
func TestAProvidersPathIsRead(t *testing.T) {
	p := "apiVersion: 1\nproviders:\n  - name: default\n    folder: \"\"\n    options:\n      path: /var/lib/grafana/dashboards/default\n"
	same(t, read(t, `{"provider": "default", "key": "options.path"}`, "p.yaml", p), "p.yaml:6=/var/lib/grafana/dashboards/default key path")
	same(t, read(t, `{"provider": "other", "key": "options.path"}`, "p.yaml", p), `no value: nothing in p.yaml matches provider "other", key options.path`)
}

// values is a Grafana chart's values file holding datasource and provider
// provisioning by file name, as the chart takes them.
const values = `admin:
  existingSecret: grafana-admin
datasources:
  datasources.yaml:
    apiVersion: 1
    datasources:
      - name: Mimir
        type: prometheus
        uid: mimir
        url: "{{ .Values.mimir }}"
        jsonData:
          "on": on
          derivedFields:
            - url: "$${__value.raw}"
dashboardProviders:
  dashboardproviders.yaml:
    apiVersion: 1
    providers:
      - name: default
        options:
          path: /var/lib/grafana/dashboards/default
`

// values reads the provisioning files a Helm values file holds under the
// chart's key: Helm reads them as YAML 1.1 and the chart runs tpl over
// them, so a plain on and a {{ are not literal there. Planted breaks:
// documents ignoring values; scalar dropping the YAML 1.1 types for helm.
func TestAValuesFileHoldsProvisioningByTheChartsKeys(t *testing.T) {
	same(t, read(t, `{"values": "datasources", "names": "datasource_uids"}`, "v.yaml", values), "v.yaml:9=mimir key uid")
	same(t, read(t, `{"values": "datasources", "datasource": "Mimir", "key": "url"}`, "v.yaml", values), "v.yaml:10={{ .Values.mimir }} (not literal) key url")
	same(t, read(t, `{"values": "datasources", "datasource": "Mimir", "key": "jsonData.on"}`, "v.yaml", values), "v.yaml:12=on (not literal) key on")
	same(t, read(t, `{"values": "datasources", "datasource": "Mimir", "key": "jsonData.derivedFields[0].url"}`, "v.yaml", values), "v.yaml:14=${__value.raw} key url")
	same(t, read(t, `{"values": "dashboardProviders", "provider": "default", "key": "options.path"}`, "v.yaml", values), "v.yaml:21=/var/lib/grafana/dashboards/default key path")
	same(t, read(t, `{"values": "alerting", "names": "datasource_uids"}`, "v.yaml", values), `no value: nothing in v.yaml matches names "datasource_uids", values "alerting"; v.yaml sets no alerting`)
	failsWith(t, read(t, `{"values": "datasources", "names": "datasource_uids"}`, "v.yaml", "datasources:\n  a.yaml: [1]\n"), "v.yaml:2: datasources.a.yaml is a list, where the chart takes a provisioning file")
	failsWith(t, read(t, `{"values": "datasources", "names": "datasource_uids"}`, "v.yaml", "datasources:\n  a.yaml: {datasources: []}\n"), "v.yaml:2: sets no apiVersion")
}

// Helm reads a values file as YAML 1.1, which types a plain key such as n,
// on or 010, and the chart writes the key back as false, true or 8, the key
// Grafana reads: a provisioning file a values file holds is refused at
// such a key, naming it, and one the chart takes from a file of the chart
// or a Secret is refused saying so. A quoted key, and such a key outside
// the chart's key, are read. Planted breaks: retypedKey looking at values
// only; checkHeld skipping chartSources.
func TestAValuesFileKeyHelmRetypesIsRefused(t *testing.T) {
	ds := "datasources:\n  ds.yaml:\n    apiVersion: 1\n    datasources:\n      - name: M\n        uid: m\n        jsonData:\n          %s: \"1:30\"\n"
	for key, want := range map[string]string{"n": `v.yaml:8: the key "n" is no string to Helm`, "on": `v.yaml:8: the key "on"`, "010": `v.yaml:8: the key "010"`, "1.0": `v.yaml:8: the key "1.0"`} {
		failsWith(t, read(t, `{"values": "datasources", "names": "datasource_uids"}`, "v.yaml", strings.Replace(ds, "%s", key, 1)), want)
	}
	same(t, read(t, `{"values": "datasources", "datasource": "M", "key": "jsonData.n"}`, "v.yaml", strings.Replace(ds, "%s", `"n"`, 1)), "v.yaml:8=1:30 key n")
	same(t, read(t, `{"values": "datasources", "names": "datasource_uids"}`, "v.yaml", "persistence:\n  on: true\n"+strings.Replace(ds, "%s", "x", 1)), "v.yaml:8=m key uid")
	for _, k := range []string{"file", "secret", "secretFile"} {
		failsWith(t, read(t, `{"values": "alerting", "group": "*", "key": "name"}`, "v.yaml", "alerting:\n  rules.yaml:\n    "+k+": alerting/rules.yaml\n"),
			"v.yaml:3: alerting.rules.yaml sets "+k+", so the chart takes this provisioning file from a file of the chart or a Secret")
	}
}

// Grafana reads an expanded string of a contact point's settings again as
// YAML: "1$UNSET" became the number 1 in the oracle, which Grafana refused
// in a string setting. A string the expansion changes and YAML reads as
// other than a string is not literal, and one YAML reads as a string is
// the expansion. Planted break: provisioning.read dropping retyped.
func TestAnExpandedStringYAMLRetypesIsNotLiteral(t *testing.T) {
	cp := "apiVersion: 1\ncontactPoints:\n  - name: c\n    receivers:\n      - settings: {a: \"[$$]\", b: \"x$$\", c: \"[x]\"}\n"
	same(t, read(t, `{"contact_point": "c", "key": "receivers[0].settings[*]"}`, "a.yaml", cp),
		`a.yaml:5=[$$] (not literal) key a when contact_point "c", receivers[0].settings.a`,
		`a.yaml:5=x$ key b when contact_point "c", receivers[0].settings.b`,
		`a.yaml:5=[x] key c when contact_point "c", receivers[0].settings.c`)
}

// ab is the reply to spec over a.yaml and b.yaml, in that order.
func ab(t *testing.T, spec, a, b string) wire.ExtractReply {
	t.Helper()
	return ext.Extract(t, spec, accepttest.File("a.yaml", a), accepttest.File("b.yaml", b))
}

// Grafana 12.3.1 refuses to start when a later file deletes by
// deleteDatasources a datasource an earlier file provisions, and when two
// datasources of one organization share a uid (the verify seat's pod runs
// A and C), so the entry refuses them too, whether it lists the uids, names
// a datasource or reads dashboards; it refuses a delete in the earlier file
// too, which Grafana starts with (the fix seat's run L), since the entry's
// order need not be Grafana's. A delete and a datasource of one name in one
// file are fine, as Grafana runs a file's deletes first (run K), and so are
// a delete of a name no file provisions and one uid in two organizations
// (run M). Planted breaks: deleted matching a delete of its own
// file; deleted ignoring the name; checkUIDs ignoring the organization;
// itemsIn skipping checkSources.
func TestADatasourceGrafanaRefusesToProvisionIsRefused(t *testing.T) {
	prom := "apiVersion: 1\ndatasources:\n  - {name: Prom, type: prometheus, uid: promx}\n"
	del := "apiVersion: 1\ndeleteDatasources:\n  - {name: Prom}\n"
	for _, spec := range []string{`{"names": "datasource_uids"}`, `{"datasource": "*", "key": "type"}`} {
		failsWith(t, ab(t, spec, prom, del), `b.yaml:3: deleteDatasources deletes "Prom", which a.yaml:3 provisions, and Grafana refuses to start`)
		failsWith(t, ab(t, spec, del, prom), `a.yaml:3: deleteDatasources deletes "Prom", which b.yaml:3 provisions`)
		failsWith(t, ab(t, spec, prom, "apiVersion: 1\ndeleteDatasources:\n  - {name: $X}\n"), `b.yaml:3: deleteDatasources deletes "Prom"`)
	}
	failsWith(t, ext.Extract(t, `{"names": "panel_datasource_uids"}`, accepttest.File("d/p.json", varDash("promx", "", `"$ds"`)), accepttest.File("a.yaml", prom), accepttest.File("b.yaml", del)), `b.yaml:3: deleteDatasources deletes "Prom"`)
	same(t, ab(t, `{"names": "datasource_uids"}`, del+"datasources:\n  - {name: Prom, type: prometheus, uid: promx}\n", "apiVersion: 1\ndeleteDatasources:\n  - {name: Gone}\n  - {orgId: 1}\n"), "a.yaml:5=promx key uid")
	twice := "apiVersion: 1\ndatasources:\n  - {name: L, type: loki, uid: promx}\n  - {name: Prom, type: prometheus, uid: promx%s}\n"
	failsWith(t, ab(t, `{"names": "datasource_uids"}`, fmt.Sprintf(twice, ""), "apiVersion: 1\n"), `a.yaml:4: a second datasource has the uid "promx", as a.yaml:3, in orgId 1, and Grafana refuses to start`)
	failsWith(t, ab(t, `{"names": "datasource_uids"}`, prom, "apiVersion: 1\ndatasources:\n  - {name: P1, type: prometheus, uid: promx, orgId: 1}\n"), `b.yaml:3: a second datasource has the uid "promx", as a.yaml:3, in orgId 1`)
	same(t, ab(t, `{"names": "datasource_uids"}`, fmt.Sprintf(twice, ", orgId: 2"), "apiVersion: 1\n"), "a.yaml:3=promx key uid", "a.yaml:4=promx key uid")
}
