package ini

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/coretest"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// entryDialects are the dialects whose extractor returns the entries its
// query wants, every dialect but fail2ban.
var entryDialects = []*iniDialect{gitDialect, ansibleDialect, toxDialect, phpDialect, systemdDialect, plainDialect}

// fuzzFiles are names that choose each dialect.
var fuzzFiles = []string{"setup.cfg", ".gitmodules", "x/.git/config", "hosts", "inventory/a", "tox.ini", "php.ini", "etc/php/conf.d/a.ini", "a.service", "web.container.d/a.conf"}

// Every dialect reads any file into entries at lines inside it, holding no
// more bytes than the file, and an ini extractor returns exactly the values
// of the entries its query wants. A spec's host over maxHostMatch bytes is
// the exception: it is refused against a line whose host has a range or a
// port, which the reader reads, so that refusal is not checked against the
// reader (TestLongSpecHostIsRefusedAgainstARange checks when it comes).
func FuzzINI(f *testing.F) {
	// The dialect is the index in entryDialects (0 git, 1 ansible, 2 tox,
	// 3 php, 4 systemd, 5 plain), and any other byte none, which the file's
	// name, the index in fuzzFiles, chooses. fail2ban, which merges files
	// rather than return each entry, has FuzzFail2ban.
	f.Add(uint8(5), uint8(0), setupCfg, "options", "", "", "install_requires")
	f.Add(uint8(5), uint8(0), "a = 1\n[s]\n  k = a\n\n  b\n# c\n\tc\n[t]\nk: 2\r\n", "s", "", "", "k")
	f.Add(uint8(0), uint8(0), gitconfig, "remote", "origin", "", "fetch")
	f.Add(uint8(9), uint8(1), gitmodules, "submodule", "Docs", "", "url")
	f.Add(uint8(0), uint8(0), "A", "A", "0", "", "A")
	f.Add(uint8(0), uint8(0), "\xef\xbb\xbf[a \"b\\\"c\"] k = \"x ; y\" \\\n z # c\r\n[A.B]K\n", "a", "b", "", "k")
	f.Add(uint8(9), uint8(3), inventory, "web", "", "web1", "")
	f.Add(uint8(1), uint8(0), inventory, "web:vars", "", "", "ntp")
	f.Add(uint8(1), uint8(0), "h1 a='x y' b=\"c\\\"d\" x=\"5 # c\" # e\fh2\u2028[g:children]\nweb # c\n", "ungrouped", "", "h1", "b")
	f.Add(uint8(9), uint8(5), "[testenv]\ndeps = a # c\n  b\\\n  c\ncommands = x \\#y\n", "testenv", "", "", "DEPS")
	f.Add(uint8(9), uint8(6), "[PHP]\na = x \"y ; z\" 'w' ; c\nb = E_ALL & ~E_DEPRECATED\nc = ${HOME:-x}\nd[] = on\n", "PHP", "", "", "a")
	f.Add(uint8(9), uint8(8), "\xef\xbb\xbf[Service]\nExecStart=/a \\\n# c\n  -x\nExecStart=\n\nExecStart=%h\\\n\r\n[Unit]\x00X=1\n\rY", "Service", "", "", "ExecStart")
	f.Add(uint8(4), uint8(0), "[S]\nK=a\\\n\\\nK=\nK=b\\", "S", "", "", "K")
	// The nightly's find of 2026-10-23: line 3's host has a port.
	f.Add(uint8(1), uint8(0), "[g]\nh v=1\ndb1:2222 v=1\n", "g", "", strings.Repeat("d", maxHostMatch+1), "v")
	f.Fuzz(func(t *testing.T, dialect, file uint8, data, section, sub, host, key string) {
		i := Spec{File: fuzzFiles[int(file)%len(fuzzFiles)], Section: section, Host: host, Key: key}
		if int(dialect) < len(entryDialects) {
			i.Dialect = entryDialects[dialect].name
		}
		if sub != "" {
			i.Subsection = &sub
		}
		_ = Place(i) // Place takes any spec, built or not
		e, err := Build(i)
		if err != nil {
			return
		}
		if len(host) > maxHostMatch {
			// By its text: core.LineError keeps the message, not the error.
			if _, err := e.(core.EntryExtractor).FromData([]byte(data)); err != nil && strings.Contains(err.Error(), errHostTooLong.Error()) {
				return
			}
		}
		coretest.CheckEntryValues(t, e.(core.EntryExtractor), []byte(data), len(data))
	})
}

