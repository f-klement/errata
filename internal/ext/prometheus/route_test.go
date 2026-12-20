package prometheus

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// amYML is an Alertmanager configuration whose route tree uses each way
// of matching: matchers, the deprecated match and match_re, a nested
// route, and continue.
const amYML = `global:
  resolve_timeout: 5m
route:
  receiver: default
  group_by: [alertname]
  group_wait: 10s
  routes:
    - matchers: ['severity="critical"']
      receiver: oncall
      continue: true
      routes:
        - matchers: [team=db]
          receiver: dba
          group_wait: 1m
    - match:
        severity: critical
      receiver: audit
      group_by: [alertname, team]
    - match_re:
        team: "front.*|web"
      receiver: web
    - matchers:
        - "{env!=\"prod\", severity=~\"warn|info\"}"
      receiver: quiet
receivers:
  - name: default
  - name: oncall
    slack_configs:
      - channel: '#oncall'
        title: '{{ template "slack.title" . }}'
        api_url_file: /etc/alertmanager/slack-url
  - name: dba
  - name: audit
  - name: web
  - name: quiet
inhibit_rules:
  - source_matchers: [severity="critical"]
    target_matchers: [severity="warning"]
    equal: [alertname]
templates: ['/etc/alertmanager/*.tmpl']
`

// route names the receivers Alertmanager picks for a label set: the first
// child that matches, and the next ones while a match sets continue; a
// nested route's own child before it; the parent when no child matches.
// Planted breaks: match not stopping after a child without continue;
// match taking the parent beside a child that matched; routeMatchers
// leaving out match_re.
func TestARouteGivesTheReceiverAlertmanagerPicks(t *testing.T) {
	f := accepttest.File("alertmanager.yml", amYML)
	for labels, want := range map[string][]string{
		`[{"key": "severity", "value": "critical"}, {"key": "team", "value": "db"}]`: {
			"alertmanager.yml:13=dba key receiver when route route.routes[0].routes[0], receiver",
			"alertmanager.yml:17=audit key receiver when route route.routes[1], receiver",
		},
		`[{"key": "severity", "value": "critical"}]`: {
			"alertmanager.yml:9=oncall key receiver when route route.routes[0], receiver",
			"alertmanager.yml:17=audit key receiver when route route.routes[1], receiver",
		},
		`[{"key": "team", "value": "frontend"}]`:                                   {"alertmanager.yml:21=web key receiver"},
		`[{"key": "team", "value": "web"}, {"key": "severity", "value": "info"}]`:  {"alertmanager.yml:21=web key receiver"},
		`[{"key": "team", "value": "webs"}, {"key": "severity", "value": "info"}]`: {"alertmanager.yml:24=quiet key receiver"},
		`[{"key": "env", "value": "prod"}, {"key": "severity", "value": "info"}]`:  {"alertmanager.yml:4=default key receiver"},
		`[{"key": "severity", "value": "warn"}]`:                                   {"alertmanager.yml:24=quiet key receiver"},
		`[{"key": "severity", "value": "warning"}]`:                                {"alertmanager.yml:4=default key receiver"},
		`[]`: {"alertmanager.yml:4=default key receiver"},
	} {
		same(t, am.ext().Extract(t, `{"route": `+labels+`, "key": "receiver"}`, f), want...)
	}
}

// A route takes receiver, group_by and the timings from the route above it
// when it sets none, at the line of the route that sets them, and the
// root's defaults when none does; any other key is the route's own.
// Planted breaks: owner stopping at the route for an inherited key; owner
// climbing for a key that is not inherited.
func TestARouteInheritsFromTheRouteAboveIt(t *testing.T) {
	f := accepttest.File("alertmanager.yml", amYML)
	db := `[{"key": "team", "value": "db"}, {"key": "severity", "value": "critical"}]`
	same(t, am.ext().Extract(t, `{"route": [{"key": "team", "value": "db"}, {"key": "severity", "value": "critical"}], "key": "group_wait"}`, f),
		"alertmanager.yml:14=1m key group_wait when route route.routes[0].routes[0], group_wait",
		"alertmanager.yml:6=10s key group_wait when route route.routes[1], group_wait")
	same(t, am.ext().Extract(t, `{"route": `+db+`, "key": "group_by[*]"}`, f),
		"alertmanager.yml:5=alertname key group_by when route route.routes[0].routes[0], group_by[0]",
		"alertmanager.yml:18=alertname key group_by when route route.routes[1], group_by[0]",
		"alertmanager.yml:18=team key group_by when route route.routes[1], group_by[1]")
	same(t, am.ext().Extract(t, `{"route": [{"key": "team", "value": "web"}], "key": "repeat_interval"}`, f),
		`no value: nothing in alertmanager.yml matches route {team="web"}, key repeat_interval; route.routes[2] and the routes above it set no repeat_interval, so it is Alertmanager's default, 4h, which no line holds`)
	same(t, am.ext().Extract(t, `{"route": [{"key": "team", "value": "web"}], "key": "continue"}`, f),
		`no value: nothing in alertmanager.yml matches route {team="web"}, key continue`)
	same(t, am.ext().Extract(t, `{"route": `+db+`, "key": "continue"}`, f),
		`no value: nothing in alertmanager.yml matches route {severity="critical", team="db"}, key continue`)
	same(t, am.ext().Extract(t, `{"route": [{"key": "severity", "value": "critical"}], "key": "continue"}`, f),
		"alertmanager.yml:10=true key continue when route route.routes[0], continue")
	same(t, am.ext().Extract(t, `{"route": [], "key": "[*]"}`, accepttest.File("a.yml", "route: {receiver: x}\nreceivers: [{name: x}]\n")), "a.yml:1=x key receiver when route route, receiver")
}

