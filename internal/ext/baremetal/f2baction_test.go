package baremetal

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// dummyAction is a run whose spec names the sshd jail's action dummy and
// props, its properties.
func dummyAction(props ...string) run {
	return run{spec: Spec{jail: "sshd", f2bAction: "dummy", f2bProps: props}}
}

// labAnswers is a toolMore that answers each of more's commands by its
// index with the fixture files holds for it, and fails the test for any
// other.
func labAnswers(t *testing.T, files map[int]string) toolMore {
	t.Helper()
	return func(i int) ([]byte, error) {
		file, ok := files[i]
		if !ok {
			t.Errorf("more's command %d was asked for", i)
			return nil, &toolStop{gap: "not asked"}
		}
		return []byte(toolFixture(t, file)), nil
	}
}

// An action's properties, as fail2ban 1.1.0 wrote them in the lab, read
// into its document by name: each whole answer is one value, less the
// line break print ends it with, so a value of several lines, an empty
// value and one with a line break at its end read as they are; a
// property get actionproperties does not list is left out and never
// asked for; and an action that lists none, the lab's Python action,
// writes {}. Planted breaks: the value keeping its line break; a property
// read without asking the list; the more command asked by the wrong index.
func TestAnActionsPropertiesAreReadByName(t *testing.T) {
	ban := toolFixture(t, "fail2ban-sshd-actionban.txt")
	for _, c := range []struct {
		r     run
		props string
		files map[int]string
		want  map[string]string
	}{
		{dummyAction("actionban", "actioncheck", "timeout", "actionprolong"), "fail2ban-sshd-actionproperties.txt",
			map[int]string{0: "fail2ban-sshd-actionban.txt", 1: "fail2ban-sshd-actioncheck.txt", 2: "fail2ban-sshd-timeout.txt"},
			map[string]string{"actionban": strings.TrimSuffix(ban, "\n"), "actioncheck": "", "timeout": "60"}},
		{dummyAction("actionban"), "fail2ban-sshd-actionproperties.txt", map[int]string{0: "fail2ban-sshd-actionban-break.txt"}, map[string]string{"actionban": "a\nb\n"}},
		{run{spec: Spec{jail: "multi", f2bAction: "second", f2bProps: []string{"blocktype", "actionstart"}}}, "fail2ban-multi-actionproperties.txt",
			map[int]string{0: "fail2ban-multi-blocktype.txt", 1: "fail2ban-multi-actionstart.txt"},
			map[string]string{"blocktype": "REJECT --reject-with icmp-port-unreachable", "actionstart": strings.TrimSuffix(toolFixture(t, "fail2ban-multi-actionstart.txt"), "\n")}},
		{run{spec: Spec{jail: "bare", f2bAction: "bare", f2bProps: []string{"ban", "name"}}}, "fail2ban-bare-actionproperties.txt", nil, map[string]string{}},
	} {
		data, err := c.r.f2bActionReply([]byte(toolFixture(t, c.props)), labAnswers(t, c.files))
		var doc f2bActionDoc
		if err != nil || json.Unmarshal(data, &doc) != nil || doc.Properties == nil {
			t.Fatalf("%s %v: %s, %v", c.props, c.r.spec.f2bProps, data, err)
		}
		if doc.Jail != c.r.spec.jail || doc.Running != "true" || doc.Action != c.r.spec.f2bAction || doc.Present != "true" || !maps.Equal(*doc.Properties, c.want) {
			t.Errorf("%s %v: %s, want the properties %q", c.props, c.r.spec.f2bProps, data, c.want)
		}
	}
}

// A property get actionproperties lists only by a name that holds ", ",
// as the lab's "x, actionprolong" lists actionprolong, which the action
// does not have, is asked for, and get action's failure stops the read
// with its own error: the rule is unknown, never the property left out
// as not there. Planted break: a failure of more's command read as the
// property left out.
func TestAPropertyListedOnlyInsideAnotherNameIsUnknown(t *testing.T) {
	stop := &toolStop{err: errors.New("fail2ban-client get sshd action dummy actionprolong on nas1 failed with status 255")}
	data, err := dummyAction("actionprolong").f2bActionReply([]byte(toolFixture(t, "fail2ban-sshd-actionproperties-comma.txt")), func(i int) ([]byte, error) {
		if i != 0 {
			t.Errorf("more's command %d was asked for", i)
		}
		return nil, stop
	})
	if !errors.Is(err, stop) || data != nil {
		t.Errorf("a property listed inside x, actionprolong: %s, %v; want the stop", data, err)
	}
}

