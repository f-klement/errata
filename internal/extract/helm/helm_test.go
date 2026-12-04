package helm

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// parsers are the yaml reader's parsers, as the facade hands them.
var parsers = core.Parsers{Noted: yaml.ParseNoted}

// build is Build with those parsers.
func build(s Spec) (check.Extractor, error) { return Build(s, parsers) }

// values lists the values as "text@file:line", with a ! after a not
// literal value.
func values(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s%s@%s:%d", v.Text, mark, v.At.File, v.At.Line))
	}
	return strings.Join(out, " ")
}

// chartYAML is a Chart.yaml that names a chart.
const chartYAML = "apiVersion: v2\nname: api\nversion: 1.2.0\n"

// spec reads path in the values of the chart c, with the values files
// files, each a file of c, merged over its values.yaml.
func spec(path string, files ...string) Spec {
	var values []string
	for _, f := range files {
		values = append(values, "c/"+f)
	}
	return Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, Values: values, Path: path}
}

// read runs s in a repository of files, with c/Chart.yaml added unless
// files sets it, and returns its values or its error's message.
func read(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	if _, ok := files["c/Chart.yaml"]; !ok {
		files["c/Chart.yaml"] = chartYAML
	}
	got, err := extracttest.Run(t, build, s, extracttest.Repo(t, files))
	if err != nil {
		return "error: " + err.Error()
	}
	return values(got)
}

