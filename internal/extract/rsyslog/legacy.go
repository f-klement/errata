package rsyslog

import (
	"errors"
	"fmt"
	"strings"
)

// priNames and facNames are syslogPriNames and syslogFacNames
// (runtime/srutils.c), which decodeSyslogName compares in lower case.
var (
	priNames = map[string]bool{"alert": true, "crit": true, "debug": true, "emerg": true, "err": true, "error": true, "info": true, "none": true, "notice": true, "panic": true, "warn": true, "warning": true, "*": true}
	facNames = map[string]bool{"auth": true, "authpriv": true, "cron": true, "daemon": true, "kern": true, "lpr": true, "mail": true, "mark": true, "news": true, "ntp": true, "security": true, "bsd_security": true, "syslog": true, "user": true, "uucp": true, "ftp": true, "audit": true, "console": true, "local0": true, "local1": true, "local2": true, "local3": true, "local4": true, "local5": true, "local6": true, "local7": true, "invld": true}
)

// knownName reports a name decodeSyslogName decodes: one that starts with
// a digit, which atoi reads, or one of names in any case.
func knownName(s string, names map[string]bool) bool {
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		return true
	}
	return names[strings.ToLower(s)]
}

// checkPriFilter refuses a selector DecodePRIFilter (runtime/conf.c)
// refuses: a priority or facility name it does not know. It walks the
// selector as the C code does: each part up to a ;, its facilities before
// the first . and the priority after it, ! and = before the priority. A
// selector whose priority is followed only by , and ; makes the C code
// read past the end of the string, so errata refuses it.
func checkPriFilter(sel string) error {
	for p := 0; p < len(sel); {
		next, err := checkPriPart(sel, p)
		if err != nil {
			return err
		}
		p = next
	}
	return nil
}

// checkPriPart checks the part of sel that starts at p, up to the , or ;
// after its priority, and returns where the next part starts.
func checkPriPart(sel string, p int) (int, error) {
	q := strings.IndexByte(sel[p:], '.')
	if q < 0 {
		q = len(sel)
	} else {
		q += p + 1
	}
	pri, after := upTo(sel[q:], ",;")
	rest := strings.TrimLeft(after, ",;")
	if after != "" && rest == "" {
		return 0, fmt.Errorf("the selector %q ends in , or ; after its last priority, past which rsyslogd reads memory that is not the selector", sel)
	}
	pri = strings.TrimPrefix(strings.TrimPrefix(pri, "!"), "=")
	if !knownName(pri, priNames) {
		return 0, fmt.Errorf("the selector %q names the priority %q, which rsyslogd does not know", sel, pri)
	}
	if err := checkFacilities(sel, sel[p:q]); err != nil {
		return 0, err
	}
	return len(sel) - len(rest), nil
}

// checkFacilities refuses a facility of the list part, before its ., that
// rsyslogd does not know; * stands for all.
func checkFacilities(sel, part string) error {
	part = strings.TrimSuffix(part, ".")
	for _, f := range strings.FieldsFunc(part, func(r rune) bool { return r == ',' }) {
		if f != "*" && !knownName(f, facNames) {
			return fmt.Errorf("the selector %q names the facility %q, which rsyslogd does not know", sel, f)
		}
	}
	return nil
}

// propOps are the compare operations of a property filter
// (DecodePropFilter, rainerscript.c).
var propOps = map[string]bool{"contains": true, "isequal": true, "isempty": true, "startswith": true, "regex": true, "ereregex": true}

// checkPropFilter refuses a property filter DecodePropFilter refuses: a
// property msgPropDescrFill does not know, and a compare operation it
// does not know. The lexer's pattern has given it its shape.
func checkPropFilter(f string) error {
	parts := strings.SplitN(f[1:], ",", 3)
	prop := strings.ToLower(strings.TrimSpace(parts[0]))
	if !knownProperty(prop) {
		return fmt.Errorf("the property filter %q reads the property %q, which rsyslogd does not know", f, prop)
	}
	op := strings.ToLower(strings.TrimSpace(parts[1]))
	if !propOps[strings.TrimPrefix(op, "!")] {
		return fmt.Errorf("the property filter %q compares with %q, which rsyslogd does not know", f, op)
	}
	return nil
}

