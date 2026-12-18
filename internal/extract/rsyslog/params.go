package rsyslog

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ptype is how rsyslogd reads a parameter's value, a cnfparamdescr's
// eCmdHdlr type (typedefs.h), read by nvlstGetParam (rainerscript.c).
type ptype uint8

const (
	pString ptype = iota
	pWord
	pArray
	pInt
	pNonNeg
	pPositive
	pSize
	pBinary
	pQueueType
	pFileMode
	pUID
	pGID
	pFacility
	pSeverity
)

// pdesc is one parameter an object takes: its name as its module's table
// writes it, which rsyslogd compares in any case, how it reads the value,
// and whether rsyslogd requires it or reports it as deprecated, which it
// logs as an error.
type pdesc struct {
	name       string
	t          ptype
	required   bool
	deprecated bool
}

// module is what errata knows of one rsyslog module: the parameters its
// module() takes, those its input() or action() takes, and the checks its
// code makes of the values once they are read.
type module struct {
	input bool
	mod   []pdesc
	inst  []pdesc
	// checks and modChecks are the checks of an instance's and of a
	// module()'s parameters.
	checks, modChecks func(p *params) error
}

// The tables below are rsyslog 8.2504.0's, from the cnfparamdescr arrays
// of action.c, runtime/queue.c, tools/omfile.c, tools/omfwd.c,
// tools/ompipe.c, tools/omusrmsg.c, plugins/imudp/imudp.c and
// plugins/imtcp/imtcp.c.

// actionParams are the parameters every action() takes (action.c), the
// queue's (runtime/queue.c) among them.
var actionParams = []pdesc{
	{name: "name", t: pWord}, {name: "type", t: pString, required: true},
	{name: "action.errorfile", t: pString}, {name: "action.errorfile.maxsize", t: pInt},
	{name: "action.writeallmarkmessages", t: pBinary}, {name: "action.execonlyeverynthtime", t: pInt},
	{name: "action.execonlyeverynthtimetimeout", t: pInt}, {name: "action.execonlyonceeveryinterval", t: pInt},
	{name: "action.execonlywhenpreviousissuspended", t: pBinary}, {name: "action.repeatedmsgcontainsoriginalmsg", t: pBinary},
	{name: "action.resumeretrycount", t: pInt}, {name: "action.reportsuspension", t: pBinary},
	{name: "action.reportsuspensioncontinuation", t: pBinary}, {name: "action.resumeintervalmax", t: pPositive},
	{name: "action.resumeinterval", t: pInt}, {name: "action.externalstate.file", t: pString},
	{name: "action.copymsg", t: pBinary},
	{name: "queue.filename", t: pWord}, {name: "queue.spooldirectory", t: pWord}, {name: "queue.size", t: pSize},
	{name: "queue.dequeuebatchsize", t: pInt}, {name: "queue.mindequeuebatchsize", t: pInt},
	{name: "queue.mindequeuebatchsize.timeout", t: pInt}, {name: "queue.maxdiskspace", t: pSize},
	{name: "queue.highwatermark", t: pInt}, {name: "queue.lowwatermark", t: pInt},
	{name: "queue.fulldelaymark", t: pInt}, {name: "queue.lightdelaymark", t: pInt},
	{name: "queue.discardmark", t: pInt}, {name: "queue.discardseverity", t: pFacility},
	{name: "queue.checkpointinterval", t: pInt}, {name: "queue.syncqueuefiles", t: pBinary},
	{name: "queue.type", t: pQueueType}, {name: "queue.workerthreads", t: pInt},
	{name: "queue.timeoutshutdown", t: pInt}, {name: "queue.timeoutactioncompletion", t: pInt},
	{name: "queue.timeoutenqueue", t: pInt}, {name: "queue.timeoutworkerthreadshutdown", t: pInt},
	{name: "queue.workerthreadminimummessages", t: pInt}, {name: "queue.maxfilesize", t: pSize},
	{name: "queue.saveonshutdown", t: pBinary}, {name: "queue.dequeueslowdown", t: pInt},
	{name: "queue.dequeuetimebegin", t: pInt}, {name: "queue.dequeuetimeend", t: pInt},
	{name: "queue.cry.provider", t: pWord}, {name: "queue.samplinginterval", t: pInt},
	{name: "queue.takeflowctlfrommsg", t: pBinary},
}