// Values files merge as helm template -f f1.yaml -f f2.yaml merges them,
// each value at the file and line that sets it. The chart's values.yaml
// and the two files below are those Helm 4.3 was run on, and each want is
// what it rendered: {"a":{"b":10,"x":null},"e":7,"g":[9],"h":{"i":1},
// "k":{"p":{"q":null}},"l":"keep","newtop":null}. Planted breaks: the
// files merged in the reverse order; a null kept where the chart sets the
// key; a list merged item by item.
func TestValuesMergeInHelmsOrder(t *testing.T) {
	files := map[string]string{
		"c/values.yaml": "a: {b: 1, c: 2}\nd: 3\ne: {f: 4}\ng: [1, 2]\nh: 5\nk: {m: {o: 1}}\nl: keep\n",
		"c/f1.yaml":     "a: {b: 10, x: null}\nd: null\nnewtop: null\ne: 7\ng: [9]\nk: {m: null, p: {q: null}}\n",
		"c/f2.yaml":     "a: {c: null}\nh: {i: 1}\n",
	}
	for path, want := range map[string]string{
		"a.b":    "10@c/f1.yaml:1",
		"a.c":    "",
		"a.x":    "null@c/f1.yaml:1",
		"a[*]":   "10@c/f1.yaml:1 null@c/f1.yaml:1",
		"d":      "",
		"e":      "7@c/f1.yaml:4",
		"e.f":    "",
		"g[*]":   "9@c/f1.yaml:5",
		"h.i":    "1@c/f2.yaml:2",
		"k.m":    "",
		"k.p.q":  "null@c/f1.yaml:6",
		"l":      "keep@c/values.yaml:7",
		"newtop": "null@c/f1.yaml:3",
		"$[*]":   "error: c/f2.yaml: the path selects a mapping at line 1, not a scalar; add [*] to take its members",
	} {
		if got := read(t, maps.Clone(files), spec(path, "f1.yaml", "f2.yaml")); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// A null in the chart's values.yaml removes its key, at any depth, unless a
// values file sets it; a null a values file writes where the chart sets a
// mapping removes it, and a later file's mapping takes the place of an
// earlier file's null. A mapping a values file writes over a chart's
// scalar keeps its nulls, since Helm coalesces no table there. Each is
// what Helm 4.3 rendered. Planted breaks: the chart's nulls kept; a null
// of an earlier file left to win over a later file's mapping; a values
// file's null over the chart's scalar kept as a null.
func TestNullsRemoveAsHelmRemovesThem(t *testing.T) {
	files := map[string]string{
		"c/values.yaml": "nl: null\ns: {t: null, w: 1}\nk: {m: null}\na: {b: 1, c: 2}\no: null\ne: 1\nr: 3\n",
		"c/g1.yaml":     "a: null\ns: {x: 1}\no: 5\nr: null\n",
		"c/g2.yaml":     "a: {b: 5}\ne: {f: null}\n",
	}
	for path, want := range map[string]string{
		"nl":   "",
		"s[*]": "1@c/values.yaml:2 1@c/g1.yaml:2",
		"k[*]": "",
		"a[*]": "5@c/g2.yaml:1 2@c/values.yaml:4",
		"o":    "5@c/g1.yaml:3",
		"e.f":  "null@c/g2.yaml:2",
		"r":    "",
	} {
		if got := read(t, maps.Clone(files), spec(path, "g1.yaml", "g2.yaml")); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	files = map[string]string{"c/values.yaml": "a: {b: 1}\n", "c/h1.yaml": "a: {b: 5}\n", "c/h2.yaml": "a: null\n"}
	if got := read(t, files, spec("a.b", "h1.yaml", "h2.yaml")); got != "" {
		t.Errorf("a null after a mapping: got %q, want nothing", got)
	}
}

// The documents of a values file merge in turn, as Helm 4.3 merges them,
// and a document that holds nothing adds nothing. Only the first document
// of a Chart.yaml is read, as Helm reads it. Planted break: only the first
// document of a values file read.
func TestDocumentsOfAFile(t *testing.T) {
	files := map[string]string{
		"c/values.yaml": "q: 0\n---\nq: 9\n",
		"c/d.yaml":      "a: 1\nb: {c: 1, d: 1}\n---\n---\na: 2\nb: {c: 2}\n",
	}
	for path, want := range map[string]string{
		"q":    "9@c/values.yaml:3",
		"a":    "2@c/d.yaml:5",
		"b[*]": "2@c/d.yaml:6 1@c/d.yaml:2",
	} {
		if got := read(t, maps.Clone(files), spec(path, "d.yaml")); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	files = map[string]string{"c/Chart.yaml": chartYAML + "---\nversion: 9.9.9\n"}
	s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "version"}
	if got, want := read(t, files, s), "1.2.0@c/Chart.yaml:3"; got != want {
		t.Errorf("Chart.yaml: got %q, want %q", got, want)
	}
}

// An alias's value is shared in the file, and a values file that changes
// it under one name leaves it as it was under the other. A merge key's
// members read as their own. Planted break: the merge writing into the
// chart's mapping in place.
func TestAliasesAreNotChangedByAMerge(t *testing.T) {
	files := map[string]string{
		"c/values.yaml": "a: &x {b: 1}\nc: *x\nd:\n  <<: *x\n  e: 2\n",
		"c/u.yaml":      "c: {b: 2}\n",
	}
	for path, want := range map[string]string{
		"a.b":  "1@c/values.yaml:1",
		"c.b":  "2@c/u.yaml:1",
		"d[*]": "2@c/values.yaml:5 1@c/values.yaml:1",
	} {
		if got := read(t, maps.Clone(files), spec(path, "u.yaml")); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// A chart with no values.yaml reads its values files alone; with none of
// either it has no values. A values file the spec lists must be there, and
// so must the Chart.yaml. A values file outside the chart's directory is
// named from the repository's root, as every file of a spec is. An empty values file is an empty
// mapping of that file. Planted breaks: a missing values file read as
// empty; the empty mapping given another file's index.
func TestFilesThatAreMissing(t *testing.T) {
	if got, want := read(t, map[string]string{"c/u.yaml": "a: 1\n"}, spec("a", "u.yaml")), "1@c/u.yaml:1"; got != want {
		t.Errorf("no values.yaml: got %q, want %q", got, want)
	}
	if got := read(t, map[string]string{}, spec("a")); got != "" {
		t.Errorf("no values at all: got %q", got)
	}
	if got := read(t, map[string]string{"c/values.yaml": "a: 1\n"}, spec("a", "u.yaml")); !strings.Contains(got, "read c/u.yaml") {
		t.Errorf("missing values file: got %q", got)
	}
	got, err := extracttest.Run(t, build, spec("a"), extracttest.Repo(t, map[string]string{"c/values.yaml": "a: 1\n"}))
	extracttest.WantError(t, err, "read c/Chart.yaml")
	if got != nil {
		t.Errorf("missing Chart.yaml: got %v", got)
	}
	if got := read(t, map[string]string{"c/e.yaml": ""}, spec("$", "e.yaml")); got != "error: c/e.yaml: the path selects a mapping at line 1, not a scalar; add [*] to take its members" {
		t.Errorf("an empty values file: got %q", got)
	}
	files := map[string]string{"charts/api/Chart.yaml": chartYAML, "env/prod.yaml": "a: 1\n"}
	s := Spec{OneFile: core.OneFile{File: "charts/api/Chart.yaml"}, Values: []string{"env/prod.yaml"}, Path: "a"}
	if got, want := read(t, files, s), "1@env/prod.yaml:1"; got != want {
		t.Errorf("values beside the chart: got %q, want %q", got, want)
	}
}

// from: chart reads the Chart.yaml, and from: lock the Chart.lock beside
// it, which must be there. Planted break: lock reading the Chart.yaml.
func TestChartAndLock(t *testing.T) {
	files := map[string]string{
		"c/Chart.yaml": chartYAML + "appVersion: \"2.0\"\ndependencies:\n- name: redis\n  version: ~17.3.0\n  repository: https://charts.example.org\n",
		"c/Chart.lock": "dependencies:\n- name: redis\n  repository: https://charts.example.org\n  version: 17.3.14\ndigest: sha256:0\n",
	}
	chart := func(from, path string) Spec {
		return Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: from, Path: path}
	}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{chart(FromChart, "version"), "1.2.0@c/Chart.yaml:3"},
		{chart(FromChart, "appVersion"), "2.0@c/Chart.yaml:4"},
		{chart(FromChart, "dependencies[?@.name == 'redis'].version"), "~17.3.0!@c/Chart.yaml:7"},
		{chart(FromLock, "dependencies[?@.name == 'redis'].version"), "17.3.14@c/Chart.lock:4"},
	} {
		if got := read(t, maps.Clone(files), c.s); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.s.From, c.s.Path, got, c.want)
		}
	}
	if got := read(t, map[string]string{}, chart(FromLock, "digest")); !strings.Contains(got, "read c/Chart.lock") {
		t.Errorf("missing Chart.lock: got %q", got)
	}
}

// A dependency's version that names no one release is not literal in a
// Chart.yaml and in a Chart.lock, and every dependency's version of a
// chart of apiVersion v1 is not literal, since Helm may take them from its
// requirements.yaml; the chart's own version is literal. A version with a
// build names no one release either. Planted breaks: ranged asking no
// version; the apiVersion not looked at; a version with a build taken as
// one release.
func TestADependencysRangeIsNotLiteral(t *testing.T) {
	deps := "dependencies:\n- name: a\n  version: 1.2.3\n- name: b\n  version: ^1.2.0\n"
	for _, c := range []struct {
		files map[string]string
		from  string
		want  string
	}{
		{map[string]string{"c/Chart.yaml": chartYAML + deps}, FromChart, "1.2.3@c/Chart.yaml:6 ^1.2.0!@c/Chart.yaml:8"},
		{map[string]string{"c/Chart.yaml": "apiVersion: v1\nname: api\nversion: 1.2.0\n" + deps}, FromChart, "1.2.3!@c/Chart.yaml:6 ^1.2.0!@c/Chart.yaml:8"},
		{map[string]string{"c/Chart.yaml": "apiVersion: v1\nname: api\nversion: 1.2.0\n", "c/Chart.lock": deps}, FromLock, "1.2.3@c/Chart.lock:3 ^1.2.0!@c/Chart.lock:5"},
		{map[string]string{"c/Chart.yaml": chartYAML + "dependencies:\n- name: a\n  version: 1.2.3+b\n"}, FromChart, "1.2.3+b!@c/Chart.yaml:6"},
	} {
		s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: c.from, Path: "dependencies[*].version"}
		if got := read(t, c.files, s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.from, got, c.want)
		}
	}
	s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "version"}
	if got := read(t, map[string]string{"c/Chart.yaml": chartYAML + deps}, s); got != "1.2.0@c/Chart.yaml:3" {
		t.Errorf("version: got %q", got)
	}
}

