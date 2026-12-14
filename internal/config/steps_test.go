package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/rule"
)

// stepConfig is a rule whose extractor reads a string of b.yaml with the
// fake plugin, as the last embedded step, its mode and word in STEP.
const stepConfig = `
checks:
  - id: step
    reason: r
    scope: repo
    extract:
      inner: {yaml: {file: b.yaml, path: PATH, embedded: [STEP]}}
    allow_empty: [inner]
    assert: size(inner) >= 0
`

// stepRun loads a repository with the fake vendored, the step and the
// path in stepConfig and b.yaml, and returns the values of inner and the
// rule's result, or the load's error.
func stepRun(t *testing.T, path, step, values string, vendored bool) ([]check.Value, check.Result, error) {
	t.Helper()
	text := strings.NewReplacer("PATH", path, "STEP", step).Replace(stepConfig)
	root := pluginRepo(t, text, map[string]string{"b.yaml": values}, vendored)
	cfg, err := Load(t.Context(), root, filepath.Join(root, DefaultFile))
	if err != nil {
		return nil, check.Result{}, err
	}
	c := cfg.Checks[0]
	x := c.Kind.(*check.Rule).Extractors[0].Extractor
	vs, xerr := x.Extract(t.Context(), root)
	res := rule.Run(t.Context(), root, c)
	if xerr != nil {
		res.Message = xerr.Error()
	}
	return vs, res, nil
}

// A step whose format is a plugin's kind is decoded as an entry of that
// kind, built with its other entries, and its strings reach the plugin as
// files under the outer file and the key, every value at the string's line.
// Planted breaks: entry not reading the steps of a built in kind's entry;
// addTo not setting the step's reader.
func TestAStepOfAPluginsFormatReadsThroughThePlugin(t *testing.T) {
	vs, res, err := stepRun(t, "a.b", `{format: fake, word: "port:", mode: files}`, "x: 1\na:\n  b: |\n    port: 1\n", true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != check.VerdictTrue || len(vs) != 1 || vs[0].Text != "b.yaml/a/b=port: 1\n" || vs[0].At != (check.Location{File: "b.yaml", Line: 3}) {
		t.Fatalf("got %+v, %+v", vs, res)
	}
}

// outerConfig is a rule whose extractor of kind KIND reads PATH of FILE and
// sends the string to the fake plugin as its last embedded step.
const outerConfig = `
checks:
  - id: step
    reason: r
    scope: repo
    extract:
      inner: {KIND: {file: FILE, path: "PATH", embedded: [{format: fake, word: "port:", mode: files}]}}
    allow_empty: [inner]
    assert: size(inner) >= 0
`

// A step of a plugin's format reads through the plugin from a json, jsonc
// and toml outer file too, and each value is at the line where its string
// starts: after comments in jsonc, at a multi line basic string's opening
// quotes in toml, and under a toml key that is quoted. Planted breaks:
// json, jsonc and toml each built with no Steps, which left the step's
// reader out and refused it at load.
func TestAStepReadsThroughEveryOuterKind(t *testing.T) {
	for _, c := range []struct {
		kind, file, path, text string
		want                   string
		line                   int
	}{
		{"json", "v.json", "a.b", "{\n  \"x\": 1,\n  \"a\": {\n    \"b\": \"port: 1\"\n  }\n}\n", "v.json/a/b=port: 1", 4},
		{"jsonc", "v.jsonc", "a.b", "// c\n{\n  /* d */\n  \"a\": {\n    \"b\": \"port: 1\" // e\n  }\n}\n", "v.jsonc/a/b=port: 1", 5},
		{"toml", "v.toml", "a.b", "x = 1\n\n[a]\nb = \"\"\"\nport: 1\n\"\"\"\n", "v.toml/a/b=port: 1\n", 4},
		{"toml", "v.toml", "c['a/b']", "x = 1\n[a]\nb = 2\n\n\n\n\n[c]\n\"a/b\" = \"port: 2\"\n", "v.toml/c/a%2Fb=port: 2", 9},
	} {
		text := strings.NewReplacer("KIND", c.kind, "FILE", c.file, "PATH", c.path).Replace(outerConfig)
		root := pluginRepo(t, text, map[string]string{c.file: c.text}, true)
		cfg, err := Load(t.Context(), root, filepath.Join(root, DefaultFile))
		if err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		vs, err := cfg.Checks[0].Kind.(*check.Rule).Extractors[0].Extractor.Extract(t.Context(), root)
		if err != nil || len(vs) != 1 || vs[0].Text != c.want || vs[0].At != (check.Location{File: c.file, Line: c.line}) {
			t.Errorf("%s %s: got %+v, %v", c.kind, c.path, vs, err)
		}
	}
}

// A step that names a plugin's format is refused at load: in a step before
// the last, whether or not the plugin is pinned, and when no plugin of
// that name is pinned, naming the command that installs it; a key in
// another case is refused as in an entry of the plugin's kind, and a key
// the kind does not take as the plugin's decode refuses it. A plugin's
// refusal of the step names its place. A format no pinned plugin reads one
// edit from yaml, json or toml, such as yml or errata's own jsonl, is
// refused in one message naming the format it is likely a typo of and the
// command that installs the plugin, in any step. Planted breaks: stepSpec
// without its not-last case; without its pin check; pluginJSON skipped for
// a step; readSteps not naming the step's place; stepSpec without its near
// case; the near case before the not-last case lost; oneEdit taking any
// two strings of one length, or a shorter that starts the longer by more
// than a byte.
func TestAStepOfAPluginsFormatIsRefusedAtLoad(t *testing.T) {
	for _, c := range []struct {
		step     string
		vendored bool
		want     string
	}{
		{`{format: fake, word: w}, {format: yaml, path: a}`, true, "extract.inner.yaml.embedded[0]: format fake is a plugin's kind, which only the last step may name"},
		{`{format: hcl, path: a}, {format: yaml, path: a}`, true, "extract.inner.yaml.embedded[0]: format hcl is a plugin's kind, which only the last step may name"},
		{`{format: hcl, path: 'storage[*].path'}`, true, "extract.inner.yaml.embedded[0]: format hcl is not yaml, json or toml, and errata-ext-hcl is not installed; install it with errata plugin install hcl"},
		{`{format: fake, Word: w}`, true, `key "Word" must be spelled "word"`},
		{`{format: fake, word: w, nope: 1}`, true, "extract.inner.yaml.embedded[0]: fake.nope: the kind takes no such key"},
		{`{format: fake, word: w, file: a.txt}`, true, "extract.inner.yaml.embedded[0]: fake: an embedded step sends the strings as the plugin's files"},
		{`{format: yml, path: a}`, false, "extract.inner.yaml.embedded[0]: format yml is not yaml, json or toml, and errata-ext-yml is not installed; install it with errata plugin install yml, or write yaml if that is the format meant"},
		{`{format: jsonl, path: a}`, false, "extract.inner.yaml.embedded[0]: format jsonl is not yaml, json or toml, and errata-ext-jsonl is not installed; install it with errata plugin install jsonl, or write json if that is the format meant"},
		{`{format: yml, path: a}, {format: yaml, path: a}`, false, "extract.inner.yaml.embedded[0]: format yml is not yaml, json or toml, and errata-ext-yml is not installed; install it with errata plugin install yml, or write yaml if that is the format meant"},
		{`{format: jsn, path: a}`, false, "or write json if that is the format meant"},
		{`{format: tomll, path: a}`, false, "or write toml if that is the format meant"},
		{`{format: yamk, path: a}`, false, "or write yaml if that is the format meant"},
		{`{format: ym, path: a}`, false, "errata-ext-ym is not installed"},
		{`{format: jsonxx, path: a}`, false, "errata-ext-jsonxx is not installed"},
		{`{format: yzzl, path: a}`, false, "errata-ext-yzzl is not installed"},
	} {
		_, _, err := stepRun(t, "a", c.step, "a: x\n", c.vendored)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %s", c.step, err, c.want)
		}
	}
}

