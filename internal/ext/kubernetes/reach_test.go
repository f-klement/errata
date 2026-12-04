package kubernetes

import (
	"fmt"
	"strings"
	"testing"

	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
)

// helpers are the named templates the cases of TestTheReachOfATemplate
// include. h.twice is defined twice, once steady and once not, as two
// files of a chart and its subchart may define one name.
const helpers = `{{- define "h.rand" }}{{ randAlpha 3 }}{{ end }}
{{- define "h.outer" }}{{ include "h.rand" . }}{{ end }}
{{- define "h.dump" }}{{ toYaml . }}{{ end }}
{{- define "h.key" }}{{ toYaml .ctx }}{{ end }}
{{- define "h.dollar" }}{{ toYaml $ }}{{ end }}
{{- define "h.steady" }}{{ .Values.x }}{{ .Release.Name }}{{ end }}
{{- define "h.a" }}{{ include "h.b" . }}{{ end }}
{{- define "h.b" }}{{ include "h.a" . }}{{ now }}{{ end }}
{{- define "h.c" }}{{ include "h.d" . }}{{ end }}
{{- define "h.d" }}{{ include "h.c" . }}{{ end }}
{{- define "h.twice" }}{{ .Values.x }}{{ end }}
{{- define "h.file" }}{{ .Files.Get "conf/a" }}{{ end }}
`

