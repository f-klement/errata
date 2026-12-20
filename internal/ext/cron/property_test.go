package cron

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line of the job that writes it,
// whatever comments, blank lines, settings and blanks stand around the
// jobs: its text is the job's schedule with one space between the fields,
// its key the command and, in a system crontab, its condition the user.
// The jobs of a user crontab keep to what busybox crond reads as Vixie
// cron does: the day of month is *, and day of week 7 is never written.
func TestPropertyEveryValueLiesOnItsJobsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		system := rapid.Bool().Draw(t, "system")
		var b strings.Builder
		var want []string
		lines := rapid.IntRange(0, 12).Draw(t, "lines")
		for n := 1; n <= lines; n++ {
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{"", "# a comment", "  \t", "\t# 0 0 * * * no"}).Draw(t, "comment"))
			case 1:
				b.WriteString(rapid.SampledFrom([]string{"MAILTO=ops", "SHELL = /bin/sh", `PATH="/bin:/usr/bin"`}).Draw(t, "setting"))
			default:
				want = append(want, drawJob(t, &b, n, system))
			}
			b.WriteByte('\n')
		}
		spec := user
		if system {
			spec = `{"format": "system"}`
		}
		got := cells(ext.Extract(t, spec, accepttest.File("c", b.String())))
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// drawJob writes a job on line n of b and returns its cell.
func drawJob(t *rapid.T, b *strings.Builder, n int, system bool) string {
	blank := rapid.StringMatching(`[ \t]{1,3}`)
	b.WriteString(rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "indent"))
	var schedule string
	if rapid.IntRange(0, 4).Draw(t, "macro") == 0 {
		schedule = rapid.SampledFrom(macros).Draw(t, "macro name")
		b.WriteString(schedule)
	} else {
		texts := make([]string, len(timeFields))
		for i, f := range timeFields {
			texts[i] = drawField(t, f, system)
			if i > 0 {
				b.WriteString(blank.Draw(t, "blank"))
			}
			b.WriteString(texts[i])
		}
		schedule = strings.Join(texts, " ")
	}
	b.WriteString(blank.Draw(t, "blank"))
	cond := ""
	if system {
		u := rapid.StringMatching(`[a-z][a-z0-9_]{0,7}`).Draw(t, "user")
		b.WriteString(u + blank.Draw(t, "blank"))
		cond = " (user=" + u + ")"
	}
	command := rapid.StringMatching(`[a-z/.][a-z0-9/._ =>|&'"-]{0,20}[a-z0-9]`).Draw(t, "command")
	b.WriteString(command)
	return "c:" + strconv.Itoa(n) + "=" + schedule + " [" + command + "]" + cond
}

// drawField is a field's text: *, a value, a range, each maybe stepped
// where the grammar takes a step, in a list of one to three. A user
// crontab's day of month is *, and its day of week stops at 6.
func drawField(t *rapid.T, f field, system bool) string {
	if f.name == "day of month" && !system {
		return "*"
	}
	hi := f.hi
	if f.name == "day of week" && !system {
		hi = 6
	}
	parts := make([]string, rapid.IntRange(1, 3).Draw(t, "items"))
	for i := range parts {
		lo := rapid.IntRange(f.lo, hi).Draw(t, "lo")
		top := rapid.IntRange(lo, hi).Draw(t, "hi")
		step := "/" + strconv.Itoa(rapid.IntRange(1, 99).Draw(t, "step"))
		parts[i] = rapid.SampledFrom([]string{"*", "*" + step, valueText(t, f, lo), valueText(t, f, lo) + "-" + valueText(t, f, top), valueText(t, f, lo) + "-" + valueText(t, f, top) + step}).Draw(t, "item")
	}
	return strings.Join(parts, ",")
}

// valueText is n as a field writes it: a number, maybe with a leading 0
// when it has one digit, or, in a field with names, maybe its name in any
// case.
func valueText(t *rapid.T, f field, n int) string {
	if f.names != nil && n-f.lo < len(f.names) && rapid.Bool().Draw(t, "name") {
		name := f.names[n-f.lo]
		return rapid.SampledFrom([]string{name, strings.ToUpper(name), strings.ToUpper(name[:1]) + name[1:]}).Draw(t, "case")
	}
	s := strconv.Itoa(n)
	if n < 10 && rapid.Bool().Draw(t, "zero") {
		s = "0" + s
	}
	return s
}
