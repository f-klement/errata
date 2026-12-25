//go:build ignore

// Command gen writes the cases the helmfile kind's oracle asks Helmfile
// about, and merges Helmfile's answers into cases.json, which the tests
// replay. From internal/ext/helmfile/testdata/oracle:
//
//	go run gen.go cases <dir>              # write <dir>/<n>/ with each case's files
//	sh oracle.sh <dir> >answers.txt        # in a pod with Helmfile v1.9.0
//	go run gen.go merge <dir> answers.txt  # write cases.json here
//
// The cases are seeded, so a run writes the same files. Each case is a
// state file, helmfile.yaml or helmfile.yaml.gotmpl, at the case's root,
// with the bases, values files and local charts it names; Helmfile's
// answers are what `helmfile --file <state> list --output json` and
// `helmfile --file <state> build` print, or that it refuses the state.
// The cases give releases kube contexts, of their own, from the top
// kubeContext:, helmDefaults and the default environment, so that two
// releases of one name are told apart or refused as Helmfile does, and
// inherit up to two templates, so that the order in which Helmfile merges
// them shows.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// tcase is one case: its files by path, the state file among them, and
// Helmfile's answers once merged.
type tcase struct {
	Root  string            `json:"root"`
	Files map[string]string `json:"files"`
	// List and Build are what Helmfile printed, nil when it refused the
	// state; ListError and BuildError are its message then.
	List       *string `json:"list,omitempty"`
	ListError  string  `json:"list_error,omitempty"`
	Build      *string `json:"build,omitempty"`
	BuildError string  `json:"build_error,omitempty"`
}

const count = 2000

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) == 4 && os.Args[1] == "merge":
		check(merge(os.Args[3]))
	default:
		fmt.Fprintln(os.Stderr, "usage: go run gen.go cases <dir> | merge <dir> <answers>")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// all is every case, in order.
func all() []tcase {
	r := rand.New(rand.NewSource(94))
	var out []tcase
	for range count {
		out = append(out, genCase(r))
	}
	return out
}

