package ini

import (
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The fail2ban dialect is compared with fail2ban's own reader through a
// corpus of generated configurations and the value fail2ban 1.1.0's
// ConfigReader resolves for every key of every section of each, on Python
// 3.13.5 (testdata/oracle/fail2ban_oracle.py). fail2ban is not in the CI
// image, so the corpus is committed, and TestRegenerateFail2banCorpus
// writes it again where it is installed:
//
//	ERRATA_FAIL2BAN_PYTHON=python3 go test ./internal/extract/ini -run TestRegenerateFail2banCorpus
//
// with a Python that imports fail2ban, as Debian's python3 does with the
// fail2ban package installed.
const fail2banCorpus = "testdata/oracle/fail2ban.json"

// The oracle's marks: a value fail2ban resolves from a name no file sets
// or one it sets at run time, and a value it refuses.
const (
	oracleNotLiteral = "\x01notliteral"
	oracleRefused    = "\x01refused:"
)

// f2bOracleFiles are the files a generated configuration may hold: the
// jail's own, and those its [INCLUDES] may name, inc.conf and inc.local
// beside the file that names them, of which every configuration holds
// inc.conf, since errata refuses a missing one.
var f2bOracleFiles = []string{"jail.conf", "jail.d/a.conf", "jail.d/b.conf", "jail.local", "jail.d/a.local", "inc.local", "jail.d/inc.local"}

// f2bValuePiece draws a part of a generated value: text, a ; that may cut
// it, and each form of %(name)s fail2ban resolves or refuses, a loop among
// them when a, b and k name each other.
func f2bValuePiece(r *rand.Rand) string {
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	return pick("v", "x y", "é", ";x", " ; c", "%%", "%(k)s", "%(port)s", "%(a)s", "%(b)s", "%(PORT)s",
		"%(__name__)s", "%(s/port)s", "%(t/k)s", "%(default/k)s", "%(S/port)s", "%(s/nope)s", "%(nope/k)s",
		"%(missing)s", "%(fail2ban_version)s", "%(fail2ban_confpath)s", "[type=allports]", "%(s-x/k)s")
}

// f2bOracleLine draws one line of a generated file. A key is drawn from
// few, so a key written twice in a section, which fail2ban refuses, comes
// up in some files.
func f2bOracleLine(r *rand.Rand) string {
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	var line string
	switch r.IntN(16) {
	case 0:
		line = pick("[DEFAULT]", "[s]", "[t]", "[s-x]", "[INCLUDES]", "[S]", "[u]", "[v]")
	case 1, 2:
		line = pick("# c", "; c", "", "  more", "\tmore %(k)s")
	case 3:
		line = pick("before = inc.conf", "after = inc.conf", "before = inc.local", "after = missing.local", "before = sub/", "after = inc.conf\n  inc.local")
	case 4:
		if r.IntN(16) == 0 {
			line = pick("junk", "k", "[s ;x]")
		}
	default:
		var v strings.Builder
		for range r.IntN(4) {
			if r.IntN(30) == 0 {
				v.WriteString(pick("50%", "%(k)"))
				continue
			}
			v.WriteString(f2bValuePiece(r))
		}
		line = pick("k", "port", "a", "b", "Port", "c", "d", "e", "f", "g", "h", "i", "j", "l", "m", "n", "o", "p", "q") + pick(" = ", "=", ": ") + v.String()
	}
	return line + pick("\n", "\n", "\n", "\r\n", "\r")
}

// f2bOracleBody draws a file: a header first most of the time, then lines.
func f2bOracleBody(r *rand.Rand) string {
	var b strings.Builder
	if r.IntN(40) != 0 {
		b.WriteString([]string{"[DEFAULT]\n", "[s]\n", "[t]\n"}[r.IntN(3)])
	}
	for range r.IntN(8) {
		b.WriteString(f2bOracleLine(r))
	}
	return b.String()
}

// fail2banInputs are the corpus's configurations, each its files as name,
// NUL, body, NUL, in turn, the two inc.conf always among them.
func fail2banInputs() []string {
	return extracttest.GenerateCorpus(359, func(r *rand.Rand) string {
		var b strings.Builder
		for _, name := range f2bOracleFiles {
			if r.IntN(2) == 0 {
				b.WriteString(name + "\x00" + f2bOracleBody(r) + "\x00")
			}
		}
		b.WriteString("jail.d/inc.conf\x00" + f2bOracleBody(r) + "\x00")
		b.WriteString("inc.conf\x00" + f2bOracleBody(r))
		return b.String()
	})
}

// f2bConfiguration is the files of a corpus input.
func f2bConfiguration(input string) memF2b {
	parts := strings.Split(input, "\x00")
	files := memF2b{}
	for i := 0; i+1 < len(parts); i += 2 {
		files[parts[i]] = parts[i+1]
	}
	return files
}

// TestRegenerateFail2banCorpus writes the corpus again, from the Python
// named in ERRATA_FAIL2BAN_PYTHON, and is skipped without it.
func TestRegenerateFail2banCorpus(t *testing.T) {
	python := os.Getenv("ERRATA_FAIL2BAN_PYTHON")
	if python == "" {
		t.Skip("set ERRATA_FAIL2BAN_PYTHON to a Python with fail2ban to write the fail2ban corpus again")
	}
	extracttest.WriteCorpus(t, fail2banCorpus, fail2banInputs(), python, "-I", "testdata/oracle/fail2ban_oracle.py")
}

// The fail2ban dialect reads every configuration of the corpus in
// fail2ban's order and resolves every key of every section as fail2ban
// does: the value, a value it marks where fail2ban finds no name or a
// run-time one, and a refusal of a read or a value fail2ban refuses.
func TestFail2banAgreesWithFail2ban(t *testing.T) {
	cases := extracttest.ReadCorpus(t, fail2banCorpus, fail2banInputs())
	var values, marked, refused int
	for i, c := range cases {
		files := f2bConfiguration(c.Input)
		var names []string
		for name := range files {
			names = append(names, name)
		}
		slices.Sort(names)
		tops, _, err := f2bOrder(names, f2bPlace{dir: ".", family: "jail"})
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		m := core.NewMeter(0)
		l := newF2bLoader(files, ".", core.MaxBytes(0), m)
		err = l.load(tops)
		switch {
		case c.Refused != "" && err == nil:
			t.Errorf("case %d %q: fail2ban refuses it (%s) and errata reads it", i, c.Input, c.Refused)
			continue
		case c.Refused == "" && err != nil:
			t.Errorf("case %d %q: fail2ban reads it and errata refuses it: %v", i, c.Input, err)
			continue
		case c.Refused != "":
			refused++
			continue
		}
		for _, e := range c.Entries {
			got, err := l.store.value(e[0], e[1], m)
			switch want := e[2]; {
			case strings.HasPrefix(want, oracleRefused):
				if err == nil {
					t.Errorf("case %d %q: %s %s: fail2ban refuses it (%s), errata reads %s", i, c.Input, e[0], e[1], want, f2bTexts(got))
				}
				refused++
			case err != nil || len(got) != 1:
				t.Errorf("case %d %q: %s %s: fail2ban reads %q, errata %s, %v", i, c.Input, e[0], e[1], want, f2bTexts(got), err)
			case want == oracleNotLiteral:
				if !got[0].NotLiteral {
					t.Errorf("case %d %q: %s %s: fail2ban finds a name no file sets, errata reads %q", i, c.Input, e[0], e[1], got[0].Text)
				}
				marked++
			case got[0].NotLiteral || got[0].Text != want:
				t.Errorf("case %d %q: %s %s: fail2ban reads %q, errata %q, not literal %t", i, c.Input, e[0], e[1], want, got[0].Text, got[0].NotLiteral)
			default:
				values++
			}
		}
	}
	if values < extracttest.OracleCases || marked < extracttest.OracleCases/4 || refused < extracttest.OracleCases/10 {
		t.Errorf("the corpus holds %d values, %d marked and %d refused", values, marked, refused)
	}
	if testing.Verbose() {
		t.Logf("%d values, %d marked, %d refused", values, marked, refused)
	}
}
