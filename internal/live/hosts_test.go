package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rule"
)

// fleet is a provider that reads one unit's ActiveState on each host of a
// fleet, as baremetal does: state is each host's, a host with none
// replies no file, and a host in gaps or errs replies that instead. It
// records each host it read, and, when ask is set, is a provider.SpecAsker
// that refuses each host in refuse.
type fleet struct {
	state  map[string]string
	gaps   map[string]string
	errs   map[string]error
	refuse map[string]string
	// keyless are hosts whose reply is a file without ActiveState.
	keyless []string
	// askFails is why Ask could not ask, when it is set.
	askFails error
	mu       *sync.Mutex
	read     *[]string
	asked    *[]string
}

func newFleet(state map[string]string) fleet {
	return fleet{state: state, mu: &sync.Mutex{}, read: &[]string{}, asked: &[]string{}}
}

func (fleet) Name() string                        { return "baremetal" }
func (fleet) Capabilities() provider.Capabilities { return provider.Capabilities{Read: true} }
func (fleet) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, errors.New("a fleet renders nothing")
}

// hostOf is the host spec names.
func hostOf(spec json.RawMessage) string {
	var s struct {
		Host string `json:"host"`
	}
	_ = json.Unmarshal(spec, &s)
	return s.Host
}

func (f fleet) ReadFiles(_ context.Context, spec json.RawMessage, _ int64) ([]provider.File, string, error) {
	h := hostOf(spec)
	f.mu.Lock()
	*f.read = append(*f.read, string(spec))
	f.mu.Unlock()
	if g, ok := f.gaps[h]; ok {
		return nil, g, nil
	}
	if err, ok := f.errs[h]; ok {
		return nil, "", err
	}
	if slices.Contains(f.keyless, h) {
		return []provider.File{{Path: "systemctl/bouncer.service/show", Data: []byte("SubState=dead\n")}}, "", nil
	}
	st, ok := f.state[h]
	if !ok {
		return nil, "", nil
	}
	return []provider.File{{Path: "systemctl/bouncer.service/show", Data: []byte("ActiveState=" + st + "\n")}}, "", nil
}

// asking is f as a provider.SpecAsker.
type asking struct{ fleet }

func (a asking) Ask(_ context.Context, objects []json.RawMessage, reader string) ([]error, error) {
	if a.askFails != nil {
		return nil, a.askFails
	}
	out := make([]error, len(objects))
	for i, o := range objects {
		*a.asked = append(*a.asked, reader+" "+string(o))
		if why, ok := a.refuse[hostOf(o)]; ok {
			out[i] = errors.New(why)
		}
	}
	return out, nil
}

// unit is the object of an entry that reads bouncer's ActiveState.
const unit = `{"unit":"bouncer.service","properties":["ActiveState"]}`

// fleetSpec is an entry that reads unit's ActiveState on hosts.
func fleetSpec(t *testing.T, hosts Hosts) Spec {
	t.Helper()
	return Spec{Provider: "baremetal", Object: json.RawMessage(unit), Read: readSpec(t, `{"ini": {"key": "ActiveState"}}`), Hosts: &hosts}
}

// inventory is a repository extractor whose values are hosts, as a shell
// variable or an inventory gives them.
type inventory []string

func (l inventory) Extract(context.Context, string) ([]check.Value, error) {
	out := make([]check.Value, len(l))
	for i, h := range l {
		out[i] = check.Value{Text: h, At: check.Location{File: "inventory.yaml", Line: i + 1}}
	}
	return out, nil
}

func (l inventory) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return l.Extract(ctx, root)
}

// everyHostActive is the ticket's assert: bouncer is active on each host,
// one value each.
const everyHostActive = "by_host(bouncer).all(h, by_host(bouncer)[h] == ['active'])"

// fleetRule is a live rule of everyHostActive over bouncer, s built with
// p, and the extractors more.
func fleetRule(t *testing.T, s Spec, p provider.Provider, more ...check.NamedExtractor) check.Check {
	t.Helper()
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	extractors := append([]check.NamedExtractor{{Name: "bouncer", Extractor: x, Description: Describe(s)}}, more...)
	a, err := rule.Compile(everyHostActive, extractors)
	if err != nil {
		t.Fatal(err)
	}
	return check.Check{ID: "bouncer-runs", Reason: "r", Scope: check.ScopeLive, Providers: []string{"baremetal"}, Kind: &check.Rule{Extractors: extractors, Assert: everyHostActive, Compiled: a}}
}