// modules are the modules whose objects errata reads, by the name an
// action's type, an input's type and a module's load write.
var modules = map[string]module{
	"omfile":   {mod: omfileMod, inst: omfileAct, checks: omfileChecks},
	"omfwd":    {mod: []pdesc{{name: "iobuffer.maxsize", t: pNonNeg}, {name: "template", t: pWord}}, inst: omfwdAct, checks: omfwdChecks},
	"ompipe":   {mod: []pdesc{{name: "template", t: pWord}}, inst: []pdesc{{name: "pipe", t: pString, required: true}, {name: "template", t: pWord}, {name: "tryresumereopen", t: pBinary}}},
	"omusrmsg": {inst: []pdesc{{name: "users", t: pString, required: true}, {name: "template", t: pWord}}},
	"imudp":    {input: true, mod: imudpMod, inst: imudpInp, modChecks: imudpChecks},
	"imtcp":    {input: true, mod: imtcpMod, inst: imtcpInp, checks: imtcpChecks, modChecks: imtcpChecks},
}

// builtins are the output modules rsyslogd loads before it reads the
// config (loadBuildInModules, rsconf.c).
var builtins = []string{"omfile", "ompipe", "omdiscard", "omfwd", "omusrmsg"}

var omfileMod = []pdesc{
	{name: "template", t: pWord}, {name: "compression.driver", t: pWord}, {name: "compression.zstd.workers", t: pPositive},
	{name: "dircreatemode", t: pFileMode}, {name: "filecreatemode", t: pFileMode}, {name: "dirowner", t: pUID},
	{name: "dirownernum", t: pInt}, {name: "dirgroup", t: pGID}, {name: "dirgroupnum", t: pInt},
	{name: "fileowner", t: pUID}, {name: "fileownernum", t: pInt}, {name: "filegroup", t: pGID},
	{name: "dynafile.donotsuspend", t: pBinary}, {name: "filegroupnum", t: pInt},
}

var omfileAct = []pdesc{
	{name: "dynafilecachesize", t: pInt}, {name: "ziplevel", t: pInt}, {name: "flushinterval", t: pInt},
	{name: "asyncwriting", t: pBinary}, {name: "veryrobustzip", t: pBinary}, {name: "flushontxend", t: pBinary},
	{name: "iobuffersize", t: pSize}, {name: "dirowner", t: pUID}, {name: "dirownernum", t: pInt},
	{name: "dirgroup", t: pGID}, {name: "dirgroupnum", t: pInt}, {name: "fileowner", t: pUID},
	{name: "fileownernum", t: pInt}, {name: "filegroup", t: pGID}, {name: "filegroupnum", t: pInt},
	{name: "dircreatemode", t: pFileMode}, {name: "filecreatemode", t: pFileMode},
	{name: "failonchownfailure", t: pBinary}, {name: "createdirs", t: pBinary}, {name: "sync", t: pBinary},
	{name: "file", t: pString}, {name: "dynafile", t: pString}, {name: "sig.provider", t: pWord},
	{name: "cry.provider", t: pWord}, {name: "closetimeout", t: pPositive}, {name: "rotation.sizelimit", t: pSize},
	{name: "rotation.sizelimitcommand", t: pString}, {name: "template", t: pWord},
}

// The parameters more than one table or check names, each spelled once.
const (
	compressionMode    = "compression.mode"
	authMode           = "streamdriver.authmode"
	permitExpiredCerts = "streamdriver.permitexpiredcerts"
	driverMode         = "streamdriver.mode"
	tlsVerifyDepth     = "streamdriver.tlsverifydepth"
	rateInterval       = "ratelimit.interval"
	rateBurst          = "ratelimit.burst"
)

