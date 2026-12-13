package audit

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/f-klement/errata/internal/extract/core"
)

// fieldKind is how audit_rule_fieldpair_data reads a field's value.
type fieldKind uint8

const (
	kindUID      fieldKind = iota // a number, unset, or a user the host resolves
	kindGID                       // a number, or a group the host resolves
	kindExit                      // a number or an errno name, on the exit list
	kindMsgType                   // a number or a record type, on the exclude or user list
	kindObject                    // a string, on the exit list
	kindString                    // a string
	kindArch                      // a machine, b32 or b64
	kindPerm                      // letters of rwxa, with =, on the exit or exclude list
	kindFileType                  // a file type, on the exit list
	kindFsType                    // a number or a file system, with = or !=, on the filesystem list
	kindArg                       // a number, negative too
	kindSession                   // a number, negative too, or unset, on the exclude, user or exit list
	kindFamily                    // an address family below familyMax
	kindExitOnly                  // a number, on the exit list
	kindNumber                    // a number
)

// fieldKinds are the fields audit_name_to_field knows (lib/fieldtab.h),
// each with how its value is read.
var fieldKinds = map[string]fieldKind{
	"pid": kindNumber, "uid": kindUID, "euid": kindUID, "suid": kindUID, "fsuid": kindUID,
	"gid": kindGID, "egid": kindGID, "sgid": kindGID, "fsgid": kindGID, "auid": kindUID,
	"loginuid": kindUID, "pers": kindNumber, "arch": kindArch, "msgtype": kindMsgType,
	"subj_user": kindString, "subj_role": kindString, "subj_type": kindString, "subj_sen": kindString,
	"subj_clr": kindString, "ppid": kindExitOnly, "obj_user": kindObject, "obj_role": kindObject,
	"obj_type": kindObject, "obj_lev_low": kindObject, "obj_lev_high": kindObject,
	"sessionid": kindSession, "devmajor": kindExitOnly, "devminor": kindExitOnly, "inode": kindExitOnly,
	"exit": kindExit, "success": kindExitOnly, "path": kindObject, "perm": kindPerm, "dir": kindObject,
	"filetype": kindFileType, "fstype": kindFsType, "obj_uid": kindUID, "obj_gid": kindGID,
	"field_compare": kindNumber, "a0": kindArg, "a1": kindArg, "a2": kindArg, "a3": kindArg,
	"key": kindString, "exe": kindString, "saddr_fam": kindFamily,
}

// familyMax is AF_MAX of glibc 2.41, past which saddr_fam is refused.
const familyMax = 46

// operators are the operators of a field, in the order
// audit_rule_fieldpair_data looks for each anywhere in it: the first found
// splits the field, wherever another one is.
var operators = []string{"!=", ">=", "<=", "&=", "=", ">", "<", "&"}

// field adds the field of -F, as opt_field and audit_rule_fieldpair_data
// read it.
func (b *builder) field(o opt) error {
	pair := o.arg
	if err := b.fieldPlace(); err != nil {
		return err
	}
	if k, ok := strings.CutPrefix(pair, "key="); ok {
		return b.keys.add(k)
	}
	if b.nfields >= maxFields {
		return fmt.Errorf("auditctl refuses a rule of more than %d fields", maxFields)
	}
	name, op, value := splitField(pair)
	switch {
	case op == "":
		return fmt.Errorf("auditctl refuses the field %s, which has no operator", core.Quote(pair))
	case name == "":
		return fmt.Errorf("auditctl refuses the field %s, which has no name", core.Quote(pair))
	case value == "":
		return fmt.Errorf("auditctl refuses the field %s, which has no value", core.Quote(pair))
	}
	k, ok := fieldKinds[name]
	if !ok {
		return fmt.Errorf("auditctl refuses the field %s: %s is no field it knows", core.Quote(pair), core.Quote(name))
	}
	if err := b.value(k, name, op, value); err != nil {
		return fmt.Errorf("auditctl refuses the field %s: %w", core.Quote(pair), err)
	}
	b.nfields++
	b.r.fields = append(b.r.fields, pair)
	return nil
}

// fieldPlace refuses -F before a list, and on a watch.
func (b *builder) fieldPlace() error {
	switch {
	case !b.listed:
		return errors.New("auditctl refuses -F before -a, -A or -d")
	case b.r.watch:
		return errors.New("errata reads a watch of -w, -p and -k alone, and the line gives -F")
	}
	return nil
}

