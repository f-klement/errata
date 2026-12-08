package baremetal

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// unitSpec is a read's spec of unit's properties on nas1, as JSON.
func unitSpec(unit string, properties ...string) string {
	return `{"host":"nas1","unit":"` + strings.ReplaceAll(unit, `\`, `\\`) + `","properties":["` + strings.Join(properties, `","`) + `"]}`
}

// A unit name systemd would not accept, which systemctl would mangle into
// another unit's, is refused before ssh starts, and so is a template such
// as getty@.service, which systemctl refuses to show; so are properties
// that are not property names, none, too many, or properties with no
// unit. Planted breaks: the unit's type not required, so nas1 reaches
// systemctl as nas1.service; a \ taken anywhere; a leading @ taken; maxUnit
// not checked; the properties' names not checked; properties without a
// unit taken; a template taken.
func TestAUnitSystemdWouldNotAcceptIsRefusedBeforeSSHRuns(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		unitSpec("k3s", "ActiveState"):                               `unit "k3s" is no unit name systemd takes`,
		unitSpec("k3s.daemon", "ActiveState"):                        "is no unit name systemd takes",
		unitSpec(".service", "ActiveState"):                          "is no unit name systemd takes",
		unitSpec("@x.service", "ActiveState"):                        "is no unit name systemd takes",
		unitSpec("a b.service", "ActiveState"):                       "is no unit name systemd takes",
		unitSpec("a;id.service", "ActiveState"):                      "is no unit name systemd takes",
		unitSpec("a'b.service", "ActiveState"):                       "is no unit name systemd takes",
		unitSpec("ssh*.service", "ActiveState"):                      "is no unit name systemd takes",
		unitSpec(`a\\b.service`, "ActiveState"):                      "is no unit name systemd takes",
		unitSpec(`a\x2.service`, "ActiveState"):                      "is no unit name systemd takes",
		unitSpec(`a\.service`, "ActiveState"):                        "is no unit name systemd takes",
		unitSpec(strings.Repeat("a", 248)+".service", "ActiveState"): "is longer than the 255 bytes systemd takes",
		unitSpec("getty@.service", "ActiveState"):                    `unit "getty@.service" is a template, which systemd does not load`,
		unitSpec("a@b@.mount", "ActiveState"):                        "is a template",
		unitSpec("k3s.service", "Active State"):                      `property "Active State" is no property name`,
		unitSpec("k3s.service", "ActiveState,ExecStart"):             "is no property name",
		unitSpec("k3s.service", "-p"):                                "is no property name",
		unitSpec("k3s.service", strings.Repeat("A", 256)):            "is no property name",
		unitSpec("k3s.service", make([]string, 65)...):               "names from 1 to 64 properties",
		`{"host":"nas1","unit":"k3s.service"}`:                       "names from 1 to 64 properties",
		`{"host":"nas1","unit":"k3s.service","properties":[]}`:       "names from 1 to 64 properties",
		`{"host":"nas1","kernel":"cmdline","properties":["A"]}`:      "the object names no unit",
		`{"host":"nas1","unit":"k3s.service","file":"/etc/a"}`:       "exactly one of file",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
}

// Each unit name systemctl shows is taken: an instance of a template, the
// root mount -.mount, systemd-escape's \x2d, at the start as
// systemd-escape -p /-foo writes it too, and a name of 255 bytes; so are a
// property name of 255 bytes and 64 properties. Its reply goes under
// systemctl/<unit>/show, with a \ written %5C, since a reply's path holds
// none. Planted breaks: the \ kept in the path; a unit opening with \xHH,
// a property of 255 bytes, or 64 properties refused.
func TestAUnitIsRepliedUnderItsShowPath(t *testing.T) {
	long := strings.Repeat("a", 247) + ".service"
	sixtyFour := make([]string, 64)
	for i := range sixtyFour {
		sixtyFour[i] = "P" + strconv.Itoa(i)
	}
	for spec, want := range map[string]string{
		unitSpec("k3s.service", strings.Repeat("A", 255)): "systemctl/k3s.service/show",
		unitSpec("k3s.service", sixtyFour...):             "systemctl/k3s.service/show",
	} {
		if s, err := ParseSpec([]byte(spec)); err != nil || s.path != want {
			t.Errorf("ParseSpec of %.60s... = %q, %v, want %s", spec, s.path, err, want)
		}
	}
	for unit, want := range map[string]string{
		"k3s.service":             "systemctl/k3s.service/show",
		"getty@tty1.service":      "systemctl/getty@tty1.service/show",
		"a@.b.service":            "systemctl/a@.b.service/show",
		"-.mount":                 "systemctl/-.mount/show",
		`\x2dfoo.mount`:           "systemctl/%5Cx2dfoo.mount/show",
		`mnt-my\x2ddisk.mount`:    "systemctl/mnt-my%5Cx2ddisk.mount/show",
		"fstrim.timer":            "systemctl/fstrim.timer/show",
		"a:b_c.d-e@f@g.automount": "systemctl/a:b_c.d-e@f@g.automount/show",
		long:                      "systemctl/" + long + "/show",
	} {
		s, err := ParseSpec([]byte(unitSpec(unit, "ActiveState")))
		if err != nil {
			t.Errorf("ParseSpec of unit %s: %v", unit, err)
			continue
		}
		if s.path != want {
			t.Errorf("unit %s replies under %s, want %s", unit, s.path, want)
		}
	}
}

// The remote command is sh running the unit script with the unit and the
// properties, LoadState and ActiveState first, FragmentPath after them
// for a slice, and none twice, each word quoted, and the script survives
// quote whole. A device is asked nothing besides, and no unit is asked
// DropInPaths. Planted breaks: LoadState not asked for; a property asked
// twice; the unit unquoted; FragmentPath not asked for a slice, or asked
// for a device.
func TestTheUnitCommandQuotesEveryWord(t *testing.T) {
	if strings.ContainsAny(unitScript, `'\`) {
		t.Fatalf("the unit script holds a single quote or a backslash: %s", unitScript)
	}
	for spec, want := range map[string]string{
		unitSpec(`mnt-my\x2ddisk.mount`, "ActiveState", "Where", "Where"): `'mnt-my\x2ddisk.mount' 'LoadState,ActiveState,Where'`,
		unitSpec("dev-sda.device", "ActiveState"):                         `'dev-sda.device' 'LoadState,ActiveState'`,
		unitSpec("user.slice", "MemoryMax", "FragmentPath"):               `'user.slice' 'LoadState,ActiveState,FragmentPath,MemoryMax'`,
	} {
		f := fakeSSH(t, "exit 0")
		readReply(t, spec, 1<<20)
		args := f.args()
		if got := args[len(args)-1]; got != "sh -c '"+unitScript+"' sh "+want || args[len(args)-2] != "nas1" || args[len(args)-3] != "--" {
			t.Errorf("ssh ran with %q, want -- nas1 and the script with %s", args, want)
		}
	}
}

// fakeSystemctl puts a systemctl first on PATH that records its arguments,
// one to a line, and writes the file show, as the host's would.
func fakeSystemctl(t *testing.T, show string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	text := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + quote(log) + "\nexec cat " + quote(show) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// The host's shell runs systemctl show with the properties after
// --property=, the unit after --, as the object wrote it, and the reply is
// the lines systemctl wrote of the properties the object names. A host
// with no systemctl is an error. Planted breaks: -- left out of the
// script; $1 and $2 swapped; nosystemctl replied as no file.
func TestAUnitIsShownThroughTheHostsShell(t *testing.T) {
	fakeSSH(t, thisHost)
	show, err := filepath.Abs("testdata/show/257-sshd.txt")
	if err != nil {
		t.Fatal(err)
	}
	log := fakeSystemctl(t, show)
	r := readReply(t, unitSpec(`-x\x2dy.mount`, "ExecStart", "Environment", "UnitFileState"), 1<<20)
	want := "ExecStart={ path=/usr/sbin/sshd ; argv[]=/usr/sbin/sshd -D $SSHD_OPTS ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nEnvironment=\nUnitFileState=enabled\n"
	if len(r.Files) != 1 || r.Files[0].Path != `systemctl/-x%5Cx2dy.mount/show` || string(r.Files[0].Data) != want {
		t.Errorf("reply = %+v", r)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if args := strings.Fields(string(got)); !slices.Equal(args, []string{"show", "--no-pager", "--property=LoadState,ActiveState,ExecStart,Environment,UnitFileState", "--", `-x\x2dy.mount`}) {
		t.Errorf("systemctl ran with %q", args)
	}
	bare := t.TempDir()
	if err := os.Symlink("/bin/sh", filepath.Join(bare, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bare)
	if r := readReply(t, unitSpec("k3s.service", "ActiveState"), 1<<20); r.Error == nil || *r.Error != "nas1 has no systemctl, so no unit k3s.service to read" {
		t.Errorf("a host with no systemctl replied %+v, want an error", r)
	}
}

// The properties each capture under testdata/show asked systemctl for:
// a service's, and a device's or a slice's.
var (
	serviceCapture = []string{"LoadState", "ActiveState", "UnitFileState", "ExecStart", "Environment"}
	unitCapture    = []string{"LoadState", "ActiveState", "FragmentPath", "DropInPaths"}
)

// served is the path of a file that holds what systemctl show would write
// for a read that asks it: the lines of the fixture file under
// testdata/show whose property is among those asked, as systemctl
// --property writes no other. A read may not ask a property the capture
// did not, since the capture cannot say whether systemctl writes it. A
// file under 252/ is a byte copy of a capture that ends with the
// command's status, rc=0, which served checks and cuts; the rest are
// systemctl's bytes alone.
func served(t *testing.T, file string, captured, asked []string) string {
	t.Helper()
	for _, p := range asked {
		if !slices.Contains(captured, p) {
			t.Fatalf("a read asks %s, which the capture %s did not", p, file)
		}
	}
	data, err := os.ReadFile(filepath.Join("testdata/show", file))
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if strings.HasPrefix(file, "252/") {
		var ok bool
		if out, ok = strings.CutSuffix(out, "rc=0\n"); !ok {
			t.Fatalf("%s does not end with the line rc=0", file)
		}
	}
	var kept strings.Builder
	for line := range strings.Lines(out) {
		if key, _, _ := strings.Cut(line, "="); slices.Contains(asked, key) {
			kept.WriteString(line)
		}
	}
	path := filepath.Join(t.TempDir(), "show")
	if err := os.WriteFile(path, []byte(kept.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// serve is a fake ssh's body that answers as the unit script does, with
// the file show's lines behind the unit mark.
func serve(t *testing.T, show string) {
	t.Helper()
	fakeSSH(t, "echo errata-baremetal:unit; exec cat "+quote(show))
}

// acceptance is the four properties the ticket's acceptance names, which a
// row of the 252 and 257 test names unless it names others.
var acceptance = []string{"ActiveState", "UnitFileState", "ExecStart", "Environment"}

// What systemctl show of systemd 252 and 257 writes comes back as written,
// the lines of the properties the object names, under the unit's path:
// ActiveState, UnitFileState, every ExecStart line and Environment's
// quoted words, an empty Environment as a line of its own. A unit
// systemctl reports not-found and inactive is no file, which exists reads
// as false, though systemctl writes Environment= and UnitFileState= for
// it. A unit with no ExecStart, as a bad-setting or a masked unit, is an
// error when the object names ExecStart. A device or a slice that systemd
// loaded for a name with nothing there, loaded and inactive with no unit
// file, is no file; a device that is plugged, a slice that is active, as
// -.slice and system.slice are with no unit file, and an inactive slice
// with a unit file are there.
//
// The 252/ files are byte copies of systemctl show <unit>
// --property=LoadState,ActiveState,UnitFileState,ExecStart,Environment
// (the .props.txt files) or
// --property=LoadState,ActiveState,FragmentPath,DropInPaths (the
// device and slice files) from systemd 252.39-1~deb12u2 (Debian 12),
// booted as PID 1 in a throwaway container on 2026-12-07; served cuts the
// status line each ends with. Their units: probe.service, enabled and
// active, with Environment=A=1 "B=two words" and C=3 from a drop-in;
// fails.service, failed; disabled.service, a static oneshot;
// emptyexec.service, whose drop-in empties ExecStart; masked.service;
// nothere.service, with no unit file; getty@x\x2dy.service, an instance
// with an escaped name; dev-nonexist.device and nope-x.slice, with
// nothing behind them; system.slice; and -.slice, in root.slice.txt to
// keep - out of the file name. The 257 files are systemctl 257.13
// (Debian 13): ssh.service, a not-found unit, a transient oneshot,
// dev-sda.device, dev-nonexist.device, nope-x.slice and machine.slice.
// Planted breaks: not-found read as a unit; a not-found unit's lines
// replied as a file; the lines asked besides kept in the reply; any type
// read as loaded for any name; a slice's unit file passed over; an active
// slice read as gone.
func TestSystemctlShowOf252And257IsReadAsWritten(t *testing.T) {
	const none = "no file"
	for _, c := range []struct {
		file, unit string
		captured   []string
		properties []string
		want       string
	}{
		{"252/probe.props.txt", "probe.service", serviceCapture, acceptance, "ExecStart={ path=/bin/sleep ; argv[]=/bin/sleep 600 ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nEnvironment=A=1 \"B=two words\" C=3\nActiveState=active\nUnitFileState=enabled\n"},
		{"252/fails.props.txt", "fails.service", serviceCapture, acceptance, "ExecStart={ path=/bin/false ; argv[]=/bin/false ; ignore_errors=no ; start_time=[Mon 2026-12-07 14:37:02 UTC] ; stop_time=[Mon 2026-12-07 14:37:02 UTC] ; pid=544 ; code=exited ; status=1 }\nEnvironment=\nActiveState=failed\nUnitFileState=static\n"},
		{"252/disabled.props.txt", "disabled.service", serviceCapture, acceptance, "ExecStart={ path=/bin/true ; argv[]=/bin/true ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nEnvironment=\nActiveState=inactive\nUnitFileState=static\n"},
		{"252/getty-escaped.props.txt", `getty@x\x2dy.service`, serviceCapture, []string{"ExecStart", "UnitFileState", "Environment"}, "ExecStart={ path=/sbin/agetty ; argv[]=/sbin/agetty -o -p -- \\u --noclear - $TERM ; ignore_errors=yes ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nEnvironment=\nUnitFileState=disabled\n"},
		{"252/emptyexec.props.txt", "emptyexec.service", serviceCapture, []string{"LoadState", "UnitFileState", "Environment"}, "Environment=\nLoadState=bad-setting\nUnitFileState=static\n"},
		{"252/emptyexec.props.txt", "emptyexec.service", serviceCapture, acceptance, "wrote no ExecStart"},
		{"252/masked.props.txt", "masked.service", serviceCapture, []string{"LoadState", "UnitFileState", "Environment"}, "Environment=\nLoadState=masked\nUnitFileState=masked\n"},
		{"252/masked.props.txt", "masked.service", serviceCapture, acceptance, "wrote no ExecStart"},
		{"252/nothere.props.txt", "nothere.service", serviceCapture, acceptance, none},
		{"257-sshd.txt", "ssh.service", serviceCapture, acceptance, "ExecStart={ path=/usr/sbin/sshd ; argv[]=/usr/sbin/sshd -D $SSHD_OPTS ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nEnvironment=\nActiveState=active\nUnitFileState=enabled\n"},
		{"257-oneshot.txt", "run-u1.service", serviceCapture, acceptance, "ExecStart={ path=/bin/true ; argv[]=/bin/true two ; ignore_errors=no ; start_time=[Mon 2026-12-07 15:08:38 CET] ; stop_time=[Mon 2026-12-07 15:08:38 CET] ; pid=2480865 ; code=exited ; status=0 }\nExecStart={ path=/bin/true ; argv[]=/bin/true three ; ignore_errors=no ; start_time=[Mon 2026-12-07 15:08:38 CET] ; stop_time=[Mon 2026-12-07 15:08:38 CET] ; pid=2480867 ; code=exited ; status=0 }\nEnvironment=\"A=b c\" D=e \"Q=x\\\\y\"\nActiveState=active\nUnitFileState=transient\n"},
		{"257-notfound.txt", "gone.service", serviceCapture, acceptance, none},
		{"257-device-plugged.txt", "dev-sda.device", unitCapture, []string{"ActiveState"}, "ActiveState=active\n"},
		{"257-device-absent.txt", "dev-nonexist.device", unitCapture, []string{"ActiveState"}, none},
		{"257-slice-absent.txt", "nope-x.slice", unitCapture, []string{"ActiveState"}, none},
		{"257-slice-inactive.txt", "machine.slice", unitCapture, []string{"ActiveState", "FragmentPath"}, "ActiveState=inactive\nFragmentPath=/usr/lib/systemd/system/machine.slice\n"},
		{"252/dev-nonexist.device.txt", "dev-nonexist.device", unitCapture, []string{"ActiveState"}, none},
		{"252/nope-x.slice.txt", "nope-x.slice", unitCapture, []string{"ActiveState"}, none},
		{"252/system.slice.txt", "system.slice", unitCapture, []string{"ActiveState"}, "ActiveState=active\n"},
		{"252/root.slice.txt", "-.slice", unitCapture, []string{"ActiveState", "FragmentPath"}, "ActiveState=active\nFragmentPath=\n"},
	} {
		serve(t, served(t, c.file, c.captured, asked(c.unit, c.properties)))
		r := readReply(t, unitSpec(c.unit, c.properties...), 1<<20)
		path := "systemctl/" + strings.ReplaceAll(c.unit, `\`, "%5C") + "/show"
		switch {
		case c.want == none:
			if r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
				t.Errorf("%s as %s replied %+v, want no file", c.file, c.unit, r)
			}
		case strings.HasPrefix(c.want, "wrote no "):
			if r.Error == nil || !strings.Contains(*r.Error, c.want) {
				t.Errorf("%s as %s replied %+v, want an error naming %q", c.file, c.unit, r, c.want)
			}
		case len(r.Files) != 1 || r.Files[0].Path != path || string(r.Files[0].Data) != c.want || r.Error != nil:
			t.Errorf("%s as %s replied %+v, want %q", c.file, c.unit, r, c.want)
		}
	}
}

// A device is there only while it is not inactive, and a slice while it
// is not inactive or has a unit file. A drop-in tells neither, since
// systemd applies one to names with nothing behind them: Debian's prefix
// drop-in for every user-<uid>.slice (the user-9999.slice row is
// systemctl 257.13's answer on Debian 13 for a uid with no user), a type
// drop-in under slice.d/ or device.d/, and the fstab generator's drop-in
// for a backup disk with x-systemd.device-timeout= that is not plugged
// in. A device unit file plugs in no device either. A masked slice has a
// FragmentPath, the mask's path, and is there as a masked service is.
// `nope--x.slice` is systemctl 257.13's answer for a name systemd refuses
// as a slice, LoadState=error with nothing behind it. Planted breaks:
// DropInPaths read; a device's FragmentPath read; a slice's FragmentPath
// passed over; an active unit read as gone; a slice's LoadState read.
func TestADeviceOrSliceIsThereByItsStateOrUnitFile(t *testing.T) {
	const none = "no file"
	dropIns := []string{"ActiveState", "DropInPaths"}
	files := []string{"ActiveState", "FragmentPath", "DropInPaths"}
	for _, c := range []struct {
		unit       string
		properties []string
		out, want  string
	}{
		{"user-9999.slice", dropIns, `LoadState=loaded\nActiveState=inactive\nFragmentPath=\nDropInPaths=/usr/lib/systemd/system/user-.slice.d/10-defaults.conf\n`, none},
		{"nope--x.slice", dropIns, `LoadState=error\nActiveState=inactive\nFragmentPath=\nDropInPaths=\n`, none},
		{"zz-probe.slice", dropIns, `LoadState=loaded\nActiveState=inactive\nFragmentPath=\nDropInPaths=/etc/systemd/system/slice.d/50-limit.conf\n`, none},
		{"dev-nope.device", dropIns, `LoadState=loaded\nActiveState=inactive\nDropInPaths=/etc/systemd/system/device.d/50-x.conf\n`, none},
		{`dev-disk-by\x2dlabel-backup.device`, files, `LoadState=loaded\nActiveState=inactive\nFragmentPath=\nDropInPaths=/run/systemd/generator/dev-disk-by\\x2dlabel-backup.device.d/50-device-timeout.conf\n`, none},
		{"dev-sdz.device", files, `LoadState=loaded\nActiveState=inactive\nFragmentPath=/etc/systemd/system/dev-sdz.device\nDropInPaths=\n`, none},
		{"dev-sdz.device", files, `LoadState=masked\nActiveState=inactive\nFragmentPath=/etc/systemd/system/dev-sdz.device\nDropInPaths=\n`, none},
		{"user-1000.slice", dropIns, `LoadState=loaded\nActiveState=active\nFragmentPath=\nDropInPaths=/usr/lib/systemd/system/user-.slice.d/10-defaults.conf\n`, "ActiveState=active\nDropInPaths=/usr/lib/systemd/system/user-.slice.d/10-defaults.conf\n"},
		{"dev-sda.device", files, `LoadState=loaded\nActiveState=active\nFragmentPath=\nDropInPaths=/etc/systemd/system/device.d/50-x.conf\n`, "ActiveState=active\nFragmentPath=\nDropInPaths=/etc/systemd/system/device.d/50-x.conf\n"},
		{"backup.slice", files, `LoadState=loaded\nActiveState=inactive\nFragmentPath=/etc/systemd/system/backup.slice\nDropInPaths=\n`, "ActiveState=inactive\nFragmentPath=/etc/systemd/system/backup.slice\nDropInPaths=\n"},
		{"backup.slice", files, `LoadState=masked\nActiveState=inactive\nFragmentPath=/etc/systemd/system/backup.slice\nDropInPaths=\n`, "ActiveState=inactive\nFragmentPath=/etc/systemd/system/backup.slice\nDropInPaths=\n"},
	} {
		fakeSSH(t, `printf 'errata-baremetal:unit\n`+c.out+`'`)
		r := readReply(t, unitSpec(c.unit, c.properties...), 1<<20)
		switch {
		case c.want == none:
			if r.Files == nil || len(r.Files) != 0 || r.Error != nil {
				t.Errorf("%s whose systemctl wrote %q replied %+v, want no file", c.unit, c.out, r)
			}
		case len(r.Files) != 1 || string(r.Files[0].Data) != c.want || r.Error != nil:
			t.Errorf("%s whose systemctl wrote %q replied %+v, want %q", c.unit, c.out, r, c.want)
		}
	}
}

// ExecMainPID is a property named Exec that holds one plain value, which
// comes back as written, and ExecStop is a list with a line for each
// command, each of which comes back. Planted breaks: ExecMainPID held to
// { path=... }; ExecStop dropped from the Exec lists.
func TestAnExecValueAndAnExecListAreReadAsSystemctlWritesThem(t *testing.T) {
	stop := "ExecStop={ path=/bin/kill ; argv[]=/bin/kill -TERM $MAINPID ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\n" +
		"ExecStop={ path=/bin/sleep ; argv[]=/bin/sleep 1 ; ignore_errors=yes ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\n"
	for property, want := range map[string]string{
		"ExecMainPID": "ExecMainPID=123\n",
		"ExecStop":    stop,
	} {
		fakeSSH(t, `printf 'errata-baremetal:unit\nLoadState=loaded\nActiveState=active\n`+strings.ReplaceAll(want, "\n", `\n`)+`'`)
		if r := readReply(t, unitSpec("k3s.service", property), 1<<20); len(r.Files) != 1 || string(r.Files[0].Data) != want || r.Error != nil {
			t.Errorf("a read of %s replied %+v, want %q", property, r, want)
		}
	}
}

// A unit whose file is gone while it runs is not-found and active, and
// systemctl does not call it missing, so neither does the plugin: its
// lines come back. Planted break: not-found alone read as no unit.
func TestANotFoundUnitThatRunsIsThere(t *testing.T) {
	fakeSSH(t, `printf 'errata-baremetal:unit\nLoadState=not-found\nActiveState=active\n'`)
	if r := readReply(t, unitSpec("gone.service", "ActiveState"), 1<<20); len(r.Files) != 1 || string(r.Files[0].Data) != "ActiveState=active\n" {
		t.Errorf("a not-found unit that runs replied %+v, want its lines", r)
	}
}

// An answer that is not systemctl's lines of one unit with every property
// the object names is an error, never a reply a reader would find no value
// in, or a value systemctl did not write for the property: a property
// systemctl left out, a misspelled one or an Exec list with no command; a
// blank line, as before a second unit; a line that is no property; a line
// of a property not asked for; an Exec command cut short or not in
// { path=... }, as when an argument of the command holds a line break and
// its second half reads as another property (P1 and P2 of the review); a
// last line cut short; a property other than an Exec list twice, while
// ExecStart has a line for each command; LoadState not at all, or a
// slice's FragmentPath not at all; no mark, and the read script's file
// mark for a unit. Planted breaks: a property left out let through; a
// property twice let through, or an Exec list's second line refused;
// LoadState not required; a line not held to property=value; a property
// not asked for let through; an Exec line not held to its opening, or to
// its end; the file mark taken for a unit.
func TestAUnitAnswerOutOfShapeIsAnError(t *testing.T) {
	file := []string{"UnitFileState"}
	exec := []string{"UnitFileState", "ExecStart"}
	for _, c := range []struct {
		unit       string
		properties []string
		out, want  string
	}{
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\n`, "wrote no UnitFileState: the unit has no such property, or it is an Exec list with no command"},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\n\nX=1\n`, `a line that is no property=value: "\n"`},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\nWelcome\n`, `a line that is no property=value: "Welcome\n"`},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\n-x=1\n`, "a line that is no property=value"},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nDescription=k3s\n`, "a line of Description, which was not asked for"},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nExecStart={ path=/bin/echo ; argv[]=/bin/echo a\nX=1 ; ignore_errors=no }\n`, "a line of ExecStart, which was not asked for"},
		{"k3s.service", exec, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nExecStart={ path=/bin/echo ; argv[]=/bin/echo a\nX=1 ; ignore_errors=no }\n`, `a line of ExecStart that is not one command in { path=... }, as when the command's argument holds a line break: "ExecStart={ path=/bin/echo ; argv[]=/bin/echo a\n"`},
		{"k3s.service", exec, `LoadState=loaded\nActiveState=active\nExecStart={ path=/bin/echo ; argv[]=/bin/echo a\nUnitFileState=enabled ; ignore_errors=no }\n`, "a line of ExecStart that is not one command"},
		{"k3s.service", exec, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nExecStart={ path=/bin/echo ; argv[]=/bin/echo a }\nX=1 ; ignore_errors=no }\n`, "a line of X, which was not asked for"},
		{"k3s.service", exec, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nExecStart=/bin/true ; ignore_errors=no }\n`, "a line of ExecStart that is not one command"},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\nUnitFileState=en`, "a last line with no line break"},
		{"k3s.service", file, `LoadState=loaded\nLoadState=loaded\nActiveState=active\nUnitFileState=\n`, "LoadState twice, where only an Exec list has a line for each command"},
		{"k3s.service", file, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nUnitFileState=masked\n`, "UnitFileState twice"},
		{"k3s.service", exec, `LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nExecStart={ path=/a ; argv[]=/a ; ignore_errors=no }\nExecStart={ path=/b ; argv[]=/b ; ignore_errors=no }\nExecStart=/c\n`, `a line of ExecStart that is not one command in { path=... }, as when the command's argument holds a line break: "ExecStart=/c\n"`},
		{"k3s.service", file, `ActiveState=active\nUnitFileState=\n`, "no LoadState, which the plugin asks for to tell whether the unit is there"},
		{"k3s.service", file, `LoadState=loaded\nUnitFileState=\n`, "no ActiveState"},
		{"backup.slice", file, `LoadState=loaded\nActiveState=inactive\nUnitFileState=\n`, "no FragmentPath"},
		{"dev-sda.device", file, `LoadState=loaded\nActiveState=active\nDropInPaths=\nUnitFileState=\n`, "a line of DropInPaths, which was not asked for"},
	} {
		fakeSSH(t, `printf 'errata-baremetal:unit\n`+c.out+`'`)
		r := readReply(t, unitSpec(c.unit, c.properties...), 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, c.want) || !strings.HasPrefix(*r.Error, "systemctl show "+c.unit+" on nas1 wrote ") {
			t.Errorf("systemctl writing %q replied %+v, want an error naming %q", c.out, r, c.want)
		}
	}
	for body, want := range map[string]string{
		"echo errata-baremetal:file; echo UnitFileState=enabled": "answered without the read script's mark",
		"echo UnitFileState=enabled":                             "answered without the read script's mark",
		"echo errata-baremetal:missing":                          "answered without the read script's mark",
	} {
		fakeSSH(t, body)
		if r := readReply(t, unitSpec("k3s.service", "UnitFileState"), 1<<20); r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a fake ssh running %q replied %+v, want an error naming %q", body, r, want)
		}
	}
}

