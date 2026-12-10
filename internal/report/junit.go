package report

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/f-klement/errata/internal/check"
)

// JUnit writes JUnit XML, which GitLab, GitHub Actions and Jenkins all render
// per check without a plugin. An erratum is a <failure>, an unknown is an
// <error> (JUnit's word for a test that could not run to a result), and a
// skipped check is <skipped> with its gap, so the CI view shows the coverage.
// When the report's skips fail the run, a skipped check is an <error> whose
// message is "skipped: " and its gap, so the suite's counts fail where the
// exit code does. A pending rule is <skipped> with a message that starts
// "pending: ", since the drift is no failure yet; when pending rules fail the run
// it is an <error> with that message.
// A rule that left not literal values out names each in <system-out>,
// whatever its verdict. A witness is a testcase of its own, id [witness
// name], which fails when the check held on it. A check that --scope or
// --only left out has no testcase; the suite's <properties> names the
// flags as errata.selection and the checks left out, in the config's
// order, as errata.not_selected, and a run of every check has no
// <properties>.
type JUnit struct{}

type junitSuite struct {
	XMLName  xml.Name `xml:"testsuite"`
	Name     string   `xml:"name,attr"`
	Tests    int      `xml:"tests,attr"`
	Failures int      `xml:"failures,attr"`
	Errors   int      `xml:"errors,attr"`
	Skipped  int      `xml:"skipped,attr"`
	// Properties comes before Cases, where the JUnit schemas of Ant and
	// Jenkins place it.
	Properties *junitProperties `xml:"properties,omitempty"`
	Cases      []junitCase      `xml:"testcase"`
}

type junitProperties struct {
	Property []junitProperty `xml:"property"`
}

type junitProperty struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// selectionProperties is the suite's properties for r's selection, nil
// when r has none.
func selectionProperties(r check.Report) *junitProperties {
	if r.Selection == "" {
		return nil
	}
	ids := make([]string, len(r.NotSelected))
	for i, c := range r.NotSelected {
		ids[i] = c.ID
	}
	return &junitProperties{Property: []junitProperty{
		{Name: "errata.selection", Value: r.Selection},
		{Name: "errata.not_selected", Value: strings.Join(ids, ", ")},
	}}
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      float64       `xml:"time,attr"`
	Failure   *junitProblem `xml:"failure,omitempty"`
	Error     *junitProblem `xml:"error,omitempty"`
	Skipped   *junitProblem `xml:"skipped,omitempty"`
	SystemOut string        `xml:"system-out,omitempty"`
}

type junitProblem struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

func (JUnit) Write(w io.Writer, r check.Report) error {
	s := junitSuite{Name: "errata", Tests: len(r.Results), Properties: selectionProperties(r)}
	for _, res := range r.Results {
		s.add(res, r.SkipsFail, r.PendingFails)
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(s); err != nil {
		return err
	}
	buf.WriteString("\n")
	// encoding/xml writes C1 controls and direction controls as they are,
	// and the file goes to stdout, so they are written as character
	// references, which XML 1.0 allows for each of them.
	_, err := w.Write(escapeActedOn(buf.Bytes(), func(r rune) string { return fmt.Sprintf("&#x%X;", r) }))
	return err
}

// add adds res as a test case, counted by its verdict: a skip as an error
// when skips fail the run, else as skipped, false as a failure, unknown as
// an error, and pending as an error when pending rules fail the run, else as
// skipped, each with a message that starts "pending: ".
func (s *junitSuite) add(res check.Result, skipsFail, pendingFails bool) {
	c := junitCase{
		Name:      res.Name(),
		Classname: "errata." + string(res.Check.Scope),
		Time:      res.Duration.Seconds(),
		SystemOut: leftOutText(res),
	}
	problem := &junitProblem{Message: res.Message, Body: res.Check.Reason}
	switch {
	case res.Skipped() && skipsFail:
		s.Errors++
		c.Error = &junitProblem{Message: "skipped: " + res.Gap, Body: res.Check.Reason}
	case res.Skipped():
		s.Skipped++
		c.Skipped = &junitProblem{Message: res.Gap}
	case res.Verdict == check.VerdictFalse:
		s.Failures++
		c.Failure = problem
	case res.Verdict == check.VerdictUnknown:
		s.Errors++
		c.Error = problem
	case res.Verdict == check.VerdictPending && pendingFails:
		s.Errors++
		c.Error = &junitProblem{Message: "pending: " + res.Message, Body: res.Check.Reason}
	case res.Verdict == check.VerdictPending:
		s.Skipped++
		c.Skipped = &junitProblem{Message: "pending: " + res.Message, Body: res.Check.Reason}
	}
	s.Cases = append(s.Cases, c)
}

// leftOutText is the test case's output that names the values
// skip_not_literal left out of res, empty when it left out none.
func leftOutText(res check.Result) string {
	left := leftOut(res)
	if len(left) == 0 {
		return ""
	}
	lines := []string{"skip_not_literal left out these values, which are not literal:"}
	for _, f := range left {
		lines = append(lines, "  "+where(f))
	}
	return strings.Join(lines, "\n")
}