// The chart's own version is literal when it names one release, with a
// build or without (core.ChartVersion), as helm 4.3.2 keeps 1.2.3+b and
// v1.2.3 in .Chart.Version; it refuses abc and 1.2.3-01, and keeps 1.2
// and 01.2.3, which the mark errs on. appVersion is not a version Helm
// parses. Planted break: the version left unchecked.
func TestTheChartsVersionNamesOneRelease(t *testing.T) {
	for v, want := range map[string]string{
		"1.2.3": "1.2.3@c/Chart.yaml:3", "1.2.3+b": "1.2.3+b@c/Chart.yaml:3", "v1.2.3": "v1.2.3@c/Chart.yaml:3",
		"abc": "abc!@c/Chart.yaml:3", "1.2.3-01": "1.2.3-01!@c/Chart.yaml:3", "1.2": "1.2!@c/Chart.yaml:3",
		"01.2.3": "01.2.3!@c/Chart.yaml:3", "1.2.3+b+c": "1.2.3+b+c!@c/Chart.yaml:3",
	} {
		files := map[string]string{"c/Chart.yaml": "apiVersion: v2\nname: api\nversion: \"" + v + "\"\nappVersion: abc\n"}
		s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "version"}
		if got := read(t, files, s); got != want {
			t.Errorf("version %s: got %q, want %q", v, got, want)
		}
		s.Path = "appVersion"
		if got := read(t, files, s); got != "abc@c/Chart.yaml:4" {
			t.Errorf("appVersion beside %s: got %q", v, got)
		}
	}
}

