//go:build ignore

// Command gen writes the cases the grafana kind's oracle provisions into
// Grafana, and merges what Grafana kept of them into the file the tests
// replay. From internal/ext/grafana/testdata/oracle:
//
//	go run gen.go cases <dir>              # write <dir>/<n>/ with each case's provisioning, dashboards and probes.json
//	sh oracle.sh <dir> >answers.txt        # in a pod of grafana/grafana:12.3.1, <dir> at /work/cases
//	go run gen.go merge <dir> answers.txt  # write grafana.json here
//
// The cases are seeded, so a run writes the same files. Each case is a
// Grafana instance. The first 60 are provisioning cases: three
// datasources, two dashboard providers each with a dashboard, and an
// alerting file of contact points, a policy and a rule group, whose strings
// are put together from tokens of plain text, $$, $NAME, ${NAME},
// $__env{}, a lone $ and the like. Grafana starts with FOO=bar and
// DOLLAR=$x in its environment. Each probe is a spec of the kind, the file
// it reads, and where its value shows in Grafana's HTTP API.
//
// The next 20 are dashboard cases (dashCases), seeded apart so the first
// 60 keep their files: four fixed datasources and two dashboards of schema
// version 27, whose panels name a datasource as a string, as an object's
// uid, through a datasource variable or a constant, or by "". Their probes
// ask which datasource Grafana resolves each panel to, by the panel's
// datasource as Grafana's v1beta1 dashboard API serves it, which runs the
// schema migration and turns a string into a provisioned datasource's uid.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// probe is one question about a case: the spec the kind reads, the file it
// reads it in, and where Grafana's API shows the value: an endpoint, the
// item of a list whose member at match is id, and the path below the item.
// Once merged, Value is what Grafana kept there, Absent says it kept
// nothing, and the case's Refused that Grafana did not load it.
type probe struct {
	Spec     string   `json:"spec"`
	File     string   `json:"file"`
	Endpoint string   `json:"endpoint"`
	Match    []string `json:"match,omitempty"`
	ID       string   `json:"id,omitempty"`
	Path     []string `json:"path"`
	Value    *string  `json:"value,omitempty"`
	Absent   bool     `json:"absent,omitempty"`
	// Panel, set on a dashboard case's probe, is the condition of the
	// panel's own datasource among the values a names spec lists; Value is
	// then the uid Grafana resolves it to, nil when the API leaves the
	// choice to the page (a datasource variable whose current value is no
	// datasource of its type), and Absent that the panel uses the default
	// datasource.
	Panel string `json:"panel,omitempty"`
}

// datasource is a datasource as Grafana's API lists it.
type datasource struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
	Type string `json:"type"`
}

// tcase is one case: its files by path below the case's directory, its
// probes, and whether Grafana refused to provision it.
type tcase struct {
	Files       map[string]string `json:"files"`
	Probes      []probe           `json:"probes"`
	Refused     bool              `json:"refused,omitempty"`
	Datasources []datasource      `json:"datasources,omitempty"`
}

// cases are the provisioning cases, and dashCases the dashboard cases
// numbered after them.
const (
	cases     = 60
	dashCases = 20
)

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) == 4 && os.Args[1] == "merge":
		check(merge(os.Args[2], os.Args[3]))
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

// tokens put strings together: each is plain text, or a $ form Grafana's
// expansion reads one way or another.
var tokens = []string{"w", "x.y", "$$", "$FOO", "${FOO}", "$__env{FOO}", "$", "$.", "$ ", "$1", "$-", "${}", "${FOO", "$UNSET", "{{ x }}", "$$$", "$$FOO", "$DOLLAR", "a$", "$FOO_x", "${FOO:-d}", "[[x]]", "$__env{UNSET}"}

// uidTokens keep a uid to letters, digits, - and _, which Grafana requires,
// whatever it expands them to.
var uidTokens = []string{"w", "$FOO", "${FOO}", "$__env{FOO}", "$UNSET", "x_1"}

// scalars are jsonData values: strings and the forms YAML types.
var scalars = []string{"010", "on", "1e3", "true", "1.50", "12", "yes", "0x1F", "~", "1_000", "-0", "0.5"}