var omfwdAct = []pdesc{
	{name: "target", t: pArray, required: true}, {name: "address", t: pWord}, {name: "device", t: pWord},
	{name: "port", t: pArray}, {name: "protocol", t: pWord}, {name: "networknamespace", t: pWord},
	{name: "tcp_framing", t: pWord}, {name: "tcp_framedelimiter", t: pInt}, {name: "ziplevel", t: pInt},
	{name: compressionMode, t: pWord}, {name: "compression.stream.flushontxend", t: pBinary},
	{name: "ipfreebind", t: pInt}, {name: "maxerrormessages", t: pInt, deprecated: true},
	{name: "rebindinterval", t: pInt}, {name: "keepalive", t: pBinary}, {name: "keepalive.probes", t: pNonNeg},
	{name: "keepalive.time", t: pNonNeg}, {name: "keepalive.interval", t: pNonNeg}, {name: "conerrskip", t: pNonNeg},
	{name: "gnutlsprioritystring", t: pString}, {name: "streamdriver", t: pWord}, {name: "streamdriver.name", t: pWord},
	{name: "streamdrivermode", t: pInt}, {name: driverMode, t: pInt}, {name: "streamdriverauthmode", t: pWord},
	{name: authMode, t: pWord}, {name: "streamdriverpermittedpeers", t: pWord},
	{name: permitExpiredCerts, t: pWord}, {name: "streamdriver.checkextendedkeypurpose", t: pBinary},
	{name: "streamdriver.prioritizesan", t: pBinary}, {name: tlsVerifyDepth, t: pPositive},
	{name: "streamdriver.cafile", t: pString}, {name: "streamdriver.crlfile", t: pString},
	{name: "streamdriver.keyfile", t: pString}, {name: "streamdriver.certfile", t: pString},
	{name: "resendlastmsgonreconnect", t: pBinary}, {name: "extendedconnectioncheck", t: pBinary},
	{name: "udp.sendtoall", t: pBinary}, {name: "udp.senddelay", t: pInt}, {name: "udp.sendbuf", t: pSize},
	{name: "template", t: pWord}, {name: "pool.resumeinterval", t: pPositive},
	{name: rateInterval, t: pInt}, {name: rateBurst, t: pInt},
}

var imudpMod = []pdesc{
	{name: "schedulingpolicy", t: pWord}, {name: "schedulingpriority", t: pInt}, {name: "batchsize", t: pInt},
	{name: "threads", t: pPositive}, {name: "timerequery", t: pInt}, {name: "preservecase", t: pBinary},
}

var imudpInp = []pdesc{
	{name: "port", t: pArray, required: true}, {name: "defaulttz", t: pString}, {name: "inputname", t: pWord},
	{name: "inputname.appendport", t: pBinary}, {name: "name", t: pWord}, {name: "name.appendport", t: pBinary},
	{name: "address", t: pString}, {name: "device", t: pString}, {name: rateInterval, t: pInt},
	{name: rateBurst, t: pInt}, {name: "rcvbufsize", t: pSize}, {name: "ipfreebind", t: pInt},
	{name: "ruleset", t: pString},
}

// imtcpTLS are the stream driver parameters imtcp's module() and input()
// both take.
var imtcpTLS = []pdesc{
	{name: driverMode, t: pNonNeg}, {name: authMode, t: pString},
	{name: permitExpiredCerts, t: pString}, {name: "streamdriver.name", t: pString},
	{name: "streamdriver.checkextendedkeypurpose", t: pBinary}, {name: "streamdriver.prioritizesan", t: pBinary},
	{name: tlsVerifyDepth, t: pPositive}, {name: "streamdriver.cafile", t: pString},
	{name: "streamdriver.crlfile", t: pString}, {name: "streamdriver.keyfile", t: pString},
	{name: "streamdriver.certfile", t: pString}, {name: "permittedpeer", t: pArray},
	{name: "keepalive", t: pBinary}, {name: "keepalive.probes", t: pNonNeg}, {name: "keepalive.time", t: pNonNeg},
	{name: "keepalive.interval", t: pNonNeg}, {name: "gnutlsprioritystring", t: pString},
	{name: "preservecase", t: pBinary},
}

