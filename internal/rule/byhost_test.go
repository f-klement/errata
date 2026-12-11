package rule

import (
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
)

// onHost is text at file line 1, read on host.
func onHost(text, file, host string) check.Value {
	v := at(text, file, 1)
	v.Host = host
	return v
}

// hosted is an extractor named name that reads on each host of a list
// (check.Description.Hosts) and returns f's values.
func hosted(name string, f fake) check.NamedExtractor {
	return check.NamedExtractor{Name: name, Extractor: f, Description: check.Description{Hosts: true}}
}

// by_host(x) groups x's values by the host each was read on, as by_file
// groups them by file, whatever file each came from; and a false all over
// it shows every value of each host it is false for, each with its host,
// and none of the others. Planted breaks: the values grouped by file,
// which merged both hosts under one path; the offenders read by file,
// which showed no value.
func TestByHostGroupsTheValuesOfEachHost(t *testing.T) {
	v := hosted("v", fake{values: []check.Value{onHost("active", "show", "a"), onHost("failed", "show", "b"), onHost("x", "other", "a")}})
	for expr, want := range map[string]check.Verdict{
		"by_host(v)['a'] == ['active', 'x'] && by_host(v)['b'] == ['failed']": check.VerdictTrue,
		"size(by_host(v)) == 2 && size(by_file(v)) == 2":                      check.VerdictTrue,
		"!('' in by_host(v))": check.VerdictTrue,
	} {
		if res := Run(t.Context(), ".", assertRule(t, expr, v)); res.Verdict != want {
			t.Errorf("%s: %v, want %v: %s", expr, res.Verdict, want, res.Message)
		}
	}
	res := Run(t.Context(), ".", assertRule(t, "by_host(v).all(h, 'active' in by_host(v)[h])", v))
	if res.Verdict != check.VerdictFalse || !strings.Contains(res.Message, "the all is false for 1 of the 2 hosts of by_host(v); their values:") ||
		!strings.Contains(res.Message, `v[1] = "failed" at show:1 on host "b"`) || strings.Contains(res.Message, `on host "a"`) {
		t.Errorf("one host lacks active: %v\n%s", res.Verdict, res.Message)
	}
}

// by_host takes only an extractor that reads each host of a list: one that
// reads none, and anything but an extractor's name, is a load error that
// says so. Planted break: every extractor given a by_host variable.
func TestByHostTakesOnlyAnExtractorThatReadsHosts(t *testing.T) {
	plain := named("p", fake{})
	for expr, want := range map[string]string{
		"size(by_host(p)) == 0":   "by_host takes an extractor that reads each host of a list, a live entry with hosts, and p reads on no list of hosts",
		"size(by_host('p')) == 0": "by_host takes the name of one of the rule's extractors that reads each host of a list",
	} {
		if _, err := Compile(expr, []check.NamedExtractor{plain}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", expr, err, want)
		}
	}
	if _, err := Compile("size(by_host(h)) == 1", []check.NamedExtractor{hosted("h", fake{})}); err != nil {
		t.Errorf("an extractor that reads hosts: %v", err)
	}
}