// gen writes one case.
type gen struct {
	r      *rand.Rand
	n      int
	files  map[string]string
	probes []probe
}

// text is a string of one to three tokens of from, after a word of plain
// text when lead is set, double quoted.
func (g *gen) text(from []string, lead string) (string, string) {
	var b strings.Builder
	b.WriteString(lead)
	for range 1 + g.r.Intn(3) {
		b.WriteString(from[g.r.Intn(len(from))])
	}
	s := b.String()
	return s, strconv.Quote(s)
}

func writeCases(dir string) error {
	r := rand.New(rand.NewSource(315))
	for n := range cases {
		g := &gen{r: r, n: n, files: map[string]string{}}
		g.datasources()
		g.providers()
		g.alerting()
		if err := g.write(dir); err != nil {
			return err
		}
	}
	r = rand.New(rand.NewSource(3150))
	for n := cases; n < cases+dashCases; n++ {
		g := &gen{r: r, n: n, files: map[string]string{}}
		g.dashCase()
		if err := g.write(dir); err != nil {
			return err
		}
	}
	return nil
}

// write writes the case's files and its probes below dir.
func (g *gen) write(dir string) error {
	n := g.n
	{
		for path, data := range g.files {
			p := filepath.Join(dir, strconv.Itoa(n), path)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				return err
			}
		}
		out, err := json.MarshalIndent(tcase{Files: g.files, Probes: g.probes}, "", " ")
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, strconv.Itoa(n), "probes.json"), out, 0o644)
	}
}

// dashDatasources are a dashboard case's datasources: a name and a uid
// apart in case, a uid of digits, and two of one type.
const dashDatasources = `apiVersion: 1
datasources:
  - name: Mimir
    uid: mimir
    type: prometheus
    url: http://mimir
    isDefault: true
  - name: Other
    uid: other
    type: prometheus
    url: http://other
  - name: Loki
    uid: "0123"
    type: loki
    url: http://loki
  - name: Logs
    uid: logs
    type: loki
    url: http://logs
`

// refs are what a panel's datasource names: names, uids, one of neither,
// the empty one, and references to the case's variables.
var refs = []string{"Mimir", "mimir", "Other", "0123", "Loki", "logs", "gone", "", "$ds", "${ds}", "[[ds]]", "$c", "${c}"}

// varValues are what a variable's option, current value and constant
// hold: uids of either type and one of neither. A name is left out: which
// datasource the page picks for a variable's name, or for a constant that
// is empty, the API does not show.
var varValues = []string{"mimir", "other", "0123", "gone"}

// dashCase writes a dashboard case: the datasources, a provider of two
// directories, and a dashboard in each.
func (g *gen) dashCase() {
	g.files[ds] = dashDatasources
	var b strings.Builder
	b.WriteString("apiVersion: 1\nproviders:\n")
	for i := range 2 {
		fmt.Fprintf(&b, "  - name: p%d\n    folder: F%d\n    type: file\n    options:\n      path: /work/cases/%d/dash%d\n", i, i, g.n, i)
		g.dashResolved(i, fmt.Sprintf("c%d-x%d", g.n, i))
	}
	g.files["p/dashboards/prov.yaml"] = b.String()
}

// pick is a random member of from.
func (g *gen) pick(from []string) string { return from[g.r.Intn(len(from))] }

// dsVariable is a datasource variable named ds of type prometheus: no
// option, one or two, and a current value that is often the one option,
// sometimes another value, and sometimes left out.
func (g *gen) dsVariable() string {
	var opts []string
	for range g.r.Intn(3) {
		opts = append(opts, fmt.Sprintf(`{"text": "o", "value": %q}`, g.pick(varValues)))
	}
	v := `{"name": "ds", "type": "datasource", "query": "prometheus", "options": [` + strings.Join(opts, ", ") + `]`
	switch c := g.r.Intn(3); {
	case c == 0 && len(opts) == 1:
		v += `, "current": {"text": "o", "value": ` + strings.TrimSuffix(strings.SplitN(opts[0], `"value": `, 2)[1], "}") + `}`
	case c < 2:
		v += fmt.Sprintf(`, "current": {"text": "c", "value": %q}`, g.pick(varValues))
	}
	return v + "}"
}