// A jail the server does not hold, which has none of its actions, and an
// action the jail does not have, are values, present false for both, as fail2ban 1.1.0 wrote them in the lab with status 255:
// the jail's Sorry but the jail and the action's 'Invalid Action name: ',
// a KeyError's text in its quotes. Any other status or text, a property
// that is not there among them, is no value. Planted breaks: the status
// not checked; the action's name in the text not checked.
func TestAnActionOrJailNotThereIsAValue(t *testing.T) {
	r := dummyAction("actionban")
	for _, c := range []struct {
		code int
		out  string
		want string
	}{
		{255, strings.Replace(toolFixture(t, "fail2ban-nojail-actionproperties.stdout"), "'nojail'", "'sshd'", 1), `{"jail":"sshd","running":"false","action":"dummy","present":"false"}`},
		{255, strings.Replace(toolFixture(t, "fail2ban-nope-action.stdout"), "nope", "dummy", 1), `{"jail":"sshd","running":"true","action":"dummy","present":"false"}`},
		{255, toolFixture(t, "fail2ban-nope-action.stdout"), ""},
		{1, strings.Replace(toolFixture(t, "fail2ban-nope-action.stdout"), "nope", "dummy", 1), ""},
		{255, toolFixture(t, "fail2ban-sshd-actionprolong.stdout"), ""},
		{255, toolFixture(t, "fail2ban-nojail-actionproperties.stdout"), ""},
	} {
		data, ok := r.f2bActionAbsent(c.code, []byte(c.out))
		if ok != (c.want != "") || string(data) != c.want {
			t.Errorf("status %d writing %q: %s, %t; want %s", c.code, c.out, data, ok, c.want)
		}
	}
}

// An answer of get actionproperties or get action that fail2ban would
// not write for the action asked for is an error: another jail's or
// action's heading, an answer with no line break at its end, and text
// that is not UTF-8. Planted breaks: the heading's jail or action not
// checked; the line break at the end not required.
func TestAnActionAnswerOutOfShapeIsAnError(t *testing.T) {
	props := toolFixture(t, "fail2ban-sshd-actionproperties.txt")
	r := dummyAction("actionban")
	for _, c := range []struct {
		props, value, want string
	}{
		{strings.Replace(props, "jail sshd", "jail multi", 1), "", `where it writes "The jail sshd action dummy has the following properties:\n"`},
		{strings.Replace(props, "action dummy", "action second", 1), "", `where it writes "The jail sshd action dummy has the following properties:\n"`},
		{"No properties for jail sshd action second\n", "", "where it writes"},
		{strings.TrimSuffix(props, "\n"), "", "which has no line break at its end"},
		{props, "printf x", "the property actionban, and get action wrote \"printf x\", which has no line break at its end"},
		{props, "\xff\n", "the property actionban, and get action wrote text that is not UTF-8"},
		{strings.Replace(props, "actionban", "action\xffban", 1), "", "text that is not UTF-8"},
	} {
		data, err := r.f2bActionReply([]byte(c.props), func(int) ([]byte, error) { return []byte(c.value), nil })
		if err == nil || !strings.Contains(err.Error(), c.want) || data != nil {
			t.Errorf("%q then %q: %s, %v; want an error naming %s", c.props, c.value, data, err, c.want)
		}
	}
}

