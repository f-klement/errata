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
{{- define "h.vol" }}{{ if eq .root.Values.mode "a" }}path: {{ .path }}{{ else }}claim: {{ .claim }}{{ end }}{{ end }}
{{- define "h.users" }}{{ if eq .Values.mode "a" }}hostUsers: false{{ end }}{{ end }}
{{- define "h.rootvar" }}{{ $r := .root }}{{ $r.Values.x }}{{ $r.Release.Name }}{{ .name }}{{ end }}
{{- define "h.rootfile" }}{{ .root.Files.Get "conf/a" }}{{ end }}
{{- define "h.deep" }}{{ .ctx.root.Values.x }}{{ .ctx.name }}{{ end }}
{{- define "h.rootout" }}{{ toYaml .root }}{{ end }}
{{- define "h.rootcap" }}{{ .root.Capabilities.KubeVersion }}{{ end }}
{{- define "h.rootrange" }}{{ range $k, $v := .root }}{{ $k }}{{ end }}{{ end }}
{{- define "h.rootpass" }}{{ include "h.dump" .root }}{{ end }}
{{- define "h.rootrev" }}{{ .root.Release.Revision }}{{ end }}
{{- define "h.rootrel" }}{{ toYaml .root.Release }}{{ end }}
{{- define "h.rootsub" }}{{ toYaml .root.Subcharts }}{{ end }}
{{- define "h.rootglob" }}{{ (.root.Files.Glob "conf/*").AsConfig }}{{ end }}
{{- define "h.name" }}{{ .name }}{{ end }}
{{- define "h.deepout" }}{{ toYaml .ctx }}{{ end }}
{{- define "h.sum" }}{{ include (print $.Template.BasePath "/sum-rand.yaml") . | sha256sum }}{{ end }}
{{- define "h.sumsteady" }}{{ include (print $.Template.BasePath "/sum-steady.yaml") . | sha256sum }}{{ end }}
{{- define "h.wrap" }}{{ include "h.wrap" (dict "a" . "b" .) }}{{ end }}
{{- define "h.retarget" }}{{ $_ := set .Template "BasePath" "c/charts/s/templates" }}{{ end }}
`

// reachCases are templates, each with whether what it renders may rest on
// a value errata cannot vouch for, read alone: the chart holds them all,
// and some change the values, which would make every one vary.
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
	{"a base path after set changes it", `{{ $_ := set .Template "BasePath" "c/charts/s/templates" }}{{ include (print $.Template.BasePath "/sum-steady.yaml") . }}`, true},
	{"a base path after a helper changes it", `{{ include "h.retarget" $ }}{{ include (print $.Template.BasePath "/sum-steady.yaml") . }}`, true},
	{"a base path after set changes it through AsMap", `{{ $_ := set .Template.AsMap "BasePath" "c/charts/s/templates" }}{{ include (print $.Template.BasePath "/sum-steady.yaml") . }}`, true},
	{"a base path after merge changes it through a variable", `{{ $t := .Template }}{{ $_ := mergeOverwrite $t (dict "BasePath" "c/charts/s/templates") }}{{ include (print $.Template.BasePath "/sum-steady.yaml") . }}`, true},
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
	{"a tpl that writes its dot, the root", `{{ tpl "{{ toYaml . }}" . }}`, true},
	{"a tpl that writes its $, the root", `{{ tpl "{{ toYaml $ }}" $ }}`, true},
	{"a tpl that writes a key of its dot that holds the root", `{{ tpl "{{ toYaml .root }}" (dict "root" $) }}`, true},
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
	{"a helper that writes out the key that holds the root", `{{ include "h.rootout" (dict "root" $ "path" "p") }}`, true},
	{"a helper that reads the Capabilities through the root's key", `{{ include "h.rootcap" (dict "root" $) }}`, true},
	{"a helper that ranges over the root's key", `{{ include "h.rootrange" (dict "root" $) }}`, true},
	{"a helper that hands the root's key to a template that writes it", `{{ include "h.rootpass" (dict "root" $) }}`, true},
	{"a helper that reads the revision through the root's key", `{{ include "h.rootrev" (dict "root" $) }}`, true},
	{"a helper that writes the release whole through the root's key", `{{ include "h.rootrel" (dict "root" $) }}`, true},
	{"a helper that writes the subcharts through the root's key", `{{ include "h.rootsub" (dict "root" $) }}`, true},
	{"a helper that globs the files of the root's key", `{{ include "h.rootglob" (dict "root" $) }}`, true},
	{"a helper handed the root under a key not written out", `{{ include "h.name" (dict .Values.k $ "name" "x") }}`, true},
	{"a dict keyed by the root", `{{ $d := dict $ "x" }}`, true},
	{"the root piped into a dict", `{{ include "h.rootout" ($ | dict "root") }}`, true},
	{"a dict a variable later trades for the root", `{{ $d := dict "name" "x" }}{{ $d = $ }}{{ include "h.name" $d }}`, true},
	{"a dict in a dict that holds the root, written out", `{{ include "h.deepout" (dict "ctx" (dict "root" $)) }}`, true},
	{"a dict nested past the bound", `{{ include "h.name" (dict "a" (dict "a" (dict "a" (dict "a" (dict "a" $))))) }}`, true},
	{"a dict that writes past the bound", `{{ include "h.name" (dict "` + strings.Repeat("k", 600) + `" $) }}`, true},
	{"a list of the root under a key", `{{ include "h.name" (dict "name" (list $)) }}`, true},
	{"a checksum of a varying template", `{{ include (print $.Template.BasePath "/sum-rand.yaml") . | sha256sum }}`, true},
	{"a checksum by a helper of a varying template", `{{ include "h.sum" . }}`, true},
	{"a base path read off values", `{{ with .Values.x }}{{ include (print .Template.BasePath "/sum-steady.yaml") . }}{{ end }}`, true},
	{"a base path of a variable that may be values", `{{ $r := .Values }}{{ $r = $ }}{{ include (print $r.Template.BasePath "/sum-steady.yaml") . }}`, true},
	{"a base path before a path not written out", `{{ include (print $.Template.BasePath .Values.p) . }}`, true},
	{"a base path printed by printf", `{{ include (printf "%s/sum-steady.yaml" $.Template.BasePath) . }}`, true},
	{"a base path before two paths", `{{ include (print $.Template.BasePath "/sum-steady.yaml" ".d") . }}`, true},
	{"a base path joined by cat", `{{ include (cat $.Template.BasePath "/sum-steady.yaml") . }}`, true},
	{"a base path after the path", `{{ include ($.Template.BasePath | print "/sum-steady.yaml") . }}`, true},
	{"the template's name in place of the base path", `{{ include (print $.Template.Name "/sum-steady.yaml") . }}`, true},
	{"a base path before a template the chart lacks", `{{ include (print $.Template.BasePath "/none.yaml") . }}`, true},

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
	{"a tpl that writes values, its dot", `{{ tpl "{{ toYaml . }}" .Values }}`, false},
	{"a tpl that writes values, its $", `{{ tpl "{{ toYaml $ }}" .Values }}`, false},
	{"a define that reads a file its caller's chart holds", `{{ include "h.file" . }}`, false},
	{"a helper that reads values through the root's key", `{{ include "h.vol" (dict "root" $ "path" .Values.p "claim" "c") | nindent 10 }}`, false},
	{"a helper handed the root that reads values", `{{ include "h.users" $ | nindent 6 }}`, false},
	{"a helper that keeps the root's key in a variable", `{{ include "h.rootvar" (dict "root" $ "name" "x") }}`, false},
	{"a helper that reads a file of the root's key's chart", `{{ include "h.rootfile" (dict "root" $) }}`, false},
	{"a dict in a dict that holds the root, read for values", `{{ include "h.deep" (dict "ctx" (dict "root" $ "name" "x")) }}`, false},
	{"a checksum of a steady template", `{{ include (print $.Template.BasePath "/sum-steady.yaml") . | sha256sum | trunc 32 }}`, false},
	{"a checksum of a steady template through a variable", `{{ $r := $ }}{{ include (print $r.Template.BasePath "/sum-steady.yaml") $r | sha256sum }}`, false},
	{"a checksum by a helper of a steady template", `{{ include "h.sumsteady" . }}`, false},
	{"a template that wraps its dot and includes itself", `{{ include "h.wrap" . }}`, false},
	{"a variable of values", `{{ $v := .Values }}{{ toYaml $v }}{{ $v.Release }}`, false},
	{"a dict of values", `{{ toYaml (dict "a" .Values.x) }}`, false},
	{"constants", `{{ add 1 2 }}{{ true }}{{ index .Values "x" }}{{ "a" | default 1 }}`, false},
}

// reachChart is a chart c of helpers, the file conf/a and the templates
// sum-steady.yaml, sum-rand.yaml and sum-steady.yaml.d, the last two of
// varying values, of the subchart s, which defines
// h.twice again with a value of the clock, holds no file and has a
// sum-steady.yaml of the clock, and of a template for each of reachCases.
func reachChart() *chart.Chart {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
		{Name: "templates/_helpers.tpl", Data: []byte(helpers)},
		{Name: "templates/sum-steady.yaml", Data: []byte(`{{ .Values.x }}`)},
		{Name: "templates/sum-rand.yaml", Data: []byte(`{{ randAlpha 3 }}`)},
		{Name: "templates/sum-steady.yaml.d", Data: []byte(`{{ now }}`)},
	}, Files: []*common.File{{Name: "conf/a"}}}
	sub := &chart.Chart{Metadata: &chart.Metadata{Name: "s"}, Templates: []*common.File{
		{Name: "templates/_twice.tpl", Data: []byte(`{{ define "h.twice" }}{{ now }}{{ end }}`)},
		{Name: "templates/sum-steady.yaml", Data: []byte(`{{ now }}`)},
	}}
	c.AddDependency(sub)
	for i, rc := range reachCases {
		c.Templates = append(c.Templates, &common.File{Name: fmt.Sprintf("templates/%d.yaml", i), Data: []byte(rc.text)})
	}
	return c
}

// Each template reaches a value errata cannot vouch for, on any branch,
// through any template it includes and any tpl, or does not. A helper
// handed the root in a dict reaches what it reads through the dict's key,
// and an include of a template the root's base path names reaches that
// template. Planted breaks: varying, cluster or fixedTops not read; the
// dot kept after a with; a container's root dropped; an include's or a
// template's root dropped; a tpl string read as steady; a cycle followed
// for ever; keys and values left out of varying; a tree read once; a
// .Files read of a path not sent, not written out or piped read as
// steady; .Files whole read as steady; a dict of the root read as the
// root; a key of the root read as nothing; a key not written out read as
// a key; a dict's key that holds the root read as steady; the piped
// argument of a dict dropped; holdDepth or holdText unbounded; a field of
// all read as a field of the root; a
// base path resolved off any value, any function, any number of
// arguments or a suffix not written out; a tpl's dot read as values.
func TestTheReachOfATemplate(t *testing.T) {
	r := newReach(reachChart())
	for i, rc := range reachCases {
		if got := r.alone(fmt.Sprintf("c/templates/%d.yaml", i)); got != rc.varies {
			t.Errorf("%s: %s varies = %v, want %v", rc.name, rc.text, got, rc.varies)
		}
	}
}

// A template of a subchart is named under the parent's charts, as Helm's
// engine names it, and reaches the parent's helpers, which read its own
// files and resolve its own base path. Planted breaks: a define's .Files
// held to the parent's files; a base path resolved to the parent's
// templates.
func TestASubchartsTemplateIsNamedUnderItsParent(t *testing.T) {
	c := reachChart()
	sub := c.Dependencies()[0]
	sub.Templates = append(sub.Templates,
		&common.File{Name: "templates/x.yaml", Data: []byte(`{{ include "h.rand" . }}`)},
		&common.File{Name: "templates/f.yaml", Data: []byte(`{{ .Files.Get "conf/a" }}`)})
	sub.Templates = append(sub.Templates,
		&common.File{Name: "templates/h.yaml", Data: []byte(`{{ include "h.file" . }}`)},
		&common.File{Name: "templates/sum.yaml", Data: []byte(`{{ include "h.sumsteady" . }}`)})
	r := newReach(c)
	if !r.alone("c/charts/s/templates/h.yaml") {
		t.Errorf("the parent's helper reads conf/a, which the subchart that calls it does not hold, as steady")
	}
	if !r.alone("c/charts/s/templates/sum.yaml") {
		t.Errorf("the subchart's checksum names the parent's sum-steady.yaml, not its own, which reads the clock")
	}
	if !r.alone("c/charts/s/templates/x.yaml") {
		t.Errorf("the subchart's template does not reach h.rand: names %v", strings.Join(keys(r.trees), " "))
	}
	if !r.alone("c/charts/s/templates/f.yaml") {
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

// A named template that includes itself with its dot wrapped in another
// dict each time is read with at most reachDots holds of its dot and then
// with all, so a chart cannot make errata read it once for each of the
// holds a bound depth allows: 40 here. Planted break: reachDots unbounded.
func TestATemplateIsReadForABoundNumberOfDots(t *testing.T) {
	grow := `{{ define "h.grow" }}{{ include "h.grow" (dict "a" .) }}{{ include "h.grow" (dict "b" .) }}{{ include "h.grow" (dict "c" .) }}{{ end }}`
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
		{Name: "templates/_grow.tpl", Data: []byte(grow)},
		{Name: "templates/a.yaml", Data: []byte(`{{ include "h.grow" (dict "root" $) }}`)},
	}}
	r := newReach(c)
	if r.varies("c/templates/a.yaml") {
		t.Errorf("a helper that writes nothing out varies")
	}
	if n := r.dots[reachKey{name: "h.grow"}]; n > 17 {
		t.Errorf("h.grow was read with %d holds of its dot, want 17 at most: reachDots and all", n)
	}
}

// The bound is exact and kept apart for each name and each mode: a template
// handed reachDots distinct dots is read under each dot's own key, the
// next distinct dot under all's, and a dot read before the bound keeps its
// own. Reading h.w to the bound in the plain mode leaves the parts mode a
// new dot's own key, and in either mode leaves h.x its own. Planted
// breaks: the bound one past reachDots (< as <=); the count running down.
func TestEachNameAndModeIsReadForExactlyReachDotsDots(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
		{Name: "templates/_w.tpl", Data: []byte(`{{ define "h.w" }}{{ .v }}{{ end }}{{ define "h.x" }}{{ .v }}{{ end }}`)},
	}}
	r := newReach(c)
	dot := func(i int) hold { return dictOf(map[string]hold{fmt.Sprintf("k%d", i): rootOf("c")}) }
	past := reachCall{"h.w", dot(reachDots)}
	for _, parts := range []bool{false, true} {
		if k := r.key(past, parts); k.dot != past.dot.String() {
			t.Errorf("before h.w is read with parts %v, a new dot is read under %q, want its own key", parts, k.dot)
		}
		for i := range reachDots {
			call := reachCall{"h.w", dot(i)}
			k := r.key(call, parts)
			if k.dot != call.dot.String() {
				t.Fatalf("dot %d of h.w with parts %v is read under %q, want its own key %q", i+1, parts, k.dot, call.dot.String())
			}
			r.read(k, call.dot)
		}
		if k := r.key(past, parts); k.dot != all.String() {
			t.Errorf("dot %d of h.w with parts %v is read under %q, want all's key %q", reachDots+1, parts, k.dot, all.String())
		}
		if first := (reachCall{"h.w", dot(0)}); r.key(first, parts).dot != first.dot.String() {
			t.Errorf("a dot of h.w read before the bound, with parts %v, is no longer read under its own key", parts)
		}
		if other := (reachCall{"h.x", past.dot}); r.key(other, parts).dot != other.dot.String() {
			t.Errorf("reading h.w to the bound with parts %v spent h.x's: a new dot of h.x is read under all's key", parts)
		}
	}
}

// Past reachDots a template is read with all, whatever dot the call that
// reaches the bound hands it, so a later dot that holds the root reads as
// the root. The include of .v comes first, so it is read last. Planted
// break: the read past the bound with its own dot.
func TestPastTheBoundEachDotIsReadAsAll(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{{ include "h.w" (dict "v" $) }}`)
	for i := range 20 {
		fmt.Fprintf(&b, `{{ include "h.w" (dict "k%d" $) }}`, i)
	}
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
		{Name: "templates/_w.tpl", Data: []byte(`{{ define "h.w" }}{{ .v }}{{ end }}`)},
		{Name: "templates/a.yaml", Data: []byte(b.String())},
	}}
	if !newReach(c).varies("c/templates/a.yaml") {
		t.Errorf("a helper that writes the root, handed it past reachDots, reads as steady")
	}
}

