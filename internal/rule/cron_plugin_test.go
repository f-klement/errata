package rule

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/ext/cron"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The cron plugin returns a crontab's schedules as text, and cron_interval
// reads them: "one cron parser" means every schedule the plugin returns,
// cron_interval reads as Vixie cron 4.1 does, or refuses. depguard keeps the
// plugin from importing this package, and leaves test files out, so this
// test joins the two. Planted breaks: the plugin's refusal of 5/15 removed;
// cron_interval's step loop stopping one value early, which the field
// check finds where few draws give evenly spaced runs.

// fataler is what pluginSchedules needs of a test, so a *rapid.T can call
// it too.
type fataler interface {
	Helper()
	Fatalf(format string, args ...any)
}

// pluginSchedules is the text of each value the cron plugin returns for a
// crontab of format holding data: none when it refuses the file.
func pluginSchedules(t fataler, format, data string) []string {
	t.Helper()
	req, err := json.Marshal(wire.ExtractRequest{
		Protocol: wire.Protocol, Op: wire.OpExtract,
		Spec:   json.RawMessage(`{"format": "` + format + `"}`),
		Files:  []wire.File{{Path: "c", Data: []byte(data)}},
		Values: map[string][]wire.Value{}, MaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatalf("%v", err)
	}
	out, err := cron.Respond(req)
	if err != nil {
		t.Fatalf("%s: %v", req, err)
	}
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the reply %s: %v", out, err)
	}
	var texts []string
	for _, v := range reply.Values {
		texts = append(texts, *v.Text)
	}
	return texts
}

// cronJob is the crontab line of schedule in format, with a user in a
// system crontab.
func cronJob(format, schedule string) string {
	if format == "system" {
		return schedule + " root x\n"
	}
	return schedule + " x\n"
}

// sameInterval fails t unless cron_interval reads schedule as want, or
// refuses it when want is 0.
func sameInterval(t fataler, schedule string, want time.Duration) {
	t.Helper()
	got, err := cronInterval(schedule)
	switch {
	case want == 0 && err == nil:
		t.Fatalf("cron_interval reads %q as %s, and Vixie cron runs it at uneven gaps", schedule, got)
	case want != 0 && (err != nil || got != want):
		t.Fatalf("cron_interval reads %q as %s, %v; Vixie cron runs it every %s", schedule, got, err, want)
	}
}

// Each row is a schedule, whether the cron plugin returns it in a system
// crontab, and its interval as Vixie cron runs it, 0 for none fixed. MON
// holds cron_interval to a day name in capitals, as the plugin returns it.
// Planted break: cron_interval's names looked up without strings.ToLower.
func TestCronIntervalReadsThePluginsSchedules(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		schedule string
		returned bool
		want     time.Duration
	}{
		{"@hourly", true, time.Hour},
		{"@daily", true, day},
		{"@midnight", true, day},
		{"@weekly", true, 7 * day},
		{"@reboot", true, 0},
		{"@monthly", true, 0},
		{"@yearly", true, 0},
		{"@annually", true, 0},
		{"*/15 * * * *", true, 15 * time.Minute},
		{"0-30/15 * * * *", true, 0},
		{"0 */90 * * *", true, day},
		{"30 5 * * 7", true, 7 * day},
		{"0 0 * * SUN,wed", true, 0},
		{"0 0 * * MON", true, 7 * day},
		{"0 0 1 * *", true, 0},
		{"5/15 * * * *", false, 0},
	} {
		got := pluginSchedules(t, "system", cronJob("system", c.schedule))
		if c.returned != (len(got) == 1 && got[0] == c.schedule) {
			t.Fatalf("the plugin returns %q of %q; want it returned: %v", got, c.schedule, c.returned)
		}
		if c.returned {
			sameInterval(t, c.schedule, c.want)
		}
	}
}

// Whatever schedule of minutes, hours and days of the week a crontab holds,
// the plugin returns it only when Vixie cron 4.1 reads it, and cron_interval
// then reads it as Vixie does: each of the three fields as the same values,
// and the schedule as the one gap between its runs in a week, or a refusal
// where the gaps differ, or where day of month or month is not *.
func TestPropertyCronIntervalReadsThePluginsSchedules(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		minute, minutes, okMinute := drawCronField(t, "minute", cronModel{hi: 59})
		hour, hours, okHour := drawCronField(t, "hour", cronModel{hi: 23})
		dow, days, okDow := drawCronField(t, "day of week", cronModel{hi: 7, names: []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}})
		dom := rapid.SampledFrom([]string{"*", "*", "*", "1", "*/1", "1-15"}).Draw(t, "day of month")
		month := rapid.SampledFrom([]string{"*", "*", "*", "jan", "*/2"}).Draw(t, "month")
		format := rapid.SampledFrom([]string{"user", "system"}).Draw(t, "format")
		schedule := strings.Join([]string{minute, hour, dom, month, dow}, " ")

		got := pluginSchedules(t, format, cronJob(format, schedule))
		if len(got) == 0 {
			return
		}
		if !okMinute || !okHour || !okDow {
			t.Fatalf("the plugin returns %q, which Vixie cron 4.1 refuses", schedule)
		}
		if len(got) != 1 || got[0] != schedule {
			t.Fatalf("the plugin returns %q of %q", got, schedule)
		}
		fields := strings.Fields(schedule)
		sameValues(t, minuteField, fields[0], minutes)
		sameValues(t, hourField, fields[1], hours)
		week := sundayIsZero(days)
		sameValues(t, weekdays, fields[4], week)
		want := vixieGap(minutes, hours, week)
		if dom != "*" || month != "*" {
			want = 0
		}
		sameInterval(t, schedule, want)
	})
}