// A spec that cannot read a chart is refused when it loads, by its reason.
// Planted breaks: each refusal's test taken out in turn.
func TestBuildRefuses(t *testing.T) {
	long := make([]string, maxValuesFiles+1)
	for i := range long {
		long[i] = "v.yaml"
	}
	one := func(f string) core.OneFile { return core.OneFile{File: f} }
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{OneFile: one("c/values.yaml"), Path: "a"}, `helm: file "c/values.yaml" is no Chart.yaml`},
		{Spec{OneFile: one("c"), Path: "a"}, `helm: file "c" is no Chart.yaml`},
		{Spec{OneFile: one("../c/Chart.yaml"), Path: "a"}, "outside the repository"},
		{Spec{OneFile: one("c/Chart.yaml"), From: "templates", Path: "a"}, `helm: from is "templates"; write values`},
		{Spec{OneFile: one("c/Chart.yaml"), From: FromChart, Values: []string{"v.yaml"}, Path: "a"}, "from: chart reads none; leave values out"},
		{Spec{OneFile: one("c/Chart.yaml"), From: FromLock, Values: []string{"v.yaml"}, Path: "a"}, "from: lock reads none"},
		{Spec{OneFile: one("c/Chart.yaml"), Values: long, Path: "a"}, "values lists 65 files, over the limit of 64"},
		{Spec{OneFile: one("c/Chart.yaml"), Values: []string{""}, Path: "a"}, "helm: values lists an empty file"},
		{Spec{OneFile: one("c/Chart.yaml"), Values: []string{"/etc/v.yaml"}, Path: "a"}, `helm: file "/etc/v.yaml" is outside the repository`},
		{Spec{OneFile: one("c/Chart.yaml"), Values: []string{"../v.yaml"}, Path: "a"}, `helm: file "../v.yaml" is outside the repository`},
		{Spec{OneFile: one("c/Chart.yaml")}, "helm: path is required"},
		{Spec{OneFile: one("c/Chart.yaml"), Path: "a["}, "helm: "},
	} {
		_, err := Build(c.s, parsers)
		extracttest.WantError(t, err, c.want)
	}
	_, err := Build(spec("a"), core.Parsers{})
	extracttest.WantError(t, err, "helm: errata was built without the YAML reader")
	if _, err := Build(Spec{OneFile: one("c/Chart.yaml"), Values: long[1:], Path: "a"}, parsers); err != nil {
		t.Errorf("%d values files: %v", maxValuesFiles, err)
	}
}

// A file that does not parse, a document that is no mapping, and a
// Chart.yaml that names nothing make the rule unknown, each naming the
// file; an empty values file is no values. Planted breaks: a list read as
// an empty mapping; an empty Chart.yaml read.
func TestFilesThatDoNotParse(t *testing.T) {
	for _, c := range []struct {
		files map[string]string
		s     Spec
		want  string
	}{
		{map[string]string{"c/u.yaml": "a: [\n"}, spec("a", "u.yaml"), "error: c/u.yaml: "},
		{map[string]string{"c/values.yaml": "- 1\n"}, spec("a"), "error: c/values.yaml: line 1: the document is a sequence, not a mapping of keys, which Helm refuses"},
		{map[string]string{"c/u.yaml": "a: 1\n---\nx\n"}, spec("a", "u.yaml"), "error: c/u.yaml: line 3: the document is a scalar, not a mapping of keys"},
		{map[string]string{"c/Chart.yaml": "# no chart\n"}, spec("a"), "error: c/Chart.yaml: the file's first document is empty, and Helm reads the chart's name and version from it"},
		{map[string]string{"c/Chart.yaml": "- 1\n"}, Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "a"}, "error: c/Chart.yaml: line 1: the document is a sequence"},
		{map[string]string{"c/values.yaml": "a: 1\n", "c/u.yaml": ""}, spec("a", "u.yaml"), "1@c/values.yaml:1"},
		{map[string]string{"c/Chart.lock": "~\n"}, Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromLock, Path: "a"}, ""},
	} {
		if got := read(t, c.files, c.s); !strings.HasPrefix(got, c.want) {
			t.Errorf("%v: got %q, want %q", c.files, got, c.want)
		}
	}
}

