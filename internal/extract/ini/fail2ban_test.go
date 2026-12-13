package ini

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// f2b is a fail2ban spec over files.
func f2b(section, key string, files ...string) Spec {
	return Spec{Where: whereOf(files), Section: section, Key: key}
}

// whereOf is file: for one name without a glob, else files:.
func whereOf(files []string) (w core.Where) {
	if len(files) == 1 && !strings.ContainsAny(files[0], "*?[") {
		w.File = files[0]
		return w
	}
	w.Files = files
	return w
}

// f2bValues extracts s from a git repository of files and lists the values
// as text@file:line, a not literal one marked with a !.
func f2bValues(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	return f2bTexts(mustRun(t, s, extracttest.Tracked(t, files)))
}

func f2bTexts(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, mark+v.Text+"@"+v.At.File+":"+strconv.Itoa(v.At.Line))
	}
	return strings.Join(out, " ")
}

// f2bError is the error of extracting s from files.
func f2bError(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	got, err := run(t, s, extracttest.Tracked(t, files))
	if err == nil {
		t.Fatalf("no error, values %s", f2bTexts(got))
	}
	return err.Error()
}

// fail2ban reads jail.conf, jail.d/*.conf by name, jail.local and
// jail.d/*.local by name, each over the one before, whichever of them
// files: names: run through fail2ban 1.1's ConfigReader, each case reads
// the value given. Planted breaks: the drop-ins read after jail.local, and
// jail.d/*.conf read in reverse.
func TestFail2banReadsFilesInFail2bansOrder(t *testing.T) {
	files := map[string]string{"jail.conf": "[sshd]\nport = 1\n"}
	for _, c := range []struct {
		name, add, body, glob, want string
	}{
		{"jail.conf alone", "", "", "jail.conf", "1@jail.conf:2"},
		{"jail.d/b.conf over jail.conf", "jail.d/b.conf", "[sshd]\nport = 2\n", "jail.d/*", "2@jail.d/b.conf:2"},
		{"jail.d/a.conf before b.conf", "jail.d/a.conf", "[sshd]\nport = 3\n", "jail.conf", "2@jail.d/b.conf:2"},
		{"jail.local over jail.d/b.conf", "jail.local", "[sshd]\nport = 4\n", "jail.d/*.conf", "4@jail.local:2"},
		{"jail.d/x.local over jail.local", "jail.d/x.local", "[sshd]\nport = 5\n", "jail.local", "5@jail.d/x.local:2"},
		{"jail.d/w.local before x.local", "jail.d/w.local", "[sshd]\nport = 6\n", "jail.d/*.local", "5@jail.d/x.local:2"},
		{"a hidden drop-in is not read", "jail.d/.y.local", "[sshd]\nport = 7\n", "jail.conf", "5@jail.d/x.local:2"},
		{"nor one of another name", "jail.d/z.local.bak", "[sshd]\nport = 8\n", "jail.d/*", "5@jail.d/x.local:2"},
	} {
		if c.add != "" {
			files[c.add] = c.body
		}
		s := f2b("sshd", "port")
		s.Files = []string{c.glob}
		if got := f2bValues(t, files, s); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// fail2ban.conf and its drop-ins read the same way, and file: reads the one
// file and what it includes.
func TestFail2banReadsTheServersFilesAndOneFile(t *testing.T) {
	files := map[string]string{
		"etc/fail2ban/fail2ban.conf":         "[Definition]\nloglevel = INFO\n",
		"etc/fail2ban/fail2ban.d/10.conf":    "[Definition]\nloglevel = DEBUG\n",
		"etc/fail2ban/fail2ban.local":        "[Definition]\nlogtarget = SYSLOG\n",
		"etc/fail2ban/fail2ban.d/README.txt": "x",
	}
	if got := f2bValues(t, files, f2b("Definition", "loglevel", "etc/fail2ban/fail2ban.d/*")); got != "DEBUG@etc/fail2ban/fail2ban.d/10.conf:2" {
		t.Errorf("files: got %s", got)
	}
	if got := f2bValues(t, files, f2b("Definition", "loglevel", "etc/fail2ban/fail2ban.conf")); got != "INFO@etc/fail2ban/fail2ban.conf:2" {
		t.Errorf("file: got %s", got)
	}
}

// Every section has the keys [DEFAULT] gives it that it does not set; a
// section no file writes has none, and section: DEFAULT reads the defaults.
// Planted break: lookup without the [DEFAULT] step.
func TestFail2banGivesEverySectionTheDefaults(t *testing.T) {
	files := map[string]string{
		"jail.conf":  "[DEFAULT]\nbantime = 10m\nport = ssh\n[sshd]\nport = 22\n",
		"jail.local": "[DEFAULT]\nbantime = 1h\n[recidive]\n",
	}
	for _, c := range []struct {
		section, key, want string
	}{
		{"sshd", "bantime", "1h@jail.local:2"},
		{"sshd", "port", "22@jail.conf:5"},
		{"recidive", "port", "ssh@jail.conf:3"},
		{"DEFAULT", "port", "ssh@jail.conf:3"},
		{"nginx", "port", ""},
		{"sshd", "maxretry", ""},
	} {
		if got := f2bValues(t, files, f2b(c.section, c.key, "jail.conf", "jail.local")); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.section, c.key, got, c.want)
		}
	}
}