var imtcpMod = append([]pdesc{
	{name: "flowcontrol", t: pBinary}, {name: "disablelfdelimiter", t: pBinary}, {name: "discardtruncatedmsg", t: pBinary},
	{name: "octetcountedframing", t: pBinary}, {name: "notifyonconnectionclose", t: pBinary},
	{name: "notifyonconnectionopen", t: pBinary}, {name: "addtlframedelimiter", t: pNonNeg},
	{name: "maxframesize", t: pInt}, {name: "maxsessions", t: pPositive}, {name: "maxlistners", t: pPositive},
	{name: "maxlisteners", t: pPositive}, {name: "workerthreads", t: pPositive},
	{name: "starvationprotection.maxreads", t: pNonNeg},
}, imtcpTLS...)

var imtcpInp = append([]pdesc{
	{name: "port", t: pString, required: true}, {name: "maxsessions", t: pPositive}, {name: "maxlisteners", t: pPositive},
	{name: "workerthreads", t: pPositive}, {name: "flowcontrol", t: pBinary}, {name: "disablelfdelimiter", t: pBinary},
	{name: "discardtruncatedmsg", t: pBinary}, {name: "notifyonconnectionclose", t: pBinary},
	{name: "notifyonconnectionopen", t: pBinary}, {name: "addtlframedelimiter", t: pNonNeg},
	{name: "maxframesize", t: pInt}, {name: "listenportfilename", t: pString}, {name: "address", t: pString},
	{name: "name", t: pString}, {name: "defaulttz", t: pString}, {name: "ruleset", t: pString},
	{name: "starvationprotection.maxreads", t: pNonNeg}, {name: "supportoctetcountedframing", t: pBinary},
	{name: rateInterval, t: pInt}, {name: "framingfix.cisco.asa", t: pBinary},
	{name: rateBurst, t: pInt}, {name: "socketbacklog", t: pNonNeg},
}, imtcpTLS...)

// nv is one parameter as an object writes it: its name as written, its
// value or the values of an array, whether a backtick computes it, and
// where it is written.
type nv struct {
	name     string
	vals     []string
	array    bool
	computed bool
	line     int
	// file is the file that wrote a value a $ directive carries into an
	// action, "" for the action's own file.
	file string
}

// params are an object's parameters once read against the tables of its
// kind: the value of each by the name the table writes in lower case.
type params struct {
	by map[string]*nv
	// names are the parameters in the order the table writes them.
	names []string
}

// get is the parameter n, nil when the object does not set it.
func (p *params) get(n string) *nv { return p.by[n] }

// text is the value of the parameter n, and whether it is set.
func (p *params) text(n string) (string, bool) {
	v := p.by[n]
	if v == nil {
		return "", false
	}
	return v.vals[0], true
}

// readParams reads the parameters list against the tables, as
// nvlstGetParams and nvlstChkUnused do: a parameter no table names, one
// written twice in any case, a missing required one and a value its type
// refuses are each an error rsyslogd logs, and errata refuses. A value
// from a backtick is read for its parameter whatever its type, since
// errata cannot know it.
func readParams(list []*nv, tables ...[]pdesc) (*params, error) {
	p := &params{by: map[string]*nv{}}
	seen := map[string]bool{}
	for _, v := range list {
		low := strings.ToLower(v.name)
		if seen[low] {
			return nil, fmt.Errorf("line %d: %s is set twice, and rsyslogd reads one and reports the other", v.line, quoteName(v.name))
		}
		seen[low] = true
	}
	for _, t := range tables {
		for _, d := range t {
			if err := p.take(list, d); err != nil {
				return nil, err
			}
		}
	}
	for _, v := range list {
		if p.by[strings.ToLower(v.name)] == nil {
			return nil, fmt.Errorf("line %d: rsyslogd knows no parameter %s here", v.line, quoteName(v.name))
		}
	}
	return p, nil
}

