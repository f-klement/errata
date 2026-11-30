package cron

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The bounds past which a cron reads a file other than as written.
const (
	// maxLine is the longest line Vixie cron keeps whole: it cuts a
	// command at 999 bytes (MAX_COMMAND), and Debian's cron refuses one
	// of 999.
	maxLine = 998
	// maxLines is how many lines that are no comment busybox crond reads
	// of a user's crontab other than root's (crond.c, MAXLINES, 256 less
	// the one its count stops at); it drops the rest.
	maxLines = 255
	// maxGarbage is how many bytes of comments and blank lines in a row a
	// user crontab may hold: cronie drops the whole crontab past 32768
	// (MAX_GARBAGE), counting the blanks before the next line's first
	// byte too, which maxLine keeps under 1000.
	maxGarbage = 30000
)

// lineReader reads one file's lines in order: the environment cronie
// gives each job, and the counts busybox and cronie bound a user crontab
// by.
type lineReader struct {
	s       spec
	path    string
	env     []string // CRON_TZ=... and RANDOM_DELAY=..., when the file sets them
	lines   int      // lines that are no comment and no blank line
	garbage int      // bytes of comments and blank lines since the last such line
}

// read is the schedule of each job of f that s selects, each at its line,
// in the file's order. A file cron would read otherwise than errata
// does is an error naming the file and the line. So is a value past room,
// the values the request's earlier files left of wire.MaxValues.
func (s spec) read(f wire.File, room int) ([]wire.Value, error) {
	if err := checkBytes(f); err != nil {
		return nil, err
	}
	r := lineReader{s: s, path: f.Path}
	lines := strings.Split(string(f.Data), "\n")
	out := []wire.Value{}
	for i, text := range lines {
		ended := i < len(lines)-1
		if !ended && text == "" {
			break
		}
		v, ok, err := r.line(text, ended)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", f.Path, i+1, err)
		}
		if !ok {
			continue
		}
		if len(out) == room {
			return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow command or the files", f.Path, i+1, wire.MaxValues)
		}
		v.File, v.Line = f.Path, i+1
		out = append(out, v)
	}
	return out, nil
}

// checkBytes refuses a file with a CR, which cron keeps in the line and
// errata ends a line at; a NUL, at which cron's C strings end; and text
// that is not UTF-8, since a value is text.
func checkBytes(f wire.File) error {
	if i := bytes.IndexByte(f.Data, '\r'); i >= 0 {
		return fmt.Errorf("%s:%d: a CR: cron keeps it in the line, so a command ends in it; save the file with LF line ends", f.Path, lineend.Line(f.Data, i))
	}
	if i := bytes.IndexByte(f.Data, 0); i >= 0 {
		return fmt.Errorf("%s:%d: a NUL byte, where cron ends the line", f.Path, lineend.Line(f.Data, i))
	}
	if !utf8.Valid(f.Data) {
		return fmt.Errorf("%s: the file is not UTF-8, and a value is text", f.Path)
	}
	return nil
}

// line reads one line, ended when a LF ends it, and returns the value of
// a job the spec selects.
func (r *lineReader) line(text string, ended bool) (wire.Value, bool, error) {
	if err := r.bounds(text); err != nil {
		return wire.Value{}, false, err
	}
	body := trimBlanks(text)
	if body == "" || body[0] == '#' {
		return wire.Value{}, false, r.comment(len(text) + 1)
	}
	if err := r.counted(ended); err != nil {
		return wire.Value{}, false, err
	}
	if name, value, ok := loadEnv(body); ok {
		return wire.Value{}, false, r.setEnv(name, value, body)
	}
	e, err := parseEntry(body, r.s.system())
	if err != nil {
		return wire.Value{}, false, err
	}
	return r.value(e)
}

