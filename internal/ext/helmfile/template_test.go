package helmfile

import (
	"testing"
	"text/template/parse"
)

// gotmpl is a .gotmpl state of the tests.
func gotmpl(text string) []string { return []string{"helmfile.yaml.gotmpl", text} }

// A .gotmpl state is read for its literal YAML: a value outside every
// template construct is literal, at its own line; one an action writes, or
// on a line of a block, is not, with the action as the template writes
// it; an action that prints nothing, a comment or a variable, changes
// nothing, and nor does one whose pipeline ends in quote or toJson, which
// print one line. Planted breaks: node marking an assignment as printing;
// inBlock testing the line before the block's first; oneLine taking
// toJson for a pipeline that only starts with it.
func TestAGotmplStateIsReadForItsLiteralYAML(t *testing.T) {
	head := "releases:\n- name: web\n  chart: repo/web\n"
	for _, c := range []struct{ text, spec, want string }{
		{head + "  version: 1.2.3\n  namespace: {{ .Environment.Name | quote }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3"},
		{head + "  version: 1.2.3\n  namespace: {{ .Environment.Name | quote }}\n", "namespace", "helmfile.yaml.gotmpl:5={{.Environment.Name | quote}} (not literal)"},
		{head + "  version: 1.2.3\n  namespace: {{ toJson .Environment.Name }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3"},
		{head + "  version: 1.2.3\n  namespace: {{ toJson .Environment.Name | lower }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3 (not literal)"},
		{head + "  version: '{{ .Values.v | quote }}-x'\n", "version", "helmfile.yaml.gotmpl:4={{.Values.v | quote}}-x (not literal)"},
		{"{{ $v := \"1\" }}\n{{/* a comment */}}\n" + head + "  version: 1.2.3 {{/* pinned */}}\n", "version", "helmfile.yaml.gotmpl:6=1.2.3"},
		{head + "  {{- if .Values.pin }}\n  version: 1.2.3\n  {{- end }}\n", "version", "helmfile.yaml.gotmpl:5=1.2.3 (not literal)"},
		{head + "  {{- if .Values.pin }}\n  version: 1.2.3\n  {{- end }}\n", "chart", "helmfile.yaml.gotmpl:3=repo/web"},
		{head + "  {{- with .Values.v }}\n  version: {{ . | quote }}\n  {{- end }}\n  namespace: web\n", "namespace", "helmfile.yaml.gotmpl:7=web"},
	} {
		expectCells(t, `{"release":"web","field":"`+c.spec+`"}`, c.want, file(gotmpl(c.text)[0], c.text))
	}
}

// What the skeleton cannot show makes the part open or wide open: a
// field a block may set is refused rather than read as unset; an action
// that prints where a key or an item stands, a template call and an else
// branch with text make every value of the file not literal, since what
// it writes may make Helmfile refuse the file; an action inside a scalar
// leaves another part as it is. Planted breaks: placed passing a mark that
// stands first on its line; branch ignoring an else branch.
func TestWhatTheSkeletonCannotShowIsNotLiteral(t *testing.T) {
	head := "releases:\n- name: web\n  chart: repo/web\n"
	for _, c := range []struct{ text, spec, want string }{
		{head + "  {{- if .Values.pin }}\n  version: 1.2.3\n  {{- end }}\n", "namespace", "error: helmfile.yaml.gotmpl:2: the release declares no namespace the kind can read, and a template of the state may declare it"},
		{head + "  version: 1.2.3\n  {{ .Values.extra | toYaml | nindent 2 }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3 (not literal)"},
		{head + "  version: 1.2.3\n{{ template \"more\" . }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3 (not literal)"},
		{head + "  version: 1.2.3\n  {{- if .X }}\n  namespace: a\n  {{- else }}\n  namespace: b\n  {{- end }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3 (not literal)"},
		{head + "  version: 1.2.3\n# {{ .Values.note }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3 (not literal)"},
		{"environments:\n  default:\n    values:\n    - {{ .Values.file | quote }}\n---\n" + head + "  version: 1.2.3\n", "version", "helmfile.yaml.gotmpl:9=1.2.3"},
		{head + "  version: 1.2.3\n  {{- if .X }}\n  namespace: a\n  {{- else }}\n  {{- end }}\n", "version", "helmfile.yaml.gotmpl:4=1.2.3"},
		{"releases:\n- name: db\n  chart: repo/db\n  {{ .Values.extra | toYaml | nindent 2 }}\n---\n" + head + "  version: 1.2.3\n", "version", "helmfile.yaml.gotmpl:9=1.2.3 (not literal)"},
	} {
		expectCells(t, `{"release":"web","field":"`+c.spec+`"}`, c.want, file(gotmpl(c.text)[0], c.text))
	}
}

