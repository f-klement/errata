package rego

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// allowedRepos is the gatekeeper-library's k8sallowedrepos template, its
// Rego v0 as the library publishes it, with a lib beside it that holds a
// constant, and a Constraint after it.
const allowedRepos = `apiVersion: templates.gatekeeper.sh/v1
kind: ConstraintTemplate
metadata:
  name: k8sallowedrepos
spec:
  crd:
    spec:
      names:
        kind: K8sAllowedRepos
      validation:
        openAPIV3Schema:
          type: object
          properties:
            repos:
              type: array
              items:
                type: string
  targets:
    - target: admission.k8s.gatekeeper.sh
      rego: |
        package k8sallowedrepos

        import data.lib.exempt

        violation[{"msg": msg}] {
          container := input.review.object.spec.containers[_]
          not strings.any_prefix_match(container.image, input.parameters.repos)
          msg := sprintf("container <%v> has an invalid image repo <%v>", [container.name, container.image])
        }
      libs:
        - |
          package lib.exempt

          namespaces := {"kube-system",
            "gatekeeper-system"}
---
apiVersion: constraints.gatekeeper.sh/v1beta1
kind: K8sAllowedRepos
metadata:
  name: repo-is-ghcr
spec:
  parameters:
    repos: ["ghcr.io/"]
`

// gatekeeperFile is the file gatekeeper/allowedrepos.yaml holding text.
func gatekeeperFile(text string) wire.File {
	return accepttest.File("gatekeeper/allowedrepos.yaml", text)
}

// A ConstraintTemplate's rego and libs are read at the lines of the YAML
// file their block scalars are written on: the violation rule, which
// reads input, at its line, not literal; the package of the module that
// defines it; the lib's constant set, each element at its line; and the
// template's kind. The Constraint after it is passed over. Planted break:
// source.lineOf counting from the line after the |, which put every value
// a line low.
func TestATemplatesRegoIsReadAtItsLines(t *testing.T) {
	f := gatekeeperFile(allowedRepos)
	tpl := func(spec map[string]any) map[string]any { spec["template"] = "k8sallowedrepos"; return spec }
	same(t, extractSpec(t, tpl(ruleSpec("violation")), f), `gatekeeper/allowedrepos.yaml:25={"msg": msg} (not literal) key violation`)
	same(t, extractSpec(t, tpl(map[string]any{"rule": "violation", "key": "package"}), f), "gatekeeper/allowedrepos.yaml:21=k8sallowedrepos key package")
	same(t, extractSpec(t, tpl(map[string]any{"key": "imports"}), f), "gatekeeper/allowedrepos.yaml:23=data.lib.exempt key import")
	same(t, extractSpec(t, tpl(ruleSpec("namespaces")), f),
		"gatekeeper/allowedrepos.yaml:34=kube-system key namespaces",
		"gatekeeper/allowedrepos.yaml:35=gatekeeper-system key namespaces")
	same(t, extractSpec(t, map[string]any{"key": "kind"}, f), "gatekeeper/allowedrepos.yaml:9=K8sAllowedRepos key kind")
}

// template reads the one ConstraintTemplate of that name and passes over
// the others of the files; without template every template is read. A
// lone CR ends a line in the YAML as in errata. Planted break: yamlFile
// ignoring template, which read the other template's set.
func TestTemplateChoosesOneTemplate(t *testing.T) {
	other := "apiVersion: templates.gatekeeper.sh/v1beta1\r" +
		"kind: ConstraintTemplate\r" +
		"metadata: {name: k8sotherrepos}\r" +
		"spec:\r  targets:\r  - rego: |\r      package other\r      namespaces := {\"default\"}\r"
	f := gatekeeperFile(allowedRepos + "---\n" + other)
	same(t, extractSpec(t, map[string]any{"rule": "namespaces", "template": "k8sotherrepos"}, f), "gatekeeper/allowedrepos.yaml:52=default key namespaces")
	same(t, extractSpec(t, ruleSpec("namespaces"), f),
		"gatekeeper/allowedrepos.yaml:34=kube-system key namespaces",
		"gatekeeper/allowedrepos.yaml:35=gatekeeper-system key namespaces",
		"gatekeeper/allowedrepos.yaml:52=default key namespaces")
	same(t, extractSpec(t, map[string]any{"rule": "namespaces", "template": "k8snone"}, f),
		`no value: no rule namespaces in gatekeeper/allowedrepos.yaml in the ConstraintTemplate "k8snone"`)
	same(t, extractSpec(t, map[string]any{"key": "kind", "template": "k8sotherrepos"}, f),
		`no value: no ConstraintTemplate in gatekeeper/allowedrepos.yaml in the ConstraintTemplate "k8sotherrepos" names its kind`)
}

// Rego in a string that is no literal block, whose lines the string
// folds or escapes, is placed at the line the string starts on. Gatekeeper
// parses a template's Rego as v0, and syntax: v1 reads it as v1. Planted
// break: source taking every style as literal, which put limit on line 9.
func TestRegoInAQuotedStringIsAtItsStart(t *testing.T) {
	text := "apiVersion: templates.gatekeeper.sh/v1\nkind: ConstraintTemplate\nmetadata:\n  name: t\nspec:\n  targets:\n  - rego: \"package t\\n\\nlimit = 3 { true }\\n\"\n"
	same(t, extractSpec(t, ruleSpec("limit"), gatekeeperFile(text)), "gatekeeper/allowedrepos.yaml:7=3 key limit")
	same(t, extractSpec(t, map[string]any{"rule": "limit", "syntax": "v1"}, gatekeeperFile(text)),
		"error: gatekeeper/allowedrepos.yaml:7: spec.targets[0].rego: `if` keyword is required before rule body")
}

