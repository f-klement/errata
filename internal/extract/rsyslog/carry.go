package rsyslog

import (
	"fmt"
	"math"
	"strings"
)

// reset is when rsyslogd drops the value a $ directive set for the legacy
// actions after it.
type reset uint8

const (
	// rNever: kept to the end of the config.
	rNever reset = iota
	// rLegacy: dropped once a legacy action takes it, as addAction
	// (action.c) resets it.
	rLegacy
	// rAction: dropped once any action other than a discard is built, as
	// actionConstructFinalize resets the queue's settings.
	rAction
)

// carry is a $ directive that sets a parameter of the legacy actions after
// it, which an action() sets for itself: the parameter, as action() writes
// it, the variable of rsyslogd's it sets, which another directive may set
// too, the module whose legacy actions take it, "" for every module's,
// for omfwd the protocol whose forwards take it, "" for both, and when it
// is dropped.
type carry struct {
	directive string
	param     string
	slot      string
	module    string
	proto     string
	reset     reset
}

// carries are the directives that set a parameter errata returns, from
// the cs variables of action.c, tools/omfile.c and tools/omfwd.c that
// addAction and each module's parseSelectorAct copy into a legacy action.
// A legacy action takes the value set last before it. The directives that
// set an action's run conditions are among them; a condition reads them
// from the parameters, of a legacy action and an action() alike.
var carries = []carry{
	{"actionname", "name", "name", "", "", rLegacy},
	{"actionwriteallmarkmessages", "action.writeallmarkmessages", "markmsgs", "", "", rLegacy},
	{"actionexeconlyeverynthtime", "action.execonlyeverynthtime", "nth", "", "", rLegacy},
	{"actionexeconlyeverynthtimetimeout", "action.execonlyeverynthtimetimeout", "nthto", "", "", rLegacy},
	{"actionexeconlyonceeveryinterval", "action.execonlyonceeveryinterval", "once", "", "", rNever},
	{"actionexeconlywhenpreviousissuspended", "action.execonlywhenpreviousissuspended", "prevsusp", "", "", rNever},
	{"repeatedmsgcontainsoriginalmsg", "action.repeatedmsgcontainsoriginalmsg", "repmsg", "", "", rNever},
	{"actionresumeinterval", "action.resumeinterval", "resumeinterval", "", "", rNever},
	{"actionresumeretrycount", "action.resumeretrycount", "resumeretry", "", "", rAction},
	{"actionqueuefilename", "queue.filename", "qfilename", "", "", rAction},
	{"actionqueuesize", "queue.size", "qsize", "", "", rAction},
	{"actionqueuedequeuebatchsize", "queue.dequeuebatchsize", "qbatch", "", "", rAction},
	{"actionqueuemaxdiskspace", "queue.maxdiskspace", "qdisk", "", "", rAction},
	{"actionqueuehighwatermark", "queue.highwatermark", "qhigh", "", "", rAction},
	{"actionqueuelowwatermark", "queue.lowwatermark", "qlow", "", "", rAction},
	{"actionqueuediscardmark", "queue.discardmark", "qdiscard", "", "", rAction},
	{"actionqueuediscardseverity", "queue.discardseverity", "qseverity", "", "", rAction},
	{"actionqueuecheckpointinterval", "queue.checkpointinterval", "qcheckpoint", "", "", rAction},
	{"actionqueuesyncqueuefiles", "queue.syncqueuefiles", "qsync", "", "", rAction},
	{"actionqueuetype", "queue.type", "qtype", "", "", rAction},
	{"actionqueueworkerthreads", "queue.workerthreads", "qworkers", "", "", rAction},
	{"actionqueuetimeoutshutdown", "queue.timeoutshutdown", "qtoshutdown", "", "", rAction},
	{"actionqueuetimeoutactioncompletion", "queue.timeoutactioncompletion", "qtoaction", "", "", rAction},
	{"actionqueuetimeoutenqueue", "queue.timeoutenqueue", "qtoenqueue", "", "", rAction},
	{"actionqueueworkertimeoutthreadshutdown", "queue.timeoutworkerthreadshutdown", "qtoworker", "", "", rAction},
	{"actionqueueworkerthreadminimummessages", "queue.workerthreadminimummessages", "qminmsgs", "", "", rAction},
	{"actionqueuemaxfilesize", "queue.maxfilesize", "qfilesize", "", "", rAction},
	{"actionqueuesaveonshutdown", "queue.saveonshutdown", "qsave", "", "", rAction},
	{"actionqueuedequeueslowdown", "queue.dequeueslowdown", "qslowdown", "", "", rAction},
	{"actionqueuedequeuetimebegin", "queue.dequeuetimebegin", "qbegin", "", "", rAction},
	{"actionqueuedequeuetimeend", "queue.dequeuetimeend", "qend", "", "", rAction},

	{"dynafilecachesize", "dynafilecachesize", "dynacache", "omfile", "", rNever},
	{"omfileziplevel", "ziplevel", "ziplevel", "omfile", "", rNever},
	{"omfileflushinterval", "flushinterval", "flushinterval", "omfile", "", rNever},
	{"omfileasyncwriting", "asyncwriting", "async", "omfile", "", rNever},
	{"omfileflushontxend", "flushontxend", "flushtx", "omfile", "", rNever},
	{"omfileiobuffersize", "iobuffersize", "iobuf", "omfile", "", rNever},
	{"dirowner", "dirowner", "diruid", "omfile", "", rNever},
	{"dirownernum", "dirownernum", "diruid", "omfile", "", rNever},
	{"dirgroup", "dirgroup", "dirgid", "omfile", "", rNever},
	{"dirgroupnum", "dirgroupnum", "dirgid", "omfile", "", rNever},
	{"fileowner", "fileowner", "fileuid", "omfile", "", rNever},
	{"fileownernum", "fileownernum", "fileuid", "omfile", "", rNever},
	{"filegroup", "filegroup", "filegid", "omfile", "", rNever},
	{"filegroupnum", "filegroupnum", "filegid", "omfile", "", rNever},
	{"dircreatemode", "dircreatemode", "dirmode", "omfile", "", rNever},
	{"filecreatemode", "filecreatemode", "filemode", "omfile", "", rNever},
	{"createdirs", "createdirs", "createdirs", "omfile", "", rNever},
	{"failonchownfailure", "failonchownfailure", "failchown", "omfile", "", rNever},
	{"actionfileenablesync", "sync", "sync", "omfile", "", rNever},

	{"actionsendtcprebindinterval", "rebindinterval", "tcprebind", "omfwd", "tcp", rNever},
	{"actionsendudprebindinterval", "rebindinterval", "udprebind", "omfwd", "udp", rNever},
	{"actionsendtcpkeepalive", "keepalive", "keepalive", "omfwd", "", rNever},
	{"actionsendtcpkeepalive_probes", "keepalive.probes", "kaprobes", "omfwd", "", rNever},
	{"actionsendtcpkeepalive_intvl", "keepalive.interval", "kaintvl", "omfwd", "", rNever},
	{"actionsendtcpkeepalive_time", "keepalive.time", "katime", "omfwd", "", rNever},
	{"actionsendstreamdriver", "streamdriver", "driver", "omfwd", "", rNever},
	{"actionsendstreamdrivermode", "streamdrivermode", "drivermode", "omfwd", "tcp", rNever},
	{"actionsendstreamdriverauthmode", "streamdriverauthmode", "authmode", "omfwd", "", rNever},
	{"actionsendresendlastmsgonreconnect", "resendlastmsgonreconnect", "resend", "omfwd", "tcp", rNever},
}