// A part the kind cannot read as Helmfile renders it is refused: a
// template text/template does not parse, YAML the skeleton breaks, and a
// trim marker that joins two lines. A trim that only takes a line's
// blanks reads. Planted break: readTemplate comparing the skeleton with
// itself.
func TestAGotmplPartTheKindCannotReadIsRefused(t *testing.T) {
	head := "releases:\n- name: web\n  chart: repo/web\n"
	for _, c := range []struct{ text, want string }{
		{head + "  version: {{ .X \n", "error: helmfile.yaml.gotmpl:1: Helmfile cannot parse the part as a Go template"},
		{head + "  version: {{ end }}\n", "error: helmfile.yaml.gotmpl:1: Helmfile cannot parse the part as a Go template"},
		{head + "  version: 1.2.3 {{- \"\" -}}\n  namespace: web\n", "error: helmfile.yaml.gotmpl:1: a trim marker, {{- or -}}, joins lines of the part"},
		{head + "  version: 1.2.3\n  {{- /* note */}}\n  namespace: web\n", "helmfile.yaml.gotmpl:4=1.2.3"},
		{head + "  version: 1.2.3\n  {{- \"-x\" }}\n", "error: helmfile.yaml.gotmpl:1: a trim marker, {{- or -}}, joins lines of the part"},
		{head + "  version: 1.2.3\nx{{ .X }}: x\n", "error: helmfile.yaml.gotmpl:5: the document has a key its template computes"},
		{head + "  version: 1.2.3\n x: {{ .X }}\n", "error: helmfile.yaml.gotmpl:1: the part's YAML around its template is not YAML the kind reads"},
	} {
		expectCells(t, `{"release":"web","field":"version"}`, c.want, file(gotmpl(c.text)[0], c.text))
	}
}

// hasText finds text in an else branch at any depth: text, an action that
// prints and a template call count; white space, a comment and an
// assignment do not. Planted break: nodeHasText taking an assignment as
// printing.
func TestHasTextLooksIntoEveryBranch(t *testing.T) {
	for text, want := range map[string]bool{
		"{{ if .A }}{{ else }} \n {{/* c */}}{{ $x := 1 }}{{ end }}":                             false,
		"{{ if .A }}{{ else }}x{{ end }}":                                                        true,
		"{{ if .A }}{{ else }}{{ .B }}{{ end }}":                                                 true,
		"{{ if .A }}{{ else }}{{ template \"t\" }}{{ end }}":                                     true,
		"{{ if .A }}{{ else }}{{ with .B }}{{ else }}{{ range .C }}y{{ end }}{{ end }}{{ end }}": true,
		"{{ if .A }}{{ else }}{{ range .C }}{{ end }}{{ end }}":                                  false,
	} {
		trees, err := parse.Parse("t", text, "{{", "}}")
		if err != nil {
			t.Fatal(err)
		}
		br := branchOf(trees["t"].Root.Nodes[0])
		if got := hasText(br.ElseList); got != want {
			t.Errorf("%q: hasText %v, want %v", text, got, want)
		}
	}
}

// An action that prints, unless its pipeline ends in quote or toJson,
// makes every value of the file not literal and its part open, since what
// it prints may hold a line end and write keys or releases (the owner's
// rule for #94). The reviewer's cases against Helmfile v1.9.0: r04 prints
// a second release web, r05 a namespace over the inherited one, r05b a top
// chart:, and r18 a version from inside values. Planted break: node
// leaving the part as it is for a printing action.
func TestAnActionThatPrintsMakesItsFileWide(t *testing.T) {
	for _, c := range []struct{ name, text, spec, want string }{
		{"r04", "releases:\n- name: web\n  chart: ./charts/web\n  version: {{ \"1.0.0\\n- name: web\\n  namespace: other\\n  chart: ./charts/forced\" }}\n", "chart", "helmfile.yaml.gotmpl:3=./charts/web (not literal)"},
		{"r05", "templates:\n  t:\n    namespace: tplns\nreleases:\n- name: web\n  chart: ./charts/web\n  inherit: [{template: t}]\n  version: {{ \"1.0.0\\n  namespace: mine\" }}\n", "namespace", "helmfile.yaml.gotmpl:3=tplns (not literal)"},
		{"r05b", "namespace: {{ \"top\\nchart: ./charts/forced\" }}\nreleases:\n- name: web\n  chart: ./charts/web\n", "chart", "helmfile.yaml.gotmpl:4=./charts/web (not literal)"},
		{"r18", "releases:\n- name: web\n  chart: ./charts/web\n  values:\n  - {{ \"v/a.yaml\\n  version: 7.7.7\" }}\n", "version", "error: helmfile.yaml.gotmpl:2: the release declares no version the kind can read, and a template of the state may declare it"},
		{"quoted", "releases:\n- name: web\n  chart: ./charts/web\n  version: 1.0.0\n  namespace: {{ \"a\\nb\" | quote }}\n", "version", "helmfile.yaml.gotmpl:4=1.0.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			expectCells(t, `{"release":"web","field":"`+c.spec+`"}`, c.want, file("helmfile.yaml.gotmpl", c.text))
		})
	}
}