// properties are the names propNameToID (runtime/msg.c) knows, in lower
// case, as it compares them.
var properties = map[string]bool{
	"msg": true, "timestamp": true, "timereported": true, "hostname": true, "source": true, "syslogtag": true,
	"rawmsg": true, "rawmsg-after-pri": true, "inputname": true, "fromhost": true, "fromhost-ip": true,
	"pri": true, "pri-text": true, "iut": true, "syslogfacility": true, "syslogfacility-text": true,
	"syslogseverity": true, "syslogpriority": true, "syslogseverity-text": true, "syslogpriority-text": true,
	"timegenerated": true, "programname": true, "protocol-version": true, "structured-data": true,
	"app-name": true, "procid": true, "msgid": true, "jsonmesg": true, "parsesuccess": true, "uuid": true,
	"$now": true, "$year": true, "$month": true, "$day": true, "$hour": true, "$hhour": true, "$qhour": true,
	"$minute": true, "$wday": true, "$now-utc": true, "$year-utc": true, "$month-utc": true, "$day-utc": true,
	"$hour-utc": true, "$hhour-utc": true, "$qhour-utc": true, "$minute-utc": true, "$wday-utc": true,
	"$now-unixtimestamp": true, "$myhostname": true, "$!all-json": true, "$!all-json-plain": true,
	"$bom": true, "$uptime": true,
}