// %(name)s is resolved against the section, then [DEFAULT], at any depth,
// on the values the last file left; %(sec/key)s, %(default/key)s and
// %(__name__)s as fail2ban resolves them. %(Sec/key)s, which configparser
// looks up in lower case, is found only where %(sec/key)s is written too. Each want is fail2ban 1.1's
// ConfigReader's. Planted breaks: names looked up in [DEFAULT] first, and
// a name resolved in the file that set it rather than after the merge.
func TestFail2banResolvesInterpolation(t *testing.T) {
	files := map[string]string{
		"jail.conf": "[DEFAULT]\nport = ssh\nbanaction = iptables-multiport\n" +
			"action_ = %(banaction)s[name=%(__name__)s, port=\"%(port)s\"]\naction = %(action_)s\n" +
			"[sshd]\nport = 2222\nlow = %(sshd/port)s\nup = %(Sshd/port)s\ndef = %(default/port)s\nname = %(__name__)s\npct = 100%%\nmixed = %(PORT)s\nboth = %(Sshd/port)s%(sshd/port)s\n" +
			"[other]\nviasec = %(sshd/banaction)s\n",
		"jail.local": "[DEFAULT]\nbanaction = nftables[type=allports]\n",
	}
	for _, c := range []struct {
		section, key, want string
	}{
		{"sshd", "action", `nftables[type=allports][name=sshd, port="2222"]@jail.conf:5`},
		{"sshd", "low", "2222@jail.conf:8"},
		{"sshd", "up", "!%(Sshd/port)s@jail.conf:9"},
		{"sshd", "def", "ssh@jail.conf:10"},
		{"sshd", "name", "sshd@jail.conf:11"},
		{"sshd", "pct", "100%@jail.conf:12"},
		{"sshd", "mixed", "2222@jail.conf:13"},
		{"sshd", "both", "22222222@jail.conf:14"},
		{"other", "viasec", "nftables[type=allports]@jail.conf:16"},
		{"other", "action", `nftables[type=allports][name=other, port="ssh"]@jail.conf:5`},
		{"DEFAULT", "banaction", "nftables[type=allports]@jail.local:2"},
	} {
		if got := f2bValues(t, files, f2b(c.section, c.key, "jail.conf", "jail.local")); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.section, c.key, got, c.want)
		}
	}
}

// A name errata cannot resolve leaves the value as written and not
// literal: one no file sets, one under known/, which fail2ban fills from
// the jail's filter, the two fail2ban-client sets, and __name__ in
// [DEFAULT], which each jail reads as its own name. Planted breaks: an
// unset name read as the empty text, and each run-time name looked up as
// a key.
func TestFail2banMarksWhatItCannotResolve(t *testing.T) {
	files := map[string]string{
		"jail.conf": "[DEFAULT]\nname = %(__name__)s\nfail2ban_confpath = /x\n" +
			"[sshd]\nlog = %(sshd_log)s\nknown = %(known/port)s\nver = %(fail2ban_version)s\npath = %(fail2ban_confpath)s\nself = %(sshd/missing)s\nknown/x = 1\nkx = %(known/x)s\n" +
			"[own]\nfail2ban_confpath = /y\npath = %(fail2ban_confpath)s\n",
	}
	for _, c := range []struct {
		section, key, want string
	}{
		{"DEFAULT", "name", "!%(__name__)s@jail.conf:2"},
		{"sshd", "name", "sshd@jail.conf:2"},
		{"sshd", "log", "!%(sshd_log)s@jail.conf:5"},
		{"sshd", "known", "!%(known/port)s@jail.conf:6"},
		{"sshd", "ver", "!%(fail2ban_version)s@jail.conf:7"},
		{"sshd", "path", "!%(fail2ban_confpath)s@jail.conf:8"},
		{"sshd", "self", "!%(sshd/missing)s@jail.conf:9"},
		{"sshd", "kx", "!%(known/x)s@jail.conf:11"},
		{"own", "path", "/y@jail.conf:14"},
	} {
		if got := f2bValues(t, files, f2b(c.section, c.key, "jail.conf")); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.section, c.key, got, c.want)
		}
	}
}