// splitField is pair split at its operator, op "" for none.
func splitField(pair string) (name, op, value string) {
	for _, o := range operators {
		if i := strings.Index(pair, o); i >= 0 {
			return pair[:i], o, pair[i+len(o):]
		}
	}
	return pair, "", ""
}

// value checks the value of a field of kind k on the line's list.
func (b *builder) value(k fieldKind, name, op, v string) error {
	return valueCheckers[k](b, field{name: name, op: op, value: v})
}

// field is one field of -F, split at its operator.
type field struct{ name, op, value string }

// valueCheckers check the value of a field of each kind, as the cases of
// audit_rule_fieldpair_data's switch do.
var valueCheckers = [...]func(*builder, field) error{
	kindUID:      func(_ *builder, f field) error { return userValue(f.value) },
	kindGID:      func(_ *builder, f field) error { return groupValue(f.value) },
	kindExit:     (*builder).exitValue,
	kindMsgType:  (*builder).msgTypeValue,
	kindObject:   (*builder).objectValue,
	kindString:   (*builder).stringValue,
	kindArch:     (*builder).archValue,
	kindPerm:     (*builder).permValue,
	kindFileType: (*builder).fileTypeValue,
	kindFsType:   (*builder).fsTypeValue,
	kindArg:      func(_ *builder, f field) error { return signedNumber(f.value) },
	kindSession:  (*builder).sessionValue,
	kindFamily:   func(_ *builder, f field) error { return familyValue(f.value) },
	kindExitOnly: (*builder).exitNumber,
	kindNumber:   func(_ *builder, f field) error { return number(f.value) },
}

// userValue checks the value of a user ID field, which
// audit_rule_fieldpair_data reads as a number when it starts with a digit
// or with a - and a digit, as -1 when it is unset, and else as a user
// name the host resolves (getpwnam), stopping the load at one it does
// not. Whether the host knows a name is the host's; a value no user can
// be named is refused.
func userValue(v string) error {
	if signedNumber(v) == nil || v == "unset" {
		return nil
	}
	return nameValue(v, "a number, unset or a user name")
}

// groupValue checks the value of a group ID field, which
// audit_rule_fieldpair_data reads as a number when it starts with a digit,
// and else as a group name the host resolves (getgrnam), so a - before a
// number makes it a name. A value no group can be named is refused.
func groupValue(v string) error {
	if isDigit(v[0]) {
		return nil
	}
	return nameValue(v, "a number or a group name")
}

