package prometheus

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A spec that does not say one thing to read is refused with the reason.
// Planted breaks: checkSelectors passing a job with an alert; checkList
// passing a key; parsePrometheus not requiring a key.
func TestASpecThatSaysNoOneThingIsRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{"job": "node"}`: "key is required",
		`{"job": "node", "alert": "A", "key": "x"}`:           "job selects a scrape job of the configuration, and takes no group, alert or record",
		`{"alert": "A", "record": "r", "key": "x"}`:           "alert and record are both set",
		`{"job": "", "key": "x"}`:                             `job is ""`,
		`{"group": "a\nb", "key": "x"}`:                       `group "a\nb" holds a control character`,
		`{"names": "jobs", "key": "x"}`:                       "names takes no job, group, alert, record or key",
		`{"names": "targets"}`:                                `names is "targets"; name one of jobs, alerts, records, unmatched_rule_files`,
		`{"names": "jobs", "annotation": "summary"}`:          "annotation takes names: alerts",
		`{"alert": "A", "annotation": "summary", "key": "x"}`: "annotation takes names: alerts",
		`{"job": "node", "key": "a..b"}`:                      `key "a..b": column 3`,
		`{"job": "node", "Key": "x"}`:                         "Key",
	} {
		if got := prom.ext().Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
	for spec, want := range map[string]string{
		`{"receiver": "a"}`:                               "key is required",
		`{"receiver": "a", "route": [], "key": "x"}`:      "receiver and route are both set",
		`{"names": "receivers", "route": [], "key": "x"}`: "names takes no receiver, route or key",
		`{"names": "routes"}`:                             `names is "routes"; name one of receivers, route_receivers`,
		`{"route": [{"key": "a", "value": "1"}, {"key": "a", "value": "2"}], "key": "x"}`: `route names the label "a" twice`,
		`{"route": [{"key": "", "value": "1"}], "key": "x"}`:                              "with no name",
		`{"receiver": "", "key": "x"}`:                                                    `receiver is ""`,
	} {
		if got := am.ext().Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// A spec is written one way, so two entries that read one place are one
// place: its key in one form, and a route's labels in their names' order.
// Planted breaks: written keeping the key as given; setLabels not sorting.
func TestASpecIsWrittenOneWay(t *testing.T) {
	for k, specs := range map[*kind][2]string{
		&prom: {`{"alert": "A", "key": "annotations['summary']"}`, `{"alert":"A","key":"annotations.summary"}`},
		&am:   {`{"route": [{"key": "team", "value": "a"}, {"key": "severity", "value": "critical"}], "key": "receiver"}`, `{"route":[{"key":"severity","value":"critical"},{"key":"team","value":"a"}],"key":"receiver"}`},
	} {
		if got := string(k.ext().Build(t, specs[0]).Spec); got != specs[1] {
			t.Errorf("%s: got %s, want %s", specs[0], got, specs[1])
		}
	}
	if got := string(am.ext().Build(t, `{"names": "receivers"}`).Spec); got != `{"names":"receivers"}` {
		t.Errorf("got %s", got)
	}
}

// What a spec reads is named in a message by its fields and its key.
// Planted break: what leaving out the key.
func TestWhatNamesTheFieldsAndTheKey(t *testing.T) {
	same(t, prom.ext().Extract(t, `{"group": "g", "alert": "A", "key": "for"}`, accepttest.File("r.yml", "groups: []\n")), `no value: nothing in r.yml matches group "g", alert "A", key for`)
	same(t, prom.ext().Extract(t, `{"names": "alerts", "annotation": "runbook_url"}`, accepttest.File("r.yml", "groups: []\n")), `no value: nothing in r.yml matches names "alerts", annotation "runbook_url"`)
	same(t, am.ext().Extract(t, `{"route": [{"key": "a", "value": "b\"c"}], "key": "group_by"}`, accepttest.File("am.yml", "route: {receiver: x, group_by: null}\n")), `no value: nothing in am.yml matches route {a="b\"c"}, key group_by`)
	same(t, am.ext().Extract(t, `{"receiver": "x", "key": "a"}`, accepttest.File("am.yml", "")), `no value: nothing in am.yml matches receiver "x", key a`)
	same(t, am.ext().Extract(t, `{"names": "receivers"}`, accepttest.File("am.yml", "")), `no value: nothing in am.yml matches names "receivers"`)
}

// A quoted name in a key reads a label with any character, in either
// quote, with \\ for a backslash and a backslash before the quote for the
// quote, and is written back in double quotes; any other backslash and an
// open quote are refused. Planted breaks: escapes passing any byte;
// quoted not closing at its own quote.
func TestAQuotedNameInAKey(t *testing.T) {
	for key, want := range map[string]string{
		`labels["app.kubernetes.io/name"]`: `labels["app.kubernetes.io/name"]`,
		`labels['it\'s']`:                  `labels["it's"]`,
		`labels["a\\b"]`:                   `labels["a\\b"]`,
		`labels["say \"hi\""]`:             `labels["say \"hi\""]`,
		`labels['a"b']`:                    `labels["a\"b"]`,
		`labels["plain"]`:                  `labels.plain`,
	} {
		got := string(prom.ext().Build(t, `{"alert": "A", "key": `+strconvQuote(key)+`}`).Spec)
		if want := `{"alert":"A","key":` + strconvQuote(want) + `}`; got != want {
			t.Errorf("%s: got %s, want %s", key, got, want)
		}
	}
	for key, want := range map[string]string{
		`labels["a\b"]`: `column 10: in a quoted name a backslash is written \\ and the quote \"`,
		`labels["ab`:    "column 11: the quoted name is not closed",
		`labels["ab'`:   "column 12: the quoted name is not closed",
	} {
		if got := prom.ext().Refusal(t, `{"alert": "A", "key": `+strconvQuote(key)+`}`); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
	same(t, prom.ext().Extract(t, `{"alert": "A", "key": "labels[\"app.kubernetes.io/name\"]"}`, accepttest.File("r.yml", "groups:\n- name: g\n  rules:\n  - alert: A\n    labels: {app.kubernetes.io/name: api}\n")), "r.yml:5=api key app.kubernetes.io/name")
}

// strconvQuote is s as a JSON string.
func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// A key holds the characters errata's own paths hold: a control
// character below U+0020 is refused, and U+007F and U+0080 to U+009F stand
// in a quoted name, as a configuration may write a key with one in an
// escape. Planted break: the key refusing every unicode.IsControl, as it
// did before.
func TestAKeyHoldsWhatErratasPathsHold(t *testing.T) {
	for r := rune(0); r < 0xA0; r++ {
		text := "[\"a" + string(r) + "\"]"
		steps, err := parsePath(text)
		switch {
		case r < 0x20 && (err == nil || !strings.HasSuffix(err.Error(), ": column 4: a key holds no control character")):
			t.Errorf("U+%04X: got %v, %v, want it refused", r, steps, err)
		case r >= 0x20 && r != '"' && r != '\\' && (err != nil || len(steps) != 1 || steps[0] != nameStep("a"+string(r))):
			t.Errorf("U+%04X: got %v, %v, want the one name", r, steps, err)
		}
	}
}