// configparser resolves ten levels of names inside names and refuses the
// eleventh, so a name that refers to itself is refused, not followed; so
// is a % that is not %% or %(name)s. Planted break: the depth check at 11.
func TestFail2banRefusesALoopAndABadPercent(t *testing.T) {
	chain := func(n int) string {
		var b strings.Builder
		b.WriteString("[s]\na = %(a1)s\n")
		for i := 1; i < n; i++ {
			b.WriteString("a" + strconv.Itoa(i) + " = %(a" + strconv.Itoa(i+1) + ")s\n")
		}
		b.WriteString("a" + strconv.Itoa(n) + " = end\n")
		return b.String()
	}
	if got := f2bValues(t, map[string]string{"jail.conf": chain(10)}, f2b("s", "a", "jail.conf")); got != "end@jail.conf:2" {
		t.Errorf("ten levels: got %s", got)
	}
	for name, c := range map[string]struct{ body, want string }{
		"eleven levels": {chain(11), "jail.conf: line 2: a in section \"s\": the value refers through more than 10 levels"},
		"a loop":        {"[DEFAULT]\na = %(b)s\nb = x%(a)s\n[s]\n", "jail.conf: line 2: a in section \"s\": the value refers through more than 10 levels"},
		"a lone %":      {"[s]\na = 50%\n", "jail.conf: line 2: a in section \"s\": a % is not followed by % or (name)s, which fail2ban refuses"},
		"%( unclosed":   {"[s]\na = %(b)\nb = 1\n", "a % is not followed by % or (name)s"},
		"a bad nested":  {"[s]\na = %(b)s\nb = 5%\n", "a % is not followed by % or (name)s"},
	} {
		if got := f2bError(t, map[string]string{"jail.conf": c.body}, f2b("s", "a", "jail.conf")); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// [INCLUDES] before and after read the files they name before and after
// the file, each followed by the .local beside it; a missing .local is
// passed over, as fail2ban passes it over. Each want is fail2ban 1.1's.
// Planted breaks: after read before, and the .local beside an include not
// read.
func TestFail2banFollowsIncludes(t *testing.T) {
	files := map[string]string{
		"jail.conf":          "[INCLUDES]\nbefore = paths-debian.conf\nafter = sub/after.conf\n[sshd]\nport = 1\nbb = %(b)s\nlog = %(sshd_log)s\n",
		"paths-debian.conf":  "[INCLUDES]\nbefore = paths-common.conf\nafter = paths-overrides.local\n[DEFAULT]\nsshd_log = /var/log/auth.log\n",
		"paths-common.conf":  "[DEFAULT]\nsshd_log = common\nb = common\n",
		"paths-common.local": "[DEFAULT]\nb = local\n",
		"sub/after.conf":     "[sshd]\nport = 2\n",
		"sub/after.local":    "[INCLUDES]\nafter = /etc/fail2ban/abs.conf\n[sshd]\nport = 3\n",
		"abs.conf":           "[sshd]\nport = 4\n",
	}
	for key, want := range map[string]string{
		"port": "4@abs.conf:2",
		"bb":   "local@jail.conf:6",
		"log":  "/var/log/auth.log@jail.conf:7",
	} {
		if got := f2bValues(t, files, f2b("sshd", key, "jail.conf")); got != want {
			t.Errorf("%s: got %s, want %s", key, got, want)
		}
	}
}

// An include that names a directory is passed over, as configparser
// passes over a file it cannot open, and max_bytes bounds the files read
// in all, the included ones too. Planted breaks: a directory refused, and
// the error that does not name the bound in all.
func TestFail2banPassesOverADirectoryAndBoundsTheBytes(t *testing.T) {
	dir := map[string]string{"jail.conf": "[INCLUDES]\nbefore = sub\n  sub/\n[s]\nk = 1\n", "sub/x.conf": "[s]\nk = 2\n"}
	if got := f2bValues(t, dir, f2b("s", "k", "jail.conf")); got != "1@jail.conf:5" {
		t.Errorf("a directory: got %s", got)
	}
	big := map[string]string{"jail.conf": "[INCLUDES]\nbefore = x.conf\n[s]\n", "x.conf": "[s]\nk = 1234567890\n"}
	s := f2b("s", "k", "jail.conf")
	s.MaxBytes = 40
	if got, want := f2bError(t, big, s), "the files the extractor reads hold at most max_bytes, 40, in all"; !strings.Contains(got, want) {
		t.Errorf("max_bytes: got %q, want %q", got, want)
	}
}

// An include errata cannot read is refused: outside the repository, a
// missing file other than a .local, and paths fail2ban resolves with %;
// a file that includes itself is read once more, as fail2ban reads it.
// Planted break: the missing .conf passed over.
func TestFail2banRefusesIncludesItCannotRead(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"outside /etc/fail2ban": {"[INCLUDES]\nbefore = /etc/x.conf\n[s]\n", `an include names "/etc/x.conf", outside the repository, whose values errata cannot read; only a relative path`},
		"above the root":        {"[INCLUDES]\nbefore = ../../x.conf\n[s]\n", `an include names "../../x.conf", outside the repository`},
		"a missing .conf":       {"[INCLUDES]\nbefore = paths-debian.conf\n[s]\n", `an include names "paths-debian.conf", which the repository does not hold`},
		"a % in the path":       {"[INCLUDES]\nbefore = %(p)s\np = x.conf\n[s]\n", "jail.conf: line 2: [INCLUDES] before is \"%(p)s\""},
	} {
		if got := f2bError(t, map[string]string{"jail.conf": c.body}, f2b("s", "k", "jail.conf")); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	// fail2ban reads ./jail.conf as a file it is not inside, until Python's
	// recursion limit ends the read; errata stops at its depth, and at a
	// count of reads, which fail2ban has none of.
	for name, c := range map[string]struct{ body, want string }{
		"itself by another path":  {"[INCLUDES]\nbefore = ./jail.conf\n[s]\n", "includes nest more than 32 deep"},
		"one file read too often": {"[INCLUDES]\nbefore = x.conf" + strings.Repeat("\n  x.conf", 10_000) + "\n[s]\n", "are read more than 10000 times in all"},
	} {
		if got := f2bError(t, map[string]string{"jail.conf": c.body, "x.conf": ""}, f2b("s", "k", "jail.conf")); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	self := map[string]string{"jail.conf": "[INCLUDES]\nbefore = jail.conf\n[s]\nk = 1\n"}
	if got := f2bValues(t, self, f2b("s", "k", "jail.conf")); got != "1@jail.conf:4" {
		t.Errorf("self: got %s", got)
	}
}

// A file fail2ban refuses is refused, each at its line: a key or a section
// twice in one file, a key before the first header, a line with no = or :,
// and a conditional section, which errata does not read. Planted break:
// the fail2ban reader out of strict mode.
func TestFail2banRefusesWhatFail2banRefuses(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"a key twice":     {"[s]\nk = 1\nK = 2\n", `jail.conf: line 3: the key "k" is set twice in section "s", which fail2ban refuses`},
		"a section twice": {"[s]\n[s]\n", `jail.conf: line 2: the section "s" is written twice, which fail2ban refuses`},
		"a key before":    {"k = 1\n[s]\n", "jail.conf: line 1: a key before the first section header, which fail2ban refuses"},
		"no = or :":       {"[s]\njunk\n", `jail.conf: line 2: "junk" is no section header`},
		"a ; inside [ ]":  {"[a ;b]\n", "jail.conf: line 1: a key before the first section header"},
		"conditional":     {"[Init?family=inet6]\nk = 1\n", `jail.conf: line 1: the section "Init?family=inet6" is conditional`},
	} {
		if got := f2bError(t, map[string]string{"jail.conf": c.body}, f2b("s", "k", "jail.conf")); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A value is cut at a ; that white space comes before, and an action with
// its parameters is returned as written, for a rule to compare or split.
func TestFail2banReadsValuesAsWritten(t *testing.T) {
	files := map[string]string{"jail.local": "[sshd] ; the jail\nbanaction = nftables[type=allports] ; all\nignoreip = 127.0.0.1/8;::1\n  10.0.0.0/8\n"}
	for key, want := range map[string]string{
		"banaction": "nftables[type=allports]@jail.local:2",
		"ignoreip":  "127.0.0.1/8;::1\n10.0.0.0/8@jail.local:3",
		"BanAction": "nftables[type=allports]@jail.local:2",
	} {
		if got := f2bValues(t, files, f2b("sshd", key, "jail.local")); got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
}

// In a template, a value inside one of the engine's blocks is not literal,
// and so is a [DEFAULT] value under a section only such a block writes.
func TestFail2banMarksATemplatesBlocks(t *testing.T) {
	files := map[string]string{"jail.local.j2": "[DEFAULT]\nport = ssh\n# {% if x %}\n[sshd]\nport = 2222\n# {% endif %}\n[web]\nport = {{ p }}\n"}
	for _, c := range []struct{ section, want string }{
		{"sshd", "!2222@jail.local.j2:5"},
		{"web", "!{{ p }}@jail.local.j2:8"},
	} {
		if got := f2bValues(t, files, f2b(c.section, "port", "jail.local.j2")); got != c.want {
			t.Errorf("%s: got %s, want %s", c.section, got, c.want)
		}
	}
	files["jail.local.j2"] = "[DEFAULT]\nport = ssh\n# {% if x %}\n[sshd]\n# {% endif %}\n"
	if got := f2bValues(t, files, f2b("sshd", "port", "jail.local.j2")); got != "!ssh@jail.local.j2:2" {
		t.Errorf("a section a block writes: got %s", got)
	}
}

// files: names one family in one directory, and files is fail2ban's alone.
// A key fail2ban sets at run time, and a section KNOWN/<s>, which fail2ban
// fills with the values later files override, are refused.
func TestFail2banRefusesFilesItCannotOrder(t *testing.T) {
	files := map[string]string{
		"a/jail.local": "[s]\n", "b/jail.d/x.local": "[s]\n", "a/fail2ban.local": "[s]\n", "a/paths-common.conf": "[s]\n",
		"a/jail.local.j2": "[s]\n",
	}
	for _, c := range []struct {
		files []string
		want  string
	}{
		{[]string{"a/jail.local", "a/paths-common.conf"}, `files names "a/paths-common.conf", which is no file of a jail`},
		{[]string{"a/jail.local", "b/jail.d/x.local"}, "which are in two directories"},
		{[]string{"a/jail.local", "a/fail2ban.local"}, "which fail2ban reads apart, as the jail and the fail2ban configuration"},
		{[]string{"a/jail.local"}, `"a/jail.local" and "a/jail.local.j2" both stand for "jail.local"`},
	} {
		s := f2b("s", "k")
		s.Files = c.files
		if got := f2bError(t, files, s); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.files, got, c.want)
		}
	}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Where: core.Where{Files: []string{"setup.cfg"}}, Section: "s", Key: "k"}, "ini: files is read only by the fail2ban dialect"},
		{Spec{Where: core.Where{File: "jail.conf", Files: []string{"jail.local"}}, Section: "s", Key: "k"}, "ini: file and files are both set"},
		{Spec{Where: core.Where{File: "jail.conf"}, Key: "k"}, "ini: fail2ban: section is required"},
		{Spec{Where: core.Where{File: "jail.conf"}, Section: "s", Key: "Known/port"}, `ini: fail2ban: key "Known/port" is one fail2ban sets at run time`},
		{Spec{Where: core.Where{File: "jail.conf"}, Section: "s", Key: "fail2ban_version"}, "is one fail2ban sets at run time"},
		{Spec{Where: core.Where{File: "jail.conf"}, Section: "KNOWN/s", Key: "port"}, `ini: fail2ban: section "KNOWN/s" is one fail2ban fills as it reads`},
	} {
		if _, err := Build(c.s); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.s, err, c.want)
		}
	}
}