// dashResolved writes the dashboard of directory i, of six panels whose
// datasources are written as a string or an object's uid, and a probe for
// each of which datasource Grafana resolves it to.
func (g *gen) dashResolved(i int, uid string) {
	file := fmt.Sprintf("dash%d/d.json", i)
	c := g.pick(varValues)
	vars := g.dsVariable() + ",\n    " + fmt.Sprintf(`{"name": "c", "type": "constant", "query": %q}`, c)
	var panels []string
	for j := range 6 {
		form, _ := json.Marshal(g.pick(refs))
		spec := `{"names": "panel_datasource_names"}`
		if g.r.Intn(2) == 0 {
			form = []byte(`{"type": "prometheus", "uid": ` + string(form) + `}`)
			spec = `{"names": "panel_datasource_uids"}`
		}
		panels = append(panels, fmt.Sprintf(`{"id": %d, "title": "P%d", "type": "timeseries", "gridPos": {"x": 0, "y": %d, "w": 6, "h": 4}, "datasource": %s}`, j+1, j, 4*j, form))
		g.probes = append(g.probes, probe{Spec: spec, File: file, Endpoint: "/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/" + uid, Path: []string{"spec", "panels", strconv.Itoa(j), "datasource"}, Panel: fmt.Sprintf("dashboard %q, panel %q", uid, "P"+strconv.Itoa(j))})
	}
	g.files[file] = fmt.Sprintf("{\n  \"uid\": %q,\n  \"title\": \"D%d\",\n  \"schemaVersion\": 27,\n  \"templating\": {\"list\": [\n    %s\n  ]},\n  \"panels\": [\n    %s\n  ]\n}\n", uid, i, vars, strings.Join(panels, ",\n    "))
}

// ds is the path of the datasource file.
const ds = "p/datasources/ds.yaml"

// datasources writes three datasources, each found again by its marker in
// jsonData, which holds no $.
func (g *gen) datasources() {
	var b strings.Builder
	b.WriteString("apiVersion: 1\ndatasources:\n")
	for i := range 3 {
		marker := fmt.Sprintf("c%d-d%d", g.n, i)
		_, name := g.text(tokens, "ds"+strconv.Itoa(i))
		_, uid := g.text(uidTokens, "u"+strconv.Itoa(i))
		_, url := g.text(tokens, "http://h/")
		_, user := g.text(tokens, "")
		_, db := g.text(tokens, "")
		_, s1 := g.text(tokens, "")
		_, l0 := g.text(tokens, "")
		_, deep := g.text(tokens, "")
		sc := scalars[g.r.Intn(len(scalars))]
		fmt.Fprintf(&b, "  - name: %s\n    type: prometheus\n    uid: %s\n    url: %s\n    user: %s\n    database: %s\n", name, uid, url, user, db)
		fmt.Fprintf(&b, "    jsonData:\n      marker: %s\n      s1: %s\n      sc: %s\n      list: [%s, %s]\n      nested: {deep: %s}\n", marker, s1, sc, l0, sc, deep)
		for _, p := range [][]string{{"name"}, {"uid"}, {"url"}, {"user"}, {"database"}, {"jsonData", "s1"}, {"jsonData", "sc"}, {"jsonData", "list", "0"}, {"jsonData", "list", "1"}, {"jsonData", "nested", "deep"}} {
			key := strings.Join(p, ".")
			key = strings.Replace(key, "list.0", "list[0]", 1)
			key = strings.Replace(key, "list.1", "list[1]", 1)
			g.probes = append(g.probes, probe{Spec: `{"key": "datasources[` + strconv.Itoa(i) + `].` + key + `"}`, File: ds, Endpoint: "/api/datasources", Match: []string{"jsonData", "marker"}, ID: marker, Path: p})
		}
	}
	g.files[ds] = b.String()
}