func writeCases(dir string) error {
	for i, c := range all() {
		d := filepath.Join(dir, strconv.Itoa(i))
		for name, text := range c.Files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(d, name)), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(d, name), []byte(text), 0o644); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(d, "root.txt"), []byte(c.Root+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// merge reads answers, lines of "<case> <list|build> <ok|refused> <base64>",
// into the cases and writes cases.json.
func merge(answers string) error {
	cases := all()
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 3 {
			continue
		}
		i, err := strconv.Atoi(parts[0])
		if err != nil || i >= len(cases) {
			return fmt.Errorf("a line names no case: %q", sc.Text())
		}
		out := ""
		if len(parts) == 4 {
			b, err := base64.StdEncoding.DecodeString(parts[3])
			if err != nil {
				return err
			}
			out = string(b)
		}
		c := &cases[i]
		switch {
		case parts[1] == "list" && parts[2] == "ok":
			c.List = &out
		case parts[1] == "list":
			c.ListError = lastLine(out)
		case parts[1] == "build" && parts[2] == "ok":
			c.Build = &out
		default:
			c.BuildError = lastLine(out)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cases, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile("cases.json", append(data, '\n'), 0o644)
}

// lastLine is the last line of text that is not blank, Helmfile's error.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

// pick is one of xs.
func pick[T any](r *rand.Rand, xs ...T) T { return xs[r.Intn(len(xs))] }

// names are the releases' and repositories' names a case draws from.
var names = []string{"web", "db", "web", " web", "{{ \"web\" }}"}

// genCase is one case.
func genCase(r *rand.Rand) tcase {
	c := tcase{Root: "helmfile.yaml", Files: map[string]string{}}
	gotmpl := r.Intn(3) == 0
	if gotmpl {
		c.Root += ".gotmpl"
	}
	var parts []string
	if r.Intn(3) == 0 {
		parts = append(parts, genEnvironments(r, c.Files))
	}
	var head strings.Builder
	if r.Intn(5) == 0 {
		head.WriteString(genBase(r, c.Files))
	}
	if r.Intn(4) == 0 {
		head.WriteString(genRepositories(r))
	}
	if r.Intn(8) == 0 {
		head.WriteString(pick(r, "namespace: forced\n", "chart: repo/forced\n", "chart: ./charts/forced\n", "namespace: ''\n"))
	}
	if r.Intn(8) == 0 {
		head.WriteString(pick(r, "kubeContext: one\n", "helmDefaults:\n  kubeContext: a\n", "kubeContext: ''\n"))
	}
	if r.Intn(4) == 0 {
		head.WriteString(genTemplates(r))
	}
	parts = append(parts, head.String()+genReleases(r, c.Files, gotmpl))
	if r.Intn(5) == 0 {
		parts = append(parts, genReleases(r, c.Files, gotmpl))
	}
	if r.Intn(10) == 0 {
		parts = append(parts, genEnvironments(r, c.Files))
	}
	sep := "---\n"
	if r.Intn(10) == 0 {
		sep = "--- \n"
	}
	c.Files[c.Root] = mutate(r, strings.Join(parts, sep))
	for _, chart := range []string{"web", "forced"} {
		if strings.Contains(c.Files[c.Root], "./charts/"+chart) {
			c.Files["charts/"+chart+"/Chart.yaml"] = "apiVersion: v2\nname: " + chart + "\nversion: 0.1.0\n"
		}
	}
	return c
}

// mutate sometimes breaks text the way a user's typo would.
func mutate(r *rand.Rand, text string) string {
	switch r.Intn(25) {
	case 0:
		return strings.Replace(text, "version:", "verison:", 1)
	case 1:
		return strings.Replace(text, "  chart:", "  chart:\n    - x", 1)
	case 2:
		return strings.ReplaceAll(text, "\n", "\r\n")
	case 3:
		return strings.Replace(text, "  wait: true", "  wait: maybe", 1)
	}
	return text
}

// genEnvironments is an environments part, with the values files it names.
func genEnvironments(r *rand.Rand, files map[string]string) string {
	var b strings.Builder
	b.WriteString("environments:\n")
	for _, e := range pickN(r, []string{"default", "prod", "dev"}) {
		b.WriteString("  " + e + ":\n")
		if r.Intn(4) == 0 {
			b.WriteString("    kubeContext: " + pick(r, "ctx", "a") + "\n")
		}
		b.WriteString("    values:\n")
		for range r.Intn(3) {
			v := pick(r, "env/"+e+".yaml", "env/common.yaml", "./env/x.yaml")
			files[strings.TrimPrefix(v, "./")] = "{}\n"
			b.WriteString("      - " + v + "\n")
		}
		if r.Intn(3) == 0 {
			b.WriteString("      - inline: 1\n")
		}
		if r.Intn(5) == 0 {
			b.WriteString("    mergeStrategy: " + pick(r, "fallback", "override") + "\n")
		}
	}
	return b.String()
}

// pickN is a few of xs, at least one, in order.
func pickN(r *rand.Rand, xs []string) []string {
	var out []string
	for _, x := range xs {
		if r.Intn(2) == 0 {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		out = append(out, xs[0])
	}
	return out
}

// genBase is a bases key, with the base it names.
func genBase(r *rand.Rand, files map[string]string) string {
	name := pick(r, "base.yaml", "bases/base.yaml", "base.yaml.gotmpl")
	var b strings.Builder
	if r.Intn(2) == 0 {
		b.WriteString(genEnvironments(r, files))
	}
	if r.Intn(2) == 0 {
		b.WriteString(genRepositories(r))
	}
	if r.Intn(2) == 0 {
		b.WriteString(genTemplates(r))
	}
	if r.Intn(2) == 0 {
		b.WriteString("releases:\n- name: basic\n  chart: repo/basic\n  version: 0.0.1\n  values:\n  - v/base.yaml\n")
	}
	if b.Len() == 0 {
		b.WriteString("helmDefaults:\n  wait: true\n")
	}
	files[name] = b.String()
	files["v/base.yaml"] = "{}\n"
	files["bases/v/base.yaml"] = "{}\n"
	return "bases:\n- " + name + "\n"
}

// genRepositories is a repositories key.
func genRepositories(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString("repositories:\n")
	for range 1 + r.Intn(2) {
		b.WriteString("- name: " + pick(r, "repo", "bitnami", "repo") + "\n")
		b.WriteString("  url: " + pick(r, "https://charts.example.com", "'{{ \"https://t.example\" }}'", "registry.example.com/charts") + "\n")
		if r.Intn(4) == 0 {
			b.WriteString("  oci: true\n")
		}
	}
	return b.String()
}

// genTemplates is a templates key of two templates, common and other,
// sometimes with defaultInherit naming one of them.
func genTemplates(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString("templates:\n  common: &common\n")
	genTemplate(r, &b, "repo/tpl", "9.9.9", "tplns", "v/tpl.yaml")
	b.WriteString("  other:\n")
	genTemplate(r, &b, "repo/other", "8.8.8", "otherns", "v/other.yaml")
	if r.Intn(4) == 0 {
		b.WriteString("defaultInherit: " + pick(r, "common", "other") + "\n")
	}
	return b.String()
}

// genTemplate is the fields of one template: its chart, and sometimes a
// version, a namespace, a kube context and a values file.
func genTemplate(r *rand.Rand, b *strings.Builder, chart, version, namespace, values string) {
	b.WriteString("    chart: " + pick(r, chart, "repo/web") + "\n")
	if r.Intn(2) == 0 {
		b.WriteString("    version: " + pick(r, version, "'1.0.0'") + "\n")
	}
	if r.Intn(2) == 0 {
		b.WriteString("    namespace: " + namespace + "\n")
	}
	if r.Intn(4) == 0 {
		b.WriteString("    kubeContext: " + pick(r, "a", "b") + "\n")
	}
	if r.Intn(2) == 0 {
		b.WriteString("    values:\n    - " + values + "\n")
	}
	if r.Intn(3) == 0 {
		b.WriteString("    wait: true\n")
	}
}

// genReleases is a releases key of one to three releases.
func genReleases(r *rand.Rand, files map[string]string, gotmpl bool) string {
	var b strings.Builder
	b.WriteString("releases:\n")
	for range 1 + r.Intn(3) {
		b.WriteString(genRelease(r, gotmpl))
	}
	return b.String()
}

// genRelease is one release.
func genRelease(r *rand.Rand, gotmpl bool) string {
	var lines []string
	add := func(s string) { lines = append(lines, s) }
	add("- name: " + quoteName(pick(r, names...)))
	if r.Intn(8) != 0 {
		add("  chart: " + pick(r, "repo/web", "bitnami/nginx", "./charts/web", "oci://registry.example.com/charts/web", "' repo/web '", "''"))
	}
	if r.Intn(4) != 0 {
		add("  version: " + pick(r, "1.2.3", "1.10", "'1.10'", "~1.2.0", "' 2.0.0 '", "''", "~", "true", "2024-01-01", "'{{ \"3.0.0\" }}'", "[1]"))
	}
	if r.Intn(3) == 0 {
		add("  namespace: " + pick(r, "web", "'{{ .Environment.Name }}'", "' spaced '", "''"))
	}
	if r.Intn(4) == 0 {
		add("  kubeContext: " + pick(r, "a", "b", "'{{ \"a\" }}'", "''"))
	}
	if r.Intn(5) == 0 {
		add("  inherit:\n" + pick(r, "  - template: common", "  - template: other", "  - template: common\n  - template: other", "  - template: other\n  - template: common") + pick(r, "", "\n    except: [values]"))
	}
	if r.Intn(8) == 0 {
		add("  <<: *common")
	}
	if r.Intn(3) == 0 {
		add("  values:")
		for range 1 + r.Intn(3) {
			add("  - " + pick(r, "values/web.yaml", "./values/db.yaml", "values/*.yaml", "values/{{ .Release.Name }}.yaml", "git::https://example.com/v.git@x.yaml?ref=main", "../outside.yaml"))
		}
		if r.Intn(3) == 0 {
			add("  - replicas: 2")
		}
	}
	if r.Intn(10) == 0 {
		add("  valuesPathPrefix: values/")
	}
	if r.Intn(6) == 0 {
		add("  wait: true")
	}
	if gotmpl {
		lines = templated(r, lines)
	}
	return strings.Join(lines, "\n") + "\n"
}

// quoteName writes a name so that YAML reads it as written.
func quoteName(n string) string {
	if strings.ContainsAny(n, " {") {
		return "'" + n + "'"
	}
	return n
}

// templated wraps some of a release's lines in Go template constructs, as
// a .gotmpl state writes them.
func templated(r *rand.Rand, lines []string) []string {
	var out []string
	for i, l := range lines {
		switch r.Intn(10) {
		case 0:
			if i > 0 && !strings.HasPrefix(l, "  - ") {
				out = append(out, "  {{- if true }}", l, "  {{- end }}")
				continue
			}
		case 1:
			if i > 0 && !strings.HasPrefix(l, "  - ") {
				out = append(out, "  {{- if false }}", l, "  {{- else }}", strings.Replace(l, ": ", ": {{ \"x\" }}", 1), "  {{- end }}")
				continue
			}
		case 2:
			out = append(out, l+" {{/* note */}}")
			continue
		case 3:
			out = append(out, "  {{ $v := 1 }}", l)
			continue
		case 4:
			if i > 0 && !strings.HasPrefix(l, "  - ") {
				out = append(out, "  {{ \"wait: true\" }}", l)
				continue
			}
		}
		out = append(out, l)
	}
	return out
}
