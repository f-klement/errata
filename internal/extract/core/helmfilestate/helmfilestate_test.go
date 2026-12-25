package helmfilestate

import (
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// Helmfile's checks of a file's top keys, before it parses it: a file of
// no top key, bases or environments after releases, and environments and
// releases in one part are refused, a separator between them read as
// Helmfile reads one, and a key read from a line's start alone. Planted
// breaks: CheckPolicy skipping the order; checkEnvironmentsWithReleases
// taking a key twice; topKeys keeping a line's trailing blanks.
func TestCheckPolicyRefusesWhatHelmfilesPolicyRefuses(t *testing.T) {
	rel := "releases:\n- name: a\n  chart: r/a\n"
	for text, want := range map[string]string{
		"# nothing\n":                                      "the file has no top key",
		"  releases: []\n":                                 "the file has no top key",
		rel + "bases: []\n":                                "the top key bases comes after releases",
		rel + "environments: {}\n":                         "the top key environments comes after releases",
		"environments: {}\n" + rel:                         "environments and releases are in one part",
		"environments: {}\n" + rel + "---\n":               "environments and releases are in one part",
		"releases: []\n---\nenvironments: {}\n---\n" + rel: "the top key environments comes after releases",
		"environments: {}\n--- \n" + rel:                   "",
		"environments: {}\n---\t\n" + rel:                  "",
		"environments: {}\n---\n" + rel:                    "",
		"bases: []\nenvironments: {}\n---\n" + rel:         "",
		"environments: {}\n---\nenvironments: {}\n" + rel:  "",
		"releases: []\n---\nreleases: []\n":                "",
		"helmDefaults: {}\n":                               "",
	} {
		err := CheckPolicy(text)
		switch {
		case want == "" && err != nil:
			t.Errorf("%q: %v, want none", text, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}

// document is the first document of text, a state.
func document(t *testing.T, text string) error {
	t.Helper()
	docs, err := yaml.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return CheckDocument(docs[0], func(k string) bool { return strings.HasPrefix(k, "computed") })
}

// A document is held to Helmfile's types: a key no type declares and a
// value its type cannot take are refused, at their line, at any depth; a
// value of any shape where Helmfile takes any passes, and so does a null
// where a type is. A key the reader says is computed is refused as one.
// Planted breaks: checkScalar passing any scalar into a bool; checkStruct
// skipping the key's value; integral taking any number.
func TestCheckDocumentHoldsADocumentToHelmfilesTypes(t *testing.T) {
	head := "releases:\n- name: a\n  chart: r/a\n"
	for text, want := range map[string]string{
		head + "  wait: maybe\n":                                 `4: releases[0].wait is the string "maybe", where Helmfile takes a bool`,
		head + "  wait: yes\n  timeout: 30\n":                    "",
		head + "  timeout: 1.0\n":                                "",
		head + "  timeout: 1.5\n":                                "",
		head + "  timeout: 1e300\n":                              "4: releases[0].timeout is the number 1e300, where Helmfile takes a int",
		head + "  timeout: 0x10\n":                               "",
		head + "  timeout: x\n":                                  `4: releases[0].timeout is the string "x", where Helmfile takes a int`,
		head + "  hooks:\n  - events: [x]\n    showLogs: true\n": `6: releases[0].hooks[0] has the key "showLogs"`,
		head + "  values: [1, {a: [b]}, x.yaml]\n":               "",
		head + "  chart2: x\n":                                   `4: releases[0] has the key "chart2", which Helmfile does not know`,
		head + "  computedKey: x\n":                              "4: releases[0] has a key its template computes",
		"helmDefaults:\n  args: x\n" + head:                      `2: helmDefaults.args is the string "x", where Helmfile takes a list`,
		"helmDefaults:\n  args: ~\n" + head:                      "",
		"helmDefaults: [1]\n" + head:                             "1: helmDefaults is a list, where Helmfile takes a mapping",
		"helmDefaults:\n  timeout: {a: 1}\n" + head:              "2: helmDefaults.timeout is a mapping, where Helmfile takes a scalar",
		"helmfiles:\n- path: x\n  bogus: 1\n" + head:             `3: helmfiles[0] has the key "bogus"`,
		"helmfiles:\n- x.yaml\n" + head:                          "",
		"- a\n":                                                  "1: the document is a list, where Helmfile takes a mapping",
		"filepath: x\n" + head:                                   "",
		"llm:\n  timeout: 30s\n" + head:                          "",
		"llm:\n  timeout: 30\n" + head:                           "",
		"llm:\n  timeout: soon\n" + head:                         `2: llm.timeout is the string "soon", where Helmfile takes a duration`,
		"llm:\n  temperature: 0.5\n" + head:                      "",
		"llm:\n  temperature: x\n" + head:                        "where Helmfile takes a float",
		"defaultInherit: [a, {b: c}]\n" + head:                   "1: defaultInherit[1] is a mapping, where Helmfile takes a scalar",
		"defaultInherit: a\n" + head:                             "",
		"defaultInherit: {a: b}\n" + head:                        "1: defaultInherit is a mapping, where Helmfile takes a scalar",
		"environments:\n  a:\n    values: [x.yaml]\n":            "",
		"environments:\n  a: [x]\n":                              "2: environments.a is a list, where Helmfile takes a mapping",
		"environments: [a]\n":                                    "1: environments is a list, where Helmfile takes a mapping",
		head + "  inherit: {template: [x]}\n":                    "4: releases[0].inherit.template is a list, where Helmfile takes a scalar",
		head + "  inherit: {template: t, except: [values]}\n":    "",
		head + "  inherit: [{template: t, other: 1}]\n":          `4: releases[0].inherit[0] has the key "other"`,
		head + "  inherit: [x]\n":                                "4: releases[0].inherit[0] is the string \"x\", where Helmfile takes a mapping",
		head + "  wait: 1\n":                                     "4: releases[0].wait is the number 1, where Helmfile takes a bool",
		head + "  timeout: true\n":                               "4: releases[0].timeout is the boolean true, where Helmfile takes a int",
		head + "  timeout: ~\n":                                  "",
	} {
		err := document(t, text)
		var shape *ShapeError
		switch {
		case want == "" && err != nil:
			t.Errorf("%q: %v, want none", text, err)
		case want == "":
		case !errors.As(err, &shape):
			t.Errorf("%q: %v, want a ShapeError %q", text, err, want)
		case !strings.Contains(err.Error(), want):
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
	if err := CheckDocument(mustParse(t, head+"  computedKey: x\n"), nil); err == nil || !strings.Contains(err.Error(), `has the key "computedKey"`) {
		t.Errorf("with no computed keys: %v", err)
	}
}

// mustParse is the first document of text.
func mustParse(t *testing.T, text string) *core.Node {
	t.Helper()
	docs, err := yaml.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return docs[0]
}

// lit and computed are fields of the tests: a literal one, and one a
// template computes.
func lit(s string) Field { return Field{Text: s, Set: true, Literal: true} }

var computed = Unknown

// A release's kube context is Helmfile's first that is not empty: the top
// kubeContext:, the release's own, the default environment's, then
// helmDefaults'. A computed one stands in for all after it, since it may
// render empty or not. Planted breaks: Of taking the release's own before
// the override; Of skipping a computed field.
func TestContextsOfFollowsHelmfilesOrder(t *testing.T) {
	for _, c := range []struct {
		ctx  Contexts
		own  Field
		want Field
	}{
		{Contexts{}, Field{}, Field{Literal: true}},
		{Contexts{Override: lit("top"), Environment: lit("env"), Defaults: lit("def")}, lit("own"), lit("top")},
		{Contexts{Environment: lit("env"), Defaults: lit("def")}, lit("own"), lit("own")},
		{Contexts{Environment: lit("env"), Defaults: lit("def")}, Field{}, lit("env")},
		{Contexts{Defaults: lit("def")}, Field{}, lit("def")},
		{Contexts{Environment: computed, Defaults: lit("def")}, Field{}, computed},
		{Contexts{Override: computed}, lit("own"), computed},
		{Contexts{Environment: computed}, lit("own"), lit("own")},
	} {
		if got := c.ctx.Of(c.own); got != c.want {
			t.Errorf("%+v.Of(%+v) = %+v, want %+v", c.ctx, c.own, got, c.want)
		}
	}
}

// Two releases are one to Helmfile when name, namespace and kube context
// agree, the name and namespace trimmed and the context as written, an
// unset field as empty; a computed field makes a pair that agrees
// elsewhere one that may be, and the first sure pair is refused at its
// later release. Planted breaks: sameRelease ignoring the context; Twice
// returning the earlier release; text not trimming; text trimming a
// context.
func TestTwiceFindsTheReleasesHelmfileTakesForOne(t *testing.T) {
	web := Release{Name: lit("web")}
	for _, c := range []struct {
		name  string
		rs    []Release
		at    int
		maybe bool
	}{
		{"one", []Release{web}, -1, false},
		{"two", []Release{web, {Name: lit(" web ")}}, 1, true},
		{"third", []Release{web, {Name: lit("db")}, web}, 2, true},
		{"namespaces", []Release{web, {Name: lit("web"), Namespace: lit("ns")}}, -1, false},
		{"contexts", []Release{web, {Name: lit("web"), Context: lit("a")}}, -1, false},
		{"same context", []Release{{Name: lit("web"), Context: lit("a")}, {Name: lit("web"), Context: lit("a")}}, 1, true},
		{"context as written", []Release{{Name: lit("web"), Context: lit("a")}, {Name: lit("web"), Context: lit(" a")}}, -1, false},
		{"computed name", []Release{web, {Name: computed}}, -1, true},
		{"computed namespace", []Release{web, {Name: lit("web"), Namespace: computed}}, -1, true},
		{"computed elsewhere", []Release{web, {Name: lit("db"), Namespace: computed}}, -1, false},
		{"empty set", []Release{web, {Name: lit("web"), Namespace: lit("  ")}}, 1, true},
	} {
		at, maybe := Twice(c.rs)
		if at != c.at || maybe != c.maybe {
			t.Errorf("%s: Twice = %d, %v, want %d, %v", c.name, at, maybe, c.at, c.maybe)
		}
	}
}