// providers writes two dashboard providers, each loading a directory of
// one dashboard, whose folder shows as the dashboard's folderTitle.
func (g *gen) providers() {
	var b strings.Builder
	b.WriteString("apiVersion: 1\nproviders:\n")
	for i := range 2 {
		_, name := g.text(tokens, "p"+strconv.Itoa(i))
		_, folder := g.text(tokens, "F")
		fmt.Fprintf(&b, "  - name: %s\n    folder: %s\n    type: file\n    options:\n      path: /work/cases/%d/dash%d\n", name, folder, g.n, i)
		uid := fmt.Sprintf("c%d-x%d", g.n, i)
		g.probes = append(g.probes, probe{Spec: `{"key": "providers[` + strconv.Itoa(i) + `].folder"}`, File: "p/dashboards/prov.yaml", Endpoint: "/api/search", Match: []string{"uid"}, ID: uid, Path: []string{"folderTitle"}})
		g.dashboard(i, uid)
	}
	g.files["p/dashboards/prov.yaml"] = b.String()
}

// dashboard writes the dashboard of provider i: its uid, its title, and
// three panels whose datasources are written each way, read back by uid.
func (g *gen) dashboard(i int, uid string) {
	file := fmt.Sprintf("dash%d/d.json", i)
	var panels []string
	for j := range 3 {
		s, _ := g.text(tokens, "")
		dsj, _ := json.Marshal(s)
		form := string(dsj)
		path := []string{"dashboard", "panels", strconv.Itoa(j), "datasource"}
		key := "panels[" + strconv.Itoa(j) + "].datasource"
		if g.r.Intn(2) == 0 {
			form = `{"type": "prometheus", "uid": ` + form + `}`
			path, key = append(path, "uid"), key+".uid"
		}
		panels = append(panels, fmt.Sprintf(`{"id": %d, "title": "P%d", "type": "timeseries", "datasource": %s}`, j+1, j, form))
		g.probes = append(g.probes, probe{Spec: `{"dashboard": "*", "key": "` + key + `"}`, File: file, Endpoint: "/api/dashboards/uid/" + uid, Path: path})
	}
	g.probes = append(g.probes, probe{Spec: `{"dashboard": "*", "key": "title"}`, File: file, Endpoint: "/api/dashboards/uid/" + uid, Path: []string{"dashboard", "title"}})
	g.files[file] = fmt.Sprintf("{\n  \"uid\": %q,\n  \"title\": \"D%d\",\n  \"panels\": [\n    %s\n  ]\n}\n", uid, i, strings.Join(panels, ",\n    "))
}

// al is the path of the alerting file.
const al = "p/alerting/a.yaml"

