// Package report renders a check.Report, and the checks errata list prints.
// Each format of a run is one Reporter and each of a listing one Lister; the
// engine never knows which one runs.
package report

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
)

// Reporter writes a report in one output format.
type Reporter interface {
	Write(w io.Writer, r check.Report) error
}

// Formats lists the reporters by the name the --format flag accepts. Each
// one is made with errata's version, which a format that names the tool that
// wrote it records; the reporter does not ask the CLI for it.
var Formats = map[string]func(version string) Reporter{
	"text":  func(string) Reporter { return Text{} },
	"junit": func(string) Reporter { return JUnit{} },
	"sarif": func(v string) Reporter { return SARIF{Version: v} },
}

// FormatNames returns the accepted --format values in a stable order.
func FormatNames() []string {
	names := make([]string, 0, len(Formats))
	for n := range Formats {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Text is the human format. It prints each erratum, each unknown and each
// pending rule with its reason, then the counts and the coverage line, which
// it prints on every run; the counts name the pending rules only when there
// is one. When the report's skips or pending rules fail the run, the
// coverage line says so, since the counts before it would read as a pass.
// When a check names witnesses, the coverage line counts those that held,
// and a witness that did not is printed as id [witness name], an erratum or
// an unknown of its own.
// When a selection (errata check --scope or --only) chose the checks, the
// coverage line counts the checks it left out and names the flags, and a
// line under it names those checks for each scope.
// Under the coverage line it names each skipped check with its gap, each
// value that skip_not_literal left out, whatever the check's verdict (a rule
// that holds held on the values that were left), and the note of each rule
// that held with one. A program check sets no note: its output is printed
// only when it fails.
// A reason comes from the config file and a message from a repository file or
// a program's output, so the output goes to the terminal through
// QuoteControls: no file can move the cursor, rewrite a line, reorder one or
// set a link.
type Text struct{}

func (Text) Write(w io.Writer, r check.Report) error {
	var b strings.Builder
	writeFailures(&b, r.Results)
	writeSummary(&b, r)
	writeSkips(&b, r.Results)
	writeNotSelected(&b, r.NotSelected)
	writeLeftOut(&b, r.Results)
	writeNotes(&b, r.Results)
	_, err := io.WriteString(w, QuoteControls(b.String()))
	return err
}

// writeFailures writes each failed result and each pending one: its
// verdict, name and scope, the check's reason and the result's message,
// which for a pending rule starts with the reconciler's state, then a blank
// line.
func writeFailures(b *strings.Builder, results []check.Result) {
	for _, res := range results {
		if !res.Failed() && res.Verdict != check.VerdictPending {
			continue
		}
		fmt.Fprintf(b, "%s %s (%s)\n", strings.ToUpper(string(res.Verdict)), res.Name(), res.Check.Scope)
		writeIndented(b, "why:  ", res.Check.Reason)
		if res.Message != "" {
			writeIndented(b, "said: ", res.Message)
		}
		b.WriteString("\n")
	}
}

// writeSummary writes the run's counts on one line: errata, unknowns, the
// pending rules when any is, coverage, with the checks a selection left out
// when one chose them, the witnesses held when any ran, and whether a skip or
// a pending rule fails it.
func writeSummary(b *strings.Builder, r check.Report) {
	ran, skipped := r.Coverage()
	fmt.Fprintf(b, "%s, %d unknown", errataCount(len(r.Errata())), len(r.Unknowns()))
	if n := len(r.Pending()); n > 0 {
		fmt.Fprintf(b, ", %d pending", n)
	}
	fmt.Fprintf(b, ". Coverage: ran %d, skipped %d", ran, skipped)
	if r.Selection != "" {
		fmt.Fprintf(b, ", not selected %d by %s", len(r.NotSelected), r.Selection)
	}
	b.WriteString(".")
	if held, ran := r.WitnessesHeld(); ran > 0 {
		fmt.Fprintf(b, " %s held.", plural(held, "witness", "witnesses"))
	}
	if r.FailingSkips() > 0 {
		b.WriteString(" A skip fails this run.")
	}
	if r.FailingPending() > 0 {
		b.WriteString(" A pending rule fails this run.")
	}
	b.WriteString("\n")
}

// writeSkips writes a line for each skipped result, with its gap.
func writeSkips(b *strings.Builder, results []check.Result) {
	for _, res := range results {
		if res.Skipped() {
			fmt.Fprintf(b, "  skipped %s (%s): %s\n", res.Check.ID, res.Check.Scope, res.Gap)
		}
	}
}

// writeNotSelected writes a line for each scope of the checks a selection
// left out, naming each of them.
func writeNotSelected(b *strings.Builder, checks []check.Check) {
	for _, l := range notSelectedLines(checks) {
		fmt.Fprintf(b, "  %s\n", l)
	}
}

// notSelectedLines is a line for each scope of checks, in the order of
// check.Scopes, that names the checks of that scope: "not selected (live):
// a, b". An id is lower-case words and digits, so a line holds no text of
// the config but its ids.
func notSelectedLines(checks []check.Check) []string {
	var lines []string
	for _, s := range check.Scopes {
		var ids []string
		for _, c := range checks {
			if c.Scope == s {
				ids = append(ids, c.ID)
			}
		}
		if len(ids) > 0 {
			lines = append(lines, fmt.Sprintf("not selected (%s): %s", s, strings.Join(ids, ", ")))
		}
	}
	return lines
}

// writeLeftOut writes a line for each value skip_not_literal left out.
func writeLeftOut(b *strings.Builder, results []check.Result) {
	for _, res := range results {
		for _, f := range leftOut(res) {
			fmt.Fprintf(b, "  left out of %s (%s), not literal: %s\n", res.Check.ID, res.Check.Scope, where(f))
		}
	}
}

// writeNotes writes the note of each true result that has one.
func writeNotes(b *strings.Builder, results []check.Result) {
	for _, res := range results {
		if res.Verdict == check.VerdictTrue && res.Note != "" {
			writeIndented(b, fmt.Sprintf("note on %s (%s): ", res.Check.ID, res.Check.Scope), res.Note)
		}
	}
}

// QuoteControls writes every rune of s that a terminal acts on instead of
// showing, but a newline and a tab, and every byte that is not UTF-8, as the
// Go escape that names it: ESC as \x1b, CR as \r, NUL as \x00, CSI as \u009b,
// a right to left override as \u202e, a stray byte as \xff. Those runes are
// the ones check.ActedOn names. Raw, a file could hide a line, fake a
// verdict, open a link, or reorder a line so that it reads as something
// else. A CR before a newline is dropped, since a Windows line end shows
// nothing. A backslash is left as it is, so the escape and a file that
// spells it out read alike; the point is that neither reaches the terminal
// as a control.
func QuoteControls(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[0])
		case r == '\n' || r == '\t' || !check.ActedOn(r):
			b.WriteString(s[:size])
		default:
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		}
		s = s[size:]
	}
	return b.String()
}