// sameValues fails t unless cron_interval reads text, a field of f, as the
// values set holds.
func sameValues(t fataler, f cronField, text string, set []bool) {
	t.Helper()
	got, err := f.parse(text)
	var want []int
	for v, on := range set {
		if on {
			want = append(want, v)
		}
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("cron_interval reads the %s field %q as %v, %v; Vixie cron reads %v", f.name, text, got, err, want)
	}
}

// sundayIsZero is the days of the week of set, day 7 read as day 0.
func sundayIsZero(set []bool) []bool {
	days := slices.Clone(set[:7])
	days[0] = days[0] || set[7]
	return days
}

// cronModel is one time field as Vixie cron 4.1 reads it, for the test's
// own reading: the values 0 to hi, and the day names, names[i] for i.
type cronModel struct {
	hi    int
	names []string
}

// drawCronField draws a field of one to three items and the values Vixie
// cron 4.1 selects by it, indexed by the value; ok is false for a field
// Vixie refuses.
func drawCronField(t *rapid.T, label string, m cronModel) (string, []bool, bool) {
	set := make([]bool, m.hi+1)
	ok := true
	var parts []string
	for i := range rapid.IntRange(1, 3).Draw(t, label+" items") {
		text, lo, hi, step, valid := drawCronItem(t, fmt.Sprintf("%s %d", label, i), m)
		parts = append(parts, text)
		ok = ok && valid
		for v := lo; valid && v <= hi; v += step {
			set[v] = true
		}
	}
	return strings.Join(parts, ","), set, ok
}

// drawCronItem draws one item of a field: *, a value or a range, with or
// without a step. Vixie cron 4.1 refuses a value past hi, a step of 0, a
// range that ends before it starts, and a step after a lone value, whose
// get_number stops at the /.
func drawCronItem(t *rapid.T, label string, m cronModel) (text string, lo, hi, step int, ok bool) {
	step, stepText := 1, ""
	if rapid.Bool().Draw(t, label+" stepped") {
		step = rapid.IntRange(0, 99).Draw(t, label+" step")
		stepText = "/" + strconv.Itoa(step)
	}
	switch rapid.IntRange(0, 2).Draw(t, label+" form") {
	case 0:
		return "*" + stepText, 0, m.hi, step, step > 0
	case 1:
		a, av := drawCronValue(t, label+" value", m)
		return a + stepText, av, av, step, stepText == "" && av <= m.hi
	}
	a, av := drawCronValue(t, label+" first", m)
	b, bv := drawCronValue(t, label+" last", m)
	return a + "-" + b + stepText, av, bv, step, step > 0 && av <= bv && bv <= m.hi
}

// drawCronValue draws a value from 0 to one past the field's last, written
// as a number, with a leading 0 or not, or as a name in either case.
func drawCronValue(t *rapid.T, label string, m cronModel) (string, int) {
	v := rapid.IntRange(0, m.hi+1).Draw(t, label)
	switch {
	case v < len(m.names) && rapid.Bool().Draw(t, label+" named"):
		return rapid.SampledFrom([]func(string) string{strings.ToLower, strings.ToUpper}).Draw(t, label+" case")(m.names[v]), v
	case v < 10 && rapid.Bool().Draw(t, label+" padded"):
		return "0" + strconv.Itoa(v), v
	}
	return strconv.Itoa(v), v
}

// vixieGap is the one gap between consecutive runs of a schedule with day
// of month and month *, as Vixie cron runs it, or 0 when the gaps around
// the week differ. days are the days of the week, 0 to 6.
func vixieGap(minutes, hours, days []bool) time.Duration {
	var runs []int
	for d, onDay := range days {
		if !onDay {
			continue
		}
		for h, onHour := range hours {
			for m, onMinute := range minutes {
				if onHour && onMinute {
					runs = append(runs, (d*24+h)*60+m)
				}
			}
		}
	}
	gaps := map[int]bool{}
	for i, r := range runs {
		gaps[(runs[(i+1)%len(runs)]-r+minutesPerWeek-1)%minutesPerWeek+1] = true
	}
	if len(gaps) != 1 {
		return 0
	}
	for g := range gaps {
		return time.Duration(g) * time.Minute
	}
	return 0
}