// A receiver's values come at their lines, a setting with {{ marked not
// literal as a template Alertmanager fills, and a *_file key as the path
// it writes; names lists the receivers and the receiver each route names.
// Planted breaks: scalar marking no {{; routeReceivers leaving
// out the root.
func TestReceiversAndTheirNames(t *testing.T) {
	f := accepttest.File("alertmanager.yml", amYML)
	same(t, am.ext().Extract(t, `{"receiver": "oncall", "key": "slack_configs[0].channel"}`, f), "alertmanager.yml:29=#oncall key channel")
	same(t, am.ext().Extract(t, `{"receiver": "oncall", "key": "slack_configs[0].title"}`, f), `alertmanager.yml:30={{ template "slack.title" . }} (not literal) key title`)
	same(t, am.ext().Extract(t, `{"receiver": "*", "key": "slack_configs[0].api_url_file"}`, f), `alertmanager.yml:31=/etc/alertmanager/slack-url key api_url_file when receiver "oncall", slack_configs[0].api_url_file`)
	same(t, am.ext().Extract(t, `{"names": "receivers"}`, f),
		"alertmanager.yml:26=default key name", "alertmanager.yml:27=oncall key name", "alertmanager.yml:32=dba key name",
		"alertmanager.yml:33=audit key name", "alertmanager.yml:34=web key name", "alertmanager.yml:35=quiet key name")
	same(t, am.ext().Extract(t, `{"names": "route_receivers"}`, f),
		"alertmanager.yml:4=default key receiver when route", "alertmanager.yml:9=oncall key receiver when route.routes[0]",
		"alertmanager.yml:13=dba key receiver when route.routes[0].routes[0]", "alertmanager.yml:17=audit key receiver when route.routes[1]",
		"alertmanager.yml:21=web key receiver when route.routes[2]", "alertmanager.yml:24=quiet key receiver when route.routes[3]")
	same(t, am.ext().Extract(t, `{"key": "receivers[1].slack_configs[0].title"}`, f), `alertmanager.yml:30={{ template "slack.title" . }} (not literal) key title`)
	same(t, am.ext().Extract(t, `{"key": "inhibit_rules[0].equal[*]"}`, f), "alertmanager.yml:39=alertname key equal when inhibit_rules[0].equal[0]")
	same(t, am.ext().Extract(t, `{"key": "templates[0]"}`, f), "alertmanager.yml:40=/etc/alertmanager/*.tmpl key templates")
}

