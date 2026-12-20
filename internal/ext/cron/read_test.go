package cron

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// readCase is a crontab, the spec read over it and the cells the reply
// holds, as cells writes them.
type readCase struct {
	name, spec, data string
	want             []string
}

const (
	user   = `{"format": "user"}`
	system = `{"format": "system"}`
)

// Each job the spec selects gives its schedule as the line writes it, its
// fields joined by one space, at its line, with the command the shell runs
// as its key. Planted breaks: shellCommand keeping the \ of \%;
// busyboxCommand used as the key; schedule kept with the line's blanks;
// setEnv keeping RANDOM_DELAY only; setEnv appending a second CRON_TZ
// beside the first; value leaving NotLiteral false; the user left out of
// the condition.
func TestTheReaderReadsEachJobAsCronDoes(t *testing.T) {
	for _, c := range []readCase{
		{"a user crontab, comments and settings at the top", `{"format": "user", "command": "backup\\.sh"}`,
			"# nightly\n\nMAILTO=ops@example.org\nSHELL = /bin/bash\n*/15 * * * * /usr/bin/backup.sh --full\n0 3 * * 1-5 other\n",
			[]string{"c:5=*/15 * * * * [/usr/bin/backup.sh --full]"}},
		{"blanks between the fields", user, "  0\t3  * *   mon  run it\n",
			[]string{"c:1=0 3 * * mon [run it]"}},
		{"every job without command", user, "@daily a\n@reboot b\n0 0 1 jan,Jul * c\n5 4 * * sun d\n",
			[]string{"c:1=@daily [a]", "c:2=@reboot [b]", "c:3=0 0 1 jan,Jul * [c]", "c:4=5 4 * * sun [d]"}},
		{"a system crontab names its user", system, "SHELL=/bin/sh\n17 * * * * root cd / && run-parts --report /etc/cron.hourly\n",
			[]string{"c:2=17 * * * * [cd / && run-parts --report /etc/cron.hourly] (user=root)"}},
		{"% ends the command in a system crontab, \\% is %", system, "0 3 * * * root date +\\%F > /tmp/d%input%more\n",
			[]string{"c:1=0 3 * * * [date +%F > /tmp/d] (user=root)"}},
		{"# is the shell's in a system crontab", system, "@hourly www curl http://x/#a\n",
			[]string{"c:1=@hourly [curl http://x/#a] (user=www)"}},
		{"a job under CRON_TZ is not literal, one before it is", user,
			"0 1 * * * a\nCRON_TZ = \"Asia/Tokyo\"\n0 22 * * * b\nRANDOM_DELAY=10\nCRON_TZ=UTC\n0 2 * * * c\n",
			[]string{"c:1=0 1 * * * [a]", "c:3=0 22 * * * [b] (CRON_TZ=Asia/Tokyo) not literal", "c:6=0 2 * * * [c] (RANDOM_DELAY=10, CRON_TZ=UTC) not literal"}},
		{"the days Vixie and busybox agree on", user, "0 0 1-15 * * a\n0 0 * * */2 b\n0 0 1,15 * mon c\n0 0 * jan-mar/2 * d\n7 7 * * 1-6 e\n",
			[]string{"c:1=0 0 1-15 * * [a]", "c:2=0 0 * * */2 [b]", "c:3=0 0 1,15 * mon [c]", "c:4=0 0 * jan-mar/2 * [d]", "c:5=7 7 * * 1-6 [e]"}},
		// Every day of the month written out is used for busybox, which
		// counts day 0 as unset, so both crons run it every day; */1 starts
		// with *, so Vixie runs it on Mondays alone, as busybox does.
		{"days written out and */1", user, "0 0 1-31 * mon a\n0 0 */1 * mon b\n",
			[]string{"c:1=0 0 1-31 * mon [a]", "c:2=0 0 */1 * mon [b]"}},
		{"a vertical tab after the time fields", user, "0 0 * * * \vx\n",
			[]string{"c:1=0 0 * * * [\vx]"}},
		{"day of week 7 and */2 days in a system crontab", system, "0 0 * * 7 root a\n0 0 */2 * * root b\n",
			[]string{"c:1=0 0 * * 7 [a] (user=root)", "c:2=0 0 */2 * * [b] (user=root)"}},
		{"a % in a job the spec does not select", `{"format": "user", "command": "^backup"}`, "0 0 * * * date +\\%F\n0 1 * * * backup\n",
			[]string{"c:2=0 1 * * * [backup]"}},
		{"a comment ending in \\ in a system crontab", system, "# a \\\n0 0 * * * root x\n",
			[]string{"c:2=0 0 * * * [x] (user=root)"}},
		{"a setting of an empty value", user, "MAILTO=\n0 0 * * * x\n",
			[]string{"c:2=0 0 * * * [x]"}},
		{"settings busybox does not read as jobs", user, "MAILTO=a b c d e f\n@x=1 2 3 4 5 6\nA=1 #2 3 4 5 6\n0 0 * * * x\n",
			[]string{"c:4=0 0 * * * [x]"}},
		{"no job runs the command", `{"format": "user", "command": "backup"}`, "0 0 * * * other\n",
			[]string{`no value: no job of c runs a command matching "backup"`}},
		{"a system crontab selects by the shell's command alone", `{"format": "system", "command": "backup"}`, "0 3 * * * root mail -s report ops%backup done\n",
			[]string{`no value: no job of c runs a command matching "backup"`}},
		{"an empty file", user, "", []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sameCells(t, ext.Extract(t, c.spec, accepttest.File("c", c.data)), c.want...)
		})
	}
}