// A values file named as a template, such as values.yaml.tmpl, is one: a
// value that holds the engine's tags, or stands inside one of its blocks,
// is not literal, and the rest are. Planted break: the blocks not asked.
func TestTemplatedValuesAreNotLiteral(t *testing.T) {
	files := map[string]string{
		"c/values.yaml":      "a: 1\nb: 1\nc: 1\n",
		"c/values.yaml.tmpl": "a: \"{{ .x }}\"\n# {{ if .y }}\nb: 2\n# {{ end }}\nc: 3\n",
	}
	if got, want := read(t, files, spec("$[*]", "values.yaml.tmpl")), "{{ .x }}!@c/values.yaml.tmpl:1 2!@c/values.yaml.tmpl:3 3@c/values.yaml.tmpl:5"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A value of an ordinary values file that holds {{ is not literal, since
// a chart's tpl may render it; the same text in a Chart.yaml, which no
// template renders, is. Planted break: tpl asked of no value.
func TestAValueATemplateMayRenderIsNotLiteral(t *testing.T) {
	files := map[string]string{
		"c/Chart.yaml":  chartYAML + "description: \"{{ x }}\"\n",
		"c/values.yaml": "image: {tag: \"{{ .Chart.AppVersion }}\"}\nport: \"80\"\n",
	}
	for path, want := range map[string]string{"image.tag": "{{ .Chart.AppVersion }}!@c/values.yaml:1", "port": "80@c/values.yaml:2"} {
		if got := read(t, maps.Clone(files), spec(path)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "description"}
	if got, want := read(t, files, s), "{{ x }}@c/Chart.yaml:4"; got != want {
		t.Errorf("chart: got %q, want %q", got, want)
	}
}

// The files hold at most max_bytes in all, and the values the path selects
// too; a file past what the files before it left is refused by its
// reason. Planted break: each file held to max_bytes alone.
func TestMaxBytesHoldsTheFilesInAll(t *testing.T) {
	body := "a: " + strings.Repeat("x", 2000) + "\n"
	files := map[string]string{"c/values.yaml": body}
	s := spec("a")
	s.MaxBytes = int64(len(chartYAML) + len(body) - 1)
	if got := read(t, files, s); !strings.Contains(got, "the files of the chart the extractor reads hold at most max_bytes") {
		t.Errorf("got %q", got)
	}
	s.MaxBytes++
	if got := read(t, maps.Clone(files), s); got != strings.Repeat("x", 2000)+"@c/values.yaml:1" {
		t.Errorf("at the limit: got %q", got)
	}
	files = map[string]string{"c/values.yaml": "x: &a " + strings.Repeat("x", 100) + "\nl: [*a, *a, *a, *a]\n"}
	s = spec("l[*]")
	s.MaxBytes = 300
	if got := read(t, files, s); !strings.Contains(got, "c/values.yaml: the values the path selects hold more than 300 bytes in all") {
		t.Errorf("values over max_bytes: got %q", got)
	}
	s.MaxBytes = 400
	if got := read(t, maps.Clone(files), s); strings.HasPrefix(got, "error") {
		t.Errorf("values at max_bytes: got %q", got)
	}
}

// A path that selects more values than core.MaxValues is refused by that
// reason, naming the last file read.
func TestTooManyValues(t *testing.T) {
	files := map[string]string{"c/values.yaml": "a:\n" + strings.Repeat("- 1\n", core.MaxValues+1)}
	got := read(t, files, spec("a[*]"))
	if !strings.HasPrefix(got, "error: c/values.yaml: ") || !strings.Contains(got, "values") {
		t.Errorf("got %q", got)
	}
}

// A values file that is a link out of the repository is refused, as every
// reader refuses one.
func TestALinkOutIsRefused(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"c/Chart.yaml": chartYAML})
	outside := filepath.Join(t.TempDir(), "v.yaml")
	if err := os.WriteFile(outside, []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	extracttest.Symlink(t, outside, filepath.Join(root, "c", "values.yaml"))
	_, err := extracttest.Run(t, build, spec("a"), root)
	extracttest.WantError(t, err, "read c/values.yaml")
}

// Place keeps what decides the read, the values files in their order
// among it, and Resolve writes out the defaults. Planted break: Place
// sorting the values files.
func TestPlaceAndResolve(t *testing.T) {
	s := Spec{OneFile: core.OneFile{File: "c/./Chart.yaml", MaxBytes: 7}, Values: []string{"b/../z.yaml", "a.yaml"}, Path: "a"}
	p := Place(s)
	if p.File != "c/Chart.yaml" || p.MaxBytes != 0 || p.From != FromValues || strings.Join(p.Values, " ") != "z.yaml a.yaml" {
		t.Errorf("Place: %+v", p)
	}
	r := Resolve(Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, Values: s.Values})
	r.Values[0] = "changed"
	if r.MaxBytes != core.DefaultMaxBytes || r.From != FromValues || s.Values[0] != "b/../z.yaml" {
		t.Errorf("Resolve: %+v, and the spec's values are %v", r, s.Values)
	}
	if d := Describe(s); d.Label != "helm" || !d.NotLiteral {
		t.Errorf("Describe: %+v", d)
	}
}

// Helm reads its files with sigs.k8s.io/yaml, as YAML 1.1, and a plain
// scalar it reads as other text than the file writes is not literal: in a
// values file, a word it takes for a boolean, a number it writes back
// otherwise, and one with a tag other than !!str; in a Chart.yaml and a
// Chart.lock, also a number its string field writes back otherwise. The
// wants are what helm template 4.3.0 printed, {{ .Values.x }} and
// .Chart.AppVersion. A quoted scalar and a !!str one are what the file
// writes. Planted breaks: the check left out of values; the plain
// note ignored; Chart.yaml read as a values file.
func TestYAML11ScalarsAreNotLiteral(t *testing.T) {
	files := map[string]string{"c/values.yaml": "b: yes\no: On\nyv: y\noct: 0777\nh: 0x1F\nf: 1e3\ntag: 1.10\nbig: 1000000\n" +
		"port: 8080\nt: true\nq: \"yes\"\ns: !!str yes\ni: !!int 12\nv: 1.2.3\nfine: 0.123456789\n"}
	for path, want := range map[string]string{
		"b": "yes!@c/values.yaml:1", "o": "On!@c/values.yaml:2", "yv": "y!@c/values.yaml:3", "oct": "0777!@c/values.yaml:4",
		"h": "0x1F!@c/values.yaml:5", "f": "1e3!@c/values.yaml:6", "tag": "1.10!@c/values.yaml:7", "big": "1000000!@c/values.yaml:8",
		"port": "8080@c/values.yaml:9", "t": "true@c/values.yaml:10", "q": "yes@c/values.yaml:11", "s": "yes@c/values.yaml:12",
		"i": "12!@c/values.yaml:13", "v": "1.2.3@c/values.yaml:14", "fine": "0.123456789@c/values.yaml:15",
	} {
		if got := read(t, maps.Clone(files), spec(path)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	files = map[string]string{"c/Chart.yaml": "apiVersion: v2\nname: api\nversion: 1000000\nappVersion: 1.10\nkubeVersion: 0.123456789\ndescription: \"1.10\"\n"}
	for path, want := range map[string]string{
		"version": "1000000!@c/Chart.yaml:3", "appVersion": "1.10!@c/Chart.yaml:4", "kubeVersion": "0.123456789!@c/Chart.yaml:5", "description": "1.10@c/Chart.yaml:6",
	} {
		s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: path}
		if got := read(t, maps.Clone(files), s); got != want {
			t.Errorf("Chart.yaml %s: got %q, want %q", path, got, want)
		}
	}
	lock := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromLock, Path: "dependencies[*].repository"}
	if got, want := read(t, map[string]string{"c/Chart.lock": "dependencies:\n- {name: a, repository: 1.10}\n- {name: b, repository: '1.10'}\n"}, lock), "1.10!@c/Chart.lock:2 1.10@c/Chart.lock:3"; got != want {
		t.Errorf("Chart.lock: got %q, want %q", got, want)
	}
}

// A plain key YAML 1.1 renames, such as yes, which Helm reads as the key
// true, makes the rule unknown, naming its line, in a values file and in
// the Chart.yaml or Chart.lock the path reads; a quoted one is the key it
// writes. The Chart.yaml a values rule reads for its dependencies alone
// is not held to it. A key over lines, which errata cannot ask the loader
// about, is refused too, by that reason. Planted breaks: the keys not
// checked; the Chart.yaml of a values rule checked; a key that loads as
// none named as loading as "".
func TestKeysYAML11RenamesAreRefused(t *testing.T) {
	if got, want := read(t, map[string]string{"c/u.yaml": "a:\n  yes: 1\n"}, spec("a.yes", "u.yaml")), `error: c/u.yaml: line 2: Helm reads YAML 1.1, which makes the key "yes" the key "true", so no path names it as written; quote it: "yes"`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := read(t, map[string]string{"c/values.yaml": "a:\n  \"yes\": 1\n"}, spec("a.yes")), "1@c/values.yaml:2"; got != want {
		t.Errorf("a quoted key: got %q, want %q", got, want)
	}
	files := map[string]string{"c/Chart.yaml": chartYAML + "annotations: {on: x}\n", "c/values.yaml": "a: 1\n"}
	if got, want := read(t, maps.Clone(files), spec("a")), "1@c/values.yaml:1"; got != want {
		t.Errorf("a renamed key in the Chart.yaml of a values rule: got %q, want %q", got, want)
	}
	s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "version"}
	if got := read(t, files, s); !strings.Contains(got, `c/Chart.yaml: line 4: Helm reads YAML 1.1, which makes the key "on" the key "true"`) {
		t.Errorf("from: chart: got %q", got)
	}
	if got, want := read(t, map[string]string{"c/values.yaml": "a: 1\n? x\n\n  y\n: 2\n"}, spec("a")), `error: c/values.yaml: line 2: Helm reads YAML 1.1, and errata cannot tell what it makes of the key "x\ny"; quote it: "x\ny"`; got != want {
		t.Errorf("a key over lines: got %q, want %q", got, want)
	}
}

// Helm copies a chart's global over the global of each subchart it
// loads, listed in Chart.yaml, in a v1 chart's requirements.yaml, or in
// charts/ alone, and of the subcharts of those, so a value the chart
// writes under any global below the top one is not literal; one beside it
// under the subchart's key, and one under the top global, are. Each row
// is a shape helm 4.3.2 was run on: with global: {x: a} at the top, it
// gave a at each marked path. Planted breaks: global's own key not looked
// for below the top; the top global marked; the walk kept to the
// Chart.yaml's dependencies.
func TestAGlobalUnderASubchartIsNotLiteral(t *testing.T) {
	listed := chartYAML + "dependencies:\n- name: redis\n  version: 1.0.0\n- name: postgresql\n  alias: db\n  version: 1.0.0\n"
	for _, c := range []struct {
		name         string
		chart        string
		values, path string
		want         string
	}{
		{"listed", listed, "redis: {global: {x: b, t: {a: c}}}", "redis.global.t.a", "c!@c/values.yaml:2"},
		{"by its alias", listed, "db: {global: {x: b}}", "db.global.x", "b!@c/values.yaml:2"},
		{"beside the global", listed, "redis: {global: {x: b}, port: 1}", "redis.port", "1@c/values.yaml:2"},
		{"the top global", listed, "redis: {global: {x: b}}", "global.x", "a@c/values.yaml:1"},
		{"a global under the top one", listed, "redis: {}", "global.global.x", "g@c/values.yaml:1"},
		{"a chart in charts/ alone (p1)", chartYAML, "sub: {global: {x: b}, yy: c}", "sub.global.x", "b!@c/values.yaml:2"},
		{"requirements.yaml (p2)", "apiVersion: v1\nname: api\nversion: 1.2.0\n", "s2: {global: {x: b}}", "s2.global.x", "b!@c/values.yaml:2"},
		{"a nested subchart (p11)", chartYAML, "sub: {global: {x: b}, inner: {global: {x: c}}}", "sub.inner.global.x", "c!@c/values.yaml:2"},
		{"under a list", chartYAML, "subs: [{global: {x: b}}]", "subs[0].global.x", "b!@c/values.yaml:2"},
	} {
		files := map[string]string{"c/Chart.yaml": c.chart, "c/values.yaml": "global: {x: a, global: {x: g}}\n" + c.values + "\n"}
		if got := read(t, files, spec(c.path)); got != c.want {
			t.Errorf("%s: %s: got %q, want %q", c.name, c.path, got, c.want)
		}
	}
}

// Helm refuses a chart whose values set a key one of its Chart.yaml's
// dependencies takes its values under to anything but a mapping, as p9
// sub: scalar, so the value is not literal; helm 4.3.2 refused each shape
// below but the mapping. Planted breaks: a scalar let through; the
// dependency's key not looked up.
func TestAScalarUnderADependencysKeyIsNotLiteral(t *testing.T) {
	chart := chartYAML + "dependencies:\n- name: sub\n  version: 0.1.0\n"
	for _, c := range []struct{ values, path, want string }{
		{"sub: scalar\n", "sub", "scalar!@c/values.yaml:1"},
		{"sub: [a]\n", "sub[0]", "a!@c/values.yaml:1"},
		{"sub: {k: v}\n", "sub.k", "v@c/values.yaml:1"},
		{"other: scalar\n", "other", "scalar@c/values.yaml:1"},
	} {
		files := map[string]string{"c/Chart.yaml": chart, "c/values.yaml": c.values}
		if got := read(t, files, spec(c.path)); got != c.want {
			t.Errorf("%q %s: got %q, want %q", c.values, c.path, got, c.want)
		}
	}
	files := map[string]string{"c/Chart.yaml": chart, "c/values.yaml": "a: 1\n", "c/u.yaml": "sub: null\n"}
	if got := read(t, files, spec("sub", "u.yaml")); got != "null!@c/u.yaml:1" {
		t.Errorf("a user's null: got %q", got)
	}
}

// The values of a chart in a charts/ directory beside a Chart.yaml are
// refused, naming the parent, since the parent's values override them;
// its Chart.yaml and Chart.lock, which the parent leaves as they are, are
// read. With no Chart.yaml above, a charts/ directory is a directory of
// charts. Planted breaks: the parent not looked for; every from refused.
func TestASubchartsValuesAreRefused(t *testing.T) {
	files := map[string]string{"p/Chart.yaml": chartYAML, "p/charts/redis/Chart.yaml": chartYAML + "appVersion: 7.2.4\n", "p/charts/redis/values.yaml": "a: 1\n",
		"p/charts/redis/Chart.lock": "dependencies:\n- {name: common, version: 2.1.0}\n"}
	s := Spec{OneFile: core.OneFile{File: "p/charts/redis/Chart.yaml"}, Path: "a"}
	want := "error: helm: p/charts/redis/Chart.yaml is a subchart of the chart p/Chart.yaml, whose values override its own; read the parent's values with file: p/Chart.yaml and, before the path, the subchart's alias in the parent's dependencies or else the name its Chart.yaml gives, as in <name>.image.tag"
	if got := read(t, maps.Clone(files), s); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	chart := Spec{OneFile: s.OneFile, From: FromChart, Path: "appVersion"}
	if got, want := read(t, maps.Clone(files), chart), "7.2.4@p/charts/redis/Chart.yaml:4"; got != want {
		t.Errorf("from: chart: got %q, want %q", got, want)
	}
	lock := Spec{OneFile: s.OneFile, From: FromLock, Path: "dependencies[*].version"}
	if got, want := read(t, maps.Clone(files), lock), "2.1.0@p/charts/redis/Chart.lock:2"; got != want {
		t.Errorf("from: lock: got %q, want %q", got, want)
	}
	delete(files, "p/Chart.yaml")
	if got, want := read(t, files, s), "1@p/charts/redis/values.yaml:1"; got != want {
		t.Errorf("no parent: got %q, want %q", got, want)
	}
}

// A Chart.yaml or a Chart.lock is its first document, even an empty one
// or a null, as Helm reads it: Helm 4.3 refused a chart whose Chart.yaml
// starts with ~ or --- null and a --- with "chart.metadata.name is
// required", and a lock's records nothing. Planted breaks: the first
// document that holds something read; a null first document read past.
func TestChartAndLockAreTheirFirstDocument(t *testing.T) {
	for _, first := range []string{"---\n---\n", "~\n---\n", "--- null\n---\n"} {
		files := map[string]string{"c/Chart.yaml": first + chartYAML}
		s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromChart, Path: "version"}
		if got, want := read(t, files, s), "error: c/Chart.yaml: the file's first document is empty"; !strings.HasPrefix(got, want) {
			t.Errorf("%q: got %q, want %q", first, got, want)
		}
	}
	for _, first := range []string{"--- # c\n---\n", "~\n---\n"} {
		files := map[string]string{"c/Chart.lock": first + "dependencies:\n- {name: a, version: 1.0.0}\n"}
		s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, From: FromLock, Path: "dependencies[*].version"}
		if got := read(t, files, s); got != "" {
			t.Errorf("Chart.lock %q: got %q, want nothing", first, got)
		}
	}
}