// An object naming an action's properties runs fixed commands of its own
// words: get actionproperties, then get action for each property, which
// errata.lock records, under a reply's path of the jail and the action.
// An action or a property whose name fails fail2ban's grammar, or the
// words a lock line and a sudoers line take, is refused before ssh
// starts: an empty name, white space, [, a ", " as get actions joins names with, , and :,
// a leading - or _, a conditional property's ? and =; so is an action
// without properties, properties without an action, none, too many, one
// twice, and a name too long. Planted breaks: the action not checked
// against its grammar; a leading _ taken; a property named twice taken.
func TestAFail2banActionObjectIsCheckedAndRunsFixedCommands(t *testing.T) {
	s, err := ParseSpec([]byte(`{"host":"admin@nas1","fail2ban":{"jail":"sshd","action":"nftables-allports","properties":["actionban","blocktype"]},"sudo":true}`))
	if err != nil {
		t.Fatal(err)
	}
	path, _ := s.module().path(s)
	want := []string{"fail2ban-client get sshd actionproperties nftables-allports", "fail2ban-client get sshd action nftables-allports actionban", "fail2ban-client get sshd action nftables-allports blocktype"}
	if !slices.Equal(s.root(), want) || path != "/fail2ban/sshd/nftables-allports.json" {
		t.Errorf("root %q under %s, want %q under /fail2ban/sshd/nftables-allports.json", s.root(), path, want)
	}
	var names []string
	for i := range maxF2bProperties + 1 {
		names = append(names, "p"+strconv.Itoa(i))
	}
	many, _ := json.Marshal(names)
	most, _ := json.Marshal(names[:maxF2bProperties])
	for _, object := range []string{
		`{"jail":"sshd","action":"` + strings.Repeat("a", 255) + `","properties":["actionban"]}`,
		`{"jail":"sshd","action":"dummy","properties":["` + strings.Repeat("a", 255) + `"]}`,
		`{"jail":"sshd","action":"dummy","properties":` + string(most) + `}`,
	} {
		if _, err := ParseSpec([]byte(`{"host":"admin@nas1","fail2ban":` + object + `}`)); err != nil {
			t.Errorf("%s: %v, want it taken", object, err)
		}
	}
	for _, c := range []struct{ object, want string }{
		{`{"jail":"sshd","action":"a, b","properties":["actionban"]}`, `fail2ban action "a, b" is no action name`},
		{`{"jail":"sshd","action":"a b","properties":["actionban"]}`, `fail2ban action "a b" is no action name`},
		{`{"jail":"sshd","action":"nftables[type=multiport]","properties":["actionban"]}`, "is no action name"},
		{`{"jail":"sshd","action":"-h","properties":["actionban"]}`, "is no action name"},
		{`{"jail":"sshd","action":"a:b","properties":["actionban"]}`, "is no action name"},
		{`{"jail":"sshd","action":"` + strings.Repeat("a", 256) + `","properties":["actionban"]}`, "is no action name"},
		{`{"jail":"sshd","action":"dummy"}`, "properties names from 1 to 64"},
		{`{"jail":"sshd","action":""}`, "fail2ban action names an action of the jail, such as nftables"},
		{`{"jail":"sshd","action":"","properties":["actionban"]}`, "fail2ban action names an action of the jail, such as nftables"},
		{`{"jail":"sshd","action":"dummy","properties":[]}`, "properties names from 1 to 64"},
		{`{"jail":"sshd","properties":["actionban"]}`, "go with action"},
		{`{"jail":"sshd","action":"dummy","properties":` + string(many) + `}`, "properties names from 1 to 64"},
		{`{"jail":"sshd","action":"dummy","properties":["_jail"]}`, `fail2ban property "_jail" is no property name`},
		{`{"jail":"sshd","action":"dummy","properties":["-h"]}`, "is no property name"},
		{`{"jail":"sshd","action":"dummy","properties":["blocktype?family=inet6"]}`, "is no property name"},
		{`{"jail":"sshd","action":"dummy","properties":["a,b"]}`, "is no property name"},
		{`{"jail":"sshd","action":"dummy","properties":["` + strings.Repeat("a", 256) + `"]}`, "is no property name"},
		{`{"jail":"sshd","action":"dummy","properties":["actionban","actionban"]}`, "names actionban twice"},
		{`{"jail":"sshd","action":"dummy","properties":["actionban"],"x":1}`, "unknown field"},
	} {
		if _, err := ParseSpec([]byte(`{"host":"admin@nas1","fail2ban":` + c.object + `}`)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want a refusal naming %s", c.object, err, c.want)
		}
	}
}