// memF2b is a fail2ban source of files in memory.
type memF2b map[string]string

func (m memF2b) read(file string, _ int64) ([]byte, error) {
	if strings.HasSuffix(file, "/") {
		return nil, core.ErrDirectory
	}
	d, ok := m[file]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(d), nil
}

// fail2ban reads any jail.conf and jail.local, the files they include named
// inc.conf and inc.local, into at most one value for a section's key, at a
// line of one of the files that holds the key. Each file's entries sit at
// their lines, as every dialect's do (coretest.CheckEntryValues). A value
// whose raw text holds no % is that text, literal unless a template
// marks it, which no file here is.
func FuzzFail2ban(f *testing.F) {
	f.Add("[INCLUDES]\nbefore = inc.conf\n[DEFAULT]\nport = ssh\naction = %(banaction)s[port=\"%(port)s\", name=%(__name__)s]\n[sshd]\nport = 2222\n",
		"[sshd]\nbanaction = nftables[type=allports] ; c\n", "[DEFAULT]\nbanaction = iptables\n", "sshd", "action")
	f.Add("[s]\na = %(b)s\nb = %(a)s\n", "[s]\nc = 100%%\n  %(s/c)s\n", "", "s", "a")
	f.Add("[DEFAULT]\nk = %(known/x)s %(fail2ban_version)s\n[s]\n", "[INCLUDES]\nafter = inc.conf\n", "[s]\nk = x;y ;z\n", "DEFAULT", "K")
	f.Add("[s]\r\nk=\r\n\tv\r\n\r\n  w ; c\r\n", "k = 1\n", "[s?x]\n", "s", "k")
	f.Add("[DEFAULT]\nport = ssh\n[sshd]\n", "[sshd]\nport = 2222 ; c\n", "", "sshd", "Port")
	f.Fuzz(func(t *testing.T, conf, local, inc, section, key string) {
		src := memF2b{"jail.conf": conf, "jail.local": local, "inc.conf": inc, "inc.local": local}
		q, err := fail2banQuery(Spec{Section: section, Key: key})
		if err != nil {
			return
		}
		for _, data := range []string{conf, local} {
			coretest.CheckEntryValues(t, core.EntryExtractor{Source: core.Source{File: "jail.conf", Limit: core.MaxBytes(0)}, Query: q, Read: fail2banDialect.read}, []byte(data), len(data))
		}
		m := core.NewMeter(len(section) + len(key))
		l := newF2bLoader(src, ".", core.MaxBytes(0), m)
		if err := l.load([]string{"jail.conf", "jail.local"}); err != nil {
			return
		}
		got, err := l.store.value(string(q.Section), string(q.Key), m)
		if err != nil {
			return
		}
		raw, found := l.store.lookup(string(q.Section), string(q.Key))
		checkFuzzFail2ban(t, src, string(q.Key), got, raw, found)
	})
}

// checkFuzzFail2ban holds FuzzFail2ban's values to its rules.
func checkFuzzFail2ban(t *testing.T, src memF2b, key string, got []check.Value, raw f2bValue, found bool) {
	t.Helper()
	if len(got) != min(1, btoi(found)) {
		t.Fatalf("%d values where the key is found: %t", len(got), found)
	}
	if len(got) == 0 {
		return
	}
	v := got[0]
	data, ok := src[v.At.File]
	if !ok || v.At.Line < 1 || v.At.Line > core.LastLine([]byte(data)) {
		t.Fatalf("a value at %s:%d, outside the files", v.At.File, v.At.Line)
	}
	if line := extracttest.RawLine([]byte(data), v.At.Line); !strings.Contains(strings.ToLower(line), key) {
		t.Fatalf("line %d of %s is %q, which does not hold the key %q", v.At.Line, v.At.File, line, key)
	}
	if !strings.Contains(raw.text, "%") && (v.NotLiteral || v.Text != raw.text) {
		t.Fatalf("the value %q, not literal %t, of a raw text %q with no %%", v.Text, v.NotLiteral, raw.text)
	}
	if v.NotLiteral && v.Text != raw.text {
		t.Fatalf("a not literal value %q that is not its raw text %q", v.Text, raw.text)
	}
}

// btoi is 1 for true.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