// escapeActedOn rewrites each rune of b that a terminal acts on and that
// encoding/json and encoding/xml write raw, DEL and every rune above it that
// check.ActedOn names, with esc. Both encoders escape the C0 controls already and
// write valid UTF-8, and every byte outside a string or text is ASCII, so
// such a rune is always inside one, where an escape is allowed.
func escapeActedOn(b []byte, esc func(r rune) string) []byte {
	var out []byte
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r >= 0x7f && check.ActedOn(r) {
			if out == nil {
				out = append(make([]byte, 0, len(b)+16), b[:i]...)
			}
			out = append(out, esc(r)...)
		} else if out != nil {
			out = append(out, b[i:i+size]...)
		}
		i += size
	}
	if out == nil {
		return b
	}
	return out
}

func writeIndented(b *strings.Builder, label, text string) {
	pad := strings.Repeat(" ", len(label))
	for i, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if i == 0 {
			fmt.Fprintf(b, "  %s%s\n", label, line)
		} else {
			fmt.Fprintf(b, "  %s%s\n", pad, line)
		}
	}
}

// errataCount says "1 erratum" and "2 errata", as GLOSSARY.md does.
func errataCount(n int) string {
	if n == 1 {
		return "1 erratum"
	}
	return fmt.Sprintf("%d errata", n)
}

// leftOut lists the values skip_not_literal left out of res's comparison,
// each with the extractor that returned it, in the order the rule ran them.
func leftOut(res check.Result) []named {
	var out []named
	for _, x := range res.Extracted {
		for _, v := range x.LeftOut {
			out = append(out, named{value: v, extractor: x.Extractor})
		}
	}
	return out
}

// quoteValue is a value's text quoted as a rule's message quotes it, cut at
// valueLimit characters with a remark giving its length.
func quoteValue(text string) string {
	if head, cut := prefix(text, valueLimit); cut {
		return fmt.Sprintf("%q (cut: the value is %d bytes)", head, len(text))
	}
	return strconv.Quote(text)
}

// prefix is the first n characters of s, and whether that leaves any out. It
// reads only those characters, so a long s costs what its prefix costs. A
// byte that is not UTF-8 counts as one character, as it does in []rune(s).
func prefix(s string, n int) (string, bool) {
	end := 0
	for range n {
		if end == len(s) {
			return s, false
		}
		_, size := utf8.DecodeRuneInString(s[end:])
		end += size
	}
	return s[:end], end < len(s)
}

// where is a value quoted, with its file and line and its extractor, as a
// rule's message names it.
func where(f named) string {
	return fmt.Sprintf("%s at %s%s (%s)", quoteValue(f.value.Text), f.value.At, f.value.Notes(), f.extractor)
}