// A user's null below the top, over a null of the chart's, stays, since
// Helm removes the chart's nulls before it coalesces; at the top it
// removes the key, as Helm 4.3 rendered: {"nest":{"a":null,"b":1}}.
// Planted break: the null removed at every depth.
func TestANestedNullOverANullStays(t *testing.T) {
	files := map[string]string{"c/values.yaml": "nest: {a: null, b: 1}\nx: {z: {a: null}}\ntop: null\n", "c/u.yaml": "nest: {a: null}\nx: {z: {a: null}}\ntop: null\n"}
	for path, want := range map[string]string{
		"nest[*]": "null@c/u.yaml:1 1@c/values.yaml:1",
		"x.z.a":   "null@c/u.yaml:2",
		"top":     "",
	} {
		if got := read(t, maps.Clone(files), spec(path, "u.yaml")); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// A line of a values file that starts with --- and holds more than a
// comment is refused, as Helm's splitter of documents refuses it; a ---
// with a comment splits. Planted break: the check left out.
func TestASeparatorThatHoldsMoreIsRefused(t *testing.T) {
	for body, want := range map[string]string{
		"x: 1\n--- {y: 2}\n": `error: c/u.yaml: line 2: the line starts a document and holds "{y: 2}" after its ---, which Helm refuses`,
		"x: 1\n----\n":       `error: c/u.yaml: line 2: the line starts a document and holds "-" after its ---`,
		"x: 1\n--- # c\n":    "1@c/u.yaml:1",
	} {
		if got := read(t, map[string]string{"c/u.yaml": body}, spec("x", "u.yaml")); !strings.HasPrefix(got, want) {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}