// carryOf is the carry of the directive name, and whether it has one.
func carryOf(name string) (carry, bool) {
	for _, c := range carries {
		if c.directive == name {
			return c, true
		}
	}
	return carry{}, false
}

// legacyState is what the $ directives read so far set for the legacy
// actions after them: the value of each carry's variable, and the permitted
// peers $ActionSendStreamDriverPermittedPeer adds up for the next tcp
// forward.
type legacyState struct {
	slots map[string]*nv
	peers *nv
}

// set keeps v, the value the directive c sets, for the legacy actions
// after it.
func (s *legacyState) set(c carry, v *nv) {
	if s.slots == nil {
		s.slots = map[string]*nv{}
	}
	s.slots[c.slot] = v
}

// addPeer adds the permitted peer v.
func (s *legacyState) addPeer(v *nv) {
	if s.peers == nil {
		s.peers = &nv{name: "streamdriverpermittedpeers", vals: []string{v.vals[0]}, line: v.line, file: v.file}
		return
	}
	s.peers.vals[0] += "," + v.vals[0]
}

// into adds to the legacy action a the parameters the directives before it
// set for it, those its line does not write, and drops what rsyslogd drops
// once the action takes it.
func (s *legacyState) into(a *action) {
	proto := ""
	if v := a.param("protocol"); v != nil {
		proto = v.vals[0]
	}
	taken := map[string]bool{}
	for _, c := range carries {
		v := s.slots[c.slot]
		if v == nil || taken[c.slot] || !c.takes(a, proto) {
			continue
		}
		taken[c.slot] = true
		a.params = append(a.params, &nv{name: v.name, vals: v.vals, line: v.line, file: v.file})
	}
	if a.typ == "omfwd" && proto == "tcp" && s.peers != nil {
		a.params = append(a.params, s.peers)
		s.peers = nil
	}
	s.built(true, a.typ)
}

// takes reports whether the legacy action a, of the protocol proto, takes
// the value c sets: a of c's module and protocol, its line not writing
// it, and for sync a file not written with -.
func (c carry) takes(a *action, proto string) bool {
	switch {
	case c.module != "" && c.module != a.typ, c.proto != "" && c.proto != proto:
		return false
	case a.param(c.param) != nil:
		return false
	}
	return c.param != "sync" || !a.noSync
}

// built drops what rsyslogd drops once it builds an action of the module
// typ, legacy or an action(): what a legacy action takes, and the queue's
// settings, which a discard keeps, as rsyslogd builds it no queue.
func (s *legacyState) built(legacy bool, typ string) {
	for _, c := range carries {
		if legacy && c.reset == rLegacy || c.reset == rAction && typ != "omdiscard" {
			delete(s.slots, c.slot)
		}
	}
}