// The base path of a value that is not a root names no chart, so a
// checksum of it varies, even in a top-level chart named templates, where
// templates/<p> is the name of one of its templates. Planted break:
// basePath resolving the base path of any hold.
func TestTheBasePathOfAValueThatIsNotARootVaries(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "templates"}, Templates: []*common.File{
		{Name: "templates/x.yaml", Data: []byte(`steady`)},
		{Name: "templates/a.yaml", Data: []byte(`{{ with .Values.ctx }}{{ include (print .Template.BasePath "/templates/x.yaml") . | sha256sum }}{{ end }}`)},
	}}
	if !newReach(c).varies("templates/templates/a.yaml") {
		t.Errorf("a checksum of the base path of .Values.ctx names the chart's own x.yaml and reads as steady")
	}
}

// A join holds what either side may: the root of one chart is that root,
// the roots of two or a root and a dict are all, and two dicts hold at
// each key what either holds there, where a key one lacks holds nothing,
// so a key that holds the root on one side alone may be the root or not.
// A part of the root joins a dict that holds nothing of the root to part,
// and one that holds the root, or the root, to all. Planted breaks: the
// roots of two charts joined to the first; a root and a dict joined to the
// root; a key of one side dropped; a part joined to part beside the root.
func TestAJoinHoldsWhatEitherSideMay(t *testing.T) {
	ctx := dictOf(map[string]hold{"root": rootOf("c")})
	cases := []struct {
		a, b hold
		want string
	}{
		{rootOf("c"), rootOf("c"), `$"c"`},
		{rootOf("c"), rootOf("c/charts/s"), "*"},
		{rootOf("c"), nothing, "*"},
		{ctx, rootOf("c"), "*"},
		{unset, ctx, `{"root":$"c",}`},
		{nothing, ctx, `{"root":*,}`},
		{dictOf(map[string]hold{"a": rootOf("c")}), ctx, `{"a":*,"root":*,}`},
		{dictOf(map[string]hold{"root": ctx}), ctx, `{"root":*,}`},
		{all, nothing, "*"},
		{part, nothing, "~"},
		{part, dictOf(map[string]hold{"a": part}), "~"},
		{part, ctx, "*"},
		{part, rootOf("c"), "*"},
		{nothing, dictOf(map[string]hold{"a": part}), `{"a":~,}`},
	}
	for _, c := range cases {
		if got := join(c.a, c.b).String(); got != c.want {
			t.Errorf("join(%s, %s) = %s, want %s", c.a, c.b, got, c.want)
		}
		if got := join(c.b, c.a).String(); got != c.want {
			t.Errorf("join(%s, %s) = %s, want %s", c.b, c.a, got, c.want)
		}
	}
}

