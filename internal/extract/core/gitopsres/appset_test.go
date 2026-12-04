package gitopsres

import (
	"strings"
	"testing"
)

// appSet is an ApplicationSet with a list generator and the generators
// given, whose template's targetRevision is rev and whose destination's
// namespace is ns.
func appSet(goTemplate, generators, rev, ns string) string {
	return `apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata: {name: guestbook}
spec:
  goTemplate: ` + goTemplate + `
  generators:
  - list:
      elements:
      - cluster: dev
        version: 1.0.0
      - cluster: prod
        version: 1.1.0
      # the elements end
` + generators + `  template:
    metadata: {name: 'guestbook'}
    spec:
      source:
        repoURL: https://charts.example.com
        chart: guestbook
        targetRevision: '` + rev + `'
      destination:
        namespace: '` + ns + `'
`
}

// A placeholder that is a template's value whole is filled from each
// list element, at the element's line, in fasttemplate's syntax and in
// goTemplate's; a value that holds more than a placeholder is the value,
// not literal. Planted breaks: the elements not read, the placeholder
// filled when it is part of the value, goTemplate's syntax read in
// fasttemplate's mode.
func TestAppSetFillsFromListElements(t *testing.T) {
	for _, c := range []struct{ goTemplate, rev, ns, want, wantNS string }{
		{"false", "{{version}}", "{{cluster}}", "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version", "dev@9 spec.generators[0].list.elements[0].cluster, prod@11 spec.generators[0].list.elements[1].cluster"},
		{"false", "{{ version }}", "{{cluster}}-ns", "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version", "{{cluster}}-ns!@22 spec.template.spec.destination.namespace"},
		{"true", "{{ .version }}", "{{.cluster}}", "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version", "dev@9 spec.generators[0].list.elements[0].cluster, prod@11 spec.generators[0].list.elements[1].cluster"},
		{"true", "{{- .version -}}", "{{version}}", "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version", "{{version}}!@22 spec.template.spec.destination.namespace"},
		{"false", "{{ .version }}", "web", "{{ .version }}!@20 spec.template.spec.source.targetRevision", "web@22 spec.template.spec.destination.namespace"},
		{"true", "{{ .Values.x }}", "{{ index . \"cluster\" }}", "{{ .Values.x }}!@20 spec.template.spec.source.targetRevision", "{{ index . \"cluster\" }}!@22 spec.template.spec.destination.namespace"},
		{"~", "1.2.3", "{{.cluster}}", "1.2.3@20 spec.template.spec.source.targetRevision", "{{.cluster}}!@22 spec.template.spec.destination.namespace"},
	} {
		src := appSet(c.goTemplate, "", c.rev, c.ns)
		if got := readAll(t, src, Version); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.goTemplate, c.rev, got, c.want)
		}
		if got := readAll(t, src, Namespace); got != c.wantNS {
			t.Errorf("%s %s: got %q, want %q", c.goTemplate, c.ns, got, c.wantNS)
		}
	}
}

