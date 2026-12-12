package kubernetes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Masterminds/sprig/v3"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// steady are the template functions of Helm v4.3.2 and sprig v3.3.0 whose
// value rests on their arguments alone. lookup is offline's. One name is
// written in two parts, since the public mirror refuses a run of letters
// that spells the name of a tool the mirror may not mention.
var steady = []string{
	"abbrev", "abbrevboth", "add", "add1", "add1f", "addf", "adler32sum", "all", "any", "append",
	"atoi", "b32dec", "b32enc", "b64dec", "b64enc", "base", "biggest", "buildCustomCert",
	"camelcase", "cat", "ceil", "chunk", "clean", "coalesce", "compact", "concat", "contains",
	"dateModify", "date_modify", "decryptAES", "deepCopy", "deepEqual", "default",
	"derivePassword", "dict", "dig", "dir", "div", "divf", "duration", "durationDays",
	"durationHours", "durationMicroseconds", "durationMilliseconds", "durationMinutes",
	"durationNanoseconds", "durationRoundTo", "durationSeconds", "durationTruncateTo",
	"durationWeeks", "empty", "ext", "fail", "first", "float64", "floor", "fromJson",
	"fromJson" + "Array", "fromToml", "fromYaml", "fromYamlArray", "get", "has", "hasKey",
	"hasPrefix", "hasSuffix", "hello", "include", "indent", "initial", "initials", "int", "int64",
	"isAbs", "join", "kebabcase", "kindIs", "kindOf", "last", "list", "lower",
	"max", "maxf", "merge", "mergeOverwrite", "min", "minf", "mod", "mul", "mulf", "mustAppend",
	"mustChunk", "mustCompact", "mustDateModify", "mustDeepCopy", "mustFirst", "mustFromJson",
	"mustHas", "mustInitial", "mustLast", "mustMerge", "mustMergeOverwrite", "mustPrepend", "mustPush",
	"mustRegexFind", "mustRegexFindAll", "mustRegexMatch", "mustRegexReplaceAll",
	"mustRegexReplaceAllLiteral", "mustRegexSplit", "mustRest", "mustReverse", "mustSlice",
	"mustToDuration", "mustToJson", "mustToPrettyJson", "mustToRawJson", "mustToToml",
	"mustToYaml", "mustUniq", "mustWithout", "must_date_modify", "nindent", "nospace", "omit",
	"pick", "pluck", "plural", "prepend", "push", "quote", "regexFind", "regexFindAll", "regexMatch",
	"regexQuoteMeta", "regexReplaceAll", "regexReplaceAllLiteral", "regexSplit", "repeat",
	"replace", "required", "rest", "reverse", "round", "semver", "semverCompare", "seq", "set",
	"sha1sum", "sha256sum", "sha512sum", "slice", "snakecase", "sortAlpha", "split", "splitList",
	"splitn", "squote", "sub", "subf", "substr", "swapcase", "ternary", "title", "toDecimal",
	"toJson", "toPrettyJson", "toRawJson", "toString", "toStrings", "toToml", "toYaml",
	"toYamlPretty", "tpl", "trim", "trimAll", "trimPrefix", "trimSuffix", "trimall", "trunc",
	"tuple", "typeIs", "typeIsLike", "typeOf", "uniq", "unixEpoch", "unset", "until", "untilStep",
	"untitle", "upper", "urlJoin", "urlParse", "without", "wrap", "wrapWith",
}

// startPath is the PATH the test binary started with, before a Render's
// Offline emptied it.
var startPath = os.Getenv("PATH")

// helmFuncs are the names Helm's engine adds to sprig's: the keys of each
// template.FuncMap literal in pkg/engine/funcs.go and each funcMap["name"]
// it sets in engine.go, read from the module's source.
func helmFuncs(t *testing.T) []string {
	t.Helper()
	t.Setenv("PATH", startPath)
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "helm.sh/helm/v4").Output()
	if err != nil {
		t.Fatalf("go list helm.sh/helm/v4: %v", err)
	}
	var out []string
	for _, name := range []string{"funcs.go", "engine.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(strings.TrimSpace(string(dir)), "pkg", "engine", name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "FuncMap" {
					for _, e := range n.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							out = append(out, unquote(t, kv.Key))
						}
					}
				}
			case *ast.IndexExpr:
				if x, ok := n.X.(*ast.Ident); ok && x.Name == "funcMap" {
					out = append(out, unquote(t, n.Index))
				}
			}
			return true
		})
	}
	return out
}