// The dialect is chosen for jail's and fail2ban's files, and for any file
// of their drop-in directories; its key is compared in lower case.
func TestFail2banDialectIsChosenByName(t *testing.T) {
	for file, want := range map[string]string{
		"jail.conf": "fail2ban", "etc/fail2ban/jail.local": "fail2ban", "fail2ban.conf": "fail2ban", "fail2ban.local": "fail2ban",
		"jail.d/sshd.local": "fail2ban", "fail2ban.d/README": "fail2ban", "jail.local.j2": "fail2ban",
		"filter.d/sshd.conf": "plain", "paths-debian.conf": "plain", "jail.ini": "plain",
	} {
		if d, _ := chooseDialect("", file); d.name != want {
			t.Errorf("%s: %s, want %s", file, d.name, want)
		}
	}
	p := Place(Spec{Where: core.Where{File: "./jail.local", MaxBytes: 3}, Section: "sshd", Key: "BanTime"})
	if p.File != "jail.local" || p.Key != "bantime" || p.Dialect != "fail2ban" || p.Section != "sshd" {
		t.Errorf("place %+v", p)
	}
	d := Describe(Spec{Where: core.Where{Files: []string{"jail.d/*.local"}}, Section: "sshd", Key: "port"})
	if d.Label != "ini, fail2ban dialect on *.local" || !d.NotLiteral {
		t.Errorf("describe %+v", d)
	}
}

