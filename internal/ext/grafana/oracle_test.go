package grafana

import (
	"encoding/json"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what Grafana
// 12.3.1 kept of each probe (testdata/oracle/oracle.sh asked it), and for
// a dashboard case the datasources Grafana lists.
type oracleCase struct {
	Files       map[string]string `json:"files"`
	Probes      []oracleProbe     `json:"probes"`
	Refused     bool              `json:"refused"`
	Datasources []struct {
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"datasources"`
}

// oracleProbe is a probe of a case: a spec, the file it reads, and
// Grafana's answer. A probe with a panel asks which datasource uid Grafana
// resolves that panel's datasource to: Value, nil when Grafana's API
// leaves it to the page, and Absent when the panel uses the default
// datasource.
type oracleProbe struct {
	Spec   string  `json:"spec"`
	File   string  `json:"file"`
	Value  *string `json:"value"`
	Absent bool    `json:"absent"`
	Panel  string  `json:"panel"`
}

// oracleTally counts how the kind's reading of the probes compares with
// Grafana's: agreements, values the kind marks not literal, refusals of a
// file Grafana loads, which cost a value and never give a wrong one, values
// the kind reads in a case Grafana refused to load, and disagreements, each
// named.
type oracleTally struct {
	agree, notLiteral, overRefused, inRefused int
	wrong                                     []string
	// resolved counts the agreements of the probes of a panel's datasource,
	// unanswered those Grafana's API leaves to the page, and pageLiteral
	// the literals the kind gives among those.
	resolved, unanswered, pageLiteral int
}

// replayOracle reads every probe of the cases as the kind does and tallies
// it against Grafana's answer.
func replayOracle(t *testing.T) oracleTally {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata", "oracle", "grafana.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var tally oracleTally
	for ci, c := range cases {
		for _, p := range c.Probes {
			r := ext.Extract(t, p.Spec, accepttest.File(p.File, c.Files[p.File]))
			where := "case " + strconv.Itoa(ci) + " " + p.File + " " + p.Spec
			if p.Panel != "" {
				r = ext.Extract(t, p.Spec, withSources(c, p.File)...)
				tally.panel(c, p, r, where+" "+p.Panel)
				continue
			}
			switch {
			case r.Error != nil && c.Refused:
				tally.agree++
			case r.Error != nil:
				tally.overRefused++
			case c.Refused:
				tally.inRefused++
			case len(r.Values) == 0 && (p.Absent || p.Value == nil):
				tally.agree++
			case len(r.Values) != 1:
				tally.wrong = append(tally.wrong, where+": the kind gives "+accepttest.JSON(shown(r))+", Grafana "+answerText(p.Value))
			case r.Values[0].NotLiteral:
				tally.notLiteral++
			case p.Value == nil || *r.Values[0].Text != *p.Value:
				tally.wrong = append(tally.wrong, where+": the kind gives "+strconv.Quote(*r.Values[0].Text)+" as literal, Grafana "+answerText(p.Value))
			default:
				tally.agree++
			}
		}
	}
	return tally
}

// withSources are the files of c a dashboard probe reads: the dashboard
// file and the case's provisioning files of datasources and of dashboard
// providers, which tell the kind the datasources a datasource variable may
// name and the organization the dashboard loads into.
func withSources(c oracleCase, file string) []wire.File {
	out := []wire.File{accepttest.File(file, c.Files[file])}
	names := slices.Sorted(maps.Keys(c.Files))
	for _, name := range names {
		if strings.HasPrefix(name, "p/datasources/") || strings.HasPrefix(name, "p/dashboards/") {
			out = append(out, accepttest.File(name, c.Files[name]))
		}
	}
	return out
}

// panel tallies the probe p of a panel's datasource: of the values the
// names spec lists, the one of the panel's own datasource. Grafana uses the
// default datasource where the kind lists none, and a literal value is the
// uid Grafana resolves to, or the name or uid of that datasource. A
// datasource variable whose current value is no datasource of its type
// Grafana's API leaves to the page, which the oracle does not run: the
// kind must mark such a probe's value not literal, and a literal there is
// wrong, since no file shows which datasource the page picks.
func (t *oracleTally) panel(c oracleCase, p oracleProbe, r wire.ExtractReply, where string) {
	var vs []wire.Value
	for _, v := range r.Values {
		if v.Condition != nil && *v.Condition == p.Panel {
			vs = append(vs, v)
		}
	}
	switch {
	case r.Error != nil && c.Refused:
		t.agree++
	case r.Error != nil:
		t.overRefused++
	case c.Refused:
		t.inRefused++
	case p.Value == nil && !p.Absent:
		t.unanswered++
		for _, v := range vs {
			if !v.NotLiteral {
				t.pageLiteral++
				t.wrong = append(t.wrong, where+": the kind gives "+strconv.Quote(*v.Text)+" as literal, where the page picks the datasource")
			}
		}
	case len(vs) == 0 && p.Absent:
		t.agree++
		t.resolved++
	case len(vs) != 1:
		t.wrong = append(t.wrong, where+": the kind gives "+accepttest.JSON(shown(r))+", Grafana resolves "+answerText(p.Value))
	case vs[0].NotLiteral:
		t.notLiteral++
	case p.Absent || uidOf(c, *vs[0].Text) != *p.Value:
		t.wrong = append(t.wrong, where+": the kind gives "+strconv.Quote(*vs[0].Text)+" as literal, Grafana resolves "+answerText(p.Value))
	default:
		t.agree++
		t.resolved++
	}
}

// uidOf is the uid of the datasource of c whose uid, or else whose name, is
// s, as Grafana resolves a datasource, and s when there is none.
func uidOf(c oracleCase, s string) string {
	for _, d := range c.Datasources {
		if d.UID == s {
			return s
		}
	}
	for _, d := range c.Datasources {
		if d.Name == s {
			return d.UID
		}
	}
	return s
}

// answerText is Grafana's answer in a message.
func answerText(v *string) string {
	if v == nil {
		return "keeps nothing"
	}
	return "keeps " + strconv.Quote(*v)
}

// The kind reads every probe of the cases testdata/oracle/gen.go wrote as
// Grafana 12.3.1 keeps it, or marks it not literal, or refuses it: a value
// it gives as literal is the one Grafana's API shows for every datasource
// field and jsonData value, dashboard provider folder, contact point name
// and setting, notification policy receiver and group_by, rule group name
// and folder, rule title, label, annotation, query datasourceUid and model,
// and dashboard panel datasource the cases hold. Of a dashboard case, the
// datasource a panel names, as a string, an object's uid, a variable or "",
// is the one Grafana's v1beta1 dashboard API resolves it to after the
// schema migration. It refuses none Grafana loads. Planted breaks:
// provisionMode expanding a rule's annotations; expand keeping $$;
// canonical letting 1.50 through; currentOption skipping the current
// value; addRef listing ""; typed skipping the datasource's type.
func TestTheKindAgreesWithGrafana(t *testing.T) {
	tally := replayOracle(t)
	for i, w := range tally.wrong {
		if i == 10 {
			t.Errorf("and %d more", len(tally.wrong)-10)
			break
		}
		t.Errorf("%s", w)
	}
	if tally.overRefused > 0 {
		t.Errorf("the kind refuses %d probes Grafana answers", tally.overRefused)
	}
	if tally.agree < 1000 {
		t.Errorf("only %d probes agree; the cases test too little", tally.agree)
	}
	if tally.resolved < 150 {
		t.Errorf("only %d panel datasources agree; the dashboard cases test too little", tally.resolved)
	}
	t.Logf("%d agree (%d of them panel datasources), %d not literal, %d left to the page (%d of them literal), %d refused where Grafana answers, %d read in a case Grafana refused, %d wrong", tally.agree, tally.resolved, tally.notLiteral, tally.unanswered, tally.pageLiteral, tally.overRefused, tally.inRefused, len(tally.wrong))
}