// take reads the parameter d from list into p.
func (p *params) take(list []*nv, d pdesc) error {
	var v *nv
	for _, c := range list {
		if strings.EqualFold(c.name, d.name) {
			v = c
		}
	}
	if v == nil && d.required {
		return fmt.Errorf("rsyslogd requires the parameter %s", quoteName(d.name))
	}
	if v == nil {
		return nil
	}
	if err := d.check(v); err != nil {
		return err
	}
	name := strings.ToLower(d.name)
	p.by[name] = v
	p.names = append(p.names, name)
	return nil
}

// check refuses v as the value of d: a deprecated parameter, an array
// where d takes a string, an empty element of an array, and a value its
// type refuses.
func (d pdesc) check(v *nv) error {
	switch {
	case d.deprecated:
		return fmt.Errorf("line %d: rsyslogd reports %s as deprecated, as an error", v.line, quoteName(d.name))
	case v.array && d.t != pArray:
		return fmt.Errorf("line %d: %s takes a string, and rsyslogd refuses an array", v.line, quoteName(d.name))
	case v.array && slices.Contains(v.vals, ""):
		return fmt.Errorf("line %d: %s holds an empty element, which no host can be or listen on", v.line, quoteName(d.name))
	case v.computed:
		return nil
	}
	if err := checkType(v.vals[0], d.t); err != nil {
		return fmt.Errorf("line %d: %s: %w", v.line, quoteName(d.name), err)
	}
	return nil
}

// quoteName is a parameter's name quoted for a message.
func quoteName(n string) string { return strconv.Quote(n) }

// typeChecks are the checks of rsyslogd's reader of each type; a type
// with none takes any string.
var typeChecks = map[ptype]func(string) error{
	pWord: checkWordValue, pInt: intCheck(pInt), pNonNeg: intCheck(pNonNeg), pPositive: intCheck(pPositive),
	pSize: checkSize, pBinary: checkBinary, pQueueType: checkQueueType, pFileMode: checkMode,
}

// checkType refuses a value rsyslogd's reader of type t refuses.
func checkType(s string, t ptype) error {
	if c := typeChecks[t]; c != nil {
		return c(s)
	}
	return nil
}

// checkWordValue refuses a word holding white space.
func checkWordValue(s string) error {
	if strings.IndexFunc(s, spaceRune) >= 0 {
		return fmt.Errorf("%q holds white space, which rsyslogd refuses in it", s)
	}
	return nil
}

// checkBinary refuses a binary other than on and off.
func checkBinary(s string) error {
	if s != "on" && s != "off" {
		return fmt.Errorf("%q is neither on nor off, as rsyslogd requires, in lower case", s)
	}
	return nil
}

// queueTypes are the queue types rsyslogd knows, in lower case.
var queueTypes = map[string]bool{"fixedarray": true, "linkedlist": true, "disk": true, "direct": true}

// checkQueueType refuses a queue type rsyslogd does not know.
func checkQueueType(s string) error {
	if !queueTypes[strings.ToLower(s)] {
		return fmt.Errorf("%q is no queue type rsyslogd knows", s)
	}
	return nil
}

// intCheck is checkInt for the type t.
func intCheck(t ptype) func(string) error {
	return func(s string) error { return checkInt(s, t) }
}

// checkInt refuses a value es_str2num does not read whole as a number, and
// one below the bound of a non-negative or a positive parameter.
func checkInt(s string, t ptype) error {
	n, ok := str2num(s)
	switch {
	case !ok:
		return fmt.Errorf("%q is no number rsyslogd reads", s)
	case t == pNonNeg && n < 0:
		return fmt.Errorf("%q is below zero", s)
	case t == pPositive && n < 1:
		return fmt.Errorf("%q is below one", s)
	}
	return nil
}

