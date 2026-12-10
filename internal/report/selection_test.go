package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
)

// notSelected are checks a selection left out, of two scopes, in the
// config's order, with live before repo, so a line per scope in the order
// of check.Scopes is not the config's order.
var notSelected = []check.Check{
	{ID: "synced", Scope: check.ScopeLive, Reason: "r"},
	{ID: "lint", Scope: check.ScopeRepo, Reason: "r"},
	{ID: "pinned", Scope: check.ScopeLive, Reason: "r"},
}

// A run of a selection counts the checks it left out on the coverage line,
// after the skips and before the witnesses, names the flags, and names the
// checks under it by scope. A skip under SkipsFail still fails the run, and
// the checks left out are not skips. Planted breaks: the count left off
// the line; the lines in the config's order rather than by scope.
func TestTextNamesTheChecksNotSelected(t *testing.T) {
	rep := check.Report{Results: []check.Result{sample.Results[0], sample.Results[3]}, SkipsFail: true,
		Selection: "--scope repo --scope applied", NotSelected: notSelected}
	var buf bytes.Buffer
	if err := (Text{}).Write(&buf, rep); err != nil {
		t.Fatal(err)
	}
	want := `0 errata, 0 unknown. Coverage: ran 1, skipped 1, not selected 3 by --scope repo --scope applied. A skip fails this run.
  skipped owner (applied): no installed plugin provides predict: errata-ext-kube is not installed; install it with errata plugin install kube
  not selected (repo): lint
  not selected (live): synced, pinned
`
	if got := buf.String(); got != want {
		t.Fatalf("text output differs.\ngot:\n%s\nwant:\n%s", got, want)
	}
	if rep.FailingSkips() != 1 {
		t.Fatalf("FailingSkips = %d, want the one skip and none of the checks not selected", rep.FailingSkips())
	}
}

// A selection that left nothing out still says it was one, so the line
// never reads as a run of the whole config by chance. Without a selection
// the line is as it was.
func TestTextSaysASelectionThatLeftNothingOut(t *testing.T) {
	var buf bytes.Buffer
	if err := (Text{}).Write(&buf, check.Report{Results: sample.Results[:1], Selection: "--only ok"}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "0 errata, 0 unknown. Coverage: ran 1, skipped 0, not selected 0 by --only ok.\n" {
		t.Fatalf("a selection of every check prints %q", got)
	}
}

// SARIF names the selection in a note of its own, first among the
// notifications, with no rule, since the checks left out have none; the
// file validates. The short form cuts the list of ids and keeps the count.
// A run with no selection has no such note. Planted breaks: the note left
// out; a rule named for it.
func TestSARIFNamesTheChecksNotSelected(t *testing.T) {
	rep := check.Report{Results: []check.Result{sarifSample.Results[0]}, Selection: "--scope repo", NotSelected: notSelected}
	b := writeSARIF(t, rep)
	if errs := loadSchema(t).validate(b); len(errs) > 0 {
		t.Fatalf("output breaks the schema:\n%s", strings.Join(errs, "\n"))
	}
	notes := decodeSARIF(t, b).Runs[0].Invocations[0].Notifications
	if len(notes) != 1 {
		t.Fatalf("notifications = %+v, want the selection's alone", notes)
	}
	want := "--scope repo left 3 checks of the config out of the run: not selected (repo): lint; not selected (live): synced, pinned"
	if n := notes[0]; n.Level != "note" || n.Message.Text != want || n.Rule != nil {
		t.Fatalf("selection notification = %+v, want a note %q with no rule", n, want)
	}

	many := make([]check.Check, 100)
	for i := range many {
		many[i] = check.Check{ID: "a-long-check-id", Scope: check.ScopeLive}
	}
	_, short := selectionNotes(check.Report{Selection: "--scope repo", NotSelected: many})
	if !strings.HasPrefix(short.Message.Text, "--scope repo left 100 checks of the config out of the run: not selected (live): a-long") || len(short.Message.Text) > 2*shortLimit {
		t.Fatalf("short selection note = %q, want the count kept and the list cut", short.Message.Text)
	}

	if notes := decodeSARIF(t, writeSARIF(t, check.Report{Results: []check.Result{sarifSample.Results[0]}})).Runs[0].Invocations[0].Notifications; len(notes) != 0 {
		t.Fatalf("a run of every check has notifications %+v", notes)
	}
}

// JUnit names the selection in the suite's properties, before the
// testcases, with the checks left out in the config's order, and has no
// testcase for them; a run with no selection has no <properties>. Planted
// break: the properties not set.
func TestJUnitNamesTheChecksNotSelected(t *testing.T) {
	var buf bytes.Buffer
	rep := check.Report{Results: sample.Results[:1], Selection: "--scope repo", NotSelected: notSelected}
	if err := (JUnit{}).Write(&buf, rep); err != nil {
		t.Fatal(err)
	}
	want := `  <properties>
    <property name="errata.selection" value="--scope repo"></property>
    <property name="errata.not_selected" value="synced, lint, pinned"></property>
  </properties>
  <testcase `
	if got := buf.String(); !strings.Contains(got, want) || strings.Count(got, "<testcase ") != 1 {
		t.Fatalf("JUnit of a selection:\n%s\nwant the properties\n%s\nand one testcase", got, want)
	}
	buf.Reset()
	if err := (JUnit{}).Write(&buf, check.Report{Results: sample.Results[:1]}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "<properties>") {
		t.Fatalf("JUnit of a run of every check has properties:\n%s", buf.String())
	}
}

// The listing of a selection counts and names the checks left out after
// the count, and its JSON names their ids under not_selected, an empty list
// without a selection. Planted break: not_selected written as null.
func TestListNamesTheChecksNotSelected(t *testing.T) {
	checks := listChecks()[:1]
	var buf bytes.Buffer
	l := Listing{Checks: checks, Required: []string{"p"}, Selection: "--only p", NotSelected: notSelected}
	if err := (ListText{}).WriteList(&buf, l); err != nil {
		t.Fatal(err)
	}
	tail := "1 check: 0 rules, 1 program check; required lists every one; not selected 3 by --only p.\n  not selected (repo): lint\n  not selected (live): synced, pinned\n"
	if !strings.HasSuffix(buf.String(), tail) {
		t.Fatalf("listing ends\n%s\nwant\n%s", buf.String(), tail)
	}
	buf.Reset()
	if err := (ListJSON{}).WriteList(&buf, l); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(buf.String(), "\"not_selected\": [\n    \"synced\",\n    \"lint\",\n    \"pinned\"\n  ]\n}\n") {
		t.Fatalf("JSON ends\n%s", buf.String())
	}
	if got := listDocument(t, checks)["not_selected"]; got == nil || len(got.([]any)) != 0 {
		t.Fatalf("not_selected without a selection = %#v, want an empty list", got)
	}
}