// reachCases are templates, each with whether what it renders may rest on
// a value errata cannot vouch for.
var reachCases = []struct {
	name, text string
	varies     bool
}{
	{"a varying call", `{{ randAlphaNum 5 }}`, true},
	{"a varying call as an argument", `{{ printf "%s" now }}`, true},
	{"a varying call in a condition", `{{ if eq (randInt 0 2) 0 }}a{{ else }}b{{ end }}`, true},
	{"a varying call in an else", `{{ if .Values.x }}a{{ else }}{{ uuidv4 }}{{ end }}`, true},
	{"a varying call in a range", `{{ range .Values.l }}{{ now }}{{ end }}`, true},
	{"the Capabilities", `{{ .Capabilities.KubeVersion.Version }}`, true},
	{"the Capabilities through $", `{{ with .Values.x }}{{ $.Capabilities.APIVersions }}{{ end }}`, true},
	{"the Capabilities by index", `{{ index . "Capabilities" }}`, true},
	{"a key named for the Capabilities", `{{ index .Values "Capabilities" }}`, true},
	{"an upgrade", `{{ if .Release.IsUpgrade }}a{{ end }}`, true},
	{"an install", `{{ .Release.IsInstall }}`, true},
	{"the revision", `{{ .Release.Revision }}`, true},
	{"the root written out", `{{ . }}`, true},
	{"$ written out", `{{ with .Values.x }}{{ $ }}{{ end }}`, true},
	{"the dot after a with is the root again", `{{ with .Values.x }}a{{ end }}{{ . }}`, true},
	{"the dot of an else is the root", `{{ with .Values.x }}a{{ else }}{{ . }}{{ end }}`, true},
	{"the release whole", `{{ toYaml .Release }}`, true},
	{"the release piped", `{{ with .Values.x }}{{ $.Release | toJson }}{{ end }}`, true},
	{"the subcharts whole", `{{ toYaml .Subcharts }}`, true},
	{"a variable of the root", `{{ $r := . }}{{ toYaml $r }}`, true},
	{"a variable assigned the root", `{{ $x := .Values.a }}{{ $x = $ }}{{ toYaml $x }}`, true},
	{"a branch on the root", `{{ if . }}a{{ end }}`, true},
	{"a range over the root", `{{ range $k, $v := $ }}{{ $k }}{{ end }}`, true},
	{"the root in a list", `{{ toYaml (list $) }}`, true},
	{"a key of a dict of the root", `{{ (dict "a" $).a | toYaml }}`, true},
	{"the root to merge", `{{ merge (dict) $ }}`, true},
	{"an include of a varying template", `{{ include "h.rand" . }}`, true},
	{"a template of a varying template", `{{ template "h.rand" . }}`, true},
	{"a template with no data", `{{ template "h.rand" }}`, true},
	{"an include that includes", `{{ include "h.outer" .Values }}`, true},
	{"the root to a template that writes its dot", `{{ include "h.dump" . }}`, true},
	{"the root to a template that writes $", `{{ include "h.dollar" . }}`, true},
	{"the root in a dict to a template that writes a key", `{{ include "h.key" (dict "ctx" $) }}`, true},
	{"a cycle that reaches the clock", `{{ include "h.a" . }}`, true},
	{"a name defined twice", `{{ include "h.twice" . }}`, true},
	{"an include of no template", `{{ include "h.none" . }}`, true},
	{"an include of a name not written out", `{{ include (print "h.rand") . }}`, true},
	{"an include with no name", `{{ "h.rand" | include }}`, true},
	{"a tpl of a value", `{{ tpl .Values.t . }}`, true},
	{"a tpl with no string", `{{ "x" | tpl }}`, true},
	{"a tpl that calls the clock", `{{ tpl "{{ now }}" .Values }}`, true},
	{"a tpl that writes its dot", `{{ tpl "{{ toYaml . }}" .Values }}`, true},
	{"a tpl that writes $", `{{ tpl "{{ toYaml $ }}" .Values }}`, true},
	{"a tpl that defines", `{{ tpl "{{ define \"z\" }}a{{ end }}" . }}`, true},
	{"a tpl errata cannot parse", `{{ tpl "{{" . }}`, true},
	{"a template errata cannot parse", `{{ if }}`, true},
	{"the keys of a map", `{{ keys .Values.m | join "," }}`, true},
	{"the values of a map", `{{ first (values .Values.m) }}`, true},
	{"a variable that takes the root late in a range", "{{ $x := dict }}{{ range $i := until 2 }}{{ if $i }}{{ toJson $x.Release }}{{ end }}{{ $x = $ }}{{ end }}", true},
	{"a variable that takes the root from one taking it late", "{{ $x := dict }}{{ $y := dict }}{{ range until 3 }}{{ toYaml $y }}{{ $y = $x }}{{ $x = $ }}{{ end }}", true},
	{"a file the chart does not hold", `{{ .Files.Get "conf/b" }}`, true},
	{"a file the chart does not hold, through $", `{{ with .Values.x }}{{ $.Files.GetBytes "conf/b" }}{{ end }}`, true},
	{"lines of a file the chart does not hold", `{{ .Files.Lines "conf/b" }}`, true},
	{"a glob that matches no file", `{{ (.Files.Glob "none/*").AsConfig }}`, true},
	{"a glob that names a file the chart holds", `{{ (.Files.Glob "conf/a").AsConfig }}`, true},
	{"a file not written out", `{{ .Files.Get .Values.p }}`, true},
	{"a file piped", `{{ "conf/a" | .Files.Get }}`, true},
	{"the files whole", `{{ .Files.AsConfig }}`, true},
	{"the files to a function", `{{ toYaml $.Files }}`, true},
	{"a define that reads a file one chart does not hold", `{{ include "h.file" . }}`, true},

	{"values", `{{ .Values.x | quote }}`, false},
	{"the release's name", `{{ .Release.Name | quote }}{{ $.Release.Namespace | toYaml }}`, false},
	{"the chart, files and template", `{{ .Chart.Name }}{{ .Files.Get "conf/a" }}{{ .Template.Name }}{{ $.Values }}`, false},
	{"files the chart holds", `{{ $.Files.GetBytes "conf/a" }}{{ range .Files.Lines "conf/a" }}{{ . }}{{ end }}`, false},
	{"a field named Files of values", `{{ .Values.Files.Get }}{{ with .Values }}{{ .Files.Get "b" }}{{ end }}`, false},
	{"a variable in a range that never takes the root", "{{ $x := dict }}{{ range until 2 }}{{ toYaml $x }}{{ $x = $.Values }}{{ end }}", false},
	{"a value written out under with", `{{ with .Values.x }}{{ toYaml . }}{{ end }}`, false},
	{"a value written out under range", `{{ range $i, $v := .Values.l }}{{ toYaml . }}{{ $v }}{{ end }}`, false},
	{"an include of a steady template", `{{ include "h.steady" . | nindent 2 }}`, false},
	{"values to a template that writes its dot", `{{ include "h.dump" .Values }}{{ template "h.dump" .Values.x }}`, false},
	{"values to a template that writes $", `{{ include "h.dollar" .Values }}`, false},
	{"values in a dict to a template that writes a key", `{{ include "h.key" (dict "ctx" .Values.x) }}`, false},
	{"a steady cycle", `{{ include "h.c" . }}`, false},
	{"a tpl of steady text", `{{ tpl "{{ .Values.x }}" . }}`, false},
	{"a variable of values", `{{ $v := .Values }}{{ toYaml $v }}{{ $v.Release }}`, false},
	{"a dict of values", `{{ toYaml (dict "a" .Values.x) }}`, false},
	{"constants", `{{ add 1 2 }}{{ true }}{{ index .Values "x" }}{{ "a" | default 1 }}`, false},
}