// A configuration Alertmanager refuses is an error naming the line: a
// root with no receiver, with matchers or with continue; a matcher it
// cannot read; two receivers of one name; and none at all. Planted
// breaks: routeTree passing a root with matchers; receivers passing a
// repeated name.
func TestARouteTreeAlertmanagerRefusesIsAnError(t *testing.T) {
	route := `{"route": [], "key": "receiver"}`
	for data, want := range map[string]string{
		"route: {group_by: [a]}\n":                                   "a.yml:1: the root route names no receiver",
		"route: {receiver: x, matchers: [a=b]}\n":                    "a.yml:1: the root route has matchers",
		"route: {receiver: x, match: {a: b}}\n":                      "a.yml:1: the root route has matchers",
		"route: {receiver: x, continue: true}\n":                     "a.yml:1: the root route sets continue",
		"receivers: []\n":                                            "a.yml: has no route",
		"route: {receiver: x, routes: [{matchers: ['a=~\"(\"']}]}\n": `a.yml:1: the matcher "a=~\"(\"": error parsing regexp`,
		"route: {receiver: x, routes: [{matchers: ['a b']}]}\n":      `a.yml:1: the matcher "a b": the label name "a" is followed by none of`,
		"route: {receiver: x, routes: [{match_re: {a: '('}}]}\n":     `a.yml:1: match_re a: "(" is no value a label is matched with`,
		"route: {receiver: x, routes: [{match: {a: [b]}}]}\n":        `a.yml:1: match a: "" is no value`,
		"route: {receiver: x, routes: [{matchers: [[a]]}]}\n":        "a.yml:1: an item of matchers is no matcher",
		"route: {receiver: x, routes: [a]}\n":                        "a.yml:1: an item of routes is no route",
	} {
		failsWith(t, am.ext().Extract(t, route, accepttest.File("a.yml", data)), want)
	}
	failsWith(t, am.ext().Extract(t, `{"names": "receivers"}`, accepttest.File("a.yml", "receivers: [{name: a}, {name: a}]\n")), `a.yml:1: two receivers are named "a"`)
	failsWith(t, am.ext().Extract(t, `{"names": "receivers"}`, accepttest.File("a.yml", "receivers: [{email_configs: []}]\n")), "a.yml:1: a receiver has no name")
	failsWith(t, am.ext().Extract(t, `{"names": "route_receivers"}`, accepttest.File("a.yml", "route:\n  receiver: x\n  routes:\n    - receiver: [y]\n")), "a.yml:4: the receiver of route.routes[0] is no name")
}

// continue is read as Alertmanager's yaml.v2 reads a bool: a plain true,
// yes, True or on goes on to the next child, a plain false, no or off
// stops, and a quoted "true" or any other text is refused, as yaml.v2
// refuses it; so is a root that sets continue by any spelling. Planted
// breaks: continues true for any value, false included; boolOf reading
// only the text true; boolOf taking a quoted "true".
func TestContinueIsReadAsAlertmanagerReadsABool(t *testing.T) {
	config := func(cont string) string {
		return "route:\n  receiver: default\n  routes:\n    - matchers: [a=b]\n      receiver: first\n      continue: " + cont + "\n    - matchers: [a=b]\n      receiver: second\n"
	}
	both := []string{"a.yml:5=first key receiver when route route.routes[0], receiver", "a.yml:8=second key receiver when route route.routes[1], receiver"}
	first := []string{"a.yml:5=first key receiver"}
	spec := `{"route": [{"key": "a", "value": "b"}], "key": "receiver"}`
	for cont, want := range map[string][]string{"true": both, "yes": both, "True": both, "ON": both, "false": first, "no": first, "Off": first, "~": first} {
		same(t, am.ext().Extract(t, spec, accepttest.File("a.yml", config(cont))), want...)
	}
	for cont, want := range map[string]string{
		`"true"`:      `a.yml:6: continue is "true", which the tool does not read as a boolean; write true or false without quotes or a tag`,
		`maybe`:       `a.yml:6: continue is "maybe", which the tool does not read as a boolean`,
		`!!bool true`: `a.yml:6: continue is "true", which the tool does not read as a boolean`,
	} {
		failsWith(t, am.ext().Extract(t, spec, accepttest.File("a.yml", config(cont))), want)
	}
	failsWith(t, am.ext().Extract(t, spec, accepttest.File("a.yml", "route: {receiver: x, continue: yes}\n")), "a.yml:1: the root route sets continue")
	same(t, am.ext().Extract(t, spec, accepttest.File("a.yml", "route: {receiver: x, continue: no}\n")), "a.yml:1=x key receiver")
}

// A route whose receiver is "" names none, so it takes its parent's, as
// Alertmanager's NewRoute does, and route_receivers lists nothing for it;
// a root whose receiver is "" names none, which Alertmanager refuses.
// Planted breaks: sets reading "" as a receiver; routeTree passing a root
// of "".
func TestAnEmptyReceiverIsTheParents(t *testing.T) {
	data := "route:\n  receiver: default\n  routes:\n    - matchers: [a=b]\n      receiver: \"\"\n"
	same(t, am.ext().Extract(t, `{"route": [{"key": "a", "value": "b"}], "key": "receiver"}`, accepttest.File("a.yml", data)), "a.yml:2=default key receiver")
	same(t, am.ext().Extract(t, `{"names": "route_receivers"}`, accepttest.File("a.yml", data)), "a.yml:2=default key receiver when route")
	failsWith(t, am.ext().Extract(t, `{"names": "route_receivers"}`, accepttest.File("a.yml", "route: {receiver: ''}\n")), "a.yml:1: the root route names no receiver")
}
