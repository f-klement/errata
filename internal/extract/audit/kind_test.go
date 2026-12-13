package audit

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Place writes the files as core.PlaceFiles does and drops max_bytes, so
// two spellings of one place are one. Planted break: Place keeping
// max_bytes.
func TestPlace(t *testing.T) {
	a := Spec{Where: core.Where{File: "./rules.d/a.rules", MaxBytes: 9}, Rules: "watch"}
	b := Spec{Where: core.Where{File: "rules.d/a.rules"}, Rules: "watch"}
	if pa, pb := Place(a), Place(b); !reflect.DeepEqual(pa, pb) {
		t.Errorf("one place reads as two: %+v and %+v", pa, pb)
	}
}

// Resolve writes out max_bytes. Planted break: Resolve returning the spec
// as given.
func TestResolve(t *testing.T) {
	if r := Resolve(Spec{Where: core.Where{File: "a.rules"}, Option: "e"}); r.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Resolve gives %+v", r)
	}
}

// Describe gives flat values for a watch's paths and an option, and the
// record of a watch or a syscall rule under as: record. Planted break:
// Describe giving a watch the syscall fields.
func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		spec Spec
		want check.Description
	}{
		{Spec{Rules: "watch"}, check.Description{Label: "audit"}},
		{Spec{Option: "e"}, check.Description{Label: "audit"}},
		{Spec{Rules: "watch", As: "record"}, check.Description{Label: "audit", Shape: check.ShapeRecord, Fields: []string{"key", "path", "perms"}}},
		{Spec{Rules: "syscall", As: "record"}, check.Description{Label: "audit", Shape: check.ShapeRecord, Fields: []string{"action", "fields", "key", "list", "syscalls"}}},
	} {
		if got := Describe(c.spec); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: %+v, want %+v", c.spec, got, c.want)
		}
	}
}

// Build refuses a spec that selects nothing, or two things, or what errata
// does not read, and one of no file or of two kinds of file. Planted
// breaks: checkSelector taking rules and option together; checkOption
// taking any option.
func TestBuildRefuses(t *testing.T) {
	f := core.Where{File: "audit.rules"}
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{Spec{Where: f}, "audit: write rules: watch"},
		{Spec{Where: f, Rules: "watch", Option: "e"}, "audit: set one of rules and option"},
		{Spec{Where: f, Rules: "watch", As: "map"}, `audit: as "map" is not one errata reads`},
		{Spec{Where: f, Rules: "syscall"}, "audit: a syscall rule has no one value; write as: record"},
		{Spec{Where: f, Rules: "rule"}, `audit: rules "rule" is not one errata reads`},
		{Spec{Where: f, Option: "-e"}, `audit: option "-e" is not one errata reads`},
		{Spec{Where: f, Option: "e", As: "record"}, "audit: an option has one value, so as: record is refused"},
		{Spec{Where: core.Where{File: "a", Files: []string{"b"}}, Rules: "watch"}, "audit: file and files are both set"},
		{Spec{Where: core.Where{Files: []string{}}, Rules: "watch"}, "audit: files lists no entry"},
		{Spec{Rules: "watch"}, "audit: "},
	} {
		_, err := Build(c.spec)
		extracttest.WantError(t, err, c.want)
	}
}

// machineTables names each machine lib/machinetab.h names but uring, which
// has no ELF number, and each with a syscall table tables.go holds.
// Planted break: armv8l left out of machineTables.
func TestEveryMachineHasItsTable(t *testing.T) {
	want := map[string]bool{}
	for _, m := range strings.Fields(machineNames) {
		want[m] = m != "uring"
	}
	for m, table := range machineTables {
		if !want[m] {
			t.Errorf("machineTables names %s, which machinetab.h does not, or which has no ELF number", m)
		}
		if _, ok := syscalls()[table]; !ok {
			t.Errorf("%s reads the table %s, which tables.go does not hold", m, table)
		}
		delete(want, m)
	}
	for m, ok := range want {
		if ok {
			t.Errorf("machineTables leaves out %s", m)
		}
	}
}