// str2num reads s as es_str2num (libestr) does in the forms errata takes:
// after an optional -, decimal digits or a 0 and octal digits, within 64
// bits. All three rsyslogd versions measured refuse 0x and hex digits.
// libestr also reads a lone -, and wraps a number past 64 bits; errata
// refuses those.
func str2num(s string) (int64, bool) {
	if !numberForm.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 0, 64)
	return n, err == nil
}

// numberForm is the form str2num takes.
var numberForm = regexp.MustCompile(`^-?(0|[1-9][0-9]*|0[0-7]+)$`)

// checkSize refuses a value doGetSize does not read: digits, then at most
// one of the suffixes k, m, g, t, p, e (binary) and K, M, G, T, P, E
// (decimal).
func checkSize(s string) error {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i < len(s) && strings.IndexByte("kmgtpeKMGTPE", s[i]) >= 0 {
		i++
	}
	if i != len(s) {
		return fmt.Errorf("%q is no size rsyslogd reads", s)
	}
	return nil
}

// checkMode refuses a value doGetFileCreateMode does not read: a 0 and
// three or four octal digits, of which it reads four or five.
func checkMode(s string) error {
	ok := len(s) >= 4 && s[0] == '0' && isOctal(s[1]) && isOctal(s[2]) && isOctal(s[3])
	if len(s) == 5 {
		ok = ok && isOctal(s[4])
	}
	if !ok || len(s) > 5 {
		return fmt.Errorf("%q is no file mode rsyslogd reads, a 0 and three or four octal digits", s)
	}
	return nil
}

// omfwdChecks are the checks omfwd's newActInst makes of the values.
func omfwdChecks(p *params) error {
	checks := []struct {
		name  string
		words []string
	}{
		{"protocol", []string{"udp", "tcp"}},
		{"tcp_framing", []string{"traditional", "octet-counted"}},
		{compressionMode, []string{"stream:always", "none", "single"}},
		{permitExpiredCerts, []string{"off", "on", "warn"}},
	}
	for _, c := range checks {
		if err := oneOf(p, c.name, c.words); err != nil {
			return err
		}
	}
	// newActInst compares streamdrivermode and streamdriverauthmode twice
	// each, so these two aliases reach its "non-handled parameter" error.
	if err := refused(p, []string{driverMode, authMode}, "omfwd 8.2504 reads it as a parameter it does not handle, and logs an error"); err != nil {
		return err
	}
	if err := bound(p, tlsVerifyDepth, 2, 1<<31-1); err != nil {
		return err
	}
	if err := bound(p, "ziplevel", 0, 10); err != nil {
		return err
	}
	if err := bound(p, "tcp_framedelimiter", -1<<63, 255); err != nil {
		return err
	}
	if err := omfwdWords(p); err != nil {
		return err
	}
	return omfwdTransport(p)
}

// omfwdWords refuses what rsyslogd 8.2312 (Ubuntu 24.04), which takes
// omfwd's target and port as words, refuses: an array, white space, and a
// cat in backticks, whose file ends in a newline. 8.2504 takes an array
// of targets and of ports.
func omfwdWords(p *params) error {
	for _, n := range []string{"target", "port"} {
		v := p.get(n)
		switch {
		case v == nil:
		case v.array:
			return fmt.Errorf("line %d: %s is an array, which rsyslogd 8.2312 (Ubuntu 24.04) refuses; 8.2504 reads it", v.line, quoteName(n))
		case v.computed && strings.HasPrefix(v.vals[0], "cat "):
			return fmt.Errorf("line %d: %s is a cat in backticks, which rsyslogd 8.2312 (Ubuntu 24.04) refuses for the newline that ends the file", v.line, quoteName(n))
		case !v.computed && strings.IndexFunc(v.vals[0], spaceRune) >= 0:
			return fmt.Errorf("line %d: %s holds white space, which rsyslogd 8.2312 (Ubuntu 24.04) refuses", v.line, quoteName(n))
		}
	}
	return nil
}

