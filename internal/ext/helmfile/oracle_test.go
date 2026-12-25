package helmfile

import (
	"cmp"
	"encoding/json"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what Helmfile
// v1.9.0 printed for it (testdata/oracle/oracle.sh asked it).
type oracleCase struct {
	Root       string            `json:"root"`
	Files      map[string]string `json:"files"`
	List       *string           `json:"list"`
	ListError  string            `json:"list_error"`
	Build      *string           `json:"build"`
	BuildError string            `json:"build_error"`
}

// listed is a release as `helmfile list --output json` prints it.
type listed struct {
	Name, Namespace, Chart, Version string
}

// oracleTally counts how the kind's reading compares with Helmfile's:
// agreements, refusals of what Helmfile reads, which cost a value and never
// give a wrong one, disagreements, each named, and the answers passed
// over, by why Helmfile failed past its reading.
type oracleTally struct {
	agree, overRefused int
	past               map[string]int
	wrong              []string
}

// oracleQuery is one question the replay asks of a case: the spec, and
// Helmfile's answer, the texts it gives in order, or refused.
type oracleQuery struct {
	spec    string
	want    []string
	refused bool
	// sorted is whether the order of want is Helmfile's listing order,
	// not the state's, so the replay compares the texts sorted.
	sorted bool
	// chart is whether the texts are charts, compared as paths when local.
	chart bool
	// past is why Helmfile failed past its reading in a command the answer
	// comes from, "" when it did not.
	past string
}

// pastReading are the marks of Helmfile's errors that come after it read
// the state, by why: fetching a chart, which the pod's network refuses,
// and executing a template, which the kind never does. An answer from a
// command that failed so says nothing of the reading, and the replay
// passes it over; the other command's answers of the case are judged.
var pastReading = map[string][]string{
	"fetching a chart":     {"dial tcp", "is corrupted", "invalid chart URL format", "invalid reference"},
	"executing a template": {"error calling", "executing \""},
}

// pastOf is why err, a command's error, came past Helmfile's reading of
// the state, "" when it did not.
func pastOf(err string) string {
	for why, marks := range pastReading {
		for _, m := range marks {
			if strings.Contains(err, m) {
				return why
			}
		}
	}
	return ""
}

// queries are the questions the replay asks of c. A release's version and
// namespace are list's answers. Its chart, values files, repositories and
// environments are build's: a release's chart is build's chartPath where
// it prints one, the chart Helmfile deploys once it applies the top
// chart:, so the replay witnesses the top chart rather than restating it.
func queries(t *testing.T, c oracleCase) []oracleQuery {
	t.Helper()
	listPast, buildPast := pastOf(c.ListError), pastOf(c.BuildError)
	var out []oracleQuery
	var rels []listed
	if c.List != nil {
		if err := json.Unmarshal([]byte(*c.List), &rels); err != nil {
			t.Fatalf("%s: %v", *c.List, err)
		}
	}
	var built *core.Node
	if c.Build != nil {
		docs, err := yaml.Parse([]byte(*c.Build))
		if err != nil {
			t.Fatalf("%s: %v", *c.Build, err)
		}
		if len(docs) > 0 {
			built = docs[0]
		}
	}
	for _, name := range []string{"web", "db", "basic"} {
		for _, f := range []string{"chart", "version", "namespace"} {
			q := oracleQuery{spec: `{"release":"` + name + `","field":"` + f + `"}`, refused: c.List == nil, sorted: true, chart: f == "chart", past: listPast}
			for _, r := range rels {
				v := map[string]string{"chart": r.Chart, "version": r.Version, "namespace": r.Namespace}[f]
				if r.Name == name && v != "" {
					q.want = append(q.want, v)
				}
			}
			if f == "chart" {
				// list refuses what build may print, such as two releases
				// Helmfile takes for one.
				q.want, q.refused, q.past = deployed(built, name), built == nil || c.List == nil, cmp.Or(listPast, buildPast)
			}
			out = append(out, q)
		}
		q := oracleQuery{spec: `{"release":"` + name + `","field":"values"}`, refused: built == nil, past: buildPast}
		for _, r := range members(built, "releases") {
			if strings.TrimSpace(text(field(r, "name"))) == name {
				q.want = append(q.want, valuePaths(field(r, "values"))...)
			}
		}
		out = append(out, q)
	}
	for _, name := range []string{"repo", "bitnami"} {
		q := oracleQuery{spec: `{"repository":"` + name + `","field":"url"}`, refused: built == nil, past: buildPast}
		for _, r := range members(built, "repositories") {
			if text(field(r, "name")) == name && text(field(r, "url")) != "" {
				q.want = append(q.want, text(field(r, "url")))
			}
		}
		out = append(out, q)
	}
	for _, name := range []string{"default", "prod", "dev"} {
		q := oracleQuery{spec: `{"environment":"` + name + `","field":"values"}`, refused: built == nil, past: buildPast}
		q.want = valuePaths(field(field(field(built, "environments"), name), "values"))
		out = append(out, q)
	}
	return out
}

// deployed is the charts Helmfile deploys for the releases named name, as
// build prints them: each one's chartPath, which build prints for a local
// chart and for every chart once it applies a top chart:, else its chart.
func deployed(built *core.Node, name string) []string {
	var out []string
	for _, r := range members(built, "releases") {
		if strings.TrimSpace(text(field(r, "name"))) != name {
			continue
		}
		if c := cmp.Or(text(field(r, "chartPath")), strings.TrimSpace(text(field(r, "chart")))); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// chartKey is a chart as the replay compares it: a local one as a clean
// path, which build's chartPath prints.
func chartKey(chart string) string {
	if strings.HasPrefix(chart, "./") || strings.HasPrefix(chart, "../") {
		return path.Clean(chart)
	}
	return chart
}

// members is the items of the list key of n.
func members(n *core.Node, key string) []*core.Node {
	if l := field(n, key); l != nil {
		return l.Items
	}
	return nil
}

// valuePaths are the values files of a values list, each a path from the
// root, as the kind gives one Helmfile reads at the case's root.
func valuePaths(l *core.Node) []string {
	var out []string
	if l == nil {
		return nil
	}
	for _, it := range l.Items {
		if it.Shape == core.Scalar && it.Type == core.TypeString {
			out = append(out, path.Clean(it.Text))
		}
	}
	return out
}

// judge compares the kind's reply to one query with Helmfile's answer. A
// literal value must be one Helmfile gives, and with no value marked not
// literal the kind must give every one Helmfile gives, in its order.
func (tl *oracleTally) judge(id string, q oracleQuery, r wire.ExtractReply) {
	if q.past != "" {
		tl.past[q.past]++
		return
	}
	var lit []string
	notLit := 0
	for _, v := range r.Values {
		switch {
		case v.NotLiteral:
			notLit++
		case q.chart:
			lit = append(lit, chartKey(*v.Text))
		default:
			lit = append(lit, *v.Text)
		}
	}
	if q.chart {
		for i, w := range q.want {
			q.want[i] = chartKey(w)
		}
	}
	switch {
	case r.Error != nil && q.refused:
		tl.agree++
	case r.Error != nil:
		tl.overRefused++
	case q.refused && len(lit) > 0:
		tl.wrong = append(tl.wrong, id+": Helmfile refuses the state, and the kind reads "+strings.Join(lit, ", "))
	case q.refused:
		tl.agree++
	case notLit == 0 && q.sorted && !slices.Equal(slices.Sorted(slices.Values(lit)), slices.Sorted(slices.Values(q.want))):
		tl.wrong = append(tl.wrong, id+": the kind reads ["+strings.Join(lit, ", ")+"], Helmfile ["+strings.Join(q.want, ", ")+"]")
	case notLit == 0 && !q.sorted && !slices.Equal(lit, q.want):
		tl.wrong = append(tl.wrong, id+": the kind reads ["+strings.Join(lit, ", ")+"], Helmfile ["+strings.Join(q.want, ", ")+"]")
	case notLit > 0 && !subset(lit, q.want):
		tl.wrong = append(tl.wrong, id+": the kind reads literal ["+strings.Join(lit, ", ")+"], not all of Helmfile's ["+strings.Join(q.want, ", ")+"]")
	default:
		tl.agree++
	}
}

// subset reports whether every text of a is one of b.
func subset(a, b []string) bool {
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

// The kind reads each generated case as Helmfile v1.9.0 does: no literal
// value Helmfile does not give, none missing where the kind marks none
// not literal, and no value from a state Helmfile refuses. A refusal of a
// state Helmfile reads costs a value, never a wrong one; the test names
// how many there are, and holds them under one in 30 agreements. An
// answer from a command Helmfile fails past reading, fetching a chart or
// executing a template, is passed over, and counted by why; the case's
// answers from the other command are judged. Planted breaks: inherit
// letting an earlier template's field win over a later one's; resolve
// skipping the top chart:; contexts leaving out the top kubeContext:.
func TestOracleHelmfileAgrees(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	// Every second case keeps the replay near half a minute; under the
	// race detector, every eighth.
	step := 2
	if extracttest.RaceEnabled {
		step = 8
	}
	tl := oracleTally{past: map[string]int{}}
	for i := 0; i < len(cases); i += step {
		c := cases[i]
		files := []wire.File{{Path: c.Root, Data: []byte(c.Files[c.Root])}}
		var context []string
		for name, text := range c.Files {
			if name != c.Root {
				files = append(files, wire.File{Path: name, Data: []byte(text)})
				context = append(context, name)
			}
		}
		for _, q := range queries(t, c) {
			spec := q.spec
			if len(context) > 0 {
				raw, _ := json.Marshal(context)
				spec = strings.TrimSuffix(spec, "}") + `,"context":` + string(raw) + "}"
			}
			tl.judge(c.Root+" case "+strconv.Itoa(i)+" "+q.spec, q, ext.Extract(t, spec, files...))
		}
	}
	for _, w := range tl.wrong {
		t.Error(w)
	}
	if tl.overRefused*30 > tl.agree {
		t.Errorf("the kind refuses %d answers Helmfile reads, against %d agreements: more than one in 30", tl.overRefused, tl.agree)
	}
	t.Logf("%d agree, %d refused where Helmfile reads; answers passed over, where Helmfile failed past reading: %d fetching a chart, %d executing a template",
		tl.agree, tl.overRefused, tl.past["fetching a chart"], tl.past["executing a template"])
}