// writerCases are a template w.yaml beside a template r.yaml that writes
// .Values.x out, each with whether r.yaml varies: Helm hands both the same
// values, so a w.yaml that varies and may change them makes r.yaml vary.
// The true cases with their own forms were rendered with helm 4.3.3, and
// r.yaml differed from render to render in each; so were the two false
// cases over a with's dot and a range's element that is a dict the
// template built, and their reader rendered the same each time.
var writerCases = []struct {
	name, text string
	varies     bool
}{
	{"set on the values", `{{ $_ := set .Values "x" (randAlphaNum 8) }}`, true},
	{"set of the root into the values", `{{ $_ := set .Values "r" $ }}`, true},
	{"unset in a template that varies", `{{ now }}{{ $_ := unset .Values "x" }}`, true},
	{"mergeOverwrite into the values", `{{ $_ := mergeOverwrite .Values (dict "x" now) }}`, true},
	{"mustMerge piped into the values", `{{ $_ := dict "x" now | mustMerge .Values }}`, true},
	{"a merge into a dict that holds the values", `{{ $_ := merge (dict "m" .Values.m) (dict "m" (dict "k" (randAlphaNum 6))) }}`, true},
	{"set through a dict the values were put in", `{{ $d := dict }}{{ $_ := set $d "v" .Values.m }}{{ $_ := set $d.v "k" (randAlphaNum 6) }}`, true},
	{"set on a variable of the values", `{{ $v := $.Values }}{{ $_ := set $v "x" (randAlphaNum 3) }}`, true},
	{"set on the dot of a with", `{{ with .Values.m }}{{ $_ := set . "k" now }}{{ end }}`, true},
	{"set on a range's element", `{{ range $k, $v := .Values.l }}{{ $_ := set $v "k" now }}{{ end }}`, true},
	{"set on an index of the values", `{{ $_ := set (index .Values "m") "k" now }}`, true},
	{"set on an index of the root", `{{ $_ := set (index $ "Values") "x" 1 }}`, true},
	{"set in a helper handed the values", `{{ now }}{{ include "h.setdot" .Values }}`, true},
	{"set in a tpl written out", `{{ $_ := tpl "{{ $_ := set .Values \"x\" (randAlphaNum 3) }}" $ }}`, true},
	{"a tpl of a value handed the root", `{{ $_ := tpl .Values.t $ }}`, true},
	{"an include not written out handed the root", `{{ include (print "h." .Values.n) $ }}`, true},
	{"set on a range's element over a dict the template built", `{{ $d := dict "a" .Values.m }}{{ range $k, $v := $d }}{{ $_ := set $v "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on a range's one variable over a dict the template built", `{{ range $v := dict "a" .Values.m }}{{ $_ := set $v "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on the dot of a range over a dict the template built", `{{ range (dict "a" .Values.m) }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on a with's dot inside such a range", `{{ range (dict "a" .Values.m) }}{{ with . }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}{{ end }}`, true},
	{"set on a key of a range's dict element", `{{ range (dict "a" (dict "b" .Values.m)) }}{{ $_ := set .b "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on the values in a range over a dict that holds the root", `{{ range (dict "a" $) }}{{ $_ := set .Values.m "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on the dot of a range over a list the template built", `{{ range (list .Values.m) }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on the dot of a range over the values of a dict", `{{ range (values (dict "a" .Values.m)) }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set on a key of a dict picked from one the template built", `{{ $_ := set (pick (dict "a" .Values.m) "a").a "k" (randAlphaNum 6) }}`, true},
	{"set on a get from a dict whose key is not written out", `{{ $d := dict (printf "a") .Values.m }}{{ $_ := set (get $d "a") "k" (randAlphaNum 6) }}`, true},
	{"set on the dot of a range over a dict whose key is not written out", `{{ range (dict (printf "a") .Values.m) }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}`, true},
	{"set in a tpl written out that defines a template", `{{ $_ := tpl "{{ define \"t\" }}{{ end }}{{ $_ := set .Values \"x\" (randAlphaNum 6) }}" $ }}`, true},
	{"set on the values that does not vary", `{{ $_ := set .Values "x" "fixed" }}{{ $_ := merge .Values (dict "m" .Values.l) }}`, false},
	{"set on a dict the template built", `{{ $d := dict "a" 1 }}{{ $_ := set $d "a" (randAlphaNum 6) }}{{ $_ := merge $d (dict "b" now) }}`, false},
	{"set on a dict that holds the root", `{{ $d := dict "root" $ }}{{ $_ := set $d "a" now }}`, false},
	{"a tpl of a value handed a dict of its own", `{{ $_ := tpl .Values.t (dict "a" 1) }}`, false},
	{"set on the dot of a with over a dict the template built", `{{ with (dict "a" .Values.m) }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}`, false},
	{"set on a range's element that is a dict the template built", `{{ range (dict "a" (dict "b" .Values.m)) }}{{ $_ := set . "k" (randAlphaNum 6) }}{{ end }}`, false},
	{"a template that varies and writes nothing", `{{ randAlphaNum 8 }}`, false},
}

// A template that varies and may change the values Helm hands every
// template makes each template of the render vary; one that writes what
// the files decide, or changes only a dict it built, does not. Planted
// breaks: changed reporting false; a writer read without varying first
// dropped (the condition removed, so the literal writer marks); the
// operands after a mutator's first dropped; a merge read as a set; a
// field of the root read as nothing in the parts mode; a field of a part
// read as nothing; unread writing nothing; a dict dropping a key that only
// reaches a part; a function of a part returning nothing; a function of
// the root returning nothing; a tpl read out of the parts mode; unset left
// out of mutators; a range's element read as the dict ranged over, or as
// part whatever its keys hold; a range's variables left at the dict; a
// with's dot read as a range's element; a dict whose key is not written
// out dropping a value that reaches a part; a tpl that defines a template
// read as varying without writing.
func TestATemplateThatVariesAndWritesTheValuesMarksEveryTemplate(t *testing.T) {
	for _, wc := range writerCases {
		c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
			{Name: "templates/_h.tpl", Data: []byte(`{{ define "h.setdot" }}{{ $_ := set . "x" 1 }}{{ end }}`)},
			{Name: "templates/w.yaml", Data: []byte(wc.text)},
			{Name: "templates/r.yaml", Data: []byte(`{{ .Values.x }}`)},
		}}
		if got := newReach(c).varies("c/templates/r.yaml"); got != wc.varies {
			t.Errorf("%s: beside %s, r.yaml varies = %v, want %v", wc.name, wc.text, got, wc.varies)
		}
	}
}

// A partial, a template file whose name starts with _, is not rendered,
// so what its text outside a define writes is never written. Planted
// break: changed reading partials.
func TestAPartialWritesNothing(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
		{Name: "templates/_w.tpl", Data: []byte(`{{ $_ := set .Values "x" (randAlphaNum 6) }}`)},
		{Name: "templates/r.yaml", Data: []byte(`{{ .Values.x }}`)},
	}}
	if newReach(c).varies("c/templates/r.yaml") {
		t.Errorf("a partial's set, which Helm never renders, marks r.yaml")
	}
}

// A chart none of whose templates varies is read in one mode alone, so
// the rule costs it no second reading. Planted break: changed reading
// every template in the parts mode before asking whether it varies.
func TestAChartThatDoesNotVaryIsReadOnce(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Templates: []*common.File{
		{Name: "templates/w.yaml", Data: []byte(`{{ $_ := set .Values "x" "fixed" }}`)},
		{Name: "templates/r.yaml", Data: []byte(`{{ .Values.x }}`)},
	}}
	r := newReach(c)
	if r.varies("c/templates/r.yaml") {
		t.Fatalf("r.yaml varies")
	}
	for k := range r.facts {
		if k.parts {
			t.Errorf("%s was read in the parts mode", k.name)
		}
	}
}
