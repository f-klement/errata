package audit

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The reader reads any file, as auditctl -R reads it and as augenrules
// merges it, into lines inside the file and in order, each the file's line
// as written but for the CR augenrules takes off; every word of a line
// holds no space but one an escape wrote; and every rule and setting
// loaded sits at a line of the file and holds what auditctl would load: a
// watch's path starts with /, its permissions are of rwxa in that order, a
// key is never empty, a list and an action are ones auditctl knows. A read
// stops on no file but one past its work budget, or with a byte or a line
// auditctl reads otherwise, or a line auditctl or the kernel refuses,
// whose refusal names the line. Planted break: splitLines numbering the
// lines from 0.
func FuzzAudit(f *testing.F) {
	f.Add("-w /etc/ufw -p wa -k firewall\n-e 2\n")
	f.Add("-D\n-b 8192\n--backlog_wait_time 60000\n-f 1\n-a always,exit -F arch=b64 -S execve -k exec\r\n")
	f.Add("  -e 1\n\t# c\n-w /a\\ b -k x\\\\y\n-A exit,never -F dir=/tmp -C euid!=uid\n")
	f.Add("-w /x -p wa\n-W /x -p aw\n-D -k k\n-iD\n--backlog=1\n-- \n-\n")
	f.Add("-a always,exit -F arch=b32 -F perm=wa -F key=a -k b\n-a exclude,never -F msgtype=CWD\n")
	f.Fuzz(func(t *testing.T, data string) {
		raw := []byte(data)
		for _, merged := range []bool{false, true} {
			fuzzRead(t, raw, merged)
		}
	})
}

// fuzzRead holds the read of raw, merged or not, to FuzzAudit's rules.
func fuzzRead(t *testing.T, raw []byte, merged bool) {
	t.Helper()
	m := core.NewMeter(len(raw))
	lines, err := splitLines("f", raw, merged, m)
	if err != nil {
		allowed(t, err, "NUL byte", "a CR before its end", "ends in a CR", "bytes long", "0x07 or 0x04")
		return
	}
	checkLines(t, raw, lines, merged)
	if merged {
		if lines, err = merge(lines); err != nil {
			allowed(t, err, "augenrules' awk reads the line as")
			return
		}
	}
	s := newState(m)
	for _, ln := range lines {
		checkWords(t, ln)
		if err := s.load(ln); err != nil {
			allowed(t, err, "f: line ")
			return
		}
	}
	for _, r := range s.rules() {
		checkRule(t, raw, r)
	}
}

// allowed fails unless err is a work budget's or holds one of wants.
func allowed(t *testing.T, err error, wants ...string) {
	t.Helper()
	if errors.Is(err, core.ErrWork) {
		return
	}
	for _, w := range wants {
		if strings.Contains(err.Error(), w) {
			return
		}
	}
	t.Fatal(err)
}

// checkLines fails unless each line is inside raw, after the one before
// it, and its text is the file's line as written, its CR taken off where
// augenrules takes it off.
func checkLines(t *testing.T, raw []byte, lines []line, merged bool) {
	t.Helper()
	last, prev := core.LastLine(raw), 0
	for _, l := range lines {
		if l.at.Line < 1 || l.at.Line > last || l.at.Line <= prev {
			t.Fatalf("a line %d after line %d in a file of %d lines", l.at.Line, prev, last)
		}
		prev = l.at.Line
		text := l.text
		if !merged {
			text = bytes.TrimSuffix(text, []byte("\r"))
		}
		if want := extracttest.RawLine(raw, l.at.Line); string(text) != want {
			t.Fatalf("line %d reads as %q, and the file writes %q", l.at.Line, text, want)
		}
	}
}

// checkWords fails when a word of ln holds a space no escape wrote.
func checkWords(t *testing.T, ln line) {
	t.Helper()
	for _, w := range tokens(ln.text) {
		if w == "" || strings.Count(w, " ") > bytes.Count(ln.text, []byte("\\ ")) {
			t.Fatalf("line %d %q has the word %q", ln.at.Line, ln.text, w)
		}
	}
}

// checkRule fails unless r sits at a line of raw and holds what auditctl
// would load.
func checkRule(t *testing.T, raw []byte, r *rule) {
	t.Helper()
	if r.at.Line < 1 || r.at.Line > core.LastLine(raw) {
		t.Fatalf("a rule at line %d of a file of %d lines", r.at.Line, core.LastLine(raw))
	}
	if !lists[r.list] || !isAction(r.action) || slices.Contains(r.keys, "") {
		t.Fatalf("line %d loads %+v", r.at.Line, r)
	}
	if p, err := permission(r.perms); r.watch && (!strings.HasPrefix(r.path, "/") || err != nil || p != r.perms) {
		t.Fatalf("line %d loads the watch %+v", r.at.Line, r)
	}
}