// Without the family's base file among the files read, a section's own key
// is the one fail2ban uses, since every other file is read after the base
// file, but a value the section takes from [DEFAULT], or through a
// %(sec/key)s name, is not literal: the host's jail.conf may set the key
// in the section, as Debian's sets [sshd] port = ssh, which
// fail2ban-client -d reads over the jail.local of the first case. With
// the base file read, or a file of no family read alone, the [DEFAULT]
// value is literal again. Planted breaks: lookup without the base file's
// mark, Extract that never sets it, shadowed that never shadows, a
// [DEFAULT] name shadowed under section: DEFAULT, a %(sec/key)s name left
// literal, the base file not seen, a file of no family taken for one, a
// %(known/key)s probed from [DEFAULT] without the base file, a key named
// known/q probed from [DEFAULT] without it, and the cause left out of a
// value read as written or resolved.
func TestFail2banMarksDefaultsWithoutTheBaseFile(t *testing.T) {
	local := "[DEFAULT]\nport = 2222\nbanaction = nftables\nact = %(banaction)s[port=%(port)s]\nbad = 50%\nknown/q = 50%\n" +
		"[sshd]\nenabled = true\nbantime = 1h\nk = %(port)s\nown = %(bantime)s\nsec = %(sshd/bantime)s\nkn = %(known/bad)s\nkq = %(known/q)s\n"
	files := map[string]string{"etc/fail2ban/jail.local": local}
	both := []string{"etc/fail2ban/jail.local", "etc/fail2ban/jail.d/*.local"}
	for _, c := range []struct {
		section, key, want string
	}{
		{"sshd", "port", "!2222@etc/fail2ban/jail.local:2"},
		{"sshd", "enabled", "true@etc/fail2ban/jail.local:8"},
		{"sshd", "k", "!%(port)s@etc/fail2ban/jail.local:10"},
		{"sshd", "own", "1h@etc/fail2ban/jail.local:11"},
		{"sshd", "sec", "!%(sshd/bantime)s@etc/fail2ban/jail.local:12"},
		{"sshd", "kn", "!%(known/bad)s@etc/fail2ban/jail.local:13"},
		{"sshd", "kq", "!%(known/q)s@etc/fail2ban/jail.local:14"},
		{"DEFAULT", "act", "nftables[port=2222]@etc/fail2ban/jail.local:4"},
	} {
		for _, s := range []Spec{f2b(c.section, c.key, both...), f2b(c.section, c.key, "etc/fail2ban/jail.local")} {
			if got := f2bValues(t, files, s); got != c.want {
				t.Errorf("%s %s from %v: got %s, want %s", c.section, c.key, s.Where, got, c.want)
			}
		}
	}
	root := extracttest.Tracked(t, files)
	for _, key := range []string{"port", "k"} {
		if got := mustRun(t, f2b("sshd", key, both...), root); len(got) != 1 || got[0].NotLiteralWhy != f2bShadowWhy {
			t.Errorf("the cause of %s: got %+v, want %q", key, got, f2bShadowWhy)
		}
	}
	files["etc/fail2ban/jail.conf"] = "[DEFAULT]\nport = 0:65535\n"
	if got := f2bValues(t, files, f2b("sshd", "port", both...)); got != "2222@etc/fail2ban/jail.local:2" {
		t.Errorf("with jail.conf: got %s", got)
	}
	alone := map[string]string{"etc/fail2ban/custom.conf": "[DEFAULT]\nport = 2222\n[sshd]\n"}
	if got := f2bValues(t, alone, Spec{Where: core.Where{File: "etc/fail2ban/custom.conf"}, Section: "sshd", Key: "port", Dialect: "fail2ban"}); got != "2222@etc/fail2ban/custom.conf:2" {
		t.Errorf("a file of no family: got %s", got)
	}
}