// knownProperty reports a property propNameToID knows: one of
// properties, or one under $!, $. or $/, or !, . or / alone, the message's
// JSON tree, the local and the global variables.
func knownProperty(n string) bool {
	if properties[strings.ToLower(n)] {
		return true
	}
	for _, p := range []string{"$!", "$.", "$/", "!", ".", "/"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// action is one action a statement loads: the module it runs and its
// parameters, by the names action() writes them in lower case, and where
// it is written.
type action struct {
	typ    string
	params []*nv
	file   string
	line   int
	// stop is the action that ends the message's way, ~.
	stop bool
	// legacy is an action of a legacy form, whose template a $ directive
	// may name.
	legacy bool
	// defaults are the parameters the module sets when left out, which
	// errata adds to a record.
	defaults []*nv
	// noSync marks a legacy file action written with -, which
	// $ActionFileEnableSync does not reach.
	noSync bool
	// cond is the condition its run settings put it under.
	cond string
}

// legacyAction reads an action written as rsyslog's legacy forms: the
// module whose parseSelectorAct takes it, in the order cflineDoAction
// asks them (loadBuildInModules, rsconf.c), and the parameters it sets.
// A form errata does not read, such as an outchannel ($), omshell's ^
// or a module's own :name:, is refused, whether or not the host's
// rsyslogd takes it.
func legacyAction(text string, line int) (*action, error) {
	a := &action{line: line, legacy: true}
	rest, err := omfilePrefix(text)
	if err != nil {
		return nil, err
	}
	switch c := rest[0]; {
	case strings.ContainsRune("$?/.-", rune(c)):
		err = a.omfile(rest)
	case c == '|':
		err = a.ompipe(rest[1:])
	case c == '~':
		err = a.omdiscard(rest, text)
	case c == '@':
		err = a.omfwd(rest[1:])
	default:
		err = a.omusrmsg(text)
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

// omfilePrefix is text without a :omfile: prefix, which must be followed
// by a file.
func omfilePrefix(text string) (string, error) {
	rest, ok := strings.CutPrefix(text, ":omfile:")
	if ok && (rest == "" || !strings.ContainsRune("$?/.-", rune(rest[0]))) {
		return "", fmt.Errorf("the action %q names omfile, which takes a file after the :omfile: prefix", text)
	}
	return rest, nil
}

// omdiscard reads ~, a discard, which takes nothing after it.
func (a *action) omdiscard(rest, text string) error {
	a.typ, a.stop = "omdiscard", true
	if rest != "~" {
		return fmt.Errorf("the action %q is ~ and more, which omdiscard refuses", text)
	}
	return nil
}

// set adds the parameter n with the value v to a.
func (a *action) set(n string, v ...string) {
	a.params = append(a.params, &nv{name: n, vals: v, array: len(v) > 1 || n == "target" || n == "port", line: a.line})
}

// omfile reads omfile's forms (parseSelectorAct, tools/omfile.c): a file
// after an optional - (no sync, the default), or ? and the template of a
// dynafile, then ;template.
func (a *action) omfile(s string) error {
	a.typ = "omfile"
	if s[0] == '$' {
		return fmt.Errorf("the action %q writes to an outchannel, which errata does not read", s)
	}
	s, a.noSync = strings.CutPrefix(s, "-")
	name := "file"
	if strings.HasPrefix(s, "?") {
		name, s = "dynafile", s[1:]
	} else if s == "" || s[0] != '/' && s[0] != '.' {
		return fmt.Errorf("the action %q has no file after -, which omfile refuses", s)
	}
	f, rest := fileName(s)
	if f == "" {
		return fmt.Errorf("the action %q names no file", s)
	}
	a.set(name, f)
	return a.template(rest)
}

// ompipe reads ompipe's form: | and the pipe, then ;template.
func (a *action) ompipe(s string) error {
	a.typ = "ompipe"
	f, rest := fileName(s)
	if f == "" {
		return fmt.Errorf("the action |%s names no pipe", s)
	}
	a.set("pipe", f)
	return a.template(rest)
}

// fileName is the file name at the start of s, up to a ; or a space, as
// cflineParseFileName (runtime/conf.c) reads it, and the rest of s.
func fileName(s string) (string, string) { return upTo(s, "; ") }

// template reads what follows an action's file, as
// cflineParseTemplateName does: white space, then nothing, a comment, or ;
// and a template name up to white space or #. Text after the name, which
// rsyslogd passes over, is refused.
func (a *action) template(s string) error {
	s = strings.TrimLeft(s, " \t")
	if s == "" || s[0] == '#' {
		return nil
	}
	if s[0] != ';' {
		return fmt.Errorf("rsyslogd expects ;template after the action, and refuses %q", s)
	}
	name, rest := upTo(strings.TrimLeft(s[1:], " \t"), " \t#")
	rest = strings.TrimLeft(rest, " \t")
	if rest != "" && rest[0] != '#' {
		return fmt.Errorf("the action holds %q after its template, which rsyslogd passes over", rest)
	}
	if name != "" {
		a.set("template", name)
	}
	return nil
}

// omfwd reads omfwd's form after @ (parseSelectorAct, tools/omfwd.c): a
// second @ for tcp, an option block of z and a digit (ziplevel) and o
// (octet-counted framing), the host, in [] for an IPv6 address, a : and
// the port, 514 when left out, then ;template. errata refuses what omfwd
// reads in ways the text does not say: an option it ignores or an
// unterminated block, which it reports, a port of no digits or followed
// by other text, and a host holding white space.
func (a *action) omfwd(s string) error {
	a.typ = "omfwd"
	proto := "udp"
	if strings.HasPrefix(s, "@") {
		proto, s = "tcp", s[1:]
	}
	a.set("protocol", proto)
	s, err := a.omfwdOptions(s)
	if err != nil {
		return err
	}
	host, rest, err := omfwdHost(s)
	if err != nil {
		return err
	}
	port, rest, err := omfwdPort(host, rest)
	if err != nil {
		return err
	}
	a.set("target", host)
	a.set("port", port)
	return a.template(rest)
}

// omfwdPort reads the : and the port at the start of rest, 514 when there
// is none, and returns the rest of rest.
func omfwdPort(host, rest string) (string, string, error) {
	if !strings.HasPrefix(rest, ":") {
		return "514", rest, nil
	}
	after := strings.TrimLeft(rest[1:], "0123456789")
	port := rest[1 : len(rest)-len(after)]
	if port == "" || after != "" && !strings.ContainsRune("; \t#", rune(after[0])) {
		return "", "", fmt.Errorf("the forward to %q has a port of no digits or of more than digits, which omfwd reads as other than written", host)
	}
	return port, after, nil
}

// omfwdOptions reads the option block at the start of s, (z9,o), and
// returns the rest of s.
func (a *action) omfwdOptions(s string) (string, error) {
	if !strings.HasPrefix(s, "(") {
		return s, nil
	}
	end := strings.IndexByte(s, ')')
	if end < 0 {
		return "", fmt.Errorf("the forward's option block %q has no ), which omfwd reports", s)
	}
	for _, o := range strings.Split(s[1:end], ",") {
		if err := a.omfwdOption(o); err != nil {
			return "", err
		}
	}
	return s[end+1:], nil
}

// omfwdOption reads one option of the block: z and a digit, the zip
// level, or o, octet-counted framing.
func (a *action) omfwdOption(o string) error {
	switch {
	case len(o) == 2 && o[0] == 'z' && o[1] >= '0' && o[1] <= '9':
		a.set("ziplevel", o[1:])
	case o == "o":
		a.set("tcp_framing", "octet-counted")
	default:
		return fmt.Errorf("the forward's option %q is none omfwd reads, z and a digit or o", o)
	}
	return nil
}

// omfwdHost is the host at the start of s, in [] or up to a ;, a : or a #,
// and the rest of s.
func omfwdHost(s string) (string, string, error) {
	var host, rest string
	if strings.HasPrefix(s, "[") {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return "", "", fmt.Errorf("the forward's host %q has no ]", s)
		}
		host, rest = s[1:end], s[end+1:]
	} else {
		host, rest = upTo(s, ";:#")
	}
	if host == "" || strings.ContainsAny(host, " \t") {
		return "", "", fmt.Errorf("the forward's host %q is empty or holds white space, which omfwd keeps in the name", host)
	}
	return host, rest, nil
}

// omusrmsg reads omusrmsg's forms (parseSelectorAct, tools/omusrmsg.c):
// :omusrmsg: and the users, * for every user, or a list of user names,
// then ;template. Any other form, which no built-in module takes, is
// refused: a module the config loads may take it, and errata does not
// read such modules.
func (a *action) omusrmsg(s string) error {
	a.typ = "omusrmsg"
	s, err := usrmsgUsers(s)
	if err != nil {
		return err
	}
	if s[0] == '*' {
		a.set("users", "*")
		return a.template(s[1:])
	}
	users, rest := upTo(s, ";")
	if strings.ContainsAny(users, " \t#") {
		return fmt.Errorf("the users %q hold white space or a #, which omusrmsg keeps in the names, up to the ;", users)
	}
	a.set("users", users)
	return a.template(rest)
}

// usrmsgUsers is what follows the :omusrmsg: prefix of s, which must be
// there and be followed by users.
func usrmsgUsers(s string) (string, error) {
	s, prefixed := strings.CutPrefix(s, ":omusrmsg:")
	switch {
	case !prefixed && s != "" && (s[0] == '*' || s[0] == '_' || isAlnum(s[0])):
		return "", fmt.Errorf("the action %q is users without :omusrmsg:, which rsyslogd reports as a warning that fails its config check; write :omusrmsg:%s", s, s)
	case !prefixed:
		return "", fmt.Errorf("errata reads the legacy actions of omfile, omfwd, ompipe, omusrmsg and ~, and not %q", s)
	case s == "":
		return "", errors.New("the action :omusrmsg: names no users")
	}
	return s, nil
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