// A rule over three hosts, one of which breaks the fact, is false, and its
// message names that host beside the reply's path and no other host's
// value; with every host active it holds. Each host is read once, with
// its host written into the object, and each value carries its host.
// Planted breaks: every host's values grouped under one host; the host
// not set on the values; one host's object sent for every host.
func TestARuleOverThreeHostsNamesTheHostThatBreaksIt(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active", "web2": "failed", "web3": "active"})
	s := fleetSpec(t, Hosts{List: []string{"web1", "web2", "web3"}})
	res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, f))
	if res.Verdict != check.VerdictFalse {
		t.Fatalf("verdict %s, want false: %s", res.Verdict, res.Message)
	}
	for _, want := range []string{"the all is false for 1 of the 3 hosts of by_host(bouncer)", `"failed" at systemctl/bouncer.service/show:1 on host "web2"`} {
		if !strings.Contains(res.Message, want) {
			t.Errorf("message lacks %q:\n%s", want, res.Message)
		}
	}
	if strings.Contains(res.Message, `on host "web1"`) {
		t.Errorf("message names a host that holds:\n%s", res.Message)
	}
	slices.Sort(*f.read)
	want := []string{`{"host":"web1",` + unit[1:], `{"host":"web2",` + unit[1:], `{"host":"web3",` + unit[1:]}
	if !slices.Equal(*f.read, want) {
		t.Errorf("read %q, want %q", *f.read, want)
	}
	f.state["web2"] = "active"
	if res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, f)); res.Verdict != check.VerdictTrue {
		t.Errorf("every host active: %s %s", res.Verdict, res.Message)
	}
}

// Hosts another extractor gives are read without any change to the rule:
// a host added to the list is read, and breaks the rule when it breaks the
// fact. The provider is asked about every such host before any is read.
// Planted breaks: the source extractor's values ignored for the list the
// entry was built with; Ask skipped.
func TestAHostAddedToTheSourceIsRead(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active", "web2": "active", "web4": "inactive"})
	s := fleetSpec(t, Hosts{From: "nodes"})
	run := func(hosts inventory) check.Result {
		return rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, asking{f}, check.NamedExtractor{Name: "nodes", Extractor: hosts}))
	}
	if res := run(inventory{"web1", "web2"}); res.Verdict != check.VerdictTrue {
		t.Fatalf("two active hosts: %s %s", res.Verdict, res.Message)
	}
	res := run(inventory{"web1", "web2", "web4"})
	if res.Verdict != check.VerdictFalse || !strings.Contains(res.Message, `"inactive" at systemctl/bouncer.service/show:1 on host "web4"`) {
		t.Errorf("a host added that breaks the fact: %s %s", res.Verdict, res.Message)
	}
	if !slices.ContainsFunc(*f.asked, func(a string) bool { return strings.Contains(a, `"host":"web4"`) }) {
		t.Errorf("web4 was not asked about: %q", *f.asked)
	}
}