// What the plugin cannot read of a template makes the rule unknown,
// naming the file and line: Rego in a target's code, which Gatekeeper
// reads and the plugin does not; an alias; a key written twice; a rego
// that is no string or does not parse; a .rego file beside template; and
// YAML that does not parse. Planted break: target skipping noRegoCode,
// which read the template without its code's rules.
func TestWhatATemplateCannotReadIsRefused(t *testing.T) {
	head := "apiVersion: templates.gatekeeper.sh/v1\nkind: ConstraintTemplate\nmetadata:\n  name: t\nspec:\n  targets:\n"
	for body, want := range map[string]string{
		"  - code:\n    - engine: Rego\n      source: {rego: \"package t\"}\n": "gatekeeper/allowedrepos.yaml:8: spec.targets[0].code holds the Rego engine",
		"  - rego: &r \"package t\"\n  - rego: *r\n":                           `gatekeeper/allowedrepos.yaml:8: an alias under "rego"`,
		"  - rego: \"package t\"\n    rego: \"package u\"\n":                   `gatekeeper/allowedrepos.yaml:8: the key "rego" is written twice`,
		"  - rego: [1]\n":                                "gatekeeper/allowedrepos.yaml:7: spec.targets[0].rego is no string",
		"  - libs: [\"package a\", 3]\n":                 "gatekeeper/allowedrepos.yaml:7: spec.targets[0].libs[1] is no string",
		"  - rego: |\n      package t\n      x := [\n":   "gatekeeper/allowedrepos.yaml:10: spec.targets[0].rego: unexpected eof token",
		"  - rego: \"package t\"\n  - {<<: {rego: x}}\n": "gatekeeper/allowedrepos.yaml:8: a merge key",
		"  - rego: \"package t\n  bad: [\n":              "gatekeeper/allowedrepos.yaml: ",
	} {
		r := extractSpec(t, ruleSpec("x"), gatekeeperFile(head+body))
		if r.Error == nil || !strings.HasPrefix(*r.Error, want) {
			t.Errorf("%q: got %q, want an error starting %q", body, shown(r), want)
		}
	}
	same(t, extractSpec(t, map[string]any{"rule": "x", "template": "t"}, rego("package p\n")),
		"error: p.rego: is a .rego file, and template reads the Rego of a ConstraintTemplate in YAML")
}

// A YAML file that holds no ConstraintTemplate gives nothing: a
// Constraint, a list, a template of another API group, and an empty file.
// What YAML reads apart from errata is refused before it is decoded: a
// file that is not UTF-8, a NEL, which YAML reads as a line end, and a
// file denser than max_bytes allows. Planted break: readTemplate taking
// any kind ConstraintTemplate, which read the one of another group.
func TestAYAMLFileWithoutATemplateGivesNothing(t *testing.T) {
	for _, text := range []string{
		allowedRepos[strings.Index(allowedRepos, "---\n")+4:],
		"- a\n- b\n",
		"apiVersion: example.com/v1\nkind: ConstraintTemplate\nspec:\n  targets:\n  - rego: \"package x\\nx := 1\"\n",
		"",
	} {
		same(t, extractSpec(t, ruleSpec("x"), gatekeeperFile(text)), "no value: no rule x in gatekeeper/allowedrepos.yaml")
	}
	for text, want := range map[string]string{
		"a: \xff\n":     "error: gatekeeper/allowedrepos.yaml: is not UTF-8, which YAML is",
		"a: b\u0085c\n": `error: gatekeeper/allowedrepos.yaml:1: holds "\u0085", which YAML reads as a line end and errata does not; write it as an escape in a quoted string`,
	} {
		same(t, extractSpec(t, ruleSpec("x"), gatekeeperFile(text)), want)
	}
	r := ext.Within(70).Extract(t, `{"rule": "x"}`, gatekeeperFile("a: [1, 2, 3]\n"))
	if r.Error == nil || !strings.Contains(*r.Error, "may hold 14 nodes, past the limit of 10") {
		t.Fatalf("a dense file: %q", shown(r))
	}
}

// A template whose Rego OPA's compiler refuses, here a call with an
// argument too many, is refused at the line of
// the YAML file the error is on, naming the string, and a template's
// libs compile with its rego: a lib the rego imports may define what the
// rego reads. Planted breaks: compileError matching the module by its
// file and not its name, which named the files and no line; and placing
// the error at the compiler's row, which named line 2.
func TestATemplateOPARefusesIsRefusedAtItsLine(t *testing.T) {
	typed := strings.Replace(allowedRepos, "          msg := sprintf(", "          msg := sprintf(1, ", 1)
	same(t, extractSpec(t, ruleSpec("violation"), gatekeeperFile(typed)),
		"error: gatekeeper/allowedrepos.yaml:28: spec.targets[0].rego: sprintf: too many arguments")
	reads := strings.Replace(allowedRepos, "          not strings.any_prefix_match", "          not exempt.namespaces[input.review.object.metadata.namespace]\n          not strings.any_prefix_match", 1)
	same(t, extractSpec(t, ruleSpec("namespaces"), gatekeeperFile(reads)),
		"gatekeeper/allowedrepos.yaml:35=kube-system key namespaces", "gatekeeper/allowedrepos.yaml:36=gatekeeper-system key namespaces")
}
