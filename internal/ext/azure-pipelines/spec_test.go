package azurepipelines

import (
	"strings"
	"testing"
)

// The plugin describes itself under its name and release, with its
// fields, in protocol 3, and declares the templates as a search from the
// top of the repository. Planted break: searches putting a pattern among
// the names.
func TestThePluginDescribesItselfAndItsSearches(t *testing.T) {
	d := ext.Describe(t)
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name)
	}
	if d.Name != Name || d.Version != Version || strings.Join(names, " ") != "stage job step variable key container repository templates" {
		t.Fatalf("describe: %+v", d)
	}
	b := ext.Build(t, `{"job": "j", "key": "pool", "templates": ["ci/steps.yml", "ci/*.yml"]}`)
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
	s := b.Description.Searches
	if len(s) != 1 || *s[0].Dir != "." || strings.Join(s[0].Names, " ") != "ci/steps.yml" || strings.Join(s[0].Patterns, " ") != "ci/*.yml" {
		t.Fatalf("searches: %+v", s)
	}
	if b := ext.Build(t, `{"job": "j", "key": "pool"}`); b.Description.Searches != nil {
		t.Fatalf("an entry without templates searches: %+v", b.Description.Searches)
	}
}

// A spec that does not say one thing to read is refused, naming why.
// Planted breaks: checkSelectors passing variable with key; checkNames
// passing an empty job; checkTemplates passing a * before the last name.
func TestASpecThatSaysNoOneThingIsRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{"job": "j"}`: "variable or key is required",
		`{"job": "j", "variable": "V", "key": "pool"}`:                                  "variable and key are both set",
		`{"job": "j", "step": "s", "variable": "V"}`:                                    "variable reads the value a job's variables give it, and takes no step",
		`{"stage": "s", "key": "pool"}`:                                                 "stage takes job",
		`{"container": "c", "repository": "r", "key": "image"}`:                         "container and repository are both set",
		`{"container": "c", "job": "j", "key": "image"}`:                                "container and repository read a resource by its alias with key",
		`{"job": "", "key": "pool"}`:                                                    `job is ""; name one`,
		`{"job": "a\u0001", "key": "pool"}`:                                             "holds a control character",
		`{"variable": "a-b"}`:                                                           `variable "a-b" holds a character other than a letter`,
		`{"key": "pool", "templates": ["ci/*/x.yml"]}`:                                  "holds a * before its last name",
		`{"key": "pool", "templates": ["../x.yml"]}`:                                    "is not names joined by / inside the repository",
		`{"key": "pool", "templates": ["ci/x?.yml"]}`:                                   `holds "?"`,
		`{"key": "pool", "templates": ["a.yml", "a.yml"]}`:                              `templates names "a.yml" twice`,
		`{"key": "pool["}`:                                                              "key",
		`{"key": "pool", "templates": [` + strings.Repeat(`"a.yml",`, 64) + `"b.yml"]}`: "templates names 65 files, more than 64",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: refused with %q, want %q", spec, got, want)
		}
	}
}

// A spec is written out with its key one way. Planted break: written
// leaving the key as the entry wrote it.
func TestASpecIsWrittenOutOneWay(t *testing.T) {
	b := ext.Build(t, `{"job": "j", "step": "s", "key": "inputs['versionSpec']"}`)
	if string(b.Spec) != `{"job":"j","step":"s","key":"inputs.versionSpec"}` {
		t.Fatalf("written: %s", b.Spec)
	}
}

// A file that holds no pipeline value says what it looked for. Planted
// break: nothing naming the spec.
func TestNoValueSaysWhatItLookedFor(t *testing.T) {
	same(t, read(t, `{"step": "s", "key": "inputs.none"}`, "steps:\n- task: A@1\n  name: s\n"),
		`no value: nothing in azure-pipelines.yml matches step "s", key inputs.none`)
}