// A host that cannot be reached, errs, or replies no file is reported by
// name and the rule is unknown, never true on the hosts that answered,
// whose values the result still shows. When no host can be reached the
// rule is skipped, as one host's gap skips it. A host that replied no
// file is named with the object sent to it, which writes the host.
// Planted breaks: a host with a gap left out of the values, which passed
// the rule on the others; the gaps counted over the hosts that answered
// too, which skipped it; Incomplete's values dropped from the result; a
// read with no empty host still naming hosts with no value
// (len(empty) >= 0); noFile handed the entry's object rather than the
// host's.
func TestAHostThatDidNotAnswerIsNamedAndTheRuleIsNotTrue(t *testing.T) {
	s := fleetSpec(t, Hosts{List: []string{"web1", "web2", "web3"}})
	for name, f := range map[string]fleet{
		"unreachable": func() fleet {
			f := newFleet(map[string]string{"web1": "active", "web3": "active"})
			f.gaps = map[string]string{"web2": "ssh cannot reach web2: no route to host"}
			return f
		}(),
		"errs": func() fleet {
			f := newFleet(map[string]string{"web1": "active", "web3": "active"})
			f.errs = map[string]error{"web2": errors.New("host key verification failed")}
			return f
		}(),
		"no file": newFleet(map[string]string{"web1": "active", "web3": "active"}),
	} {
		res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, f))
		if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `1 of the 3 hosts were not read`) || !strings.Contains(res.Message, `host "web2": `) {
			t.Errorf("%s: %s %s, %q; want unknown naming web2", name, res.Verdict, res.Message, res.Gap)
		}
		if strings.Contains(res.Message, "found no value on") {
			t.Errorf("%s: %s, names a host with no value where every host read gave one", name, res.Message)
		}
		if i := slices.IndexFunc(res.Extracted, func(x check.Extracted) bool { return x.Extractor == "bouncer" }); i < 0 || len(res.Extracted[i].Values) != 2 {
			t.Errorf("%s: extracted %+v, want the two hosts that answered", name, res.Extracted)
		}
		if want := `replied with no file for {"host":"web2",` + unit[1:]; name == "no file" && !strings.Contains(res.Message, want) {
			t.Errorf("no file: %s, want it to name the object on web2, %s", res.Message, want)
		}
	}
	down := newFleet(nil)
	down.gaps = map[string]string{"web1": "no route", "web2": "no route", "web3": "no route"}
	res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, down))
	if !res.Skipped() || !strings.Contains(res.Gap, `no host of the list could be read: host "web1": no route; host "web2": no route`) {
		t.Errorf("every host down: %s %q %q", res.Verdict, res.Message, res.Gap)
	}
}

// A host whose reply holds a file in which the reader finds no value is
// never left out so that the rule holds on the others: the rule is
// unknown and names it, unless allow_empty lists the entry, as it would
// for an entry on that one host; then it holds on the hosts that gave a
// value. When no host gave a value, the entry found none, naming each
// host, and allow_empty decides as for any extractor; a host not read
// stays a problem beside one with no value, whatever allow_empty says.
// Planted breaks: such a host counted as read, which made the rule true
// on the other two; the hosts left unnamed when none gave a value;
// allow_empty excusing a host not read beside one with no value, which
// made the rule true over a host never read.
func TestAHostThatGaveNoValueIsNamedUnlessAllowEmptyListsTheEntry(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active", "web3": "active"})
	f.keyless = []string{"web2"}
	s := fleetSpec(t, Hosts{List: []string{"web1", "web2", "web3"}})
	res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, f))
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "bouncer" found no value on 1 of the 3 hosts: host "web2"`) {
		t.Errorf("a host with no value: %s %s", res.Verdict, res.Message)
	}
	allowed := fleetRule(t, s, f)
	allowed.Rule().AllowEmpty = []string{"bouncer"}
	if res := rule.Run(t.Context(), t.TempDir(), allowed); res.Verdict != check.VerdictTrue {
		t.Errorf("a host with no value under allow_empty: %s %s", res.Verdict, res.Message)
	}
	none := newFleet(nil)
	none.keyless = []string{"web1", "web2", "web3"}
	res = rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, none))
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "bouncer" found no value`) || strings.Contains(res.Message, "found no value on") || !strings.Contains(res.Message, "on 3 hosts of the list") {
		t.Errorf("no host with a value: %s %s", res.Verdict, res.Message)
	}
	noneAllowed := fleetRule(t, s, none)
	noneAllowed.Rule().AllowEmpty = []string{"bouncer"}
	if res := rule.Run(t.Context(), t.TempDir(), noneAllowed); res.Verdict != check.VerdictTrue {
		t.Errorf("no host with a value under allow_empty: %s %s", res.Verdict, res.Message)
	}
	gapped := newFleet(map[string]string{"web1": "active"})
	gapped.keyless = []string{"web2"}
	gapped.gaps = map[string]string{"web3": "no route"}
	mixed := fleetRule(t, s, gapped)
	mixed.Rule().AllowEmpty = []string{"bouncer"}
	if res := rule.Run(t.Context(), t.TempDir(), mixed); res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `host "web3": no route`) {
		t.Errorf("a gap beside a host with no value under allow_empty: %s %s", res.Verdict, res.Message)
	}
}

