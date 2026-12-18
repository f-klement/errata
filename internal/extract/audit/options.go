package audit

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// shortOptions are auditctl's short options, as getopt_long reads its
// optstring: each takes an argument when its value is true.
var shortOptions = map[byte]bool{
	'h': false, 'i': false, 'c': false, 's': false, 'l': false, 'D': false, 'v': false, 't': false,
	'C': true, 'e': true, 'f': true, 'r': true, 'b': true, 'a': true, 'A': true, 'd': true, 'S': true,
	'F': true, 'm': true, 'R': true, 'w': true, 'W': true, 'k': true, 'p': true, 'q': true,
}

// loginuidImmutable is the long option that makes the login UID immutable,
// which auditctl's option table, its stops and its handlers all name.
const loginuidImmutable = "loginuid-immutable"

// longOptions are auditctl's long options, each with whether it takes an
// argument.
var longOptions = []struct {
	name string
	arg  bool
}{{"help", false}, {loginuidImmutable, false}, {"backlog_wait_time", true}, {"reset-lost", false}, {"reset_backlog_wait_time_actual", false}, {"signal", true}}

// opt is one option getopt_long returns: a short option's letter, or a
// long option's name, and its argument.
type opt struct {
	name string
	arg  string
}

// errLeftOver is auditctl's refusal of a word no option takes.
var errLeftOver = errors.New("auditctl refuses a word that is no option and no option's argument (parameter passed without an option given)")