// A placeholder some element does not fill, or another generator fills
// too, is kept as the value, not literal, beside the elements that fill
// it: a git generator, a list from elementsYaml, a list with a selector,
// a matrix. A git generator's repoURL is a source and its revision a
// revision. Planted breaks: the git generator not taken for another, an
// element without the key passed over, elementsYaml read as a list, the
// selector passed over.
func TestAppSetKeepsWhatOtherGeneratorsFill(t *testing.T) {
	both := "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version, {{version}}!@ spec.template.spec.source.targetRevision"
	for _, c := range []struct{ name, generators, want string }{
		{"git", "  - git: {repoURL: https://git.example.com/a.git, revision: HEAD, directories: [{path: '*'}]}\n", both},
		{"elementsYaml", "  - list: {elements: [], elementsYaml: '{{ .x }}'}\n", both},
		{"selector", "  - list: {elements: [{version: 2.0.0}]}\n    selector: {matchLabels: {a: b}}\n", both},
		{"matrix", "  - matrix: {generators: []}\n", both},
		{"lacking", "  - list: {elements: [{cluster: x}, ~]}\n", both},
		{"another list", "  - list: {elements: [{version: 2.0.0}]}\n", "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version, 2.0.0@14 spec.generators[1].list.elements[0].version"},
		{"scalar", "  - x\n", both},
	} {
		got := readAll(t, appSet("false", c.generators, "{{version}}", "web"), Version)
		if c.want == both {
			// The line of the template's value moves with the generators.
			got = cutLine(got)
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	src := appSet("false", "  - git: {repoURL: https://git.example.com/a.git, revision: HEAD}\n", "{{version}}", "web")
	if got, want := readAll(t, src, Source), "https://charts.example.com@19 spec.template.spec.source.repoURL, https://git.example.com/a.git@14 spec.generators[1].git.repoURL"; got != want {
		t.Errorf("source: got %q, want %q", got, want)
	}
	if got, want := readAll(t, src, Revision), "1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version, {{version}}!@21 spec.template.spec.source.targetRevision, HEAD@14 spec.generators[1].git.revision"; got != want {
		t.Errorf("revision: got %q, want %q", got, want)
	}
}

// cutLine drops the line of the value that ends got, the template's.
func cutLine(got string) string {
	i := strings.LastIndex(got, "!@")
	j := strings.Index(got[i:], " ")
	if i < 0 || j < 0 {
		return got
	}
	return got[:i+2] + got[i+j:]
}

// An ApplicationSet with no generators, or none with elements, fills no
// placeholder, which stays the value, not literal. Planted break: the
// value dropped when no element fills it.
func TestAppSetWithNoElements(t *testing.T) {
	src := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  template: {spec: {source: {targetRevision: '{{v}}', chart: c}}}\n"
	if got, want := readAll(t, src, Revision), "{{v}}!@4 spec.template.spec.source.targetRevision"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	src = "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  generators: [{list: {elements: []}}]\n  template: {spec: {source: {targetRevision: '{{v}}', chart: c}}}\n"
	if got, want := readAll(t, src, Version), "{{v}}!@5 spec.template.spec.source.targetRevision"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// An ApplicationSet's charts are its template's, each version filled from
// the list elements. Planted break: the versions of an ApplicationSet's
// chart not filled.
func TestAppSetCharts(t *testing.T) {
	want := "guestbook@spec.template.spec.source.chart: 1.0.0@10 spec.generators[0].list.elements[0].version, 1.1.0@12 spec.generators[0].list.elements[1].version"
	if got := chartsOf(t, appSet("false", "", "{{version}}", "web")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	bad := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  template: {spec: {sources: x}}\n"
	if got := chartsOf(t, bad); got != "error: line 4: spec.template.spec.sources is not a list" {
		t.Errorf("bad: got %q", got)
	}
}

// A templatePatch, applied after the template (renderTemplatePatch), and
// a template a generator writes, which the template merges into
// (mergeGeneratorTemplate), may override any value of the template, so
// each is not literal, the ones the elements fill too. A git generator's
// own values are not the template's. Planted breaks: templatePatch not
// asked, a generator's template not asked, one in a matrix's generator
// not found.
func TestAppSetOverriddenTemplate(t *testing.T) {
	want := "1.0.0!@10 spec.generators[0].list.elements[0].version, 1.1.0!@12 spec.generators[0].list.elements[1].version"
	for _, c := range []struct{ name, src string }{
		{"templatePatch", appSet("false", "", "{{version}}", "web") + "  templatePatch: |\n    spec: {source: {targetRevision: release}}\n"},
		{"generator template", appSet("false", "  - list:\n      elements: []\n      template: {spec: {source: {targetRevision: release}}}\n", "{{version}}", "web")},
		{"matrix template", appSet("false", "  - matrix: {generators: [{list: {elements: [], template: {spec: {}}}}]}\n", "{{version}}", "web")},
	} {
		got := readAll(t, c.src, Version)
		if c.name == "matrix template" {
			got = cutLine(got)
			if want := want + ", {{version}}!@ spec.template.spec.source.targetRevision"; got != want {
				t.Errorf("%s: got %q, want %q", c.name, got, want)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", c.name, got, want)
		}
		if got := readAll(t, c.src, Namespace); got != "web!@22 spec.template.spec.destination.namespace" && got != "web!@25 spec.template.spec.destination.namespace" {
			t.Errorf("%s: a literal value of the template: %q", c.name, got)
		}
	}
	src := appSet("false", "  - git: {repoURL: https://git.example.com/a.git}\n", "{{version}}", "web") + "  templatePatch: x\n"
	if got := readAll(t, src, Source); got != "https://charts.example.com!@19 spec.template.spec.source.repoURL, https://git.example.com/a.git@14 spec.generators[1].git.repoURL" {
		t.Errorf("git: %q", got)
	}
	if got := readAll(t, appSet("false", "", "{{version}}", "web")+"  templatePatch: ~\n", Namespace); got != "web@22 spec.template.spec.destination.namespace" {
		t.Errorf("a null templatePatch: %q", got)
	}
}

// Without goTemplate, Argo CD's list generator fails on an element that is
// no mapping, a parameter that is no string, and a values that is no
// mapping of strings (ListGenerator.GenerateParams), so the field is
// refused; with goTemplate, a parameter that is no string is printed as
// Go prints it, 1.2 for a YAML 1.20, so the placeholder it fills stays
// not literal. Planted breaks: a number taken as an element's value, the
// parameters not checked without goTemplate, values not checked.
func TestAppSetElementsAsTheGeneratorTypesThem(t *testing.T) {
	gen := func(goTemplate, elements string) string {
		return "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  goTemplate: " + goTemplate +
			"\n  generators: [{list: {elements: " + elements + "}}]\n  template: {spec: {source: {chart: c, targetRevision: '{{.v}}'}}}\n"
	}
	for _, c := range []struct{ goTemplate, elements, want string }{
		{"false", "[{v: 1.20}]", "error: line 5: spec.generators[0].list.elements[0].v is not a string, which Argo CD's list generator refuses without goTemplate"},
		{"false", "[{v: '1.0.0', w: ~}]", "error: line 5: spec.generators[0].list.elements[0].w is not a string, which Argo CD's list generator refuses without goTemplate"},
		{"false", "[{v: [a]}]", "error: line 5: spec.generators[0].list.elements[0].v is not a string, which Argo CD's list generator refuses without goTemplate"},
		{"false", "[{values: {a: 1}}]", "error: line 5: spec.generators[0].list.elements[0].values.a is not a string, which Argo CD's list generator refuses without goTemplate"},
		{"false", "[{values: x}]", "error: line 5: spec.generators[0].list.elements[0].values is no mapping, which Argo CD's list generator refuses without goTemplate"},
		{"false", "[{values: {a: b}}]", "{{.v}}!@6 spec.template.spec.source.targetRevision"},
		{"false", "[x]", "error: line 5: spec.generators[0].list.elements[0] is no mapping, which Argo CD's list generator refuses"},
		{"true", "[[x]]", "error: line 5: spec.generators[0].list.elements[0] is no mapping, which Argo CD's list generator refuses"},
		{"true", "[{v: 1.20}, {v: '2.0.0'}, {v: true}, {v: ~}]", "2.0.0@5 spec.generators[0].list.elements[1].v, {{.v}}!@6 spec.template.spec.source.targetRevision"},
		{"true", "[{v: '2.0.0', w: 1}]", "2.0.0@5 spec.generators[0].list.elements[0].v"},
	} {
		if got := readAll(t, gen(c.goTemplate, c.elements), Revision); got != c.want {
			t.Errorf("%s %s:\ngot  %q\nwant %q", c.goTemplate, c.elements, got, c.want)
		}
	}
	if got := chartsOf(t, gen("false", "[{v: 1.20}]")); !strings.HasPrefix(got, "error: line 5: spec.generators[0].list.elements[0].v is not a string") {
		t.Errorf("charts: %q", got)
	}
}

// A git generator's values are not filled from a list generator beside
// it: Argo CD fills one generator from another only in a matrix. Planted
// break: the git generator's values expanded with the template's.
func TestAppSetGitIsNotFilledFromAList(t *testing.T) {
	src := appSet("false", "  - git: {repoURL: '{{repo}}'}\n", "{{version}}", "web")
	src = strings.Replace(src, "cluster: dev\n", "cluster: dev\n        repo: https://wrong.example.com/x.git\n", 1)
	if got := readAll(t, src, Source); strings.Contains(got, "wrong") || !strings.HasSuffix(got, "{{repo}}@15 spec.generators[1].git.repoURL") {
		t.Errorf("got %q", got)
	}
}

// destinationSet is an ApplicationSet whose goTemplate is goTemplate,
// whose generators are generators and whose template's destination has
// the server and the name given, each on a line of its own: the server
// at line 7 and the name at line 8.
func destinationSet(goTemplate, generators, server, name string) string {
	return "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  goTemplate: " + goTemplate +
		"\n  template:\n    spec:\n      destination: {server: '" + server + "',\n        name: '" + name + "'}\n" +
		"  generators:\n" + generators
}

// Each Application a list element renders has its destination checked as
// Argo CD v3.6.3 checks it (GetDestinationServer, util/argo/argo.go:1153):
// an element whose Application has a server and a name both set for
// certain is refused at the element's line. Set for certain is a value
// the element fills, not empty; the template's literal; a tag written
// back for a key the element lacks (fasttemplate) or <no value> printed
// for it (goTemplate); the template unrendered for a null or empty
// element; a number, a boolean or a null printed under goTemplate; text
// kept around a placeholder, a comment's too; a {{values.k}} the
// element's values fill; an element's string that holds {{, which is not
// rendered again; and several placeholders one of which is set. An
// element whose server is empty is read; so are several placeholders the
// element fills with empty strings, a text/template action, which may
// come out empty, the elements of a matrix, which errata does not render,
// a null server, and a value or an element the file only computes.
// Planted breaks: the elements not checked, the template's literal taken
// for no name, an element's empty server taken for one, a missing key
// taken for empty, a null or empty element rendered, a value that is no
// string taken for empty, text around a tag not read, a value errata
// cannot say taken for one, a null taken for its text, goTemplate's
// syntax not read, an element's textAround asked in fasttemplate's
// syntax under goTemplate, the template's empty literal taken for set,
// values.k not looked up in values, an element's {{ taken for unset,
// only the first of several placeholders asked, a Flux variable taken
// for set, a marked value, element or template scalar taken for set.
func TestAppSetDestinationAsEachElementRendersIt(t *testing.T) {
	both := " fills spec.template.spec.destination.server and spec.template.spec.destination.name both, and Argo CD refuses a destination that names both a server and a name"
	first := "error: line 10: spec.generators[0].list.elements[0]" + both
	for _, c := range []struct{ name, goTemplate, generators, server, dname, want string }{
		{"both filled", "false", "  - list: {elements: [{s: https://x, n: cl}]}\n", "{{s}}", "{{n}}", first},
		{"second element", "false", "  - list:\n      elements:\n      - {s: ''}\n      - {s: https://y, n: cl}\n", "{{s}}", "{{n}}",
			"error: line 13: spec.generators[0].list.elements[1]" + both},
		{"goTemplate", "true", "  - list: {elements: [{s: https://x, n: cl}]}\n", "{{ .s }}", "{{ .n }}", first},
		{"beside the template's name", "false", "  - list: {elements: [{s: https://x}]}\n", "{{s}}", "cl", first},
		{"a key the element lacks", "false", "  - list: {elements: [{s: https://x}]}\n", "{{s}}", "{{n}}", first},
		{"a key the element lacks under goTemplate", "true", "  - list: {elements: [{s: https://x}]}\n", "{{ .s }}", "{{ .n }}", first},
		{"a null element", "false", "  - list: {elements: [~]}\n", "{{s}}", "cl", first},
		{"an empty element", "true", "  - list: {elements: [{}]}\n", "{{ .s | lower }}", "cl", first},
		{"a number under goTemplate", "true", "  - list: {elements: [{s: 1, n: cl}]}\n", "{{ .s }}", "{{ .n }}", first},
		{"a null under goTemplate", "true", "  - list: {elements: [{s: ~, n: cl}]}\n", "{{ .s }}", "{{ .n }}", first},
		{"an empty null under goTemplate", "true", "  - list:\n      elements:\n      - s:\n        n: cl\n", "{{ .s }}", "{{ .n }}",
			"error: line 12: spec.generators[0].list.elements[0]" + both},
		{"text around a placeholder", "false", "  - list: {elements: [{s: x, n: cl}]}\n", "https://{{s}}", "{{n}}", first},
		{"an empty server", "false", "  - list: {elements: [{s: '', n: cl}]}\n", "{{s}}", "{{n}}",
			"@10 spec.generators[0].list.elements[0].s, cl@10 spec.generators[0].list.elements[0].n"},
		{"several placeholders", "false", "  - list: {elements: [{a: '', b: '', n: cl}]}\n", "{{a}}{{b}}", "{{n}}",
			"{{a}}{{b}}!@7 spec.template.spec.destination.server, cl@10 spec.generators[0].list.elements[0].n"},
		{"several placeholders, one set", "false", "  - list: {elements: [{a: '', b: y, n: cl}]}\n", "{{a}}{{b}}", "{{n}}", first},
		{"several placeholders, one the element lacks", "false", "  - list: {elements: [{a: '', n: cl}]}\n", "{{a}} {{b}}", "{{n}}", first},
		{"a key of values", "false", "  - list: {elements: [{values: {x: https://x}, n: cl}]}\n", "{{values.x}}", "{{n}}", first},
		{"an empty key of values", "false", "  - list: {elements: [{values: {x: ''}, n: cl}]}\n", "{{values.x}}", "{{n}}",
			"{{values.x}}!@7 spec.template.spec.destination.server, cl@10 spec.generators[0].list.elements[0].n"},
		{"values.x beside values", "false", "  - list: {elements: [{values: {x: https://x}, values.x: '', n: cl}]}\n", "{{values.x}}", "{{n}}",
			"{{values.x}}!@7 spec.template.spec.destination.server, cl@10 spec.generators[0].list.elements[0].n"},
		{"an element's {{", "false", "  - list: {elements: [{s: '{{x}}', n: cl}]}\n", "{{s}}", "{{n}}", first},
		{"a comment beside text", "true", "  - list: {elements: [{s: '', n: cl}]}\n", "x{{/* c */}}", "{{ .n }}", first},
		{"blanks outside a tag", "false", "  - list: {elements: [{s: '', n: cl}]}\n", " {{s}}", "{{n}}", first},
		{"an action beside text under goTemplate", "true", "  - list: {elements: [{s: '', n: cl}]}\n", "x{{ .s | lower }}", "{{ .n }}",
			"x{{ .s | lower }}!@7 spec.template.spec.destination.server, cl@10 spec.generators[0].list.elements[0].n"},
		{"the template's empty server", "false", "  - list: {elements: [{n: cl}]}\n", "", "{{n}}",
			"@7 spec.template.spec.destination.server, cl@10 spec.generators[0].list.elements[0].n"},
		{"a marked empty element", "false", "  - list: {elements: [!Ref {}]}\n", "{{s}}", "{{n}}",
			"{{s}}!@7 spec.template.spec.destination.server, {{n}}!@8 spec.template.spec.destination.name"},
		{"an element's Flux variable", "false", "  - list: {elements: [{s: '${x}', n: cl}]}\n", "{{s}}", "{{n}}",
			"${x}@10 spec.generators[0].list.elements[0].s, cl@10 spec.generators[0].list.elements[0].n"},
		{"a marked element value", "false", "  - list: {elements: [{s: !Ref x, n: cl}]}\n", "{{s}}", "{{n}}",
			"x@10 spec.generators[0].list.elements[0].s, cl@10 spec.generators[0].list.elements[0].n"},
		{"an action", "true", "  - list: {elements: [{s: x, n: cl}]}\n", "{{ .s | lower }}", "{{ .n }}",
			"{{ .s | lower }}!@7 spec.template.spec.destination.server, cl@10 spec.generators[0].list.elements[0].n"},
		{"matrix", "false", "  - matrix: {generators: [{list: {elements: [{s: https://x, n: cl}]}}]}\n", "{{s}}", "{{n}}",
			"{{s}}!@7 spec.template.spec.destination.server, {{n}}!@8 spec.template.spec.destination.name"},
	} {
		if got := readAll(t, destinationSet(c.goTemplate, c.generators, c.server, c.dname), Destination); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	marked := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  template: {spec: {destination: {server: !Ref '{{s}}', name: '{{n}}'}}}\n  generators: [{list: {elements: [{s: x, n: cl}]}}]\n"
	if got, want := readAll(t, marked, Destination), "x@5 spec.generators[0].list.elements[0].s, cl@5 spec.generators[0].list.elements[0].n"; got != want {
		t.Errorf("a marked template server: got %q, want %q", got, want)
	}
	null := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  template: {spec: {destination: {server: ~, name: cl}}}\n  generators: [{list: {elements: [{s: x}]}}]\n"
	if got, want := readAll(t, null, Destination), "cl@4 spec.template.spec.destination.name"; got != want {
		t.Errorf("a null server: got %q, want %q", got, want)
	}
}