// A step whose plugin is pinned and not installed loads, and its rule is
// unknown, naming the plugin and how to install it, never true on no
// value. Planted break: readSteps refusing a step whose plugin cannot run.
func TestAStepWhosePluginIsNotInstalledIsUnknown(t *testing.T) {
	_, res, err := stepRun(t, "a", `{format: fake, word: w}`, "a: x\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "plugin errata-ext-fake 0.1.0 is not installed") {
		t.Fatalf("got %+v", res)
	}
}

// A plugin that fails on the strings makes the rule unknown with its
// message, and one that says no_value finds no value, which allow_empty
// decides. Planted break: fromPlugin returning no value on an error.
func TestAStepsPluginThatFailsMakesTheRuleUnknown(t *testing.T) {
	_, res, err := stepRun(t, "a", `{format: fake, word: w, mode: error}`, "a: x\n", true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `b.yaml: path "a" then fake: plugin errata-ext-fake 0.1.0 could not read its files`) {
		t.Fatalf("got %+v", res)
	}
}

// errata list prints a step of a plugin's format with every key the config
// gave it. Planted break: embedded leaving the fields out.
func TestAStepOfAPluginsFormatIsListedAsWritten(t *testing.T) {
	text := strings.NewReplacer("PATH", "a", "STEP", `{format: fake, word: w, mode: files}`).Replace(stepConfig)
	root := pluginRepo(t, text, map[string]string{"b.yaml": "a: x\n"}, true)
	cfg, err := Load(t.Context(), root, filepath.Join(root, DefaultFile))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cfg.Checks[0].Kind.(*check.Rule).Extractors[0].Spec)
	if err != nil || !strings.Contains(string(raw), `"embedded":[{"format":"fake","mode":"files","word":"w"}]`) {
		t.Fatalf("got %s, %v", raw, err)
	}
}