// With the base file unseen, a value a .conf drop-in wrote last is not
// literal, since a drop-in only the host holds may sort after it: Debian's
// jail.d/defaults-debian.conf sets [sshd] enabled = true and backend =
// systemd, and fail2ban 1.1 with it reads those over a jail.d/custom.conf
// that sets false and auto, and reads false and auto from a jail.d/sshd.conf.
// A value a .local wrote last is literal, as every .local is read after
// every .conf, and with the base file read nothing changes. Planted
// breaks: the drop-in mark left off, set on a .local, set on the files a
// drop-in includes not at all, set with the base file read, a drop-in's
// own key taken as literal in a resolution, and one of [DEFAULT] under
// section: DEFAULT taken as literal there.
func TestFail2banMarksAConfDropInWithoutTheBaseFile(t *testing.T) {
	custom := "[INCLUDES]\nafter = /etc/fail2ban/inc.conf\n[DEFAULT]\nba = nft\n[sshd]\nenabled = false\nbackend = auto\n"
	files := map[string]string{
		"jail.d/custom.conf": custom,
		"inc.conf":           "[sshd]\nport = 1\n",
		"jail.local":         "[DEFAULT]\nact = %(ba)s\n[sshd]\nbantime = 1h\nb2 = %(backend)s-x\n",
		"jail.d/z.local":     "[sshd]\nfindtime = 1d\n",
	}
	conf := []string{"jail.d/*.conf"}
	for _, c := range []struct {
		section, key, want string
		from               []string
	}{
		{"sshd", "enabled", "!false@jail.d/custom.conf:6", conf},
		{"sshd", "enabled", "!false@jail.d/custom.conf:6", []string{"jail.d/custom.conf"}},
		{"sshd", "port", "!1@inc.conf:2", conf},
		{"sshd", "b2", "!%(backend)s-x@jail.local:5", conf},
		{"DEFAULT", "ba", "!nft@jail.d/custom.conf:4", conf},
		{"DEFAULT", "act", "!%(ba)s@jail.local:2", conf},
		{"sshd", "bantime", "1h@jail.local:4", conf},
		{"sshd", "findtime", "1d@jail.d/z.local:2", conf},
	} {
		if got := f2bValues(t, files, f2b(c.section, c.key, c.from...)); got != c.want {
			t.Errorf("%s %s from %v: got %s, want %s", c.section, c.key, c.from, got, c.want)
		}
	}
	root := extracttest.Tracked(t, files)
	for _, key := range []string{"enabled", "b2"} {
		if got := mustRun(t, f2b("sshd", key, conf...), root); len(got) != 1 || got[0].NotLiteralWhy != f2bDropInWhy {
			t.Errorf("the cause of %s: got %+v, want %q", key, got, f2bDropInWhy)
		}
	}
	files["jail.local"] += "enabled = true\n"
	if got := f2bValues(t, files, f2b("sshd", "enabled", conf...)); got != "true@jail.local:6" {
		t.Errorf("a .local over the drop-in: got %s", got)
	}
	files["jail.conf"] = "[sshd]\n"
	if got := f2bValues(t, files, f2b("sshd", "backend", conf...)); got != "auto@jail.d/custom.conf:7" {
		t.Errorf("with jail.conf: got %s", got)
	}
	server := map[string]string{"fail2ban.d/log.conf": "[Definition]\nloglevel = DEBUG\n"}
	if got := f2bValues(t, server, f2b("Definition", "loglevel", "fail2ban.d/*.conf")); got != "!DEBUG@fail2ban.d/log.conf:2" {
		t.Errorf("fail2ban.d: got %s", got)
	}
}