// getopt is the options of words as GNU getopt_long reads auditctl's
// arguments: a short option's argument is the rest of its word, or the
// next word whatever it starts with; short options without one may share
// a word; a long option is named in full or by a prefix of one alone, its
// argument after = or in the next word; -- ends the options. A word left
// over, which getopt_long moves past the options, is refused, as setopt
// refuses it.
func getopt(words []string) ([]opt, error) {
	var out []opt
	for i := 0; i < len(words); i++ {
		w := words[i]
		var err error
		switch {
		case w == "--":
			return out, endOfOptions(words[i+1:])
		case len(w) < 2 || w[0] != '-':
			return nil, errLeftOver
		case strings.HasPrefix(w, "--"):
			out, i, err = longOpt(words, i, out)
		default:
			out, i, err = shortOpts(words, i, out)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// endOfOptions refuses the words after --, which are no options.
func endOfOptions(rest []string) error {
	if len(rest) > 0 {
		return errLeftOver
	}
	return nil
}

// shortOpts adds the short options of words[i] to out, and returns the
// index of the last word they took.
func shortOpts(words []string, i int, out []opt) ([]opt, int, error) {
	w := words[i]
	for j := 1; j < len(w); j++ {
		arg, ok := shortOptions[w[j]]
		name := w[j : j+1]
		switch {
		case !ok:
			return nil, i, fmt.Errorf("auditctl refuses the option %s, which it does not have", core.Quote("-"+name))
		case !arg:
			out = append(out, opt{name: name})
			continue
		case j+1 < len(w):
			return append(out, opt{name: name, arg: w[j+1:]}), i, nil
		case i+1 < len(words):
			return append(out, opt{name: name, arg: words[i+1]}), i + 1, nil
		}
		return nil, i, fmt.Errorf("auditctl refuses -%s with no argument after it", name)
	}
	return out, i, nil
}

// longOpt adds the long option of words[i] to out, and returns the index
// of the last word it took.
func longOpt(words []string, i int, out []opt) ([]opt, int, error) {
	name, value, eq := strings.Cut(words[i][2:], "=")
	k, err := longOption(name, words[i])
	if err != nil {
		return nil, i, err
	}
	o := longOptions[k]
	switch {
	case !o.arg && eq:
		return nil, i, fmt.Errorf("auditctl refuses --%s=, since --%s takes no argument", o.name, o.name)
	case !o.arg:
		return append(out, opt{name: o.name}), i, nil
	case eq:
		return append(out, opt{name: o.name, arg: value}), i, nil
	case i+1 < len(words):
		return append(out, opt{name: o.name, arg: words[i+1]}), i + 1, nil
	}
	return nil, i, fmt.Errorf("auditctl refuses --%s with no argument after it", o.name)
}

// longOption is the index of the long option name names: in full, or as
// the prefix of one alone.
func longOption(name, word string) (int, error) {
	var found []int
	for k, o := range longOptions {
		if o.name == name {
			return k, nil
		}
		if strings.HasPrefix(o.name, name) {
			found = append(found, k)
		}
	}
	if len(found) != 1 {
		return 0, fmt.Errorf("auditctl refuses %s, which names no long option or more than one", core.Quote(word))
	}
	return found[0], nil
}

// command is what one line asks of auditctl: settings, a rule to add or
// delete, or a delete of every rule or of those of one key.
type command struct {
	settings  []setting
	rule      *rule
	remove    bool // -d or -W: delete the rule
	deleteAll bool
	deleteKey string // -D -k: delete the rules whose keys hold it
}

// setting is the value an option sets.
type setting struct {
	name, value string
	at          check.Location
}

// rule is a watch or a syscall rule a line adds or deletes.
type rule struct {
	at       check.Location
	watch    bool
	path     string // a watch's path, its trailing slashes taken off
	perms    string // a watch's permissions, of rwxa in that order
	list     string
	action   string
	fields   []string // each -F and -C but key=, as written
	syscalls []string
	keys     []string
	prepend  bool // -A
	dead     bool // deleted since it was added
}

// parseLine is the command of the words of one line at at, nil for a line
// that asks nothing, such as -i alone.
func parseLine(words []string, at check.Location) (*command, error) {
	if words[0] == "-D" {
		return deleteAll(words, at)
	}
	c, err := build(words)
	if err != nil {
		return nil, lineErr(at, "%s", err)
	}
	if c != nil && c.rule != nil {
		c.rule.at = at
	}
	for i := range c.settingsOf() {
		c.settings[i].at = at
	}
	return c, nil
}

// settingsOf is c's settings, none for a nil c.
func (c *command) settingsOf() []setting {
	if c == nil {
		return nil
	}
	return c.settings
}

// build is the command of words, which getopt splits into options and
// each handler applies.
func build(words []string) (*command, error) {
	opts, err := getopt(words)
	if err != nil {
		return nil, err
	}
	if len(opts) == 0 && words[0] != "--" {
		return nil, errLeftOver
	}
	if err := checkStops(opts); err != nil {
		return nil, err
	}
	b := &builder{}
	for _, o := range opts {
		if err := b.apply(o); err != nil {
			return nil, err
		}
	}
	return b.finish()
}

// stops are the options whose handlers return OPT_SUCCESS_NO_REPLY,
// which ends setopt's loop: auditctl refuses a word left after one, and
// sends no rule of a line that holds one.
var stops = map[string]bool{"i": true, "c": true, loginuidImmutable: true}

// checkStops refuses a line that gives a stop with any other option.
func checkStops(opts []opt) error {
	for _, o := range opts {
		if stops[o.name] && len(opts) > 1 {
			return fmt.Errorf("errata reads %s on a line of its own: auditctl stops reading a line at it, and loads no rule the line gives", dashed(o.name))
		}
	}
	return nil
}

// deleteAll is the command of a line that starts with -D: -D alone, or
// -D -k and a key, the two forms auditctl's opt_delete_all takes.
func deleteAll(words []string, at check.Location) (*command, error) {
	switch {
	case len(words) == 1:
		return &command{deleteAll: true}, nil
	case len(words) == 3 && words[1] == "-k":
		k := keys{}
		if err := k.add(words[2]); err != nil {
			return nil, lineErr(at, "%s", err)
		}
		return &command{deleteKey: words[2]}, nil
	}
	return nil, lineErr(at, "auditctl reads -D alone, or as -D -k and a key in three words, and refuses %s", core.Quote(strings.Join(words, " ")))
}

// maxKeyLen is the most bytes a rule's keys hold, joined by keySep
// (AUDIT_MAX_KEY_LEN).
const maxKeyLen = 256

// keySep joins a rule's keys (AUDIT_KEY_SEPARATOR).
const keySep = "\x01"

// keys are the keys of a rule, as process_key_option adds them.
type keys []string

// add adds k, and refuses a key that holds keySep, an empty one, and one
// that takes the keys past maxKeyLen.
func (ks *keys) add(k string) error {
	joined := strings.Join(*ks, keySep)
	switch {
	case k == "":
		return errors.New("errata reads no empty key, which auditctl adds as nothing or as a separator alone")
	case strings.Contains(k, keySep):
		return fmt.Errorf("auditctl refuses the key %s, which holds the byte 0x01 that separates keys", core.Quote(k))
	case keyOperator(k) != "":
		return fmt.Errorf("auditctl refuses the key %s: it adds the keys as the field key=, and splits that at the %s the key holds", core.Quote(k), keyOperator(k))
	case len(joined)+len(k)+min(len(joined), 1) > maxKeyLen:
		return fmt.Errorf("auditctl refuses the key %s, which takes the rule's keys past %d bytes", core.Quote(k), maxKeyLen)
	}
	*ks = append(*ks, k)
	return nil
}

// keyOperator is the first operator of two bytes k holds, which
// audit_rule_fieldpair_data finds before the = after key, or "".
func keyOperator(k string) string {
	for _, op := range []string{"!=", ">=", "<=", "&="} {
		if strings.Contains(k, op) {
			return op
		}
	}
	return ""
}

// maxFields is the most fields a rule holds before auditctl adds one
// more (AUDIT_MAX_FIELDS - 1).
const maxFields = 63

// builder builds the command of one line, option by option, as auditctl's
// handlers do.
type builder struct {
	settings []setting
	r        rule
	keys     keys
	listed   bool // -a, -A, -d, -w or -W given
	remove   bool
	nfields  int
	// what auditctl's _audit_*added flags hold: a syscall, a perm, path or
	// dir field, an exe field and an fstype field given; and whether an
	// arch is, with the syscall table of its machine, or b32 or b64.
	syscallAdded, permAdded, exeAdded, fsAdded bool
	archSet                                    bool
	machine                                    string
}

// handlers apply each option errata reads, as auditctl's opt_handlers do.
var handlers = map[string]func(*builder, opt) error{
	"i": none, "c": none,
	"e": (*builder).flag, "f": (*builder).flag,
	"b": (*builder).number, "r": (*builder).number, "backlog_wait_time": (*builder).number,
	loginuidImmutable: (*builder).immutable,
	"a":               (*builder).list, "A": (*builder).list, "d": (*builder).list,
	"w": (*builder).watch, "W": (*builder).watch,
	"p": (*builder).perms,
	"k": (*builder).key,
	"S": (*builder).syscall,
	"F": (*builder).field,
	"C": (*builder).compare,
	"R": func(*builder, opt) error { return errors.New("auditctl refuses -R inside a rules file") },
	"D": func(*builder, opt) error {
		return errors.New("auditctl reads -D as the first word of its line, alone or as -D -k and a key")
	},
}

// none is the handler of an option that changes no rule and no setting.
func none(*builder, opt) error { return nil }

// apply applies the option o.
func (b *builder) apply(o opt) error {
	if h, ok := handlers[o.name]; ok {
		return h(b, o)
	}
	return fmt.Errorf("errata does not read the option %s in a rules file, which reads or sends something rather than loading a rule or a setting", core.Quote(dashed(o.name)))
}

// flag sets -e or -f, which take 0, 1 or 2 alone.
func (b *builder) flag(o opt) error {
	if o.arg != "0" && o.arg != "1" && o.arg != "2" {
		return fmt.Errorf("auditctl refuses -%s %s: it takes 0, 1 or 2", o.name, core.Quote(o.arg))
	}
	b.settings = append(b.settings, setting{name: o.name, value: o.arg})
	return nil
}

// number sets -b, -r or --backlog_wait_time, whose argument must start
// with a digit and is read as strtoul reads it, kept to 32 bits.
func (b *builder) number(o opt) error {
	if o.arg == "" || !isDigit(o.arg[0]) {
		return fmt.Errorf("auditctl refuses %s %s: it takes a number", dashed(o.name), core.Quote(o.arg))
	}
	v, ok := cStrtoul(o.arg, 0)
	if !ok {
		return fmt.Errorf("auditctl refuses %s %s: the number is past 64 bits", dashed(o.name), core.Quote(o.arg))
	}
	b.settings = append(b.settings, setting{name: o.name, value: strconv.FormatUint(uint64(uint32(v)), 10)}) //nolint:gosec // G115: auditctl keeps the low 32 bits, as its uint32_t does
	return nil
}

// immutable sets --loginuid-immutable, which takes no argument.
func (b *builder) immutable(o opt) error {
	b.settings = append(b.settings, setting{name: o.name, value: "true"})
	return nil
}

// dashed is the option name as a line writes it.
func dashed(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// list sets the list and action of -a, -A or -d, as audit_rule_setup
// reads them: list,action or action,list.
func (b *builder) list(o opt) error {
	switch {
	case b.r.watch:
		return errors.New("errata reads a watch of -w, -p and -k alone, and the line gives -a, -A or -d too")
	case b.listed:
		return errors.New("auditctl refuses a second -a, -A or -d on one line")
	}
	l, a, err := ruleSetup(o.arg)
	if err != nil {
		return err
	}
	b.listed, b.remove, b.r.prepend, b.r.list, b.r.action = true, o.name == "d", o.name == "A", l, a
	return nil
}

// lists are the lists audit_name_to_flag knows (lib/flagtab.h).
var lists = map[string]bool{"task": true, "exit": true, "user": true, "exclude": true, "filesystem": true, "io_uring": true}

// ruleSetup is the list and the action of arg, which names one of each
// around one comma, in either order.
func ruleSetup(arg string) (list, action string, err error) {
	first, second, ok := strings.Cut(arg, ",")
	if first == "possible" || second == "possible" {
		return "", "", errors.New("errata reads no rule of the action possible, which auditctl drops as deprecated or refuses")
	}
	if isAction(first) {
		first, second = second, first
	}
	if !ok || !lists[first] || !isAction(second) {
		return "", "", fmt.Errorf("auditctl refuses %s: it takes a list and an action around one comma, such as always,exit", core.Quote(arg))
	}
	return first, second, nil
}

// isAction reports an action audit_rule_setup reads.
func isAction(s string) bool { return s == "always" || s == "never" }

// watch sets the path of -w or -W, as audit_setup_watch_name reads it.
func (b *builder) watch(o opt) error {
	if b.listed {
		return errors.New("auditctl refuses a watch on a line that gives a list or another watch")
	}
	p, err := watchPath(o.arg)
	if err != nil {
		return err
	}
	b.listed, b.remove, b.syscallAdded, b.nfields = true, o.name == "W", true, 2
	b.r.watch, b.r.path, b.r.perms, b.r.list, b.r.action = true, p, "rwxa", "exit", "always"
	return nil
}

// watchPath is p as check_path takes it, its trailing slashes taken off
// when it is longer than two bytes.
func watchPath(p string) (string, error) {
	switch {
	case len(p) >= pathMax:
		return "", fmt.Errorf("auditctl refuses the watch of a path of %d bytes or more", pathMax)
	case !strings.HasPrefix(p, "/"):
		return "", fmt.Errorf("auditctl refuses the watch of %s: the path must start with /", core.Quote(p))
	}
	if len(p) > 2 {
		p = strings.TrimRight(p, "/")
	}
	if p == "" {
		p = "/"
	}
	if base := p[strings.LastIndexByte(p, '/')+1:]; len(base) > nameMax {
		return "", fmt.Errorf("auditctl refuses the watch of %s: its last name is longer than %d bytes", core.Quote(p), nameMax)
	}
	return p, nil
}

// The limits of a path, PATH_MAX and NAME_MAX.
const (
	pathMax = 4096
	nameMax = 255
)

// perms sets the permissions of -p, as audit_setup_perms reads them.
func (b *builder) perms(o opt) error {
	switch {
	case !b.listed:
		return errors.New("auditctl refuses -p before a watch")
	case !b.r.watch:
		return errors.New("errata reads -p on a watch alone; write -F perm= on a syscall rule")
	}
	p, err := permission(o.arg)
	if err != nil {
		return err
	}
	b.r.perms = p
	return nil
}

// permission is arg, letters of rwxa in any case and order, in the order
// rwxa, as auditctl -l writes it.
func permission(arg string) (string, error) {
	if len(arg) > 4 {
		return "", fmt.Errorf("auditctl refuses the permissions %s, which are longer than 4 letters", core.Quote(arg))
	}
	var set [4]bool
	for _, c := range strings.ToLower(arg) {
		i := strings.IndexRune("rwxa", c)
		if i < 0 {
			return "", fmt.Errorf("auditctl refuses the permissions %s: each is r, w, x or a", core.Quote(arg))
		}
		set[i] = true
	}
	var out strings.Builder
	for i, on := range set {
		if on {
			out.WriteByte("rwxa"[i])
		}
	}
	return out.String(), nil
}

// key adds the key of -k, after a watch, or after a syscall, a perm, path
// or dir, an exe or an fstype field of a rule.
func (b *builder) key(o opt) error {
	if !b.listed || !b.keyable() {
		return errors.New("auditctl refuses -k before a watch, or before a syscall, a perm, path, dir, exe or fstype field of a rule")
	}
	return b.keys.add(o.arg)
}

// keyable reports whether the rule may take a key: a syscall, a perm, path
// or dir field, an exe field or an fstype field is given.
func (b *builder) keyable() bool { return b.syscallAdded || b.permAdded || b.exeAdded || b.fsAdded }

// finish is the command of the line, once each option is applied.
func (b *builder) finish() (*command, error) {
	switch {
	case !b.listed && len(b.settings) == 0:
		return nil, nil
	case !b.listed:
		return &command{settings: b.settings}, nil
	case len(b.settings) > 0:
		return nil, errors.New("errata reads a setting and a rule on lines of their own, and the line gives both")
	}
	if err := b.keyField(); err != nil {
		return nil, err
	}
	r := b.r
	r.keys = b.keys
	// A perm field after an arch adds the syscalls of its class, as
	// audit_add_perm_syscalls does, and names none: the record keeps all,
	// which the kernel narrows to the class as it does without an arch.
	if !r.watch && len(r.syscalls) == 0 && r.list != "task" {
		r.syscalls = []string{"all"}
	}
	return &command{rule: &r, remove: b.remove}, nil
}

// keyField checks the field the keys make, which setopt adds last: the
// rule must have room for it, and a syscall, a perm, path, dir, exe or
// fstype field, which a key given by -F key= alone does not check before.
func (b *builder) keyField() error {
	switch {
	case len(b.keys) == 0:
		return nil
	case b.nfields >= maxFields:
		return fmt.Errorf("auditctl refuses a rule of more than %d fields", maxFields)
	case !b.keyable():
		return errors.New("auditctl refuses a key on a rule with no syscall and no perm, path, dir, exe or fstype field")
	}
	return nil
}

// isDigit reports an ASCII digit, as isdigit does in the C locale.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// cStrtoul is the number at the start of s as C's strtoul reads it in
// base (0 for the base its prefix names, as 0x and 0 do): white space and
// a sign before it, the digits of its base, and nothing of what follows.
// ok is false past 64 bits, where strtoul sets ERANGE. A - before the
// digits negates the value modulo 2^64, as strtoul does.
func cStrtoul(s string, base int) (uint64, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(s, "-")
	if neg || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	s, base = numberBase(s, base)
	v, ok := digits(s, uint64(base)) //nolint:gosec // G115: base is 8, 10 or 16
	if neg {
		v = -v
	}
	return v, ok
}

// numberBase is s past a 0x that names base 16, and the base it is read
// in: base, or for 0 the one its prefix names.
func numberBase(s string, base int) (string, int) {
	hex := len(s) >= 3 && s[0] == '0' && s[1]|0x20 == 'x' && digitValue(s[2]) < 16
	switch {
	case hex && (base == 0 || base == 16):
		return s[2:], 16
	case base != 0:
		return s, base
	case strings.HasPrefix(s, "0"):
		return s, 8
	}
	return s, 10
}

// digits is the value of the digits of base at the start of s, and false
// past 64 bits.
func digits(s string, base uint64) (uint64, bool) {
	var v uint64
	for i := 0; i < len(s) && uint64(digitValue(s[i])) < base; i++ { //nolint:gosec // G115: digitValue is never negative
		d := uint64(digitValue(s[i])) //nolint:gosec // G115: digitValue is never negative
		if v > (^uint64(0)-d)/base {
			return ^uint64(0), false
		}
		v = v*base + d
	}
	return v, true
}

// digitValue is the value of c as a digit of any base to 36, 36 for none.
func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 36
}
