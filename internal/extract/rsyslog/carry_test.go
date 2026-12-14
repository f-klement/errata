package rsyslog

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// record is the spec of a record of each action of module in
// etc/rsyslog.conf.
func record(module string) Spec {
	return Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Action: module, As: "record"}
}

// An action that runs only when the one before it is suspended, once in
// every n times or at most once every n seconds carries that in its
// condition, whether a $ directive before a legacy action or action()'s
// own parameter sets it. The failover chain of rsyslog's docs runs the
// second forward and the file only while the first is suspended; the
// count of every n times holds for the next legacy action, past any
// action() before it, the others to the end, and none reaches an action(). Planted break: the
// run settings left out of the condition.
func TestRunSettingsAreConditions(t *testing.T) {
	failover := "*.* @@primary.example.com:6514\n$ActionExecOnlyWhenPreviousIsSuspended on\n" +
		"& @@secondary.example.com:6514\n& /var/log/localbuffer\n$ActionExecOnlyWhenPreviousIsSuspended off\n*.* /var/log/after\n"
	nth := "$ActionExecOnlyEveryNthTime 5\naction(type=\"omfile\" file=\"/var/log/a\")\n*.* /var/log/b\n*.* /var/log/c\n"
	rates := "$ActionExecOnlyEveryNthTime 10\n$ActionExecOnlyEveryNthTimeTimeout 60\n$ActionExecOnlyOnceEveryInterval 30\n" +
		"*.* /var/log/a\n*.* /var/log/b\naction(type=\"omfile\" file=\"/var/log/c\")\n*.* /var/log/d\n" +
		"action(type=\"omfile\" file=\"/var/log/e\" action.execOnlyEveryNthTime=\"3\" action.execOnlyOnceEveryInterval=\"5\")\n" +
		"action(type=\"omfwd\" target=\"f\" action.execOnlyWhenPreviousIsSuspended=\"on\" action.execOnlyEveryNthTime=\"1\")\n"
	runReads(t, []readCase{
		{"failover targets", conf(failover), param("omfwd", "target"),
			"etc/rsyslog.conf:1 primary.example.com [*.*] | etc/rsyslog.conf:3 secondary.example.com [*.*; when the previous action is suspended]"},
		{"failover files", conf(failover), param("omfile", "file"),
			"etc/rsyslog.conf:4 /var/log/localbuffer [*.*; when the previous action is suspended] | etc/rsyslog.conf:6 /var/log/after [*.*]"},
		{"rates", conf(rates), param("omfile", "file"),
			"etc/rsyslog.conf:4 /var/log/a [*.*; once in every 10 times, the count started anew after 60 seconds; at most once every 30 seconds] | " +
				"etc/rsyslog.conf:5 /var/log/b [*.*; at most once every 30 seconds] | etc/rsyslog.conf:6 /var/log/c | " +
				"etc/rsyslog.conf:7 /var/log/d [*.*; at most once every 30 seconds] | etc/rsyslog.conf:8 /var/log/e [once in every 3 times; at most once every 5 seconds]"},
		{"count past an action()", conf(nth), param("omfile", "file"),
			"etc/rsyslog.conf:2 /var/log/a | etc/rsyslog.conf:3 /var/log/b [*.*; once in every 5 times] | etc/rsyslog.conf:4 /var/log/c [*.*]"},
		{"action()", conf(rates), param("omfwd", "target"), "etc/rsyslog.conf:9 f [when the previous action is suspended]"},
		{"record", conf(failover), record("omfwd"),
			`etc/rsyslog.conf:1 {"condition": "*.*", "params": {"protocol": "tcp", "target": ["primary.example.com"], "port": ["6514"]}} [*.*] | ` +
				`etc/rsyslog.conf:3 {"condition": "*.*; when the previous action is suspended", "params": {"protocol": "tcp", "target": ["secondary.example.com"], "port": ["6514"], "action.execonlywhenpreviousissuspended": "on"}} [*.*; when the previous action is suspended]`},
	})
	runRefused(t, []refusedCase{
		{"from a backtick", conf("action(type=\"omfile\" file=\"/a\" action.execOnlyWhenPreviousIsSuspended=`echo on`)\n"), param("omfile", "file"), "the host decides when the action runs"},
		{"count from a backtick", conf("action(type=\"omfile\" file=\"/a\" action.execOnlyEveryNthTime=`echo 2`)\n"), param("omfile", "file"), "the host decides when the action runs"},
		{"timeout from a backtick", conf("action(type=\"omfile\" file=\"/a\" action.execOnlyEveryNthTime=\"2\" action.execOnlyEveryNthTimeTimeout=`echo 2`)\n"), param("omfile", "file"), "the host decides when the action runs"},
		{"interval from a backtick", conf("action(type=\"omfile\" file=\"/a\" action.execOnlyOnceEveryInterval=`echo 2`)\n"), param("omfile", "file"), "the host decides when the action runs"},
	})
}