// A file included from inside a template's block may be left out by the
// engine: its keys are not literal, and so is a [DEFAULT] value under a
// section only it writes. A %(sec/key)s name into a section only a block
// writes, and a name whose value a template computes, are not literal
// either. Planted breaks: an include line in a block not marked, the keys
// of a file it names left literal, a section only it writes counted as
// written, %(sec/key)s into a section a block writes falling back to
// [DEFAULT] as literal, and a name with a template's value resolved.
func TestFail2banMarksWhatATemplatesBlockIncludes(t *testing.T) {
	files := map[string]string{
		"jail.conf.j2": "[DEFAULT]\nport = ssh\n# {% if x %}\n[INCLUDES]\nbefore = inc.conf\n[web]\n# {% endif %}\n" +
			"[sshd]\nk = %(web/port)s\nba = {{ ba }}\nk2 = %(ba)s\n",
		"inc.conf": "[sshd]\nport = 2222\n[extra]\n",
	}
	for _, c := range []struct{ section, key, want string }{
		{"sshd", "port", "!2222@inc.conf:2"},
		{"extra", "port", "!ssh@jail.conf.j2:2"},
		{"sshd", "k", "!%(web/port)s@jail.conf.j2:9"},
		{"sshd", "k2", "!%(ba)s@jail.conf.j2:11"},
	} {
		if got := f2bValues(t, files, f2b(c.section, c.key, "jail.conf.j2")); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.section, c.key, got, c.want)
		}
	}
}

// An include path a template computes is refused, and a section whose
// name before the ? is not all of \w, such as a-b?x, is an ordinary
// section to fail2ban, not a conditional one. Planted breaks: the Jinja
// check of an include path dropped, and the \w check of a conditional
// section dropped.
func TestFail2banRefusesAComputedIncludeAndReadsAnOrdinaryQuestionMark(t *testing.T) {
	inc := map[string]string{"jail.conf.j2": "[INCLUDES]\nbefore = {{ inc }}.conf\n[s]\n"}
	if got, want := f2bError(t, inc, f2b("s", "k", "jail.conf.j2")), "jail.conf.j2: line 2: [INCLUDES] before names files a template engine computes"; !strings.Contains(got, want) {
		t.Errorf("a computed include: got %q, want %q", got, want)
	}
	plain := map[string]string{"jail.conf": "[a-b?x]\nk = 1\n"}
	if got := f2bValues(t, plain, f2b("a-b?x", "k", "jail.conf")); got != "1@jail.conf:2" {
		t.Errorf("[a-b?x]: got %s", got)
	}
}