// A file a cron reads otherwise than errata would makes the rule unknown,
// naming the file, the line and why. Each row's planted break is the
// guard it names removed or loosened: checkBytes, bounds, comment,
// counted, setEnv's busybox check, parseEntry's - and * checks,
// parseSchedule's macro and field count, the field grammar's checks,
// checkCommand, sameInEachCron's \\ check, and each case of
// commandInBusybox and daysInBusybox.
func TestTheReaderRefusesWhatCronReadsOtherwise(t *testing.T) {
	long := "0 0 * * * " + strings.Repeat("x", maxLine-9) + "\n"
	for _, c := range []readCase{
		{"a CR", user, "0 0 * * * a\r\n", []string{"error: c:1: a CR: cron keeps it in the line"}},
		{"a NUL", user, "0 0 * * * a\n0 0 * * * b\x00\n", []string{"error: c:2: a NUL byte"}},
		{"not UTF-8", user, "0 0 * * * \xff\n", []string{"error: c: the file is not UTF-8"}},
		{"a line too long", user, long, []string{"error: c:1: a line of 999 bytes: Vixie cron keeps 999 of a line"}},
		{"a line ending in \\", user, "# a \\\n0 0 * * * x\n", []string{"error: c:1: the line ends with \\: busybox crond joins it"}},
		{"a command ending in \\", system, "0 0 * * * root x \\\n", []string{"error: c:1: the command ends with \\"}},
		{"too many comments in a row", user, strings.Repeat("#"+strings.Repeat(" ", 98)+"\n", 301) + "0 0 * * * x\n",
			[]string{"error: c:301: more than 30000 bytes of comments and blank lines in a row"}},
		{"too many lines", user, strings.Repeat("0 0 * * * x\n", maxLines+1), []string{"error: c:256: more than 255 lines that are no comment"}},
		{"no line end at the end", user, "0 0 * * * x\n0 1 * * * y", []string{"error: c:2: no line end after the last line"}},
		{"a setting busybox runs as a job of six words", user, "A = 1 2 3 4\n", []string{"error: c:1: the line sets A for Vixie cron and cronie"}},
		{"a setting busybox runs", user, "FOO = 1 2 3 4 5\n", []string{"error: c:1: the line sets FOO for Vixie cron and cronie, and busybox crond reads it as a job"}},
		{"a - before the schedule", system, "-0 0 * * * root x\n", []string{"error: c:1: a - before the schedule"}},
		{"a macro in capitals", user, "@Daily x\n", []string{`error: c:1: "@Daily" is none of cron's macros`}},
		{"four fields", user, "0 0 * *\n", []string{"error: c:1: the job has 4 of the five time fields"}},
		{"a minute out of range", user, "60 * * * * x\n", []string{`error: c:1: the minute field "60": "60" is no number from 0 to 59`}},
		{"day of month 0", user, "0 0 0 * * x\n", []string{`error: c:1: the day of month field "0": "0" is no number from 1 to 31`}},
		{"a month name that is no month", user, "0 0 * june * x\n", []string{`error: c:1: the month field "june": "june" is no number from 1 to 12 nor a name such as jan`}},
		{"a step of 0", user, "*/0 * * * * x\n", []string{`error: c:1: the minute field "*/0": the step "0" is no number from 1 to 99`}},
		{"a step with no range", user, "5/15 * * * * x\n", []string{`error: c:1: the minute field "5/15": "5/15" has a step and no range: busybox crond reads it as 5 alone, and cronie, Vixie cron 4.1 and Debian's cron refuse it; write the range, such as 5-59/15`}},
		{"a range that ends before it starts", user, "0 22-2 * * * x\n", []string{`error: c:1: the hour field "22-2": the range "22-2" ends before it starts`}},
		{"cronie's ~", user, "0~30 * * * * x\n", []string{`error: c:1: the minute field "0~30": "0~30" is no number`}},
		{"an empty item", user, "1,,2 * * * * x\n", []string{`error: c:1: the minute field "1,,2": "" is no number`}},
		{"three digits", user, "005 * * * * x\n", []string{`error: c:1: the minute field "005": "005" is no number from 0 to 59`}},
		{"a signed number", user, "+5 * * * * x\n", []string{`error: c:1: the minute field "+5": "+5" is no number`}},
		{"no command", user, "0 0 * * *  \n", []string{"error: c:1: the job has no command"}},
		{"a sixth time field", user, "0 0 * * * * x\n", []string{"error: c:1: a * after the schedule"}},
		{"no command after the user", system, "0 0 * * * root\n", []string{`error: c:1: the job has no command after its user "root"`}},
		{"a cron option", user, "0 0 * * * -n x\n", []string{"error: c:1: the command starts with -"}},
		{"a % in a user crontab", user, "0 0 * * * date +\\%F\n", []string{"error: c:1: the command holds a %"}},
		{"a # in a user crontab", user, "0 0 * * * curl x/#a\n", []string{"error: c:1: the command holds a #"}},
		{"blanks after the command", user, "0 0 * * * x \n", []string{"error: c:1: the command ends with blanks"}},
		{"a tab after the command", user, "0 0 * * * x\t\n", []string{"error: c:1: the command ends with blanks"}},
		{"a vertical tab after a macro", user, "@daily \vx\n", []string{"error: c:1: the command after the macro starts with a vertical tab"}},
		{"\\\\ in a system crontab", system, "0 3 * * * root a \\\\%b\n", []string{"error: c:1: the command holds \\\\: Debian's cron"}},
		{"\\\\ in a user crontab", user, "0 3 * * * printf 'a\\\\b'\n", []string{"error: c:1: the command holds \\\\: Debian's cron"}},
		{"day of week 7", user, "0 0 * * 5-7 x\n", []string{"error: c:1: day of week 7: Vixie cron and cronie read it as Sunday"}},
		{"every other day", user, "0 0 */2 * * x\n", []string{`error: c:1: the days of "0 0 */2 * *": Vixie cron and busybox crond run the job on different days`}},
		{"a weekday with a starred day", user, "0 0 */2 * mon x\n", []string{`error: c:1: the days of "0 0 */2 * mon"`}},
		{"every weekday written out", user, "0 0 1 * 0-6 x\n", []string{`error: c:1: the days of "0 0 1 * 0-6"`}},
		{"a selected job by busybox's reading", `{"format": "user", "command": "^a$"}`, "0 0 * * * a #b\n", []string{"error: c:1: the command holds a #"}},
		{"a system job only Debian's reading selects", `{"format": "system", "command": "a\\\\b"}`, "0 0 * * * root a\\\\b\n", []string{"error: c:1: the command holds \\\\: Debian's cron"}},
		{"a user job only Debian's reading selects", `{"format": "user", "command": "a\\\\b"}`, "0 0 * * * a\\\\b\n", []string{"error: c:1: the command holds \\\\: Debian's cron"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := cells(ext.Extract(t, c.spec, accepttest.File("c", c.data)))
			if len(got) != 1 || !strings.HasPrefix(got[0], c.want[0]) {
				t.Fatalf("got %q, want a reply starting %q", got, c.want[0])
			}
		})
	}
}

