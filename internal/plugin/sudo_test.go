package plugin

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// The paths a plugin may read as root are lines of three fields after the
// plugin's pin, which Format writes back after its builds' lines; a plugin
// whose version changes keeps them. Planted breaks: addLine reading a
// sudo line as a pin; Format leaving the sudo lines out; Put dropping
// them with the pin.
func TestALockRecordsThePathsAPluginReadsAsRoot(t *testing.T) {
	text := "baremetal 0.1.0 darwin/arm64 " + sumA + "\nbaremetal 0.1.0 linux/amd64 " + sumA + " env=HOME,SSH_AUTH_SOCK\n" +
		"baremetal sudo /etc/shadow\nbaremetal sudo /root/.ssh/authorized_keys\n" +
		"csv 0.1.0 linux/amd64 " + sumA + "\n"
	l, err := ParseLock([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{"baremetal": {"/etc/shadow", "/root/.ssh/authorized_keys"}}; !maps.EqualFunc(l.Sudo, want, slices.Equal[[]string]) {
		t.Fatalf("Sudo = %q, want %q", l.Sudo, want)
	}
	if got := string(l.Format()); got != text {
		t.Fatalf("Format wrote\n%s\nwant\n%s", got, text)
	}
	l.Put(Pin{Name: "baremetal", Version: "0.2.0", Sums: map[string]string{"linux/amd64": strings.Repeat("c", 64)}})
	want := "baremetal 0.2.0 linux/amd64 sha256:" + strings.Repeat("c", 64) + "\nbaremetal sudo /etc/shadow\nbaremetal sudo /root/.ssh/authorized_keys\ncsv 0.1.0 linux/amd64 " + sumA + "\n"
	if got := string(l.Format()); got != want {
		t.Fatalf("after an upgrade Format wrote\n%s\nwant\n%s", got, want)
	}
}

// A sudo line before the plugin's pin, one whose path errata would not
// record, and one written twice are refused with the line's number. A
// path that holds a character sudoers reads as syntax is one errata would
// not record: a hand written line /root/x,/bin/sh would stand for a
// sudoers line that grants a root shell (#342). Planted breaks:
// addSudo not asking for the pin; CheckRootPath not called; the
// duplicate let through; CheckRootPath taking sudoers' syntax.
func TestALockRefusesASudoLineItCannotRecord(t *testing.T) {
	pin := "baremetal 0.1.0 linux/amd64 " + sumA + "\n"
	for text, want := range map[string]string{
		"baremetal sudo /etc/shadow\n" + pin:                             "errata.lock:1: the sudo line of baremetal comes before any line that pins baremetal",
		pin + "baremetal sudo etc/shadow\n":                              `errata.lock:2: the sudo line of baremetal: the path "etc/shadow" is not absolute`,
		pin + "baremetal sudo /etc/../shadow\n":                          "is not absolute and written clean",
		pin + "baremetal sudo /\n":                                       "is not absolute and written clean",
		pin + "baremetal sudo /etc/shadow/\n":                            "is not absolute and written clean",
		pin + "baremetal sudo /etc/shadow\nbaremetal sudo /etc/shadow\n": "errata.lock:3: the sudo line of baremetal names /etc/shadow twice",
		pin + "baremetal sudo /etc/shadow extra\n":                       "holds 4 fields; a sudo line is",
		pin + "baremetal sudo /root/x,/bin/sh\n":                         `errata.lock:2: the sudo line of baremetal: the path "/root/x,/bin/sh" holds ',', which sudoers reads as syntax`,
		pin + "baremetal sudo /etc/a#b\n":                                `holds '#', which sudoers reads as syntax`,
		pin + "baremetal sudo /etc/a*b\n":                                `holds '*', which sudoers reads as syntax`,
		pin + "baremetal sudo /etc/a:b\n":                                `holds ':', which sudoers reads as syntax`,
	} {
		if _, err := ParseLock([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseLock(%q) = %v, want %q", text, err, want)
		}
	}
	for _, p := range []string{"/etc/a\x01b", "/etc/a\u00a0b", "/etc/a\u0085b", "/etc/a\u2028b"} {
		if err := CheckRootPath(p); err == nil || !strings.Contains(err.Error(), "a space or a control character") {
			t.Errorf("CheckRootPath(%q) = %v, want a space or a control character refused", p, err)
		}
	}
}

// A sudo line may record a command, a program's name and its arguments,
// which a plugin runs through sudo -n as written (ADR 0039): Format writes
// it back as it was, and a spec reply may declare it. A command whose
// program names a path, or whose argument holds sudoers' syntax, a =, a
// quote or a control character, is refused, and a word that is no
// program's name is read as a path, so a path written without its / is
// still refused as a path. A program with no arguments, which a sudoers
// line grants with any, and sudo or sudoedit as the program are refused.
// Planted breaks: addLine's command case dropped; CheckRootRead reading a
// command as a path; commandWord taking a ,; a command with no argument
// taken; sudo taken as the program; sudoedit taken as the program.
func TestALockRecordsACommandAPluginRunsAsRoot(t *testing.T) {
	text := "baremetal 0.1.0 linux/amd64 " + sumA + "\n" +
		"baremetal sudo /etc/shadow\nbaremetal sudo auditctl -l\nbaremetal sudo nft -j list table inet crowdsec\n"
	l, err := ParseLock([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{"baremetal": {"/etc/shadow", "auditctl -l", "nft -j list table inet crowdsec"}}; !maps.EqualFunc(l.Sudo, want, slices.Equal[[]string]) {
		t.Fatalf("Sudo = %q, want %q", l.Sudo, want)
	}
	if got := string(l.Format()); got != text {
		t.Fatalf("Format wrote\n%s\nwant\n%s", got, text)
	}
	for _, c := range []string{"sshd -T", "auditctl -l", "nft -j list table inet crowdsec", "sudoers -x"} {
		if err := CheckRootRead(c); err != nil {
			t.Errorf("CheckRootRead(%q) = %v, want it taken", c, err)
		}
	}
	for c, want := range map[string]string{
		"nft -j list table inet a,b":  `the command "nft -j list table inet a,b" holds an argument "a,b"`,
		"nft -j list table inet a:b":  `holds an argument "a:b"`,
		"nft -j list table inet a#b":  `holds an argument "a#b"`,
		"nft -j list table inet a=b":  `holds an argument "a=b"`,
		"nft -j list table inet 'a'":  `holds an argument "'a'"`,
		"nft -j list table inet a*":   `holds an argument "a*"`,
		"nft -j list table inet a\tb": `holds an argument "a\tb"`,
		"nft -j  list":                `holds an argument ""`,
		"nft -j ":                     `holds an argument ""`,
		"usr/sbin/nft -j":             `the path "usr/sbin/nft -j" is not absolute`,
		"Nft -j":                      `the path "Nft -j" is not absolute`,
		"":                            `the path "" is not absolute`,
		"auditctl":                    `the command "auditctl" has no argument`,
		"sudo -l":                     `the command "sudo -l" runs sudo`,
		"sudoedit /etc/shadow":        `the command "sudoedit /etc/shadow" runs sudoedit`,
	} {
		if err := CheckRootRead(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CheckRootRead(%q) = %v, want %q", c, err, want)
		}
	}
	pin := "baremetal 0.1.0 linux/amd64 " + sumA + "\n"
	if _, err := ParseLock([]byte(pin + "baremetal sudo nft -j list table inet a,b\n")); err == nil || !strings.Contains(err.Error(), "errata.lock:2: the sudo line of baremetal: the command") {
		t.Errorf("a lock line of a command with a ,: %v", err)
	}
	if _, err := ParseLock([]byte(pin + "baremetal sudo nft\n")); err == nil || !strings.Contains(err.Error(), `errata.lock:2: the sudo line of baremetal: the command "nft" has no argument`) {
		t.Errorf("a lock line of a program alone: %v", err)
	}
}

// WriteLock refuses a lock whose paths it would not read back: one for a
// plugin the lock does not pin, which Format has no place for. Planted
// break: WriteLock not comparing Sudo.
func TestWriteLockRefusesSudoItWouldNotReadBack(t *testing.T) {
	l := Lock{Pins: []Pin{{Name: "csv", Version: "0.1.0", Sums: map[string]string{"linux/amd64": strings.Repeat("a", 64)}, Source: SourceRelease}}, Sudo: map[string][]string{"baremetal": {"/etc/shadow"}}}
	if err := WriteLock(t.TempDir(), l); err == nil {
		t.Error("a path of a plugin the lock does not pin was written")
	}
}

// A read whose spec reply declared a path as root that the lock does not
// record is refused before the plugin starts, naming the path and the
// command that records it, and so is one that declared two paths of which
// the lock records one; once the lock records every path, the read goes
// to the plugin unchanged. Planted breaks: ReadFiles not asking
// rootRecorded; load not handing the plugin the lock's paths;
// rootRecorded ignoring declared's error; rootRecorded checking only the
// first declared path.
func TestARunRefusesARootReadTheLockDoesNotRecord(t *testing.T) {
	root := newRepo(t, nil, "metal4")
	one := json.RawMessage(`{"host":"nas1","file":"/etc/shadow","root":["/etc/shadow"]}`)
	two := json.RawMessage(`{"host":"nas2","file":"/etc/shadow","root":["/root/key","/etc/shadow"]}`)
	open := func() *Provider {
		set := openSet(t, root)
		set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal4", "ini", string(one)), ownRead("metal4", "ini", string(two))})
		return set.Providers(context.Background(), []string{"metal4"})[0].(*Provider)
	}
	v := open()
	_, _, err := v.ReadFiles(t.Context(), one, 1000)
	if want := "plugin errata-ext-metal4 0.1.0 would read /etc/shadow as root, which its spec reply declares for the object " + string(one) + ", and errata.lock does not record that path for it: errata plugin sudo records every path the config reads as root"; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("an unrecorded root read: %v, want %s", err, want)
	}
	if _, _, err := v.ReadFiles(t.Context(), json.RawMessage(`{"host":"nas3","file":"/etc/shadow"}`), 1000); err == nil || !strings.Contains(err.Error(), "took no spec request") {
		t.Fatalf("a read no spec reply took: %v", err)
	}
	lock := lockText(t, root)
	writeFile(t, root, LockFile, lock+"metal4 sudo /etc/other\n")
	if _, _, err := open().ReadFiles(t.Context(), one, 1000); err == nil || !strings.Contains(err.Error(), "would read /etc/shadow as root") {
		t.Fatalf("a root read another path's line let through: %v", err)
	}
	writeFile(t, root, LockFile, lock+"metal4 sudo /etc/shadow\n")
	v = open()
	if _, _, err := v.ReadFiles(t.Context(), two, 1000); err == nil || !strings.Contains(err.Error(), "would read /root/key as root") {
		t.Fatalf("a read of two root paths, one recorded: %v", err)
	}
	files, gap, err := v.ReadFiles(t.Context(), one, 1000)
	if err != nil || gap != "" || len(files) != 1 || !strings.Contains(string(files[0].Data), string(one)) {
		t.Errorf("a recorded root read: %+v, %q, %v", files, gap, err)
	}
}

// A root read of an object only a rule asked about while it ran, as on a
// host another extractor gives, that the lock does not record is refused
// with a message that says to list the hosts in the entry, since errata
// plugin sudo records only what the load asks; an object the load asked
// about keeps the message that names errata plugin sudo. Planted break:
// the load's message for every object.
func TestARootReadOfAnObjectAskedWhileARuleRanSaysToListTheHosts(t *testing.T) {
	root := newRepo(t, nil, "metal4")
	listed := json.RawMessage(`{"host":"nas1","file":"/etc/shadow","root":["/etc/shadow"]}`)
	computed := json.RawMessage(`{"host":"nas2","file":"/etc/shadow","root":["/etc/shadow"]}`)
	set := openSet(t, root)
	set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal4", "ini", string(listed))})
	v := set.Providers(context.Background(), []string{"metal4"})[0].(*Provider)
	if refused, failed := v.Ask(t.Context(), []json.RawMessage{computed, listed}, "ini"); failed != nil || refused[0] != nil || refused[1] != nil {
		t.Fatalf("Ask = %v, %v", refused, failed)
	}
	if _, _, err := v.ReadFiles(t.Context(), computed, 1000); err == nil || !strings.Contains(err.Error(), "so list the hosts in the entry's hosts to read as root on them") || strings.Contains(err.Error(), "errata plugin sudo records every path") {
		t.Errorf("a root read of an object asked about at run: %v", err)
	}
	if _, _, err := v.ReadFiles(t.Context(), listed, 1000); err == nil || !strings.Contains(err.Error(), "errata plugin sudo records every path the config reads as root") {
		t.Errorf("a root read of an object the load asked about: %v", err)
	}
}

// RecordSudo sets each plugin's paths to those the config reads as root,
// sorted and each once, says each path it adds and drops, and refuses a
// plugin the lock does not pin, leaving the lock as it was. Planted
// breaks: a path no entry reads kept; the unpinned plugin let through.
func TestRecordSudoAddsAndDropsAndRefusesAnUnpinnedPlugin(t *testing.T) {
	l := Lock{Pins: []Pin{{Name: "baremetal"}, {Name: "csv"}}, Sudo: map[string][]string{"baremetal": {"/etc/old"}}}
	said, err := l.RecordSudo(map[string][]string{"baremetal": {"/root/b", "/etc/shadow", "/root/b"}})
	want := []string{"errata-ext-baremetal reads /etc/shadow as root: recorded", "errata-ext-baremetal reads /root/b as root: recorded", "errata-ext-baremetal no longer reads /etc/old as root: dropped"}
	if err != nil || !slices.Equal(said, want) || !slices.Equal(l.Sudo["baremetal"], []string{"/etc/shadow", "/root/b"}) || len(l.Sudo) != 1 {
		t.Fatalf("RecordSudo said %q, %v; Sudo %q", said, err, l.Sudo)
	}
	if said, err := l.RecordSudo(nil); err != nil || len(l.Sudo) != 0 || len(said) != 2 {
		t.Fatalf("with no entry: said %q, %v; Sudo %q", said, err, l.Sudo)
	}
	l.Sudo = map[string][]string{"baremetal": {"/etc/old"}}
	if _, err := l.RecordSudo(map[string][]string{"nas": {"/etc/shadow"}}); err == nil || err.Error() != "an entry reads /etc/shadow as root through plugin nas, and errata.lock does not pin it; install it first with errata plugin install nas" || !slices.Equal(l.Sudo["baremetal"], []string{"/etc/old"}) {
		t.Errorf("an unpinned plugin: %v; Sudo %q", err, l.Sudo)
	}
}

// CheckSudo names each path the configs read as root that the lock does
// not record, and each the lock records that no entry reads, and changes
// nothing; with the two equal it names none. A plugin the lock does not
// pin is refused as RecordSudo refuses it. Planted breaks: the paths an
// entry reads and the lock lacks not named; the lock's own paths not
// named.
func TestCheckSudoNamesEachDifferenceInEitherDirection(t *testing.T) {
	l := Lock{Pins: []Pin{{Name: "baremetal"}, {Name: "csv"}}, Sudo: map[string][]string{"baremetal": {"/etc/old", "/etc/shadow"}}}
	said, err := l.CheckSudo(map[string][]string{"baremetal": {"/root/b", "/etc/shadow"}})
	want := []string{"errata-ext-baremetal reads /root/b as root, and errata.lock does not record it", "errata.lock records /etc/old for errata-ext-baremetal, and no entry reads it as root"}
	if err != nil || !slices.Equal(said, want) || !slices.Equal(l.Sudo["baremetal"], []string{"/etc/old", "/etc/shadow"}) {
		t.Fatalf("CheckSudo said %q, %v; Sudo %q", said, err, l.Sudo)
	}
	if said, err := l.CheckSudo(map[string][]string{"baremetal": {"/etc/shadow", "/etc/old", "/etc/old"}}); err != nil || len(said) != 0 {
		t.Errorf("an equal lock: said %q, %v", said, err)
	}
	if _, err := l.CheckSudo(map[string][]string{"nas": {"/etc/shadow"}}); err == nil || !strings.HasSuffix(err.Error(), "install it first with errata plugin install nas") {
		t.Errorf("an unpinned plugin: %v", err)
	}
}

// CheckSudo names a command the lock records by its output, as it
// names a path by the path, in either direction. Planted break: rootRead
// naming a command as it names a path.
func TestCheckSudoNamesACommandByItsOutput(t *testing.T) {
	l := Lock{Pins: []Pin{{Name: "baremetal"}}, Sudo: map[string][]string{"baremetal": {"auditctl -l"}}}
	said, err := l.CheckSudo(map[string][]string{"baremetal": {"sshd -T"}})
	want := []string{"errata-ext-baremetal reads the output of sshd -T as root, and errata.lock does not record it", "errata.lock records the output of auditctl -l for errata-ext-baremetal, and no entry reads it as root"}
	if err != nil || !slices.Equal(said, want) {
		t.Errorf("CheckSudo said %q, %v; want %q", said, err, want)
	}
}

// lockText is the text of root's lock.
func lockText(t *testing.T, root string) string {
	t.Helper()
	l, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	return string(l.Format())
}
