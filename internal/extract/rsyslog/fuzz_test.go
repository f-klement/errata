package rsyslog

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The reader reads any file, as readConfFile hands it to rsyslogd's lexer,
// into lines inside the file and in order, each line that no \ joins the
// file's line as written but for its trailing white space; and every
// action, input and module loaded sits at a line of the file, each value
// a parameter's of its object, from that line on. A read stops on no file
// but one past its work budget, or with a byte or a line rsyslogd reads
// otherwise, or a line rsyslogd or errata refuses, whose refusal names a
// line of the file. Planted break: preprocess numbering a joined line from
// its last line.
func FuzzRsyslog(f *testing.F) {
	f.Add("*.* @@(o,z5)collector.lan:6514;RSYSLOG_ForwardFormat\nauth.* /var/log/auth\n")
	f.Add(":programname, startswith, \"fail2ban\" /var/log/fail2ban.log\n& stop\r\n")
	f.Add("if $programname startswith 'sshd' then {\n  action(type=\"omfile\" file=\"/var/log/s\")\n  stop\n} else \\\n   /var/log/x\n")
	f.Add("module(load=\"imudp\" threads=\"2\")\ninput(type=\"imudp\" port=[\"514\", \"515\"])\n$ModLoad imtcp\n")
	f.Add("template(name=\"t\" type=\"string\" string=\"%msg%\\n\")\nruleset(name=\"r\") { *.* /var/log/r;t }\ncall r\n")
	f.Add("action(type=\"omfwd\" target=`echo x` port=\"1\" protocol=\"tcp\")\n/* c */ # c\n$RuleSet r2\n*.* ~\n")
	f.Fuzz(func(t *testing.T, data string) {
		fuzzRead(t, []byte(data))
	})
}

// fuzzRead holds the read of raw, as rsyslog.conf alone, to FuzzRsyslog's
// rules.
func fuzzRead(t *testing.T, raw []byte) {
	t.Helper()
	b, err := preprocess("f", raw)
	if err != nil {
		allowed(t, raw, err, "NUL byte|bytes long|a CR before no LF")
		return
	}
	checkLines(t, raw, b)
	m := core.NewMeter(len(raw))
	m.Budget += core.WorkPerByte * int64(len(raw))
	lx := &lexer{meter: m.Charge}
	p := &parser{lx: lx, conf: newConfig()}
	lx.onDirective = func(text string, line int) error {
		l := &loader{lx: lx}
		return ownLine(l.directive(p, text, line))
	}
	refuse := func(string, bool, int) error { return errors.New("line 1: includes") }
	lx.onInclude = func(s string, line int) error { return refuse(s, false, line) }
	p.include = refuse
	lx.push(b)
	if err := p.run(); err != nil {
		allowed(t, raw, err, "")
		return
	}
	if err := p.conf.check(); err != nil {
		allowed(t, raw, err, "")
		return
	}
	for _, mod := range []string{"omfile", "omfwd", "ompipe", "omusrmsg"} {
		x := extractor{kind: "action", module: mod, record: true}
		list, err := x.actions(p.conf, m.Charge)
		if err != nil {
			allowed(t, raw, err, "")
			return
		}
		for _, f := range list {
			checkFound(t, raw, f)
		}
	}
	for _, o := range append(p.conf.inputs, p.conf.modules...) {
		checkFound(t, raw, found{params: o.params, line: o.line})
	}
}

// allowed fails unless err is a work budget's, or names a line of raw and
// holds one of the |-separated wants.
func allowed(t *testing.T, raw []byte, err error, want string) {
	t.Helper()
	if errors.Is(err, core.ErrWork) {
		return
	}
	var n int
	msg := err.Error()
	if i := strings.Index(msg, "line "); i >= 0 {
		if _, e := fmt.Sscanf(msg[i:], "line %d", &n); e != nil || n < 1 || n > core.LastLine(raw)+1 {
			t.Fatalf("the refusal %q names no line of a file of %d lines", msg, core.LastLine(raw))
		}
	} else if !strings.Contains(msg, "the config ends inside a statement") && !strings.Contains(msg, "names the ruleset") && !strings.Contains(msg, "loads no action") {
		t.Fatalf("the refusal %q names no line", msg)
	}
	for _, w := range strings.Split(want, "|") {
		if strings.Contains(msg, w) {
			return
		}
	}
	t.Fatal(err)
}

// checkLines fails unless each line of b's text starts at a line of raw
// after the one before it, and is the file's line as written but for the
// white space rsyslogd trims at its end, or starts with it, its \ taken
// off, when it joins the next.
func checkLines(t *testing.T, raw []byte, b *buffer) {
	t.Helper()
	last, prev := core.LastLine(raw), 0
	text := strings.Split(strings.TrimSuffix(string(b.text), "\n"), "\n")
	for i, n := range b.lines {
		if n < 1 || n > max(last, 1) || n <= prev {
			t.Fatalf("a line %d after line %d in a file of %d lines", n, prev, last)
		}
		prev = n
		if i >= len(text) {
			continue
		}
		want := strings.TrimRight(extracttest.RawLine(raw, n), " \t\v\f\r")
		joined, ok := strings.CutSuffix(want, "\\")
		if ok && !strings.HasPrefix(text[i], joined) || !ok && text[i] != want {
			t.Fatalf("line %d reads as %q, and the file writes %q", n, text[i], want)
		}
	}
}

// checkFound fails unless f sits at a line of raw and each of its
// parameters at that line or after it.
func checkFound(t *testing.T, raw []byte, f found) {
	t.Helper()
	last := core.LastLine(raw)
	if f.line < 1 || f.line > last {
		t.Fatalf("an object at line %d of a file of %d lines", f.line, last)
	}
	for _, v := range f.params {
		if v.line < f.line || v.line > last || len(v.vals) == 0 {
			t.Fatalf("the parameter %s at line %d of an object at line %d, of a file of %d lines", v.name, v.line, f.line, last)
		}
	}
}