// A list on which one host gaps and another fails, and no host is read,
// is unknown and names both: only a list on which every host gaps is
// skipped. Planted break: the list skipped whenever no host gave a value.
func TestAGapAndAnErrorWithNoHostReadAreUnknown(t *testing.T) {
	f := newFleet(nil)
	f.gaps = map[string]string{"web1": "no route"}
	f.errs = map[string]error{"web2": errors.New("host key changed")}
	s := fleetSpec(t, Hosts{List: []string{"web1", "web2"}})
	res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, f))
	if res.Skipped() || res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `host "web1": no route`) || !strings.Contains(res.Message, `host "web2": `) {
		t.Errorf("a gap and an error: %s %q %q", res.Verdict, res.Message, res.Gap)
	}
}

// A request that asks the provider about the hosts another extractor gave
// and cannot be made makes the rule unknown with why, and no host is read.
// Planted break: the failed request ignored, which read every host.
func TestAComputedHostsAskThatFailsReadsNoHost(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active"})
	f.askFails = errors.New("plugin errata-ext-baremetal 0.1.0 replied with 0 results for 1 entries")
	s := fleetSpec(t, Hosts{From: "nodes"})
	res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, asking{f}, check.NamedExtractor{Name: "nodes", Extractor: inventory{"web1"}}))
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "replied with 0 results for 1 entries") {
		t.Errorf("a failed ask: %s %s", res.Verdict, res.Message)
	}
	if len(*f.read) != 0 {
		t.Errorf("read %q after the ask failed", *f.read)
	}
}