// All of systemctl's lines and the reply's path are held to max_bytes as a
// file's are, past the unit mark, the lines asked besides among them:
// lines that fill it exactly come back, and one byte more is an error that
// names the unit, not the reply's path, as is a systemctl that fails.
// Planted breaks: the bound sized off a mark of another length; the reply
// path named in the errors.
func TestAUnitPastMaxBytesIsAnError(t *testing.T) {
	out := "LoadState=loaded\nActiveState=active\n"
	fakeSSH(t, `printf 'errata-baremetal:unit\n`+strings.ReplaceAll(out, "\n", `\n`)+`'`)
	budget := int64(len("systemctl/k3s.service/show") + len(out))
	if r := readReply(t, unitSpec("k3s.service", "ActiveState"), budget); len(r.Files) != 1 || r.Error != nil {
		t.Errorf("lines that fill max_bytes replied %+v, want them", r)
	}
	if r := readReply(t, unitSpec("k3s.service", "ActiveState"), budget-1); r.Error == nil || !strings.HasPrefix(*r.Error, "unit k3s.service on nas1 holds more than max_bytes") {
		t.Errorf("lines one byte past max_bytes replied %+v, want an error naming the unit", r)
	}
	fakeSSH(t, `echo 'Unit name getty@.service is neither a valid invocation ID nor unit name.' >&2; exit 1`)
	if r := readReply(t, unitSpec("getty@x.service", "ActiveState"), 1<<20); r.Error == nil || !strings.HasPrefix(*r.Error, "reading unit getty@x.service on nas1 failed with status 1: Unit name") {
		t.Errorf("a systemctl that fails replied %+v, want an error naming the unit", r)
	}
}
