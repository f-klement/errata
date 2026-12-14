package rsyslog

import (
	"errors"
	"os"
	"regexp"
	"testing"
)

// verdictHead is the line before each config of testdata's
// rsyslogd-verdicts.txt: its number and the exit code of rsyslogd -N1 on
// it, 0 when rsyslogd loads it and 1 when it reports an error.
var verdictHead = regexp.MustCompile(`(?m)^### case (\d+) rsyslogd -N1 exit (\d)\n`)

// verdict is one recorded config and whether rsyslogd loads it.
type verdict struct {
	name  string
	body  string
	loads bool
}

// readVerdicts are the configs of testdata's rsyslogd-verdicts.txt.
func readVerdicts(t *testing.T) []verdict {
	t.Helper()
	data, err := os.ReadFile("testdata/rsyslogd-verdicts.txt")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	heads := verdictHead.FindAllStringSubmatchIndex(s, -1)
	var out []verdict
	for i, h := range heads {
		end := len(s)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		out = append(out, verdict{name: s[h[2]:h[3]], body: s[h[1]:end], loads: s[h[4]:h[5]] == "0"})
	}
	return out
}

// readAlone reads body as rsyslog.conf alone, its includes refused, and
// returns the error that refuses it.
func readAlone(body string) error {
	b, err := preprocess("rsyslog.conf", []byte(body))
	if err != nil {
		return err
	}
	lx := &lexer{meter: func(int) error { return nil }}
	p := &parser{lx: lx, conf: newConfig()}
	lx.onDirective = func(text string, line int) error { return ownLine((&loader{lx: lx}).directive(p, text, line)) }
	refuse := func(string, bool, int) error { return errors.New("includes a file") }
	lx.onInclude = func(s string, line int) error { return refuse(s, false, line) }
	p.include = refuse
	lx.push(b)
	if err := p.run(); err != nil {
		return err
	}
	return p.conf.check()
}

// Every config of testdata's rsyslogd-verdicts.txt that rsyslogd 8.2504.0
// (Debian trixie) refuses, reporting an error under rsyslogd -N1, errata
// refuses too: no line rsyslogd refuses reads as a value. The configs are
// mutations of the forms the reader reads, generated and run through
// rsyslogd in a lab (docs/reference.md, rsyslog). A config rsyslogd loads
// that errata refuses is a form errata does not read, and is counted and
// held to refusedAlone, so that a change refusing more of what rsyslogd
// loads fails. Planted break: checkPriFilter taking any facility.
func TestRsyslogdRefusesNothingErrataReads(t *testing.T) {
	agree, stricter := 0, 0
	for _, v := range readVerdicts(t) {
		err := readAlone(v.body)
		switch {
		case !v.loads && err == nil:
			t.Errorf("case %s: rsyslogd refuses it and errata reads it:\n%s", v.name, v.body)
		case v.loads && err != nil:
			stricter++
			if testing.Verbose() {
				t.Logf("case %s: errata refuses what rsyslogd loads: %v", v.name, err)
			}
		default:
			agree++
		}
	}
	t.Logf("%d configs read alike, %d refused by errata alone", agree, stricter)
	if stricter != refusedAlone {
		t.Errorf("errata alone refuses %d configs, not %d; read what it refuses with -v, and write the new count when it is right", stricter, refusedAlone)
	}
}

// refusedAlone is how many configs of the verdicts rsyslogd loads and
// errata refuses: those of re_match() and its kind, of an array of omfwd
// targets, which rsyslogd 8.2312 refuses, and of the forms the reference
// names as refused.
const refusedAlone = 58