// A host another extractor gives that the provider refuses, as baremetal
// refuses a host that starts with -, makes the rule unknown before any
// host is read, naming it; so does a source with no host, whatever
// allow_empty says of it. Planted breaks: the refusal ignored, which read
// the other hosts; an empty source read as no host to fail.
func TestAComputedHostTheProviderRefusesIsUnknownBeforeAnyRead(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active"})
	f.refuse = map[string]string{"-oProxyCommand=x": `host "-oProxyCommand=x" starts with -, which ssh would read as an option`}
	s := fleetSpec(t, Hosts{From: "nodes"})
	nodes := check.NamedExtractor{Name: "nodes", Extractor: inventory{"web1", "-oProxyCommand=x"}}
	res := rule.Run(t.Context(), t.TempDir(), fleetRule(t, s, asking{f}, nodes))
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `the provider refuses 1 host, so no host was read: host "-oProxyCommand=x": host "-oProxyCommand=x" starts with -`) {
		t.Errorf("a refused host: %s %s", res.Verdict, res.Message)
	}
	if len(*f.read) != 0 {
		t.Errorf("read %q before the refusal", *f.read)
	}
	c := fleetRule(t, s, asking{f}, check.NamedExtractor{Name: "nodes", Extractor: inventory{}})
	c.Rule().AllowEmpty = []string{"nodes"}
	if res := rule.Run(t.Context(), t.TempDir(), c); res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "nodes" found no host, so the entry read on none`) {
		t.Errorf("no host: %s %s", res.Verdict, res.Message)
	}
}

// A host the source lists twice is read once, and values keep the host
// they came from, so by_host maps each host to its own, and a source of
// exactly MaxHosts hosts is read on each. Planted breaks: the list read as
// found, which read web1 twice; the bound compared with >=.
func TestASourceHostListedTwiceIsReadOnce(t *testing.T) {
	f := newFleet(map[string]string{"web1": "active", "web2": "failed"})
	x, err := Build(fleetSpec(t, Hosts{From: "nodes"}), f)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.ExtractWith(t.Context(), t.TempDir(), map[string][]check.Value{"nodes": {{Text: "web1"}, {Text: "web2"}, {Text: "web1"}}})
	if err != nil || len(vs) != 2 || vs[0].Host != "web1" || vs[0].Text != "active" || vs[1].Host != "web2" || vs[1].Text != "failed" {
		t.Errorf("values %+v, %v; want active on web1, failed on web2", vs, err)
	}
	if len(*f.read) != 2 {
		t.Errorf("read %q, want each host once", *f.read)
	}
	if _, err := x.ExtractWith(t.Context(), "", map[string][]check.Value{"nodes": {{Text: "a", Data: &check.Data{}}}}); err == nil || !strings.Contains(err.Error(), "hands its values over whole") {
		t.Errorf("a whole value: %v", err)
	}
	many := make([]check.Value, MaxHosts+1)
	for i := range many {
		many[i] = check.Value{Text: fmt.Sprintf("h%d", i)}
	}
	if _, err := x.ExtractWith(t.Context(), "", map[string][]check.Value{"nodes": many}); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("found %d hosts, and an entry reads on at most %d", MaxHosts+1, MaxHosts)) {
		t.Errorf("too many hosts: %v", err)
	}
	full := newFleet(map[string]string{})
	for _, v := range many[:MaxHosts] {
		full.state[v.Text] = "active"
	}
	y, err := Build(fleetSpec(t, Hosts{From: "nodes"}), full)
	if err != nil {
		t.Fatal(err)
	}
	if vs, err := y.ExtractWith(t.Context(), "", map[string][]check.Value{"nodes": many[:MaxHosts]}); err != nil || len(vs) != MaxHosts {
		t.Errorf("MaxHosts hosts: %d values, %v; want one on each", len(vs), err)
	}
}

// The config alone shows some lists of hosts wrong, and the entry does not
// load: an empty list, more than MaxHosts, a host twice, an object that
// writes its own host, and hosts on kubernetes; a list of exactly
// MaxHosts loads. Planted breaks: each refusal removed in turn; the bound
// compared with >=.
func TestBuildRefusesAWrongListOfHosts(t *testing.T) {
	many := make([]string, MaxHosts+1)
	for i := range many {
		many[i] = fmt.Sprintf("h%d", i)
	}
	withHost := fleetSpec(t, Hosts{List: []string{"a"}})
	withHost.Object = json.RawMessage(`{"host":"a","file":"/etc/x"}`)
	for name, c := range map[string]struct {
		s    Spec
		want string
	}{
		"empty":      {fleetSpec(t, Hosts{List: []string{}}), "hosts lists no host"},
		"too many":   {fleetSpec(t, Hosts{List: many}), fmt.Sprintf("hosts lists %d hosts, and an entry reads on at most %d", MaxHosts+1, MaxHosts)},
		"twice":      {fleetSpec(t, Hosts{List: []string{"a", "b", "a"}}), `hosts lists "a" twice`},
		"own host":   {withHost, "leave host out of object"},
		"kubernetes": {Spec{Provider: Kubernetes, Object: json.RawMessage(`{"kind":"Pod"}`), Path: "spec", Hosts: &Hosts{List: []string{"a"}}}, "kubernetes reads one cluster, so leave out hosts"},
	} {
		if _, err := Build(c.s, newFleet(nil)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if _, err := Build(fleetSpec(t, Hosts{List: many[:MaxHosts]}), newFleet(nil)); err != nil {
		t.Errorf("MaxHosts hosts: %v, want them read", err)
	}
}

// A listed host's object is asked about at load, each host once, and a
// host the provider refused there is the entry's config error, naming the
// host; one it could not be asked about fails that host's read alone.
// OwnObjects are the objects the load asks about: one for each listed
// host, and none for hosts another extractor gives. Planted breaks: the
// object without its host asked; a failed host failing every host.
func TestAListedHostIsAskedAboutAtLoad(t *testing.T) {
	s := fleetSpec(t, Hosts{List: []string{"web1", "web2"}})
	got := OwnObjects(s)
	if len(got) != 2 || string(got[0]) != `{"host":"web1",`+unit[1:] || string(got[1]) != `{"host":"web2",`+unit[1:] {
		t.Errorf("OwnObjects = %s", got)
	}
	if got := OwnObjects(fleetSpec(t, Hosts{From: "nodes"})); got != nil {
		t.Errorf("OwnObjects of hosts from an extractor = %s, want none", got)
	}
	if got := OwnObjects(hostSpec(t, `{"exists": {}}`)); len(got) != 1 || string(got[0]) != modprobe {
		t.Errorf("OwnObjects of one host = %s", got)
	}
	var asked []string
	refuses := checkedOn{fleet: newFleet(nil), refused: map[string]error{"web2": errors.New("refused")}, asked: &asked}
	if _, err := Build(s, refuses); err == nil || err.Error() != `live: host "web2": refused` {
		t.Errorf("a refused host: %v", err)
	}
	if !slices.Equal(asked, []string{string(got[0]), string(got[1])}) {
		t.Errorf("asked %q, want each host's object", asked)
	}
	f := newFleet(map[string]string{"web1": "active", "web2": "active"})
	fails := checkedOn{fleet: f, failed: map[string]error{"web2": errors.New("the spec request failed")}, asked: &asked}
	x, err := Build(s, fails)
	if err != nil {
		t.Fatal(err)
	}
	_, err = x.ExtractWith(t.Context(), "", nil)
	var in *check.Incomplete
	if !errors.As(err, &in) || len(in.Values) != 1 || in.Values[0].Host != "web1" || !strings.Contains(err.Error(), `host "web2": the spec request failed`) {
		t.Errorf("a host not asked about: %v", err)
	}
}

// checkedOn is a fleet that was asked at load about each object, and
// refused or failed those whose host is in refused or failed.
type checkedOn struct {
	fleet
	refused, failed map[string]error
	asked           *[]string
}

func (c checkedOn) Checked(object json.RawMessage, _ string) (error, error) {
	*c.asked = append(*c.asked, string(object))
	h := hostOf(object)
	return c.refused[h], c.failed[h]
}

// hosts reads a list of strings, or from alone, and refuses any other
// form, naming it; it writes itself back as it read. Planted breaks: a
// number read as a host; a key beside from taken.
func TestHostsReadsAListOrFrom(t *testing.T) {
	for raw, want := range map[string]string{
		`["a", "b"]`:            `["a","b"]`,
		`{"from": "nodes"}`:     `{"from":"nodes"}`,
		`["a", 5]`:              "hosts[1] is 5, not a string; write it quoted",
		`{"from": "n", "x": 1}`: "hosts.x: hosts takes from alone",
		`{}`:                    "hosts.from names no extractor",
		`"a"`:                   "hosts is a list of hosts",
	} {
		var h Hosts
		err := json.Unmarshal([]byte(raw), &h)
		if err != nil {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, want %q", raw, err, want)
			}
			continue
		}
		out, _ := json.Marshal(h)
		if string(out) != want {
			t.Errorf("%s: wrote %s, want %s", raw, out, want)
		}
	}
}

// The values of all hosts are held to max_bytes together, as a rule holds
// any extractor's values: each host's read fits alone, and three hosts'
// values together are refused, where two hosts' pass, as they do when
// they fill max_bytes exactly. Planted breaks: the total not checked after
// the reads; the total compared with >=.
func TestTheHostsValuesShareMaxBytes(t *testing.T) {
	long := strings.Repeat("a", 12)
	s := fleetSpec(t, Hosts{From: "nodes"})
	s.MaxBytes = 30
	x, err := Build(s, newFleet(map[string]string{"web1": long, "web2": long, "web3": long}))
	if err != nil {
		t.Fatal(err)
	}
	hosts := func(names ...string) map[string][]check.Value {
		var vs []check.Value
		for _, n := range names {
			vs = append(vs, check.Value{Text: n})
		}
		return map[string][]check.Value{"nodes": vs}
	}
	if vs, err := x.ExtractWith(t.Context(), "", hosts("web1", "web2")); err != nil || len(vs) != 2 {
		t.Errorf("two hosts: %v, %v", vs, err)
	}
	if _, err := x.ExtractWith(t.Context(), "", hosts("web1", "web2", "web3")); err == nil || !strings.Contains(err.Error(), "the values read on the hosts hold more than max_bytes, 30, in all") {
		t.Errorf("three hosts: %v", err)
	}
	s.MaxBytes = 2 * int64(len(long))
	exact, err := Build(s, newFleet(map[string]string{"web1": long, "web2": long}))
	if err != nil {
		t.Fatal(err)
	}
	if vs, err := exact.ExtractWith(t.Context(), "", hosts("web1", "web2")); err != nil || len(vs) != 2 {
		t.Errorf("two hosts that fill max_bytes exactly: %v, %v", vs, err)
	}
}