// alerting writes two contact points, a policy that routes to the first,
// and a rule group of one rule that queries the first datasource, whose
// uid it writes as the datasource file does.
func (g *gen) alerting() {
	var b strings.Builder
	b.WriteString("apiVersion: 1\ncontactPoints:\n")
	var first string
	for i := range 2 {
		n0, _ := g.text(tokens, "cp"+strconv.Itoa(i))
		name := strconv.Quote(n0 + "z")
		_, chat := g.text(tokens, "c")
		_, msg := g.text(tokens, "")
		if i == 0 {
			first = name
		}
		id := fmt.Sprintf("c%d_t%d", g.n, i)
		fmt.Fprintf(&b, "  - orgId: 1\n    name: %s\n    receivers:\n      - uid: %s\n        type: telegram\n        settings:\n          bottoken: x\n          chatid: %s\n          message: %s\n", name, id, chat, msg)
		for _, p := range [][]string{{"name"}, {"settings", "chatid"}, {"settings", "message"}} {
			key := "contactPoints[" + strconv.Itoa(i) + "]."
			if p[0] == "name" {
				key += "name"
			} else {
				key += "receivers[0].settings." + p[1]
			}
			g.probes = append(g.probes, probe{Spec: `{"key": "` + key + `"}`, File: al, Endpoint: "/api/v1/provisioning/contact-points", Match: []string{"uid"}, ID: id, Path: p})
		}
	}
	_, gb := g.text(tokens, "l")
	_, rgb := g.text(tokens, "m")
	fmt.Fprintf(&b, "policies:\n  - orgId: 1\n    receiver: %s\n    group_by: [%s]\n    routes:\n      - receiver: %s\n        group_by: [%s]\n        continue: true\n", first, gb, first, rgb)
	for _, c := range []struct {
		key  string
		path []string
	}{{"receiver", []string{"receiver"}}, {"group_by[0]", []string{"group_by", "0"}}, {"routes[0].receiver", []string{"routes", "0", "receiver"}}, {"routes[0].group_by[0]", []string{"routes", "0", "group_by", "0"}}} {
		g.probes = append(g.probes, probe{Spec: `{"key": "policies[0].` + c.key + `"}`, File: al, Endpoint: "/api/v1/provisioning/policies", Path: c.path})
	}
	_, group := g.text(tokens, "g")
	_, folder := g.text(tokens, "A")
	_, title := g.text(tokens, "T")
	_, label := g.text(tokens, "")
	_, ann := g.text(tokens, "")
	_, expr := g.text(tokens, "up")
	_, legend := g.text(tokens, "")
	dsUID := strings.SplitN(strings.SplitN(g.files[ds], "uid: ", 2)[1], "\n", 2)[0]
	rid := fmt.Sprintf("c%d_r", g.n)
	fmt.Fprintf(&b, "groups:\n  - orgId: 1\n    name: %s\n    folder: %s\n    interval: 1m\n    rules:\n      - uid: %s\n        title: %s\n        condition: B\n        for: 5m\n        labels: {l: %s}\n        annotations: {a: %s}\n", group, folder, rid, title, label, ann)
	fmt.Fprintf(&b, "        data:\n          - refId: A\n            relativeTimeRange: {from: 600, to: 0}\n            datasourceUid: %s\n            model: {refId: A, expr: %s, legendFormat: %s}\n", dsUID, expr, legend)
	b.WriteString("          - refId: B\n            datasourceUid: __expr__\n            model: {refId: B, type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [0]}}]}\n")
	for _, c := range []struct {
		key  string
		path []string
	}{{"name", []string{"ruleGroup"}}, {"rules[0].title", []string{"title"}}, {"rules[0].labels.l", []string{"labels", "l"}}, {"rules[0].annotations.a", []string{"annotations", "a"}}, {"rules[0].data[0].datasourceUid", []string{"data", "0", "datasourceUid"}}, {"rules[0].data[0].model.expr", []string{"data", "0", "model", "expr"}}, {"rules[0].data[0].model.legendFormat", []string{"data", "0", "model", "legendFormat"}}} {
		g.probes = append(g.probes, probe{Spec: `{"key": "groups[0].` + c.key + `"}`, File: al, Endpoint: "/api/v1/provisioning/alert-rules", Match: []string{"uid"}, ID: rid, Path: c.path})
	}
	g.probes = append(g.probes, probe{Spec: `{"key": "groups[0].folder"}`, File: al, Endpoint: "/api/folders", Match: []string{"__rulefolder"}, ID: rid, Path: []string{"title"}})
	g.files[al] = b.String()
}

// merge reads the oracle's answers, one block a case and endpoint headed
// "### <case> <endpoint>", and "### <case> refused" for a case Grafana did
// not provision, and writes grafana.json.
func merge(dir, answers string) error {
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	got := map[int]map[string]any{}
	refused := map[int]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var c int
	var ep string
	for sc.Scan() {
		line := sc.Text()
		if rest, ok := strings.CutPrefix(line, "### "); ok {
			cs, e, _ := strings.Cut(rest, " ")
			c, _ = strconv.Atoi(cs)
			ep = e
			if ep == "refused" {
				refused[c] = true
			}
			continue
		}
		if got[c] == nil {
			got[c] = map[string]any{}
		}
		dec := json.NewDecoder(strings.NewReader(line))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) == nil {
			got[c][ep] = v
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	var all []tcase
	for n := range cases + dashCases {
		data, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(n), "probes.json"))
		if err != nil {
			return err
		}
		var tc tcase
		if err := json.Unmarshal(data, &tc); err != nil {
			return err
		}
		tc.Refused = refused[n]
		if n >= cases && !tc.Refused {
			tc.Datasources = datasourcesOf(got[n])
		}
		for i := range tc.Probes {
			switch {
			case tc.Refused:
			case tc.Probes[i].Panel != "":
				resolve(&tc.Probes[i], got[n], tc.Datasources)
			default:
				answer(&tc.Probes[i], got[n])
			}
		}
		all = append(all, tc)
	}
	out, err := json.MarshalIndent(all, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile("grafana.json", append(out, '\n'), 0o644)
}