// bounds refuses a line longer than cron keeps, and in a user crontab a
// line that ends with \, which busybox crond joins to the next and Vixie
// cron and cronie do not, a comment's too.
func (r *lineReader) bounds(text string) error {
	if len(text) > maxLine {
		return fmt.Errorf("a line of %d bytes: Vixie cron keeps %d of a line", len(text), maxLine+1)
	}
	if !r.s.system() && strings.HasSuffix(text, `\`) {
		return errors.New(`the line ends with \: busybox crond joins it to the next line, and Vixie cron and cronie do not`)
	}
	return nil
}

// comment counts a comment or a blank line of size bytes, its line end
// included, toward cronie's bound on a user crontab.
func (r *lineReader) comment(size int) error {
	r.garbage += size
	if !r.s.system() && r.garbage > maxGarbage {
		return fmt.Errorf("more than %d bytes of comments and blank lines in a row: cronie drops a user crontab past 32768", maxGarbage)
	}
	return nil
}

// counted counts a line that is no comment toward busybox's bound on a
// user crontab, and refuses one that no line end closes: Vixie cron and
// cronie ignore it.
func (r *lineReader) counted(ended bool) error {
	r.garbage = 0
	r.lines++
	if !r.s.system() && r.lines > maxLines {
		return fmt.Errorf("more than %d lines that are no comment: busybox crond reads %d of a user's crontab and drops the rest", maxLines, maxLines)
	}
	if !ended {
		return errors.New("no line end after the last line: Vixie cron and cronie ignore such a line")
	}
	return nil
}

// setEnv keeps the settings cronie schedules a job by, CRON_TZ and
// RANDOM_DELAY, for the jobs after them. In a user crontab it refuses a
// setting busybox crond reads as a job.
func (r *lineReader) setEnv(name, value, line string) error {
	if !r.s.system() && busyboxJob(line) {
		return fmt.Errorf("the line sets %s for Vixie cron and cronie, and busybox crond reads it as a job", name)
	}
	if name != "CRON_TZ" && name != "RANDOM_DELAY" {
		return nil
	}
	kept := r.env[:0:0]
	for _, kv := range r.env {
		if !strings.HasPrefix(kv, name+"=") {
			kept = append(kept, kv)
		}
	}
	kept = append(kept, name+"="+value)
	r.env = kept
	return nil
}

// value is e's value when the spec selects it: its schedule, with the
// command the shell runs as its key. The user of a system crontab and the
// settings cronie schedules it by are its condition, and under such a
// setting it is not literal: cronie runs it at other times than its
// schedule names, and Vixie cron and busybox crond ignore the setting.
func (r *lineReader) value(e entry) (wire.Value, bool, error) {
	command := shellCommand(e.command)
	if !r.selected(e, command) {
		return wire.Value{}, false, nil
	}
	if err := r.sameInEachCron(e, command); err != nil {
		return wire.Value{}, false, err
	}
	schedule := e.schedule
	v := wire.Value{Text: &schedule, Key: &command, NotLiteral: len(r.env) > 0}
	var cond []string
	if r.s.system() {
		cond = append(cond, "user="+e.user)
	}
	if cond = append(cond, r.env...); len(cond) > 0 {
		c := strings.Join(cond, ", ")
		v.Condition = &c
	}
	return v, true, nil
}

// selected reports whether the spec selects e, whose shell command is
// command. A system crontab is Vixie cron's and cronie's alone, so only
// their reading of the command counts there, and Debian's, which is
// Vixie's with each \\ read as \; in a user crontab busybox crond's counts
// too. A job only Debian's reading selects is then refused by
// sameInEachCron rather than dropped from the values.
func (r *lineReader) selected(e entry, command string) bool {
	debian := strings.ReplaceAll(command, `\\`, `\`)
	if r.s.system() {
		return r.s.selects(command, debian)
	}
	return r.s.selects(command, busyboxCommand(e.command), debian)
}

// sameInEachCron refuses a selected job that the crons of its format run
// otherwise: one whose shell command holds \\, which Debian's cron hands
// the shell as \ (do_command.c), and in a user crontab one busybox crond
// runs otherwise than Vixie cron and cronie.
func (r *lineReader) sameInEachCron(e entry, command string) error {
	if strings.Contains(command, `\\`) {
		return errors.New(`the command holds \\: Debian's cron hands the shell \, and cronie, Vixie cron and busybox crond hand it both`)
	}
	if r.s.system() {
		return nil
	}
	if err := e.commandInBusybox(); err != nil {
		return err
	}
	return e.daysInBusybox()
}

// commandInBusybox refuses a command busybox crond hands the shell
// otherwise than Vixie cron and cronie: one with a % or a #, one with
// blanks at its end, and a macro's command led by a vertical tab or a form
// feed, which busybox skips as space (skip_whitespace) and the others keep.
func (e entry) commandInBusybox() error {
	switch {
	case strings.Contains(e.command, "%"):
		return errors.New("the command holds a %: Vixie cron and cronie end the command there and hand the rest to its input, and busybox crond hands the shell the % as it is")
	case strings.Contains(e.command, "#"):
		return errors.New("the command holds a #: busybox crond ends the line there, and Vixie cron and cronie hand the shell the rest")
	case strings.TrimRight(e.command, " \t") != e.command:
		return errors.New("the command ends with blanks: busybox crond cuts them, and Vixie cron and cronie hand them to the shell")
	case e.dom == nil && strings.TrimLeft(e.command, "\v\f") != e.command:
		return errors.New("the command after the macro starts with a vertical tab or a form feed: busybox crond skips it as space, and Vixie cron and cronie hand it to the shell")
	}
	return nil
}

// daysInBusybox refuses days busybox crond reads otherwise than Vixie cron
// and cronie: day of week 7, and day fields the two join differently.
func (e entry) daysInBusybox() error {
	switch {
	case e.dow == nil:
		return nil
	case e.dow.seven:
		return errors.New("day of week 7: Vixie cron and cronie read it as Sunday, and busybox crond does not; write 0 or sun")
	case !daysAgree(*e.dom, *e.dow):
		return fmt.Errorf("the days of %s: Vixie cron and busybox crond run the job on different days, since Vixie joins a day field starting with * to the other with and, and busybox's * of the day of month starts at 0", strconv.Quote(e.schedule))
	}
	return nil
}