// A word omfwd, a stream driver, omfile, imudp or a queue compares in any
// case is returned in lower case, as rsyslogd reads it, and a value none
// of the words names is still refused. Planted break: oneOf comparing in
// the value's case.
func TestWordsReadInLowerCase(t *testing.T) {
	body := "action(type=\"omfwd\" target=\"h\" protocol=\"UDP\" tcp_framing=\"Octet-Counted\" queue.type=\"LinkedList\" streamDriverAuthMode=\"X509/Name\")\n" +
		"module(load=\"imudp\" schedulingPolicy=\"FIFO\")\n"
	runReads(t, []readCase{
		{"protocol", conf(body), param("omfwd", "protocol"), "etc/rsyslog.conf:1 udp"},
		{"record", conf(body), record("omfwd"),
			`etc/rsyslog.conf:1 {"condition": "", "params": {"target": ["h"], "protocol": "udp", "tcp_framing": "octet-counted", "streamdriverauthmode": "x509/name", "queue.type": "linkedlist", "port": ["514"]}}`},
		{"module", conf(body), Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Module: "imudp", Param: "schedulingpolicy"}, "etc/rsyslog.conf:2 fifo"},
		{"from a backtick", conf("action(type=\"omfwd\" target=\"h\" protocol=`echo TCP`)\n"), param("omfwd", "protocol"), "etc/rsyslog.conf:1 echo TCP !lit"},
	})
	runRefused(t, []refusedCase{
		{"no word", conf("action(type=\"omfwd\" target=\"h\" protocol=\"UDPX\")\n"), param("omfwd", "protocol"), `"protocol" is "UDPX"`},
	})
}