// answer sets p's value from the endpoints' replies of its case.
func answer(p *probe, replies map[string]any) {
	item := replies[p.Endpoint]
	if p.Match != nil && p.Match[0] == "__rulefolder" {
		item = ruleFolder(replies, p.ID)
	} else if p.Match != nil {
		item = find(item, p.Match, p.ID)
	}
	v := at(item, p.Path)
	switch t := v.(type) {
	case string:
		p.Value = &t
	case json.Number:
		s := string(t)
		p.Value = &s
	case bool:
		s := strconv.FormatBool(t)
		p.Value = &s
	default:
		p.Absent = true
	}
}

// datasourcesOf are the datasources Grafana's API lists in replies.
func datasourcesOf(replies map[string]any) []datasource {
	var out []datasource
	list, _ := replies["/api/datasources"].([]any)
	for _, it := range list {
		name, _ := at(it, []string{"name"}).(string)
		uid, _ := at(it, []string{"uid"}).(string)
		typ, _ := at(it, []string{"type"}).(string)
		out = append(out, datasource{name, uid, typ})
	}
	return out
}

// resolve sets the uid Grafana resolves the panel datasource of p to, as
// the v1beta1 dashboard API serves it: none for {}, which is the default
// datasource; for a reference to a variable, the variable's value, a
// constant's query, or the current value of a datasource variable when a
// datasource of its type has that uid, which the page keeps, and nil
// otherwise, where the page picks one the API does not show; then the uid of the datasource whose uid or name that is, or
// the text itself when there is none.
func resolve(p *probe, replies map[string]any, dss []datasource) {
	dash := replies[p.Endpoint]
	uid, _ := at(dash, append(slices.Clone(p.Path), "uid")).(string)
	if uid == "" {
		p.Absent = true
		return
	}
	if name := variable(uid); name != "" {
		v, ok := variableValue(dash, name, dss)
		if !ok {
			return
		}
		uid = v
	}
	for _, d := range dss {
		if d.UID == uid {
			p.Value = &d.UID
			return
		}
	}
	for _, d := range dss {
		if d.Name == uid {
			p.Value = &d.UID
			return
		}
	}
	p.Value = &uid
}

// variable is the name s refers to when s is one reference to a variable,
// and "" otherwise.
func variable(s string) string {
	for _, f := range [][2]string{{"$", ""}, {"${", "}"}, {"[[", "]]"}} {
		if rest, ok := strings.CutPrefix(s, f[0]); ok && strings.HasSuffix(rest, f[1]) {
			if name := strings.TrimSuffix(rest, f[1]); name != "" && !strings.ContainsAny(name, "${}[]") {
				return name
			}
		}
	}
	return ""
}

// variableValue is the value of the variable name of dash, as variable
// says, and whether there is one.
func variableValue(dash any, name string, dss []datasource) (string, bool) {
	list, _ := at(dash, []string{"spec", "templating", "list"}).([]any)
	for _, v := range list {
		if at(v, []string{"name"}) != name {
			continue
		}
		switch at(v, []string{"type"}) {
		case "constant":
			q, ok := at(v, []string{"query"}).(string)
			return q, ok && q != ""
		case "datasource":
			cur, _ := at(v, []string{"current", "value"}).(string)
			typ, _ := at(v, []string{"query"}).(string)
			for _, d := range dss {
				if d.UID == cur && d.Type == typ {
					return cur, true
				}
			}
		}
		return "", false
	}
	return "", false
}

// find is the item of the list v whose member at match is id.
func find(v any, match []string, id string) any {
	list, _ := v.([]any)
	for _, it := range list {
		if s, _ := at(it, match).(string); s == id {
			return it
		}
	}
	return nil
}

// ruleFolder is the folder of the rule rid, from the alert rules and the
// folders.
func ruleFolder(replies map[string]any, rid string) any {
	uid, _ := at(find(replies["/api/v1/provisioning/alert-rules"], []string{"uid"}, rid), []string{"folderUID"}).(string)
	return find(replies["/api/folders"], []string{"uid"}, uid)
}

// at is the value below v at path, nil when there is none.
func at(v any, path []string) any {
	for _, p := range path {
		switch t := v.(type) {
		case map[string]any:
			v = t[p]
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}