// nameValue refuses v, the value of a field that takes want, when it is
// no name a host resolves or a tool creates. glibc's files lookup returns
// no name that starts with -, +, # or white space, so auditctl stops the
// load there on every host. useradd and groupadd create no name that
// holds a : or a control byte, or starts with =, !, <, > or &, and such a
// value is far more often a slip, as auid==1000 is, than a user's name.
func nameValue(v, want string) error {
	if strings.ContainsAny(v[:1], "-+# =!<>&") || strings.ContainsFunc(v, func(r rune) bool { return r == ':' || r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("its value is %s, and no user or group is named %s", want, core.Quote(v))
	}
	return nil
}

// number refuses a value that does not start with a digit.
func number(v string) error {
	if !isDigit(v[0]) {
		return errors.New("its value is a number")
	}
	return nil
}

// signedNumber refuses a value that does not start with a digit, or with
// a - and a digit.
func signedNumber(v string) error {
	if isDigit(v[0]) || len(v) >= 2 && v[0] == '-' && isDigit(v[1]) {
		return nil
	}
	return errors.New("its value is a number")
}

// onList refuses a field on a list other than those it takes.
func onList(list string, want ...string) error {
	for _, w := range want {
		if list == w {
			return nil
		}
	}
	return fmt.Errorf("the field is read on the %s list alone, and the rule is on the %s list", strings.Join(want, " or "), list)
}

// exitValue checks exit=, a number or an errno name.
func (b *builder) exitValue(f field) error {
	if err := onList(b.r.list, "exit"); err != nil {
		return err
	}
	if signedNumber(f.value) == nil || errnos().has(strings.TrimPrefix(f.value, "-")) {
		return nil
	}
	return errors.New("its value is a number or an errno name, such as EPERM")
}

// msgTypeValue checks msgtype=, a number or a record type.
func (b *builder) msgTypeValue(f field) error {
	if err := onList(b.r.list, "exclude", "user"); err != nil {
		return err
	}
	if isDigit(f.value[0]) || msgTypes().has(f.value) {
		return nil
	}
	return errors.New("errata reads its value as a number or a record type audit names, such as SYSCALL")
}

// fileTypeValue checks filetype=, a file type, on the exit list.
func (b *builder) fileTypeValue(f field) error {
	if err := onList(b.r.list, "exit"); err != nil {
		return err
	}
	if !fileTypes().has(f.value) {
		return errors.New("its value is a file type audit names, such as file or dir")
	}
	return nil
}

// objectValue checks an object's field, path or dir, read on the exit
// list alone.
func (b *builder) objectValue(f field) error {
	if err := onList(b.r.list, "exit"); err != nil {
		return err
	}
	if f.name == "path" || f.name == "dir" {
		b.permAdded = true
	}
	return stringLength(f.value, pathMax)
}

// stringValue checks a subject's field, exe or key: exe with = or !=
// alone, and key with = alone, which errata reads.
func (b *builder) stringValue(f field) error {
	switch {
	case f.name == "key":
		return errors.New("errata reads key with = alone")
	case f.name == "exe" && f.op != "=" && f.op != "!=":
		return errors.New("exe takes = or != alone")
	case f.name == "exe":
		b.exeAdded = true
	}
	return stringLength(f.value, pathMax)
}

// stringLength refuses a value longer than limit.
func stringLength(v string, limit int) error {
	if len(v) > limit {
		return fmt.Errorf("its value is longer than %d bytes", limit)
	}
	return nil
}

// archValue checks arch=, read before any syscall, by number, by machine,
// or as b32 or b64 of the host's machine, and sets the machine whose
// syscalls the rule's names are.
func (b *builder) archValue(f field) error {
	switch {
	case b.syscallAdded:
		return errors.New("arch goes before every syscall of the rule")
	case f.op != "=" && f.op != "!=":
		return errors.New("arch takes = or != alone")
	}
	m, ok := archMachine(f.value)
	if !ok {
		return errors.New("its value is b32, b64, a machine such as x86_64, or the number of one")
	}
	b.archSet, b.machine = true, m
	return nil
}

// archMachine is the syscall table of the machine an arch value names,
// as the value's first byte chooses how to read it: by number in C's
// base, as b32 or b64 of the host's machine, or by name, or failing that
// by number in base 16, as audit_determine_machine reads it.
func archMachine(v string) (string, bool) {
	switch {
	case isDigit(v[0]):
		return elfMachine(cStrtoul(v, 0))
	case strings.EqualFold(v, "b64"), strings.EqualFold(v, "b32"):
		return strings.ToLower(v), true
	}
	if m, ok := machineTables[v]; ok {
		return m, true
	}
	return elfMachine(cStrtoul(v, 16))
}

// elfMachine is the syscall table of the machine whose ELF number is n.
func elfMachine(n uint64, fits bool) (string, bool) {
	m, ok := elfTables[n]
	return m, ok && fits
}

// machineTables are the machines arch names (lib/machinetab.h), each with
// the syscall table audit_name_to_syscall reads for it. uring has no ELF
// number, so arch refuses it.
var machineTables = map[string]string{
	"i386": "i386", "i486": "i386", "i586": "i386", "i686": "i386", "x86_64": "x86_64",
	"ppc64": "ppc", "ppc64le": "ppc", "ppc": "ppc", "s390x": "s390x", "s390": "s390",
	"armeb": "arm", "arm": "arm", "armv5tejl": "arm", "armv5tel": "arm", "armv6l": "arm",
	"armv7l": "arm", "aarch64": "aarch64", "armv8l": "aarch64", "riscv32": "riscv32", "riscv64": "riscv64",
}

// elfTables are the ELF numbers audit_elf_to_machine knows (elftab), each
// with its machine's syscall table.
var elfTables = map[uint64]string{
	0x40000003: "i386", 0xc000003e: "x86_64", 0x80000015: "ppc", 0xc0000015: "ppc", 0x14: "ppc",
	0x80000016: "s390x", 0x16: "s390", 0x40000028: "arm", 0xc00000b7: "aarch64",
	0x400000f3: "riscv32", 0xc00000f3: "riscv64",
}

// permValue checks perm=, letters of rwxa with =; with an arch named, it
// adds the syscalls of each letter, as audit_add_perm_syscalls does.
func (b *builder) permValue(f field) error {
	if err := onList(b.r.list, "exit", "exclude"); err != nil {
		return err
	}
	if f.op != "=" {
		return errors.New("perm takes = alone")
	}
	if _, err := permission(f.value); err != nil {
		return errors.New("its value is up to 4 letters, each r, w, x or a")
	}
	b.permAdded = true
	if b.archSet {
		b.syscallAdded = true
	}
	return nil
}

// fsTypeValue checks fstype=, on the filesystem list, with = or !=.
func (b *builder) fsTypeValue(f field) error {
	if err := onList(b.r.list, "filesystem"); err != nil {
		return err
	}
	if f.op != "=" && f.op != "!=" {
		return errors.New("fstype takes = or != alone")
	}
	if !isDigit(f.value[0]) && !fsTypes().has(f.value) {
		return errors.New("its value is a number or a file system audit names, such as tracefs")
	}
	b.fsAdded = true
	return nil
}

// sessionValue checks sessionid=: a number, or unset, on the exclude, user
// or exit list. auditctl takes any other value too, as a number it never
// sets; errata refuses it.
func (b *builder) sessionValue(f field) error {
	if err := onList(b.r.list, "exclude", "user", "exit"); err != nil {
		return err
	}
	if f.value != "unset" && signedNumber(f.value) != nil {
		return errors.New("errata reads its value as a number or unset")
	}
	return nil
}

// familyValue checks saddr_fam=, read as strtoul reads it, below
// familyMax.
func familyValue(v string) error {
	if n, ok := cStrtoul(v, 0); !ok || n >= familyMax {
		return fmt.Errorf("its value is an address family below %d", familyMax)
	}
	return nil
}

// exitNumber checks ppid, devmajor, devminor, inode and success: on the
// exit list, inode with = or !=, and a number.
func (b *builder) exitNumber(f field) error {
	if err := onList(b.r.list, "exit"); err != nil {
		return err
	}
	if f.name == "inode" && f.op != "=" && f.op != "!=" {
		return errors.New("inode takes = or != alone")
	}
	return number(f.value)
}

// compareGroups are the fields -C compares, each with the group whose
// other fields it may be compared with, auid and loginuid being one field.
var compareGroups = map[string]struct{ group, id string }{
	"uid": {"uid", "uid"}, "euid": {"uid", "euid"}, "suid": {"uid", "suid"}, "fsuid": {"uid", "fsuid"},
	"auid": {"uid", "auid"}, "loginuid": {"uid", "auid"}, "obj_uid": {"uid", "obj_uid"},
	"gid": {"gid", "gid"}, "egid": {"gid", "egid"}, "sgid": {"gid", "sgid"}, "fsgid": {"gid", "fsgid"},
	"obj_gid": {"gid", "obj_gid"},
}

// compare adds the comparison of -C, as audit_rule_interfield_comp_data
// reads it: two fields with = or !=, on the exit list, both user IDs or
// both group IDs and not one field twice.
func (b *builder) compare(o opt) error {
	pair := o.arg
	switch {
	case b.r.watch:
		return errors.New("errata reads a watch of -w, -p and -k alone, and the line gives -C")
	case b.nfields >= maxFields:
		return fmt.Errorf("auditctl refuses a rule of more than %d fields", maxFields)
	}
	op := "!="
	l, r, ok := strings.Cut(pair, op)
	if !ok {
		op = "="
		l, r, ok = strings.Cut(pair, op)
	}
	switch {
	case !ok:
		return fmt.Errorf("auditctl refuses the comparison %s, which has no = or !=", core.Quote(pair))
	case b.r.list != "exit":
		return fmt.Errorf("auditctl refuses the comparison %s off the exit list", core.Quote(pair))
	}
	if !comparable(l, r) {
		return fmt.Errorf("auditctl refuses the comparison %s: it compares two user IDs, or two group IDs, such as euid!=uid", core.Quote(pair))
	}
	b.nfields++
	b.r.fields = append(b.r.fields, pair)
	return nil
}

// noSyscalls are the lists whose rules take no syscall.
var noSyscalls = map[string]bool{"task": true, "user": true, "filesystem": true, "exclude": true}

// comparable reports two fields -C compares: both user IDs or both group
// IDs, and not one field twice.
func comparable(l, r string) bool {
	lg, lok := compareGroups[l]
	rg, rok := compareGroups[r]
	return lok && rok && lg.group == rg.group && lg.id != rg.id
}

// syscall adds the syscalls of -S, split at commas, as opt_syscall reads
// them on the rule's list and machine.
func (b *builder) syscall(o opt) error {
	arg := o.arg
	switch {
	case !b.listed:
		return errors.New("errata reads -S after -a, -A or -d")
	case b.r.watch:
		return errors.New("errata reads a watch of -w, -p and -k alone, and the line gives -S")
	case noSyscalls[b.r.list]:
		return fmt.Errorf("auditctl refuses a syscall on the %s list", b.r.list)
	}
	names := strings.FieldsFunc(arg, func(r rune) bool { return r == ',' })
	if len(names) == 0 {
		return fmt.Errorf("errata reads -S with a syscall's name, and %s names none", core.Quote(arg))
	}
	for _, n := range names {
		if err := b.syscallName(n); err != nil {
			return err
		}
	}
	b.syscallAdded = true
	b.r.syscalls = append(b.r.syscalls, names...)
	return nil
}

// syscallName refuses a syscall no table of the rule's machine names, and
// a number past the 2048 a rule's mask holds. Without an arch, or with b32
// or b64, the host's machine decides, so a name of any table of the width
// is read.
func (b *builder) syscallName(n string) error {
	if b.r.list == "io_uring" {
		if n == "all" || uringOps().has(n) {
			return nil
		}
		return fmt.Errorf("auditctl refuses the io_uring operation %s", core.Quote(n))
	}
	if n == "all" || syscallTables(b.machine)(n) {
		return nil
	}
	if syscallNumber(n) {
		return nil
	}
	return fmt.Errorf("auditctl refuses the syscall %s, which the %s names no syscall of", core.Quote(n), machineName(b.machine))
}

// syscallNumber reports a syscall written as a number a rule's mask
// holds, below 2048, read into an int as auditctl reads it.
func syscallNumber(n string) bool {
	if !isDigit(n[0]) {
		return false
	}
	v, _ := cStrtoul(n, 0)
	nr := int32(min(v, 1<<63-1)) //nolint:gosec // G115: auditctl reads the number into an int, keeping 32 bits
	return nr >= 0 && nr < 2048
}

// machineName names the machine m for a refusal.
func machineName(m string) string {
	switch m {
	case "":
		return "table of no machine"
	case "b32", "b64":
		return "table of no " + m[1:] + "-bit machine"
	}
	return m + " table"
}

// syscallTables is the test of a syscall's name on the machine m: its own
// table, those of the machines of b32 or b64, or every table.
func syscallTables(m string) func(string) bool {
	var tables []string
	switch m {
	case "b64":
		tables = []string{"x86_64", "aarch64", "ppc", "s390x", "riscv64"}
	case "b32":
		tables = []string{"i386", "arm", "ppc", "s390", "riscv32"}
	case "":
		tables = []string{"x86_64", "i386", "aarch64", "arm", "ppc", "s390", "s390x", "riscv32", "riscv64"}
	default:
		tables = []string{m}
	}
	return func(n string) bool {
		for _, t := range tables {
			if syscalls()[t].has(n) {
				return true
			}
		}
		return false
	}
}

// nameSet is a set of names.
type nameSet map[string]bool

func (s nameSet) has(n string) bool { return s[n] }

// setOf is the names of a table of tables.go.
func setOf(table string) nameSet {
	s := nameSet{}
	for _, n := range strings.Fields(table) {
		s[n] = true
	}
	return s
}

// The tables, each built once when first read.
var (
	syscalls = sync.OnceValue(func() map[string]nameSet {
		return map[string]nameSet{
			"x86_64": setOf(syscallsX8664), "i386": setOf(syscallsI386), "aarch64": setOf(syscallsAarch64),
			"arm": setOf(syscallsArm), "ppc": setOf(syscallsPpc), "s390": setOf(syscallsS390),
			"s390x": setOf(syscallsS390x), "riscv32": setOf(syscallsRiscv32), "riscv64": setOf(syscallsRiscv64),
		}
	})
	uringOps  = sync.OnceValue(func() nameSet { return setOf(uringOpNames) })
	msgTypes  = sync.OnceValue(func() nameSet { return setOf(msgTypeNames) })
	errnos    = sync.OnceValue(func() nameSet { return setOf(errnoNames) })
	fileTypes = sync.OnceValue(func() nameSet { return setOf(fileTypeNames) })
	fsTypes   = sync.OnceValue(func() nameSet { return setOf(fsTypeNames) })
)