// param is a's parameter n, nil when a does not set it.
func (a *action) param(n string) *nv {
	for _, v := range a.params {
		if strings.EqualFold(v.name, n) {
			return v
		}
	}
	return nil
}

// gate is the condition the run settings of a, its parameters
// action.execonly..., put it under, as action.c's actionWriteToAction
// tests them: when the previous action is suspended, once in every n
// times, and at most once every n seconds. A setting from a backtick is
// refused: the host decides when the action runs.
func (a *action) gate() (string, error) {
	var conds []string
	for _, g := range []func() (string, error){a.suspendedGate, a.nthGate, a.intervalGate} {
		c, err := g()
		if err != nil {
			return "", err
		}
		if c != "" {
			conds = append(conds, c)
		}
	}
	return strings.Join(conds, "; "), nil
}

// suspendedGate is the condition of action.execonlywhenpreviousissuspended.
func (a *action) suspendedGate() (string, error) {
	v := a.param("action.execonlywhenpreviousissuspended")
	switch {
	case v == nil:
		return "", nil
	case v.computed:
		return "", computedGate(v)
	case v.vals[0] == "on":
		return "when the previous action is suspended", nil
	}
	return "", nil
}

// nthGate is the condition of action.execonlyeverynthtime and its timeout.
func (a *action) nthGate() (string, error) {
	nth, err := gateNumber(a.param("action.execonlyeverynthtime"))
	if err != nil || nth <= 1 {
		return "", err
	}
	c := fmt.Sprintf("once in every %d times", nth)
	to, err := gateNumber(a.param("action.execonlyeverynthtimetimeout"))
	if err != nil {
		return "", err
	}
	if to > 0 {
		c += fmt.Sprintf(", the count started anew after %d seconds", to)
	}
	return c, nil
}

// intervalGate is the condition of action.execonlyonceeveryinterval.
func (a *action) intervalGate() (string, error) {
	once, err := gateNumber(a.param("action.execonlyonceeveryinterval"))
	if err != nil || once <= 0 {
		return "", err
	}
	return fmt.Sprintf("at most once every %d seconds", once), nil
}

// gateNumber is the number of a run setting, 0 when it is not set.
func gateNumber(v *nv) (int64, error) {
	if v == nil {
		return 0, nil
	}
	if v.computed {
		return 0, computedGate(v)
	}
	n, _ := str2num(v.vals[0])
	return n, nil
}

// computedGate refuses a run setting from a backtick.
func computedGate(v *nv) error {
	return fmt.Errorf("line %d: %s comes from a backtick, so the host decides when the action runs", v.line, quoteName(strings.ToLower(v.name)))
}

// queueMarks refuses an action whose queue's discard mark is above its
// size, which qqueueCorrectParams (runtime/queue.c) reports as an error.
// An action that sets neither has a size of 1000 and a mark of 980 in
// rsyslogd 8.2312 (8.2504 has -1), so a size below 980 alone is refused.
// rsyslogd keeps both in a C int: a legacy action's size of 2^31 wraps
// below zero, an action()'s past 2^31 - 1 is cut to it. A value from a
// backtick is the host's.
func (a *action) queueMarks() error {
	size, ok := a.queueSize()
	if !ok {
		return nil
	}
	mark, line, ok := a.discardMark()
	if !ok || mark <= size {
		return nil
	}
	return fmt.Errorf("line %d: the action's queue.discardmark, %d, is above its queue.size, %d, which rsyslogd refuses; a mark not set is 980, as rsyslogd 8.2312 (Ubuntu 24.04) has it", line, mark, size)
}

// queueSize is a's queue.size as rsyslogd keeps it, 1000 when a sets
// none. It reports false for a size from a backtick.
func (a *action) queueSize() (int64, bool) {
	v := a.param("queue.size")
	if v == nil {
		return 1000, true
	}
	n, ok := sizeOf(v.vals[0])
	switch {
	case v.computed || !ok:
		return 0, false
	case !a.legacy:
		return min(n, math.MaxInt32), true
	}
	return int64(int32(n)), true //nolint:gosec // rsyslogd keeps the size in a C int, which wraps as this does
}

// discardMark is a's queue.discardmark as rsyslogd keeps it and its line,
// 980 at a's line when a sets none. It reports false for a mark from a
// backtick.
func (a *action) discardMark() (int64, int, bool) {
	v := a.param("queue.discardmark")
	if v == nil {
		return 980, a.line, true
	}
	n, ok := str2num(v.vals[0])
	if v.computed || !ok {
		return 0, 0, false
	}
	return int64(int32(n)), v.line, true //nolint:gosec // rsyslogd keeps the mark in a C int, which wraps as this does
}

// sizeOf reads a size as action() and $ directives write it: decimal
// digits, after a - for a directive's, and an optional size suffix. It
// reports false for any other text.
func sizeOf(s string) (int64, bool) {
	n, rest, err := size(s)
	return n, err == nil && rest == ""
}