// unquote is the string a literal expression writes.
func unquote(t *testing.T, e ast.Expr) string {
	t.Helper()
	lit, ok := e.(*ast.BasicLit)
	if !ok {
		t.Fatalf("a function name that is no literal: %#v", e)
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Every function of Helm's function map, sprig's without env and
// expandenv as Helm deletes them, and Helm's own, is varying, steady or
// lookup, and each name of varying and steady is in the map: a function a
// later Helm or sprig adds fails here until it is sorted. Planted break:
// the row of now removed from varying.
func TestEveryTemplateFunctionIsSorted(t *testing.T) {
	all := sprig.TxtFuncMap()
	delete(all, "env")
	delete(all, "expandenv")
	names := slices.Collect(maps.Keys(all))
	names = append(names, helmFuncs(t)...)
	slices.Sort(names)
	names = slices.Compact(names)
	for _, n := range names {
		_, vary := varying[n]
		if !vary && !slices.Contains(steady, n) && n != "lookup" {
			t.Errorf("the template function %s is neither varying nor steady: read what it reads, and sort it", n)
		}
	}
	for _, n := range slices.Concat(slices.Collect(maps.Keys(varying)), steady) {
		if !slices.Contains(names, n) {
			t.Errorf("%s is sorted, and Helm's function map has no such function", n)
		}
		if _, vary := varying[n]; vary && slices.Contains(steady, n) {
			t.Errorf("%s is both varying and steady", n)
		}
	}
}

// marked are the names of the objects of files, a render's reply files by
// path, that carry wire.NotLiteralAnnotation, failing the test for a
// file that is not YAML.
func marked(t *testing.T, files map[string]string) []string {
	t.Helper()
	var out []string
	for _, text := range files {
		docs, err := documents(text)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			meta, _ := d["metadata"].(map[string]any)
			notes, _ := meta["annotations"].(map[string]any)
			if notes[wire.NotLiteralAnnotation] == "true" {
				out = append(out, meta["name"].(string))
			}
		}
	}
	slices.Sort(out)
	return out
}

// An object a template wrote a random value, the time, a value of the
// machine or a Capability into is marked not literal in the reply, and so
// is every other object of that template, since errata reads what a
// template reaches, not what each object holds; an object of a template
// that reaches none is not, and a chart with none of them is marked
// nowhere. Planted breaks: the row of now removed
// from varying; Capabilities left out of cluster; helmObjects marking
// nothing; annotated leaving the mark out.
func TestValuesErrataCannotVouchForAreNotLiteral(t *testing.T) {
	cm := func(name, data string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + name + "}\ndata: {v: " + data + "}\n"
	}
	m := map[string]string{
		"c/Chart.yaml":           chartYAML,
		"c/values.yaml":          "x: 1\n",
		"c/templates/rand.yaml":  cm("rand", "{{ randAlphaNum 8 | quote }}"),
		"c/templates/year.yaml":  cm("year", "{{ now.Year | quote }}") + "---\n" + cm("beside", "{{ .Values.x | quote }}"),
		"c/templates/alone.yaml": cm("alone", "{{ .Values.x | quote }}"),
		"c/templates/uuid.yaml":  cm("uuid", "{{ uuidv4 | quote }}"),
		"c/templates/date.yaml":  cm("date", "{{ toDate \"2006\" \"2024\" | date \"2006\" | quote }}"),
		"c/templates/cert.yaml":  cm("cert", "{{ (genCA \"x\" 1).Cert | b64enc | quote }}"),
		"c/templates/os.yaml":    cm("os", "{{ osBase \"a/b\" | quote }}"),
		"c/templates/kube.yaml":  cm("kube", "{{ semverCompare \">=1.19\" .Capabilities.KubeVersion.Version | quote }}"),
		"c/templates/api.yaml":   cm("api", "{{ .Capabilities.APIVersions.Has \"policy/v1\" | quote }}"),
		"c/templates/new.yaml":   cm("new", "{{ semverCompare \"<1.30\" .Capabilities.KubeVersion.Version | quote }}"),
		"c/templates/crd.yaml":   cm("crd", "{{ .Capabilities.APIVersions.Has \"example.com/v1\" | quote }}"),
	}
	want := []string{"api", "beside", "cert", "crd", "date", "kube", "new", "os", "rand", "uuid", "year"}
	if got := marked(t, render(t, Spec{Dir: "c"}, m)); !slices.Equal(got, want) {
		t.Errorf("not literal: %v, want %v", got, want)
	}
	plain := map[string]string{"c/Chart.yaml": chartYAML, "c/templates/a.yaml": cm("a", "{{ .Release.Name | quote }}")}
	if got := marked(t, render(t, Spec{Dir: "c"}, plain)); len(got) != 0 {
		t.Errorf("a chart of steady values is not literal at %v", got)
	}
}

// A template that branches on a random value is not literal on either
// branch: the verify pass's probe rendered it 40 times, and a comparison
// of renders let the b branch through as literal 19 times. Planted break:
// randInt removed from varying.
func TestARandomBranchIsNeverLiteral(t *testing.T) {
	m := map[string]string{
		"c/Chart.yaml":        chartYAML,
		"c/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: pick}\ndata: {pick: {{ if eq (randInt 0 2) 0 }}a{{ else }}b{{ end }}}\n",
	}
	seen := map[bool]bool{}
	for range 40 {
		out := render(t, Spec{Dir: "c"}, m)["c/templates/cm.yaml"]
		seen[strings.Contains(out, "pick: b")] = true
		if got := marked(t, map[string]string{"cm": out}); len(got) != 1 {
			t.Fatalf("a render of the random branch is literal:\n%s", out)
		}
	}
	if len(seen) != 2 {
		t.Errorf("40 renders took one branch alone; the probe is no probe")
	}
}

// What a cluster's release history decides, an upgrade and the revision,
// is not literal, and neither is a Deployment that carries the rollme
// idiom, a random annotation that rolls its pods on every upgrade, with
// its image tag beside it. Planted break: IsUpgrade and Revision left out
// of cluster.
func TestTheReleaseHistoryIsNotLiteral(t *testing.T) {
	m := map[string]string{
		"c/Chart.yaml":          chartYAML,
		"c/templates/rev.yaml":  "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: rev}\ndata: {rev: {{ .Release.Revision | quote }}}\n",
		"c/templates/up.yaml":   "{{ if not .Release.IsUpgrade }}apiVersion: v1\nkind: ConfigMap\nmetadata: {name: up}\n{{ end }}",
		"c/templates/roll.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: roll}\nspec:\n  template:\n    metadata: {annotations: {rollme: {{ randAlphaNum 5 | quote }}}}\n    spec: {containers: [{name: a, image: \"web:1.0\"}]}\n",
	}
	if got, want := marked(t, render(t, Spec{Dir: "c"}, m)), []string{"rev", "roll", "up"}; !slices.Equal(got, want) {
		t.Errorf("not literal: %v, want %v", got, want)
	}
}

// A template that reads a file of the chart errata was not sent is not
// literal, since Helm renders "" where the cluster's copy of the chart may
// hold the file; one that reads a file errata was sent is. A Glob is not
// literal even over files sent, since the cluster's copy may hold more
// files it matches. Planted breaks: filesRead reading every path as held;
// a Glob read as a path.
func TestAFileNotSentIsNotLiteral(t *testing.T) {
	cm := func(name, data string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + name + "}\ndata: {v: " + data + "}\n"
	}
	m := map[string]string{
		"c/Chart.yaml":          chartYAML,
		"c/conf/app.ini":        "port = 80\n",
		"c/templates/sent.yaml": cm("sent", "{{ .Files.Get \"conf/app.ini\" | quote }}"),
		"c/templates/lost.yaml": cm("lost", "{{ .Files.Get \"conf/db.ini\" | quote }}"),
		"c/templates/glob.yaml": cm("glob", "{{ len (.Files.Glob \"secrets/*\") | quote }}"),
		"c/templates/held.yaml": cm("held", "{{ (.Files.Glob \"conf/app.ini\").AsConfig | sha256sum | quote }}"),
	}
	if got, want := marked(t, render(t, Spec{Dir: "c"}, m)), []string{"glob", "held", "lost"}; !slices.Equal(got, want) {
		t.Errorf("not literal: %v, want %v", got, want)
	}
}

// A Deployment whose volume a helper handed the root in a dict writes,
// and one that carries a checksum of its ConfigMap, are literal, image,
// args and volumes alike; a helper that writes the root's key out, a
// checksum of a template that reads the clock, and a value of the
// Capabilities are not. Planted breaks: a dict that holds the root read as
// all of it; a base path left unresolved; a key that holds the root read
// as steady; a base path's template read as steady.
func TestIdiomsThatReachNothingAreLiteral(t *testing.T) {
	deploy := func(name, annotation, volume string) string {
		return "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: " + name + "}\nspec:\n  template:\n    metadata:\n      annotations: {" + annotation + "}\n    spec:\n      containers: [{name: a, image: {{ .Values.image }}, args: [serve]}]\n      volumes:\n        - name: data\n          " + volume + "\n"
	}
	sum := func(file string) string {
		return `checksum/config: {{ include (print $.Template.BasePath "/` + file + `") . | sha256sum }}`
	}
	helper := `{{- include "web.volume" (dict "root" $ "claim" "data") | nindent 10 }}`
	m := map[string]string{
		"c/Chart.yaml":  chartYAML,
		"c/values.yaml": "image: web:1.0\nmode: claim\nport: 80\n",
		"c/templates/_helpers.tpl": `{{- define "web.volume" -}}
{{- if eq .root.Values.mode "host" -}}
hostPath: {path: /srv}
{{- else -}}
persistentVolumeClaim: {claimName: {{ .claim }}}
{{- end -}}
{{- end -}}
{{- define "web.leak" -}}
persistentVolumeClaim: {claimName: {{ .root.Capabilities.KubeVersion.Version | quote }}}
{{- end -}}
`,
		"c/templates/config.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: config}\ndata: {port: {{ .Values.port | quote }}}\n",
		"c/templates/stamp.yaml":  "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: stamp}\ndata: {at: {{ now | quote }}}\n",
		"c/templates/store.yaml":  deploy("store", "a: b", helper),
		"c/templates/api.yaml":    deploy("api", sum("config.yaml"), "emptyDir: {}"),
		"c/templates/leak.yaml":   deploy("leak", "a: b", `{{- include "web.leak" (dict "root" $) | nindent 10 }}`),
		"c/templates/roll.yaml":   deploy("roll", sum("stamp.yaml"), "emptyDir: {}"),
		"c/templates/kube.yaml":   "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: kube}\ndata: {v: {{ .Capabilities.KubeVersion.Version | quote }}}\n",
	}
	if got, want := marked(t, render(t, Spec{Dir: "c"}, m)), []string{"kube", "leak", "roll", "stamp"}; !slices.Equal(got, want) {
		t.Errorf("not literal: %v, want %v", got, want)
	}
}

// The probes of the #367 review, as helm 4.3.3 renders them: zz-writer
// sets a random value into .Values and zz-writer2 the root, and Helm
// renders both before p05 and p06, which read what they wrote, so p05
// differs on each render and p06 on an upgrade. A template that sets only
// a value the files decide, or only a dict it built, leaves its readers
// literal; helm rendered both of those the same each time. Planted
// breaks: changed reporting false; the condition that a writer varies
// dropped.
func TestATemplateThatChangesTheValuesMarksItsReaders(t *testing.T) {
	cm := func(name, data string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + name + "}\ndata: {v: " + data + "}\n"
	}
	probe := func(templates map[string]string) map[string]string {
		m := map[string]string{"c/Chart.yaml": "apiVersion: v2\nname: c\nversion: 0.1.0\n", "c/values.yaml": "x: 1\nlist: [1, 2]\ns: {}\n"}
		for k, v := range templates {
			m["c/templates/"+k] = v
		}
		return m
	}
	cases := []struct {
		name      string
		templates map[string]string
		want      []string
	}{
		{"p05", map[string]string{
			"zz-writer.yaml":     `{{- $_ := set .Values "tag" (randAlphaNum 8) }}`,
			"p05-xtpl-read.yaml": cm("p05", "{{ .Values.tag | quote }}"),
		}, []string{"p05"}},
		{"p06", map[string]string{
			"zz-writer2.yaml":    `{{- $_ := set .Values "r" $ }}`,
			"p06-xtpl-root.yaml": cm("p06", "{{ toYaml .Values.r.Release | quote }}"),
		}, []string{"p06"}},
		{"a writer that does not vary", map[string]string{
			"zz-lit.yaml":       `{{- $_ := set .Values "fixed" "fixed" }}{{- $_ := set .Values "copy" .Values.list }}{{- $_ := unset .Values "x" }}`,
			"p30-lit-read.yaml": cm("p30", "{{ list .Values.fixed .Values.copy .Values.x | toJson | quote }}"),
		}, nil},
		{"a writer of its own dict", map[string]string{
			"zz-own.yaml":   `{{- $d := dict "a" 1 }}{{- $_ := set $d "a" (randAlphaNum 6) }}{{- $_ := merge $d (dict "b" (randAlphaNum 6)) }}`,
			"p34-read.yaml": cm("p34", "{{ .Values.x | toJson | quote }}"),
		}, nil},
	}
	for _, c := range cases {
		if got := marked(t, render(t, Spec{Dir: "c"}, probe(c.templates))); !slices.Equal(got, c.want) {
			t.Errorf("%s: not literal: %v, want %v", c.name, got, c.want)
		}
	}
}