// Each field takes the values and the operators auditctl takes for it, on
// the lists that take it, and refuses the rest. Planted breaks:
// fsTypeValue taking any file system; sessionValue taking any value;
// familyValue taking 46; exitNumber taking inode with >; fileTypeValue
// taking any type.
func TestFieldValues(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"-a always,filesystem -F fstype=tracefs -k k", ""},
		{"-a always,filesystem -F fstype!=4", ""},
		{"-a always,filesystem -F fstype=nosuchfs", "a number or a file system audit names"},
		{"-a always,filesystem -F fstype>tracefs", "fstype takes = or != alone"},
		{"-a always,exit -F fstype=tracefs", "the rule is on the exit list"},
		{"-a always,exit -S open -F sessionid=unset", ""},
		{"-a always,user -F sessionid=-1", ""},
		{"-a always,exit -S open -F sessionid=x", "a number or unset"},
		{"-a always,task -F sessionid=1", "the rule is on the task list"},
		{"-a always,exit -S open -F saddr_fam=10", ""},
		{"-a always,exit -S open -F saddr_fam=0x2d", ""},
		{"-a always,exit -S open -F saddr_fam=46", "an address family below 46"},
		{"-a always,exit -S open -F inode=12", ""},
		{"-a always,exit -S open -F inode>12", "inode takes = or != alone"},
		{"-a always,exit -S open -F ppid=x", "its value is a number"},
		{"-a always,user -F success=1", "the rule is on the user list"},
		{"-a always,exit -S open -F filetype=dir", ""},
		{"-a always,exit -S open -F filetype=nosuch", "a file type audit names"},
		{"-a always,user -F filetype=dir", "the rule is on the user list"},
		{"-a always,exit -F arch=b64 -S 59", ""},
		{"-a always,exit -S 0x3B", ""},
		{"-a always,exit -S -1", "auditctl refuses the syscall"},
		{"-a always,exit -S 4294967296", ""},
		{"-a always,io_uring -S nosuch", "auditctl refuses the io_uring operation"},
		{"-a always,exit -F arch=ARMv7l -S open", "auditctl refuses the field"},
		{"-a always,exit -F arch=armv7l -S open", ""},
		{"-w /a\\\\b -k x\\\\y", ""},
		{"-w /a\\ b -k x", ""},
		{"-b 0XaF", ""},
	} {
		fieldValue(t, c.line, c.want)
	}
}

// A user ID field takes a number, a - and a digit, unset, or a name, and
// a group ID field a number or a name, a - before a number making it one;
// each refuses a value no user or group can be named, such as the =1000 of
// auid==1000. Planted breaks: userValue taking any value; groupValue
// taking a - and a digit; nameValue taking a : or a control byte, or a
// leading +, # or space.
func TestUserAndGroupValues(t *testing.T) {
	users := []string{"uid", "euid", "suid", "fsuid", "auid", "loginuid", "obj_uid"}
	groups := []string{"gid", "egid", "sgid", "fsgid", "obj_gid"}
	both := map[string]string{"0": "", "1000x": "", "root": "", "unset_x": "", "domain\\ users": "", "=1000": "is named", "!0": "is named",
		"<1": "is named", ">1": "is named", "&1": "is named", "-x": "is named", "a:b": "is named", "a\tb": "is named", "a\x7fb": "is named",
		"+x": "is named", "#x": "is named", "\\ x": "is named"}
	for _, c := range []struct {
		fields []string
		values map[string]string
	}{
		{users, map[string]string{"-1": "", "unset": ""}},
		{groups, map[string]string{"-1": "a number or a group name, and no user or group is named \"-1\"", "unset": ""}},
		{append(users, groups...), both},
	} {
		for _, f := range c.fields {
			for v, want := range c.values {
				fieldValue(t, fmt.Sprintf("-a always,exit -S open -F %s=%s", f, v), want)
			}
		}
	}
}

// fieldValue reads line alone from audit.rules, and wants it read when
// want is empty, else refused with want.
func fieldValue(t *testing.T, line, want string) {
	t.Helper()
	t.Run(line, func(t *testing.T) {
		root := extracttest.Repo(t, map[string]string{"audit.rules": line + "\n"})
		_, err := extracttest.Run(t, Build, Spec{Where: core.Where{File: "audit.rules"}, Rules: "watch"}, root)
		if want == "" {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		extracttest.WantError(t, err, want)
	})
}

// filevercmp orders a name that starts with a . first, an empty name
// before any, and equal names as equal. Planted break: leading ordering
// a . name last.
func TestFilevercmpLeading(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{".a", "a", -1}, {"a", ".a", 1}, {"", "a", -1}, {"a", "", 1}, {"a", "a", 0}, {".a", ".b", -1}} {
		if got := filevercmp(c.a, c.b); (got > 0) != (c.want > 0) || (got < 0) != (c.want < 0) {
			t.Errorf("filevercmp(%q, %q) = %d, want the sign of %d", c.a, c.b, got, c.want)
		}
	}
}