// The $ directives that set a parameter of the legacy actions after them
// carry it into each, at the directive's line, as action() would write
// it: omfile's modes and owners, sync but for a file written with -,
// omfwd's stream driver, its mode for tcp alone and the permitted peers
// for the next tcp forward alone, the queue's settings and the resume
// retry count for the next action, which a discard does not take. No
// action() takes them. The default stream driver, which omfwd reads when
// it connects, reaches every tcp forward
// that names none, whether $DefaultNetstreamDriver or global() names it
// last. Planted break: a legacy action taking no carried value.
func TestDirectivesCarryIntoLegacyActions(t *testing.T) {
	files := "$FileCreateMode 0640\n$FileOwner syslog\n$FileOwnerNum 104\n$ActionFileEnableSync on\n$FileGroupNum 4\n$FileGroup adm\n" +
		"*.* /var/log/a\n*.* -/var/log/b\naction(type=\"omfile\" file=\"/var/log/c\")\n*.* /var/log/d\n"
	fwds := "$ActionSendStreamDriver gtls\n$ActionSendStreamDriverMode 1\n$ActionSendStreamDriverAuthMode X509/Name\n" +
		"$ActionSendStreamDriverPermittedPeer a.example\n$ActionSendStreamDriverPermittedPeer b.example\n" +
		"*.* @@c1:6514\n*.* @c2\n*.* @@c3\n"
	queues := "$ActionQueueType LinkedList\n$ActionQueueSize 1,000k\n$ActionName first\nmail.* ~\n*.* /var/log/a\n*.* /var/log/b\n" +
		"$ActionQueueType Disk\naction(type=\"omfwd\" target=\"x\")\n*.* /var/log/c\n"
	drivers := "$DefaultNetstreamDriver gtls\n*.* @@c1\n*.* @c2\naction(type=\"omfwd\" target=\"c3\" protocol=\"tcp\")\n" +
		"action(type=\"omfwd\" target=\"c4\" protocol=\"tcp\" streamdriver=\"ptcp\")\naction(type=\"omfwd\" target=\"c5\" protocol=`echo tcp`)\n"
	runReads(t, []readCase{
		{"file records", conf(files), record("omfile"),
			`etc/rsyslog.conf:7 {"condition": "*.*", "params": {"file": "/var/log/a", "fileownernum": "104", "filegroup": "adm", "filecreatemode": "0640", "sync": "on"}} [*.*] | ` +
				`etc/rsyslog.conf:8 {"condition": "*.*", "params": {"file": "/var/log/b", "fileownernum": "104", "filegroup": "adm", "filecreatemode": "0640"}} [*.*] | ` +
				`etc/rsyslog.conf:9 {"condition": "", "params": {"file": "/var/log/c"}} | ` +
				`etc/rsyslog.conf:10 {"condition": "*.*", "params": {"file": "/var/log/d", "fileownernum": "104", "filegroup": "adm", "filecreatemode": "0640", "sync": "on"}} [*.*]`},
		{"file modes at their line", conf(files), param("omfile", "filecreatemode"), "etc/rsyslog.conf:1 0640 [*.*] | etc/rsyslog.conf:1 0640 [*.*] | etc/rsyslog.conf:1 0640 [*.*]"},
		{"forward records", conf(fwds), record("omfwd"),
			`etc/rsyslog.conf:6 {"condition": "*.*", "params": {"protocol": "tcp", "target": ["c1"], "port": ["6514"], "streamdriver": "gtls", "streamdrivermode": "1", "streamdriverauthmode": "x509/name", "streamdriverpermittedpeers": "a.example,b.example"}} [*.*] | ` +
				`etc/rsyslog.conf:7 {"condition": "*.*", "params": {"protocol": "udp", "target": ["c2"], "port": ["514"], "streamdriver": "gtls", "streamdriverauthmode": "x509/name"}} [*.*] | ` +
				`etc/rsyslog.conf:8 {"condition": "*.*", "params": {"protocol": "tcp", "target": ["c3"], "port": ["514"], "streamdriver": "gtls", "streamdrivermode": "1", "streamdriverauthmode": "x509/name"}} [*.*]`},
		{"queues", conf(queues), record("omfile"),
			`etc/rsyslog.conf:5 {"condition": "*.*; unless mail.*", "params": {"file": "/var/log/a", "queue.size": "1024000", "queue.type": "linkedlist"}} [*.*; unless mail.*] | ` +
				`etc/rsyslog.conf:6 {"condition": "*.*; unless mail.*", "params": {"file": "/var/log/b"}} [*.*; unless mail.*] | ` +
				`etc/rsyslog.conf:9 {"condition": "*.*; unless mail.*", "params": {"file": "/var/log/c"}} [*.*; unless mail.*]`},
		{"retries for the next action", conf("$ActionResumeRetryCount 5\n*.* /var/log/a\n*.* /var/log/b\n"), param("omfile", "action.resumeretrycount"),
			"etc/rsyslog.conf:1 5 [*.*]"},
		{"drivers", conf(drivers), param("omfwd", "streamdriver"),
			"etc/rsyslog.conf:1 gtls [*.*] | etc/rsyslog.conf:1 gtls | etc/rsyslog.conf:5 ptcp | etc/rsyslog.conf:1 gtls !lit"},
		{"global driver last", conf(drivers + "global(defaultNetstreamDriver=\"ossl\")\n"), param("omfwd", "streamdriver"),
			"etc/rsyslog.conf:7 ossl [*.*] | etc/rsyslog.conf:7 ossl | etc/rsyslog.conf:5 ptcp | etc/rsyslog.conf:7 ossl !lit"},
	})
}