// %(known/key)s is the jail filter's key where the filter sets it, which
// errata does not read, so the value is not literal. Where it does not,
// fail2ban reads a key of that name, else the section's key before the
// last file overrode it, else [DEFAULT]'s; errata resolves that one as
// fail2ban does and refuses what fail2ban refuses, unless a file writes
// [KNOWN/<section>], which fail2ban mixes in. Each want is fail2ban 1.1's
// ConfigReader's where it refuses, and not literal where it reads. Planted
// breaks: an overridden key not kept, an override in a block kept as sure,
// [DEFAULT] given a KNOWN, a written [KNOWN/s] not checked, a key named
// known/port not probed, a probe that always stops, a probe that never
// stops, a template's value probed, and the refusal named at every level
// of a loop.
func TestFail2banProbesTheKnownFallback(t *testing.T) {
	for name, c := range map[string]struct{ conf, local, want string }{
		"the overridden key":                {"[DEFAULT]\nport = 50%\n[s]\nport = 1\n", "[s]\nport = 2\nx = %(known/port)s\n", "!%(known/port)s@jail.local:3"},
		"a written [KNOWN/s]":               {"[DEFAULT]\nport = 50%\n[KNOWN/s]\nport = 1\n[s]\nx = %(known/port)s\n", "", "!%(known/port)s@jail.conf:6"},
		"the fallback stops":                {"[DEFAULT]\nport = %(missing)s\n[s]\nx = %(known/port)s%(x)s\n", "", "!%(known/port)s%(x)s@jail.conf:4"},
		"an override a block may leave out": {"[DEFAULT]\nport = 1\n[s]\nport = 50%\n", "", "!%(known/port)s@jail.local.j2:2"},
	} {
		files, names := map[string]string{"jail.conf": c.conf}, []string{"jail.conf", "jail.d/*"}
		if c.local != "" {
			files["jail.local"] = c.local
		}
		if strings.HasPrefix(name, "an override") {
			files["jail.local.j2"] = "[s]\nx = %(known/port)s\n# {% if x %}\nport = 2\n# {% endif %}\n"
		}
		if got := f2bValues(t, files, f2b("s", "x", names...)); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
	tmpl := map[string]string{"jail.conf.j2": "[DEFAULT]\nport = {{ p }}%\n[s]\nx = %(known/port)s\n"}
	if got := f2bValues(t, tmpl, f2b("s", "x", "jail.conf.j2")); got != "!%(known/port)s@jail.conf.j2:4" {
		t.Errorf("a template's default: got %s", got)
	}
	defaults := map[string]string{"jail.conf": "[DEFAULT]\nport = 50%\nx = %(known/port)s\n", "jail.local": "[DEFAULT]\nport = 1\n"}
	if got := f2bValues(t, defaults, f2b("DEFAULT", "x", "jail.conf", "jail.d/*")); got != "!%(known/port)s@jail.conf:3" {
		t.Errorf("[DEFAULT], which has no KNOWN: got %s", got)
	}
	for name, c := range map[string]struct{ body, want string }{
		"the default":        {"[DEFAULT]\nport = 50%\n[s]\nx = %(known/port)s\n", `jail.conf: line 4: x in section "s": %(known/port)s is "50%" where the jail's filter does not set port, which fail2ban refuses: a % is not followed by`},
		"a key of that name": {"[s]\nknown/port = 50%\nx = %(known/port)s\n", `%(known/port)s is "50%" where the jail's filter does not set port, which fail2ban refuses`},
		"a loop":             {"[DEFAULT]\nx = %(known/x)s\n[s]\n", `%(known/x)s is "%(known/x)s" where the jail's filter does not set x, which fail2ban refuses: the value refers through more than 10 levels`},
		"reading on":         {"[DEFAULT]\nport = 1\n[s]\nx = %(known/port)s%(x)s\n", "the value refers through more than 10 levels"},
		"a run-time name":    {"[s]\nx = %(known/fail2ban_version)s%(x)s\n", "the value refers through more than 10 levels"},
	} {
		got := f2bError(t, map[string]string{"jail.conf": c.body}, f2b("s", "x", "jail.conf"))
		if !strings.Contains(got, c.want) || strings.Count(got, "where the jail's filter") > 1 {
			t.Errorf("%s: got %q, want %q once", name, got, c.want)
		}
	}
}

// A file that is not UTF-8 is refused, and the refusal says what fail2ban
// does with it: logs it and starts without it.
func TestFail2banRefusesAFileThatIsNotUTF8(t *testing.T) {
	got := f2bError(t, map[string]string{"jail.local": "[s]\nk = \xff\n"}, f2b("s", "k", "jail.local"))
	if want := "jail.local: line 2: the file is not UTF-8, which fail2ban logs and passes over, starting without any value it sets; errata refuses it rather than return values fail2ban never reads"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