// reachChart is a chart c of helpers and the file conf/a, of the subchart
// s, which defines h.twice again with a value of the clock and holds no
// file, and of a template for each of reachCases.
func reachChart() *chart.Chart {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{{Name: "templates/_helpers.tpl", Data: []byte(helpers)}}, Files: []*common.File{{Name: "conf/a"}}}
	sub := &chart.Chart{Metadata: &chart.Metadata{Name: "s"}, Templates: []*common.File{{Name: "templates/_twice.tpl", Data: []byte(`{{ define "h.twice" }}{{ now }}{{ end }}`)}}}
	c.AddDependency(sub)
	for i, rc := range reachCases {
		c.Templates = append(c.Templates, &common.File{Name: fmt.Sprintf("templates/%d.yaml", i), Data: []byte(rc.text)})
	}
	return c
}

// Each template reaches a value errata cannot vouch for, on any branch,
// through any template it includes and any tpl, or does not. Planted
// breaks: varying, cluster or fixedTops not read; the dot kept after a
// with; a container's root dropped; an include's or a template's root
// dropped; a tpl string read as steady; a cycle followed for ever; keys
// and values left out of varying; a tree read once; a .Files read of a
// path not sent, not written out or piped read as steady; .Files whole
// read as steady.
func TestTheReachOfATemplate(t *testing.T) {
	r := newReach(reachChart())
	for i, rc := range reachCases {
		if got := r.varies(fmt.Sprintf("c/templates/%d.yaml", i)); got != rc.varies {
			t.Errorf("%s: %s varies = %v, want %v", rc.name, rc.text, got, rc.varies)
		}
	}
}

// A template of a subchart is named under the parent's charts, as Helm's
// engine names it, and reaches the parent's helpers.
func TestASubchartsTemplateIsNamedUnderItsParent(t *testing.T) {
	c := reachChart()
	sub := c.Dependencies()[0]
	sub.Templates = append(sub.Templates,
		&common.File{Name: "templates/x.yaml", Data: []byte(`{{ include "h.rand" . }}`)},
		&common.File{Name: "templates/f.yaml", Data: []byte(`{{ .Files.Get "conf/a" }}`)})
	r := newReach(c)
	if !r.varies("c/charts/s/templates/x.yaml") {
		t.Errorf("the subchart's template does not reach h.rand: names %v", strings.Join(keys(r.trees), " "))
	}
	if !r.varies("c/charts/s/templates/f.yaml") {
		t.Errorf("the subchart's template reads conf/a, which only its parent holds, as steady")
	}
}

// keys are the names of trees.
func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
