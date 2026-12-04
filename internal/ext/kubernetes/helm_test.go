package kubernetes

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"

	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
)

// tgz is a chart archive of m, a map of path to text.
func tgz(t *testing.T, m map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for p, d := range m {
		if err := tw.WriteHeader(&tar.Header{Name: p, Mode: 0o644, Size: int64(len(d)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(d)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// An object of a subchart vendored as an archive is at the chart's
// Chart.yaml, since errata sent no file of the template's path. Planted
// break: helmObjects keeping the template's path for every object.
func TestAnArchivedSubchartsObjectIsAtTheChart(t *testing.T) {
	deps := chartYAML + "dependencies:\n- {name: redis, version: 1.0.0, repository: https://charts.example.com}\n"
	got := render(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml": deps,
		"c/charts/redis-1.0.0.tgz": tgz(t, map[string]string{
			"redis/Chart.yaml":         "apiVersion: v2\nname: redis\nversion: 1.0.0\n",
			"redis/templates/sts.yaml": "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: redis}\n",
		}),
	})
	if len(got) != 1 || !strings.Contains(got["c/Chart.yaml"], "kind: StatefulSet") {
		t.Errorf("the archived subchart's object is not at c/Chart.yaml: %v", got)
	}
}

// A subchart's values are held to its own values.schema.json: the
// parent's values for it that break the schema are refused, with the
// subchart named, and values that meet it render. Planted break:
// validateSchemas not reading the subcharts.
func TestASubchartsValuesMeetItsSchema(t *testing.T) {
	deps := chartYAML + "dependencies:\n- {name: redis, version: 1.0.0, repository: https://charts.example.com}\n"
	m := func(replicas string) map[string]string {
		return map[string]string{
			"c/Chart.yaml":                      deps,
			"c/values.yaml":                     "redis: {replicas: " + replicas + "}\n",
			"c/charts/redis/Chart.yaml":         "apiVersion: v2\nname: redis\nversion: 1.0.0\n",
			"c/charts/redis/values.schema.json": `{"properties": {"replicas": {"type": "integer"}}}`,
			"c/charts/redis/templates/sts.yaml": "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: redis}\nspec: {replicas: {{ .Values.replicas }}}\n",
		}
	}
	refused(t, Spec{Dir: "c"}, m("many"), "redis:\n")
	if got := render(t, Spec{Dir: "c"}, m("3"))["c/charts/redis/templates/sts.yaml"]; !strings.Contains(got, "replicas: 3") {
		t.Errorf("the subchart renders %q", got)
	}
}

// Values of another type than common.Values are refused, not let through
// unchecked, so a Helm that changes the type cannot drop the schema check.
// Planted break: checkValues returning nil for values it cannot read.
func TestValuesErrataCannotHoldToTheSchemaAreRefused(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "c"}, Schema: []byte(`{"type": "object"}`)}
	err := checkValues(c, common.Values{"Values": map[string]any{"a": 1}})
	if err == nil || !strings.Contains(err.Error(), "the chart's values are a map[string]interface {}") {
		t.Errorf("checkValues of a plain map = %v", err)
	}
	if err := checkValues(c, common.Values{"Values": common.Values{"a": 1}}); err != nil {
		t.Errorf("checkValues of common.Values = %v", err)
	}
}

// A chart is loaded as helm install loads a directory: a file the chart's
// .helmignore matches, a file under a directory it matches and a hidden
// file under templates (Helm's default rule) are left out, so their
// templates render nothing and .Files.Glob does not find them; a
// .helmignore Helm cannot read is refused. Planted breaks: chartFiles
// keeping every file; the defaults not added; a directory rule not read
// for the files it holds.
func TestWhatHelmIgnoresIsNotLoaded(t *testing.T) {
	cm := func(n string) string { return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + n + "}\n" }
	m := map[string]string{
		"c/Chart.yaml":           chartYAML,
		"c/.helmignore":          "# drafts\ntemplates/skip.yaml\n*.bak\nold/\n",
		"c/templates/keep.yaml":  cm("keep") + "data: {files: \"{{ range $p, $_ := .Files.Glob \"**\" }}{{ $p }} {{ end }}\"}\n",
		"c/templates/skip.yaml":  cm("skip"),
		"c/templates/.hide.yaml": cm("hide"),
		"c/templates/old/x.yaml": cm("old"),
		"c/conf/a.ini":           "a",
		"c/conf/a.bak":           "b",
		"c/old/c.ini":            "c",
	}
	got := render(t, Spec{Dir: "c"}, m)
	if len(got) != 1 || !strings.Contains(got["c/templates/keep.yaml"], "files: '.helmignore conf/a.ini '") {
		t.Errorf("errata renders what helm install leaves out: %v", got)
	}
	m["c/.helmignore"] = "conf/**\n"
	refused(t, Spec{Dir: "c"}, m, "c/.helmignore: double-star (**) syntax is not supported")
}

// A file is read without a leading UTF-8 byte order mark, as helm install
// reads a chart's directory: a file read through .Files and a template
// that each start with one render as Helm renders them. Planted break:
// chartFiles keeping the mark.
func TestAByteOrderMarkIsTrimmed(t *testing.T) {
	got := render(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml":          chartYAML,
		"c/templates/keep.yaml": "\xef\xbb\xbfapiVersion: v1\nkind: ConfigMap\nmetadata: {name: keep}\ndata: {app: {{ .Files.Get \"conf/a.ini\" | b64enc | quote }}}\n",
		"c/conf/a.ini":          "\xef\xbb\xbfa\n",
	})
	if k := got["c/templates/keep.yaml"]; !strings.Contains(k, "app: YQo=") || strings.Contains(k, "not-literal") {
		t.Errorf("not what helm template renders (app: YQo=, literal): %v", got)
	}
}