// A $ directive's argument is read as its handler reads it, and one the
// handler or the directive's setter refuses, or text after it other than
// a comment, is refused. Planted break: a binary taking any word.
func TestDirectiveArgumentsRefused(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"queue type", withAction("$ActionQueueType Bogus\n"), file, "no queue type"},
		{"number", withAction("$ActionResumeRetryCount abc\n"), file, "takes a number"},
		{"lone minus", withAction("$ActionResumeRetryCount -\n"), file, "takes a number"},
		{"mode", withAction("$FileCreateMode 999\n"), file, "takes a 0 and three octal digits"},
		{"short mode", withAction("$FileCreateMode 064\n"), file, "takes a 0 and three octal digits"},
		{"binary", withAction("$RepeatedMsgReduction maybe\n"), file, "takes on or off"},
		{"binary in upper case", withAction("$RepeatedMsgReduction On\n"), file, "takes on or off"},
		{"no owner", withAction("$FileOwner\n"), file, "takes a user or group name"},
		{"owner after two spaces", withAction("$FileOwner  syslog\n"), file, "takes a user or group name"},
		{"text after", withAction("$ActionQueueSize 10 junk\n"), file, `holds "junk" after its value`},
		{"past 2^31", withAction("$ActionQueueSize 2147483649\n"), file, "at most 2147483648"},
		{"past 64 bits", withAction("$ActionQueueSize 99999999999999999999\n"), file, "past what rsyslogd reads whole"},
		{"size past 64 bits", withAction("$ActionQueueMaxDiskSpace 9000000e\n"), file, "past what rsyslogd reads whole"},
		{"cache of none", withAction("$DynaFileCacheSize 0\n"), file, "below one"},
		{"reset", withAction("$ResetConfigVariables\n"), file, "drops every template defined before it"},
		{"negative queue", withAction("$ActionQueueSize -2\n"), file, "line 2: the action's queue.discardmark, 980, is above its queue.size, -2"},
		{"queue past 2^31 - 1", withAction("$ActionQueueSize 2147483648\n"), file, "queue.size, -2147483648"},
		{"mark above size", conf("action(type=\"omfile\" file=\"/a\" queue.size=\"10\"\n  queue.discardMark=\"11\")\n"), file, "line 2: the action's queue.discardmark, 11, is above its queue.size, 10"},
		{"small queue", conf("action(type=\"omfile\" file=\"/a\" queue.size=\"979\")\n"), file, "980, is above its queue.size, 979"},
		{"mark past 2^31 - 1", conf("action(type=\"omfile\" file=\"/a\" queue.size=\"2147483646\" queue.discardmark=\"-2147483649\")\n"), file, "2147483647, is above its queue.size, 2147483646"},
		{"empty name", withAction("$ActionName\n"), file, "names nothing"},
		{"no character", withAction("$ControlCharacterEscapePrefix\n"), file, "takes a character"},
	})
	runReads(t, []readCase{
		{"read", withAction("$RepeatedMsgReduction on # comment\n$ActionQueueSize 1.000k#c\n$FileCreateMode 0640 \n$ControlCharacterEscapePrefix #\n$ActionQueueMaxDiskSpace 1g\n"), file,
			"etc/rsyslog.conf:6 /var/log/all [*.*]"},
		{"sizes", conf("$ActionQueueMaxDiskSpace 1G\n$ActionQueueSize 2k\n*.* /a\n$ActionQueueSize 980\n*.* /b\naction(type=\"omfile\" file=\"/d\" queue.size=\"2g\")\naction(type=\"omfile\" file=\"/c\" queue.size=\"10\" queue.discardmark=\"10\")\n"), record("omfile"),
			`etc/rsyslog.conf:3 {"condition": "*.*", "params": {"file": "/a", "queue.size": "2048", "queue.maxdiskspace": "1000000000"}} [*.*] | ` +
				`etc/rsyslog.conf:5 {"condition": "*.*", "params": {"file": "/b", "queue.size": "980"}} [*.*] | ` +
				`etc/rsyslog.conf:6 {"condition": "", "params": {"file": "/d", "queue.size": "2g"}} | ` +
				`etc/rsyslog.conf:7 {"condition": "", "params": {"file": "/c", "queue.size": "10", "queue.discardmark": "10"}}`},
	})
}

// omfwd's target and port that rsyslogd 8.2312 (Ubuntu 24.04) refuses are
// refused: an array, white space, a cat in backticks. Planted break: an
// array of targets read.
func TestForwardWords8_2312Refuses(t *testing.T) {
	target := param("omfwd", "target")
	runRefused(t, []refusedCase{
		{"array of targets", conf("action(type=\"omfwd\" target=[\"a\", \"b\"])\n"), target, `"target" is an array`},
		{"array of ports", conf("action(type=\"omfwd\" target=\"a\" port=[\"1\"])\n"), target, `"port" is an array`},
		{"port with a space", conf("action(type=\"omfwd\" target=\"a\" port=\" 514\")\n"), target, `"port" holds white space`},
		{"target from cat", conf("action(type=\"omfwd\" target=`cat /etc/hostname`)\n"), target, "a cat in backticks"},
	})
}