// Values are counted across the request's files, and the one past
// wire.MaxValues is an error, read stops at it. Planted break: read
// appending past room.
func TestReadStopsAtTheLimit(t *testing.T) {
	s, err := parseSpec([]byte(user))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.read(accepttest.File("c", "0 0 * * * a\n0 1 * * * b\n"), 1)
	if err == nil || err.Error() != "c:2: the files hold more than 100000 values, the limit; narrow command or the files" {
		t.Fatalf("got %v", err)
	}
	if vs, err := s.read(accepttest.File("c", "0 0 * * * a\n"), 1); err != nil || len(vs) != 1 {
		t.Fatalf("got %v, %v", vs, err)
	}
}

// The values of several files come in the files' order, and a command no
// file runs is named with the count of files. Planted break: noJob naming
// the first file for every request.
func TestFilesAreReadInOrder(t *testing.T) {
	spec := `{"format": "user", "command": "x"}`
	sameCells(t, ext.Extract(t, spec, accepttest.File("a", "0 1 * * * x\n"), accepttest.File("b", "0 2 * * * x\n")), "a:1=0 1 * * * [x]", "b:1=0 2 * * * [x]")
	sameCells(t, ext.Extract(t, spec, accepttest.File("a", ""), accepttest.File("b", "")), `no value: no job of the 2 files runs a command matching "x"`)
}
