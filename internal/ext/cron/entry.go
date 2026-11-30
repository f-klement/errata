package cron

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// entry is one job line of a crontab, as Vixie cron 4.1 and cronie read it
// (entry.c, load_entry).
type entry struct {
	// schedule is the five time fields joined by one space, or the macro,
	// such as @daily, as the line writes it.
	schedule string
	// dom and dow are the day fields; a macro has none to compare.
	dom, dow *values
	user     string
	// command is the rest of the line, as cron keeps it: the blanks at its
	// end too.
	command string
}

// macros are the @ schedules Vixie cron, cronie and busybox crond each
// take in place of the five fields, compared with case.
var macros = []string{"@reboot", "@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"}

// parseEntry reads one line that is no comment and no environment
// setting, its blanks at the start cut. system reads a user between the
// schedule and the command.
func parseEntry(line string, system bool) (entry, error) {
	if strings.HasPrefix(line, "-") {
		return entry{}, errors.New("a - before the schedule: cronie reads it as not logging the job, and Vixie cron refuses the line")
	}
	e, rest, err := parseSchedule(line)
	if err != nil {
		return entry{}, err
	}
	if rest == "" {
		return entry{}, errors.New("the job has no command")
	}
	if rest[0] == '*' {
		return entry{}, errors.New("a * after the schedule: cron refuses it as a sixth time field")
	}
	if system {
		e.user, rest = token(rest)
		if rest == "" {
			return entry{}, fmt.Errorf("the job has no command after its user %s", strconv.Quote(e.user))
		}
	}
	e.command = rest
	return e, checkCommand(rest)
}

// checkCommand refuses a command cron reads differently than it is
// written: a - at its start, cron's options (cronie's -n, Vixie's -q),
// and a \ at its end, which joins the next line in busybox crond and in
// none of the others.
func checkCommand(command string) error {
	switch {
	case strings.HasPrefix(command, "-"):
		return errors.New("the command starts with -, which cronie and Vixie cron read as options of their own, each different")
	case strings.HasSuffix(command, `\`):
		return errors.New(`the command ends with \: Vixie cron and cronie do not join it to the next line, and busybox crond does`)
	}
	return nil
}

// parseSchedule reads the macro or the five time fields at the start of
// line, and returns the rest after the blanks that follow them.
func parseSchedule(line string) (entry, string, error) {
	if strings.HasPrefix(line, "@") {
		macro, rest := token(line)
		if !slices.Contains(macros, macro) {
			return entry{}, "", fmt.Errorf("%s is none of cron's macros, %s", strconv.Quote(macro), strings.Join(macros, ", "))
		}
		return entry{schedule: macro}, rest, nil
	}
	var e entry
	texts := make([]string, len(timeFields))
	got := make([]values, len(timeFields))
	rest := line
	for i, f := range timeFields {
		texts[i], rest = token(rest)
		if texts[i] == "" {
			return entry{}, "", fmt.Errorf("the job has %d of the five time fields: minute, hour, day of month, month and day of week", i)
		}
		v, err := f.parse(texts[i])
		if err != nil {
			return entry{}, "", err
		}
		got[i] = v
	}
	e.schedule = strings.Join(texts, " ")
	e.dom, e.dow = &got[2], &got[4]
	return e, rest, nil
}

// token is the text of s up to the first blank, and the rest after the
// blanks there. cron's blanks are a space and a tab.
func token(s string) (string, string) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], trimBlanks(s[i:])
}

// trimBlanks is s without the spaces and tabs at its start.
func trimBlanks(s string) string {
	return strings.TrimLeft(s, " \t")
}

// shellCommand is the command Vixie cron and cronie hand the shell
// (do_command.c, child_process): the text before the first % that no \
// escapes, with each \% read as %. The text after that % is the command's
// standard input.
func shellCommand(command string) string {
	out := make([]byte, 0, len(command))
	escaped := false
	for i := range len(command) {
		c := command[i]
		switch {
		case escaped && c == '%':
			out[len(out)-1] = '%'
			escaped = false
			continue
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '%':
			return string(out)
		}
		out = append(out, c)
	}
	return string(out)
}

// busyboxCommand is the command busybox crond hands the shell: the line
// ends at a #, its blanks at the end are cut, and a % is a %
// (crond.c, load_crontab, with libbb's config_read and PARSE_EOL_COMMENTS).
func busyboxCommand(command string) string {
	before, _, _ := strings.Cut(command, "#")
	return strings.TrimRight(before, " \t")
}

// busyboxJob reports whether busybox crond reads line, which Vixie cron
// reads as an environment setting, as a job: six fields or more, or a
// macro and a command, and not one of the three settings busybox reads,
// MAILTO, SHELL and PATH.
func busyboxJob(line string) bool {
	before, _, _ := strings.Cut(line, "#")
	words := strings.FieldsFunc(before, func(r rune) bool { return r == ' ' || r == '\t' })
	if len(words) == 0 {
		return false
	}
	for _, p := range []string{"MAILTO=", "SHELL=", "PATH="} {
		if strings.HasPrefix(words[0], p) {
			return false
		}
	}
	if strings.HasPrefix(words[0], "@") {
		return slices.Contains(macros, words[0]) && len(words) >= 2
	}
	return len(words) >= 6
}