// An extractor that read some hosts and not others shows the values it
// read and makes the rule unknown with its reason, under agree and assert
// alike, even when those values would make it true; the values still meet
// the bounds every extractor's values meet. Planted breaks: extractAll
// treating Incomplete as any other error, which dropped the values;
// Incomplete's values passed as a whole read, which made the rule true;
// extractOne returning them before bounded. Its message joins why a part
// was not read and the parts that gave no value.
func TestAnIncompleteReadIsUnknownAndShowsWhatItRead(t *testing.T) {
	read := []check.Value{onHost("active", "show", "a")}
	incomplete := fake{err: &check.Incomplete{Values: read, Why: `live: 1 of the 2 hosts were not read: host "b": no route`}}
	for name, c := range map[string]check.Check{
		"agree":  agreeRule(hosted("v", incomplete), named("w", fake{values: []check.Value{at("active", "f", 1)}})),
		"assert": assertRule(t, "by_host(v).all(h, by_host(v)[h] == ['active'])", hosted("v", incomplete)),
	} {
		res := Run(t.Context(), "", c)
		if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "v": live: 1 of the 2 hosts were not read: host "b": no route`) {
			t.Errorf("%s: %v %q, want unknown naming b", name, res.Verdict, res.Message)
		}
		if len(res.Extracted) == 0 || res.Extracted[0].Extractor != "v" || len(res.Extracted[0].Values) != 1 {
			t.Errorf("%s: extracted %+v, want v's value", name, res.Extracted)
		}
	}
	outside := fake{err: &check.Incomplete{Values: []check.Value{onHost("x", "../out", "a")}, Why: "partial"}}
	if res := Run(t.Context(), "", agreeRule(hosted("v", outside))); res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "no path inside the repository") {
		t.Errorf("a value outside the repository: %v %q", res.Verdict, res.Message)
	}
	var in *check.Incomplete
	if !errors.As(error(&check.Incomplete{Why: "w"}), &in) || in.Error() != "w" {
		t.Errorf("Incomplete's message: %v", in)
	}
	for in, want := range map[*check.Incomplete]string{
		{Empty: "1 of the 2 hosts: host \"b\""}:           `no value on 1 of the 2 hosts: host "b"`,
		{Why: "w", Empty: "1 of the 3 hosts: host \"b\""}: `w; no value on 1 of the 3 hosts: host "b"`,
	} {
		if in.Error() != want {
			t.Errorf("Incomplete's message: %q, want %q", in.Error(), want)
		}
	}
}

// A live rule's false that rests on unsettled values grouped by host is
// pending: falseWithout sets aside the extractor's by_host as it does its
// by_file. Planted break: by_host left known while the extractor is set
// aside, which kept the rule false.
func TestByHostOfUnsettledValuesIsSetAside(t *testing.T) {
	unsettled := fake{err: &check.Unsettled{Values: []check.Value{onHost("failed", "live/a.json", "a")}, State: "syncing"}}
	res := Run(t.Context(), "", live(assertRule(t, "by_host(v).all(h, by_host(v)[h] == ['active'])", hosted("v", unsettled))))
	if res.Verdict != check.VerdictPending {
		t.Errorf("verdict %v, want pending: %s", res.Verdict, res.Message)
	}
}

// A part of an incomplete read that gave no value is a problem of its own
// only while another part gave one, and allow_empty does not list the
// extractor; when no part gave a value, emptyProblem speaks alone. Planted
// breaks: each condition of incompleteProblems negated, and its count of
// values compared with >= 0, which named the empty host beside the
// extractor that found no value at all.
func TestAPartThatGaveNoValueIsNamedOnlyBesideAValue(t *testing.T) {
	const empty = `1 of the 2 hosts: host "b"`
	const named = `extractor "v" found no value on ` + empty
	one := []check.Value{onHost("active", "show", "a")}
	for _, tc := range []struct {
		name       string
		in         check.Incomplete
		allowEmpty []string
		want       bool
	}{
		{"a host gave no value beside one that did", check.Incomplete{Values: one, Why: "w", Empty: empty}, nil, true},
		{"allow_empty lists another extractor", check.Incomplete{Values: one, Why: "w", Empty: empty}, []string{"other"}, true},
		{"allow_empty lists it", check.Incomplete{Values: one, Why: "w", Empty: empty}, []string{"v"}, false},
		{"every host it read gave a value", check.Incomplete{Values: one, Why: "w"}, nil, false},
		{"no host gave a value", check.Incomplete{Why: "w", Empty: empty}, nil, false},
	} {
		c := agreeRule(hosted("v", fake{err: &tc.in}))
		c.Rule().AllowEmpty = tc.allowEmpty
		res := Run(t.Context(), "", c)
		if got := strings.Contains(res.Message, named); got != tc.want {
			t.Errorf("%s: names the empty host %v, want %v: %q", tc.name, got, tc.want, res.Message)
		}
		if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "v": w`) {
			t.Errorf("%s: %v %q, want unknown naming the part not read", tc.name, res.Verdict, res.Message)
		}
		if len(tc.in.Values) == 0 && !strings.Contains(res.Message, `extractor "v" found no value`) {
			t.Errorf("%s: %q, want the extractor that found no value named", tc.name, res.Message)
		}
	}
}
