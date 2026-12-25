package helmfile

import (
	"strings"
	"testing"
)

// A spec is refused for what it cannot read, each naming the reason; one
// that builds is written back with its context sorted. Planted breaks:
// pick passing two of release, repository and environment; parseSpec
// passing a field the thing has not.
func TestASpecIsRefusedForWhatItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"field":"version"}`:                                        "give one of release, repository and environment",
		`{"release":"a","repository":"b","field":"url"}`:             "the entry gives 2",
		`{"release":"a"}`:                                            "field is required",
		`{"release":"a","field":"url"}`:                              `field is "url", which a release has not`,
		`{"repository":"a","field":"version"}`:                       "which a repository has not",
		`{"environment":"a","field":"chart"}`:                        "which a environment has not",
		`{"release":"","field":"chart"}`:                             "names no release",
		`{"release":" a","field":"chart"}`:                           "trims a name",
		`{"release":"a","field":"chart","context":[""]}`:             "context holds",
		`{"release":"a","field":"chart","versio":"1"}`:               "versio",
		`{"environment":"default","field":"values","context":["x"]}`: "",
	} {
		got := ext.Refusal(t, spec)
		if want == "" {
			if got != "" {
				t.Errorf("%s: refused: %s", spec, got)
			}
			continue
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s: refusal %q, want one naming %q", spec, got, want)
		}
	}
	b := ext.Build(t, `{"release":"web","field":"values","context":["b.yaml","a.yaml"]}`)
	if b.Error != nil || string(b.Spec) != `{"context":["a.yaml","b.yaml"],"field":"values","release":"web"}` {
		t.Fatalf("built %s, %v", b.Spec, b.Error)
	}
}

// A context file the request does not hold is refused, and an entry whose
// every file is context says it reads none. Planted break: read passing
// a context name the request lacks.
func TestContextNamesFilesOfTheEntry(t *testing.T) {
	expectCells(t, `{"release":"a","field":"chart","context":["base.yaml"]}`, "error: context names \"base.yaml\"",
		file("helmfile.yaml", "releases:\n- name: a\n  chart: r/a\n"))
	expectCells(t, `{"release":"a","field":"chart","context":["helmfile.yaml"]}`, "no value: every file of the entry is context",
		file("helmfile.yaml", "releases:\n- name: a\n  chart: r/a\n"))
}

// Helmfile's checks of a file's top keys, before it parses it: a file of
// no top key, bases or environments after releases, and environments and
// releases in one part are refused, a separator between them read as
// Helmfile reads one. Planted breaks: checkPolicy skipping the order;
// checkEnvironmentsWithReleases taking a key twice.
func TestHelmfilesChecksOfTheTopKeys(t *testing.T) {
	spec := `{"release":"a","field":"chart"}`
	rel := "releases:\n- name: a\n  chart: r/a\n"
	for text, want := range map[string]string{
		"# nothing\n":                                             "error: helmfile.yaml: the file has no top key",
		rel + "bases: []\n":                                       "error: helmfile.yaml: the top key bases comes after releases",
		"environments: {}\n" + rel:                                "error: helmfile.yaml: environments and releases are in one part",
		"environments: {}\n--- \n" + rel:                          "helmfile.yaml:5=r/a",
		"environments: {}\n---\n" + rel:                           "helmfile.yaml:5=r/a",
		"bases: []\n" + rel:                                       "helmfile.yaml:4=r/a",
		"environments: {}\n---\nenvironments: {}\n" + rel:         "helmfile.yaml:6=r/a",
		"environments: {}\n" + rel + "---\n":                      "error: helmfile.yaml: environments and releases are in one part",
		"releases: []\n---\nreleases:\n- name: a\n  chart: r/a\n": "helmfile.yaml:5=r/a",
	} {
		expectCells(t, spec, want, file("helmfile.yaml", text))
	}
}

// A document is held to Helmfile's types: a key no type declares and a
// value its type cannot take are refused, at their line, at any depth;
// a value of any shape where Helmfile takes any is read. Planted breaks:
// checkScalar passing any scalar into a bool; checkStruct skipping the
// key's value.
func TestADocumentIsHeldToHelmfilesTypes(t *testing.T) {
	spec := `{"release":"a","field":"chart"}`
	head := "releases:\n- name: a\n  chart: r/a\n"
	for text, want := range map[string]string{
		head + "  wait: maybe\n":                                 `error: helmfile.yaml:4: releases[0].wait is the string "maybe", where Helmfile takes a bool`,
		head + "  wait: yes\n  timeout: 30\n":                    "helmfile.yaml:3=r/a",
		head + "  timeout: x\n":                                  "error: where Helmfile takes a int",
		head + "  hooks:\n  - events: [x]\n    showLogs: true\n": `error: has the key "showLogs"`,
		head + "  values: [1, {a: [b]}, x.yaml]\n":               "helmfile.yaml:3=r/a",
		head + "  chart2: x\n":                                   `error: releases[0] has the key "chart2"`,
		"helmDefaults:\n  args: x\n" + head:                      "error: helmDefaults.args is the string \"x\", where Helmfile takes a list",
		"helmfiles:\n- path: x\n  bogus: 1\n" + head:             `error: has the key "bogus"`,
		"helmfiles:\n- x.yaml\n" + head:                          "helmfile.yaml:5=r/a",
		"- a\n":                                                  "error: helmfile.yaml",
		"filepath: x\n" + head:                                   "helmfile.yaml:4=r/a",
		"llm:\n  timeout: 30s\n" + head:                          "helmfile.yaml:5=r/a",
		"defaultInherit: [a, {b: c}]\n" + head:                   "error: helmfile.yaml:1: defaultInherit[1] is a mapping, where Helmfile takes a scalar",
		"defaultInherit: 2\n" + head:                             "error: helmfile.yaml",
		head + "  inherit: {template: [x]}\n":                    "error: helmfile.yaml:4: releases[0].inherit.template is a list, where Helmfile takes a scalar",
		head + "  inherit: [{template: t, other: 1}]\n":          `error: helmfile.yaml:4: releases[0].inherit[0] has the key "other"`,
		head + "  wait: 1\n":                                     "error: helmfile.yaml:4: releases[0].wait is the number 1, where Helmfile takes a bool",
		head + "  timeout: true\n":                               "error: helmfile.yaml:4: releases[0].timeout is the boolean true, where Helmfile takes a int",
		"helmDefaults: [1]\n" + head:                             "error: helmfile.yaml:1: helmDefaults is a list, where Helmfile takes",
		"helmDefaults:\n  timeout: {a: 1}\n" + head:              "error: helmfile.yaml:2: helmDefaults.timeout is a mapping, where Helmfile takes a scalar",
		"helmDefaults:\n  args: ~\n" + head:                      "helmfile.yaml:5=r/a",
		"llm:\n  timeout: soon\n" + head:                         "error: where Helmfile takes a duration",
	} {
		expectCells(t, spec, want, file("helmfile.yaml", text))
	}
}