// omfwdTransport refuses udp.sendtoall and address beside protocol tcp,
// which omfwd ignores and reports as an error.
func omfwdTransport(p *params) error {
	proto, _ := p.text("protocol")
	if !strings.EqualFold(proto, "tcp") {
		return nil
	}
	return refused(p, []string{"udp.sendtoall", "address"}, "omfwd ignores it with protocol tcp, and logs an error")
}

// refused refuses the first of names that p holds, saying why.
func refused(p *params, names []string, why string) error {
	for _, n := range names {
		if v := p.get(n); v != nil {
			return fmt.Errorf("line %d: %s: %s", v.line, quoteName(n), why)
		}
	}
	return nil
}

// foldedParams are the parameters whose value rsyslogd compares in any
// case: omfwd's protocol, tcp_framing and compression.mode, the stream
// driver's auth mode and permitexpiredcerts, which the drivers compare so,
// omfile's compression.driver, imudp's schedulingpolicy and every queue's
// type.
var foldedParams = map[string]bool{
	"protocol": true, "tcp_framing": true, compressionMode: true, permitExpiredCerts: true,
	"streamdriverauthmode": true, authMode: true, "compression.driver": true,
	"schedulingpolicy": true, "queue.type": true,
}

// fold writes the value of each of foldedParams that p holds in lower
// case, as rsyslogd reads it, unless a backtick computes it.
func (p *params) fold() {
	for n, v := range p.by {
		if foldedParams[n] && !v.computed {
			v.vals[0] = strings.ToLower(v.vals[0])
		}
	}
}

// oneOf refuses a value of the parameter n that is none of words, in any
// case, as the module compares it.
func oneOf(p *params, n string, words []string) error {
	v := p.get(n)
	if v == nil || v.computed {
		return nil
	}
	for _, w := range words {
		if strings.EqualFold(v.vals[0], w) {
			return nil
		}
	}
	return fmt.Errorf("line %d: %s is %q, and the module takes only %s", v.line, quoteName(n), v.vals[0], strings.Join(words, ", "))
}

// bound refuses a number of the parameter n outside lo and hi.
func bound(p *params, n string, lo, hi int64) error {
	v := p.get(n)
	if v == nil || v.computed {
		return nil
	}
	if x, _ := str2num(v.vals[0]); x < lo || x > hi {
		return fmt.Errorf("line %d: %s is %s, outside what the module takes, %d to %d", v.line, quoteName(n), v.vals[0], lo, hi)
	}
	return nil
}

// omfileChecks are omfile's newActInst's checks: one of file and dynafile,
// not both, holding more than white space, and no signature or encryption
// provider, which loads a module errata does not read.
func omfileChecks(p *params) error {
	f, d := p.get("file"), p.get("dynafile")
	v := cmp.Or(f, d)
	switch {
	case f != nil && d != nil:
		return fmt.Errorf("line %d: omfile reports file and dynafile together as an error, and writes to the dynafile", d.line)
	case v == nil:
		return errors.New("omfile requires file or dynafile")
	case !v.computed && strings.TrimFunc(v.vals[0], spaceRune) == "":
		return fmt.Errorf("line %d: omfile refuses a file or dynafile of white space or nothing", v.line)
	}
	return refused(p, []string{"sig.provider", "cry.provider"}, "loads a module errata does not read")
}

// imudpChecks are imudp's checks: at most 32 worker threads.
func imudpChecks(p *params) error { return bound(p, "threads", 1, 32) }

// imtcpChecks are imtcp's checks: a frame of at most 200000000 bytes and a
// TLS verify depth of 2 or more.
func imtcpChecks(p *params) error {
	if err := bound(p, "maxframesize", -1<<63, 200000000); err != nil {
		return err
	}
	return bound(p, tlsVerifyDepth, 2, 1<<31-1)
}
