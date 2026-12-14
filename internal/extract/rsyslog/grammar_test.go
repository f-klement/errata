package rsyslog

import (
	"strings"
	"testing"
)

// withAction is a repository of etc/rsyslog.conf holding body and a file
// action, so that rsyslogd starts on it.
func withAction(body string) map[string]string { return conf(body + "*.* /var/log/all\n") }

// prifilt() reads, its selector checked as a legacy line's is. Planted
// break: prifilt left out of the functions errata reads.
func TestPrifiltRead(t *testing.T) {
	runReads(t, []readCase{
		{"files", conf("if prifilt(\"mail.*;auth.none\") then /var/log/pf\n"), param("omfile", "file"), `etc/rsyslog.conf:1 /var/log/pf [if prifilt("mail.*;auth.none")]`},
	})
}

// A stop in the other branch of an if adds nothing to an action in this
// branch; an action that a stop under none of the action's conditions
// stands before, at the top or in the action's own block, is never run and
// not returned. Planted break: a stop in the else of the action's if read
// as standing before it.
func TestStopsBeforeActions(t *testing.T) {
	body := "if $msg contains 'a' then stop else /var/log/else\n" +
		"if $msg contains 'b' then {\n  stop\n  /var/log/after-inner\n}\n/var/log/kept\nstop\n/var/log/never\n"
	runReads(t, []readCase{
		{"files", conf(body), param("omfile", "file"),
			`etc/rsyslog.conf:1 /var/log/else [else of if $msg contains 'a'] | ` +
				`etc/rsyslog.conf:6 /var/log/kept [unless if $msg contains 'a'; unless if $msg contains 'b']`},
	})
}

// A $RuleSet line names one ruleset. Planted break: a second name read.
func TestLegacyRulesetNamesOne(t *testing.T) {
	runRefused(t, []refusedCase{
		{"two names", withAction("$RuleSet a b\n"), param("omfile", "file"), "$RuleSet names one ruleset"},
	})
	runReads(t, []readCase{
		{"comment", conf("$RuleSet a # the first\n*.* /var/log/a\n"), param("omfile", "file"), `etc/rsyslog.conf:2 /var/log/a [ruleset "a"; *.*]`},
	})
}

// The statements of a script read as grammar.y reads them: exists(), an
// array, call_indirect and continue, and a call of a ruleset that may stop
// adds "after" the call to the actions after it, and one that cannot stop
// adds nothing. Planted break: a stop inside an if of a called ruleset not
// seen.
func TestScriptStatementsRead(t *testing.T) {
	body := "ruleset(name=\"stops\") {\n  if $msg contains 'x' then stop\n}\n" +
		"ruleset(name=\"passes\") {\n  continue\n}\n" +
		"if exists($!a) and $programname == [\"a\", \"b\"] then /var/log/one\n" +
		"call passes\n/var/log/two\ncall stops\n/var/log/three\n" +
		"call_indirect \"st\" & \"ops\";\n/var/log/four\n"
	runReads(t, []readCase{
		{"files", conf(body), param("omfile", "file"),
			`etc/rsyslog.conf:7 /var/log/one [if exists($!a) and $programname == ["a", "b"]] | ` +
				`etc/rsyslog.conf:9 /var/log/two | ` +
				`etc/rsyslog.conf:11 /var/log/three [after call stops] | ` +
				`etc/rsyslog.conf:13 /var/log/four [after call stops; after call_indirect]`},
	})
}

// A ruleset whose stop is in an else, or which reaches call_indirect,
// may stop too. Planted break: an else of a called ruleset not walked.
func TestCalledRulesetsStopInEveryBranch(t *testing.T) {
	body := "ruleset(name=\"rr\") {\n  if $msg contains 'x' then action(type=\"omfile\" file=\"/var/log/r\") else {\n    call qq\n  }\n}\n" +
		"ruleset(name=\"qq\") {\n  call_indirect \"rr\";\n}\n" +
		"call rr\n/var/log/after\n"
	runReads(t, []readCase{
		{"files", conf(body), param("omfile", "file"),
			`etc/rsyslog.conf:10 /var/log/after [after call rr] | etc/rsyslog.conf:2 /var/log/r [ruleset "rr"; if $msg contains 'x']`},
	})
}

// Directives of a loaded module, a $ModLoad with a comment or of a .so,
// the default templates, an action() naming its own template past an
// undefined default, and escapes in strings read. Planted break: a
// directive whose module is loaded refused.
func TestDirectivesAndEscapesRead(t *testing.T) {
	runReads(t, []readCase{
		{"a .so", withAction("$ModLoad imtcp.so\n$InputTCPServerRun 514\n"), param("omfile", "file"), "etc/rsyslog.conf:3 /var/log/all [*.*]"},
	})
	body := "$ModLoad imudp # the UDP input\n$UDPServerRun 514\n" +
		"$template T,\"%msg%\\n\"\n$ActionFileDefaultTemplate T\n" +
		"if $msg == \"\\x41\\101\\n\" then /var/log/x\n"
	own := "$ActionFileDefaultTemplate Nope\n$ActionForwardDefaultTemplate Nope\n" +
		"action(type=\"omfile\" file=\"/var/log/x\" Template=\"RSYSLOG_FileFormat\")\n" +
		"action(type=\"omfwd\" target=\"h\" template=\"RSYSLOG_ForwardFormat\")\n"
	runReads(t, []readCase{
		{"files", conf(body), param("omfile", "file"), `etc/rsyslog.conf:5 /var/log/x [if $msg == "\x41\101\n"]`},
		{"own template past an undefined default", conf(own), param("omfile", "file"), "etc/rsyslog.conf:3 /var/log/x"},
		{"own forward template past an undefined default", conf(own), param("omfwd", "target"), "etc/rsyslog.conf:4 h"},
	})
}

// Each form rsyslogd refuses is refused, and errata reads no value of the
// config. Planted break: exists() of a string read.
func TestScriptRefusals(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"exists of a string", withAction("if exists(\"x\") then /var/log/x\n"), file, "syntax error"},
		{"exists unclosed", withAction("if exists($!x then /var/log/x\n"), file, "syntax error"},
		{"exists unknown", withAction("if exists($nope) then /var/log/x\n"), file, "names no property"},
		{"array of numbers", withAction("if $msg == [1] then /var/log/x\n"), file, "syntax error"},
		{"array unclosed", withAction("if $msg == [\"a\" \"b\"] then /var/log/x\n"), file, "syntax error"},
		{"bracket", withAction("if ] then /var/log/x\n"), file, "syntax error"},
		{"arguments", withAction("if strlen($msg $msg) > 1 then /var/log/x\n"), file, "syntax error"},
		{"no arguments", withAction("if strlen() > 1 then /var/log/x\n"), file, "takes 1 to 1 arguments"},
		{"regex function", withAction("if re_match($msg, 'x') then /var/log/x\n"), file, "line 1: rsyslogd compiles the regular expression of re_match()"},
		{"checked function", withAction("if exec_template('t') == 'x' then /var/log/x\n"), file, "line 1: rsyslogd checks the arguments of exec_template()"},
		{"prifilt of a variable", withAction("if prifilt($msg) then /var/log/x\n"), file, "line 1: prifilt() takes a constant string"},
		{"prifilt from a backtick", withAction("if prifilt(`echo mail.*`) then /var/log/x\n"), file, "prifilt() takes a constant string"},
		{"prifilt of a sum", withAction("if prifilt('mail' & '.*') then /var/log/x\n"), file, "prifilt() takes a constant string"},
		{"prifilt facility", withAction("if prifilt('mial.*') then /var/log/x\n"), file, `line 1: prifilt(): the selector "mial.*" names the facility "mial"`},
		{"facility number", withAction("if $syslogfacility == 99 then /var/log/x\n"), file, "out of 0 to 24"},
		{"severity name", withAction("if $syslogseverity-text == 'loud' then /var/log/x\n"), file, "names none"},
		{"call of no name", withAction("call \"r\"\n"), file, "in a call statement"},
		{"call undefined", withAction("call nowhere\n"), file, `the ruleset "nowhere"`},
		{"call_indirect unended", withAction("call_indirect \"r\"\n/var/log/x\n"), file, "syntax error"},
		{"reload", withAction("reload_lookup_table(\"t\", \"x\")\n"), file, "reload_lookup_table"},
		{"object in script", withAction("if $msg contains 'x' then {\n  module(load=\"imudp\")\n}\n"), file, "not permitted inside a script"},
		{"set a property", withAction("set $msg = 'x';\n"), file, "sets only a variable"},
		{"set of no variable", withAction("set 'x' = 'y';\n"), file, "syntax error"},
		{"unset unended", withAction("unset $!x\n"), file, "syntax error"},
		{"foreach of no variable", withAction("foreach ('x' in $!a) do /var/log/x\n"), file, "syntax error"},
		{"ruleset twice", withAction("ruleset(name=\"r\") {\n}\nruleset(name=\"r\") {\n}\n"), file, "defined twice"},
		{"ruleset of no name", withAction("ruleset(name=[\"r\"]) {\n}\n"), file, "has no name"},
	})
}

// Directives, modules and inputs rsyslogd refuses are refused. Planted
// break: a directive of a module the config has not loaded read.
func TestDirectiveAndModuleRefusals(t *testing.T) {
	file := param("omfile", "file")
	long := "$" + strings.Repeat("a", 64)
	runRefused(t, []refusedCase{
		{"directive of no module", withAction("$UDPServerRun 514\n"), file, "is imudp's"},
		{"directive too long", withAction(long + " x\n"), file, "longer than the 63 bytes"},
		{"two modules", withAction("$ModLoad imudp imtcp\n"), file, "names one module"},
		{"no default template", withAction("$ActionFileDefaultTemplate\n"), file, "names nothing"},
		{"undefined default template", withAction("$ActionFileDefaultTemplate Nope\n"), file, `takes the template "Nope"`},
		{"undefined default of an omfile action()", conf("$ActionFileDefaultTemplate Nope\naction(type=\"omfile\" file=\"/var/log/x\")\n"), file, `line 2: takes the template "Nope"`},
		{"undefined default of an omfwd action()", conf("$ActionForwardDefaultTemplate Nope\naction(type=\"omfwd\" target=\"h\")\n"), param("omfwd", "target"), `line 2: takes the template "Nope"`},
		{"template name too long", withAction("$template " + long[1:] + long[1:] + ",\"x\"\n"), file, "longer than the 127 bytes"},
		{"template trailer", withAction("$template T,\"x\" junk\n"), file, "after its template"},
		{"template no comma", withAction("$template T\n"), file, "takes a name, a comma"},
		{"module twice", withAction("module(load=\"imudp\")\nmodule(load=\"imudp\")\n"), file, "a second time"},
		{"module not shipped", withAction("module(load=\"imnope\")\n"), file, "does not ship"},
		{"builtin not built in", withAction("module(load=\"builtin:imudp\")\n"), file, "does not ship"},
		{"module with space", withAction("module(load=\"im udp\")\n"), file, "holds white space"},
		{"module of no name", withAction("module(load=[\"imudp\"])\n"), file, "names no module"},
		{"module parameter", withAction("module(load=\"imudp\" threads=\"64\")\n"), file, "outside what the module takes"},
		{"input of no type", withAction("input(port=\"514\")\n"), file, "names no module"},
		{"input not loaded", withAction("input(type=\"imudp\" port=\"514\")\n"), file, "which no module() or $ModLoad"},
		{"input parameter", withAction("module(load=\"imtcp\")\ninput(type=\"imtcp\" port=\"514\" maxframesize=\"300000000\")\n"), file, "outside what the module takes"},
		{"word of white space", withAction("include(file=\"/etc/x\" mode=\"a b\")\n"), file, "holds white space"},
		{"include mode", withAction("include(file=\"/etc/x\" mode=\"maybe\")\n"), file, "none rsyslogd reads"},
		{"include text", withAction("include(text=\"x\")\n"), file, "include(text=...)"},
		{"include of no file", withAction("include(file=`echo x`)\n"), file, "names no file"},
		{"include parameter", withAction("include(path=\"/etc/x\")\n"), file, "include(): "},
	})
}

// Actions and templates rsyslogd refuses are refused. Planted break: an
// omfile action of no file read.
func TestActionAndTemplateRefusals(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"omfile of no file", conf("action(type=\"omfile\")\n"), file, "requires file or dynafile"},
		{"file and dynafile", conf("template(name=\"d\" type=\"string\" string=\"/x\")\naction(type=\"omfile\" file=\"/a\" dynafile=\"d\")\n"), file, "file and dynafile together"},
		{"file of white space", conf("action(type=\"omfile\" file=\"  \")\n"), file, "white space or nothing"},
		{"signature provider", conf("action(type=\"omfile\" file=\"/a\" sig.provider=\"ksi\")\n"), file, "loads a module errata does not read"},
		{"binary", conf("action(type=\"omfile\" file=\"/a\" sync=\"yes\")\n"), file, "neither on nor off"},
		{"queue type", conf("action(type=\"omfile\" file=\"/a\" queue.type=\"ring\")\n"), file, "no queue type"},
		{"action of no type", conf("action(file=\"/a\")\n"), file, "has no type"},
		{"action of an array type", conf("action(type=[\"omfile\"] file=\"/a\")\n"), file, "no word errata can read"},
		{"action not loaded", conf("action(type=\"omrelp\" target=\"x\")\n"), file, "which no module() or $ModLoad"},
		{"omfile prefix", conf("*.* :omfile:x\n"), file, "takes a file after the :omfile: prefix"},
		{"discard and more", conf("*.* /a\n*.* ~x\n"), file, "~ and more"},
		{"outchannel", conf("*.* :omfile:$chan\n"), file, "outchannel"},
		{"no file after -", conf("*.* -x\n"), file, "no file after -"},
		{"template from a backtick", withAction("template(name=`echo t` type=\"string\" string=\"x\")\n"), file, "comes from a backtick"},
		{"template body of a string", withAction("template(name=\"t\" type=\"string\" string=\"x\") {\n  constant(value=\"x\")\n}\n"), file, "only when it is a list"},
		{"template property", withAction("template(name=\"t\" type=\"string\" string=\"%nope%\")\n"), file, `the property "nope"`},
		{"template subtree", withAction("template(name=\"t\" type=\"subtree\" subtree=\"$msg\")\n"), file, "no variable under $!"},
		{"template options", withAction("template(name=\"t\" type=\"string\" string=\"x\" option.sql=\"on\" option.json=\"on\")\n"), file, "more than one of"},
		{"template body object", withAction("template(name=\"t\" type=\"list\") {\n  action(type=\"omfile\")\n}\n"), file, "syntax error"},
	})
}

// Bytes rsyslogd reads otherwise than errata's lines are refused. Planted
// break: a NUL read.
func TestBytesRefused(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"NUL", conf("*.* /a\n*.* /b\x00\n"), file, "line 2: holds a NUL byte"},
		{"lone CR", conf("*.* /a\r*.* /b\n"), file, "a CR before no LF"},
		{"escape", conf("action(type=\"omfile\" file=\"/a\\1\")\n"), file, `the escape \1`},
		{"hex NUL", withAction("if $msg == 'a\\x00' then /var/log/x\n"), file, `\x00 ends the string`},
		{"octal NUL", withAction("if $msg == 'a\\000' then /var/log/x\n"), file, `\000 ends the string`},
	})
}

// A glob's match that is a directory reads its files in name order, and a
// line ending in \ joins the next, at the line it starts on, at the end of
// a file too. Planted break: a directory match read as a file.
func TestDirectoryMatchesAndJoinedLines(t *testing.T) {
	files := map[string]string{
		"etc/rsyslog.conf":         "$IncludeConfig /etc/rsyslog.d/*\nauth.* \\\n  /var/log/joined\n",
		"etc/rsyslog.d/a.conf":     "auth.* /var/log/a\n",
		"etc/rsyslog.d/sub/c.conf": "auth.* /var/log/c \\",
		"etc/rsyslog.d/sub/b.conf": "auth.* /var/log/b\n",
	}
	runReads(t, []readCase{
		{"order", files, param("omfile", "file"),
			"etc/rsyslog.d/a.conf:1 /var/log/a [auth.*] | etc/rsyslog.d/sub/b.conf:1 /var/log/b [auth.*] | " +
				"etc/rsyslog.d/sub/c.conf:1 /var/log/c [auth.*] | etc/rsyslog.conf:2 /var/log/joined [auth.*]"},
	})
	files["etc/rsyslog.d/sub/b.conf"] = "auth.* /var/log/b\x00\n"
	runRefused(t, []refusedCase{{"NUL in a directory's file", files, param("omfile", "file"), "holds a NUL byte"}})
}

// A file mode rsyslogd does not read is refused. Planted break: a mode of
// three digits read.
func TestFileModesRefused(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"three digits", conf("action(type=\"omfile\" file=\"/a\" filecreatemode=\"644\")\n"), file, "no file mode"},
		{"fifth not octal", conf("action(type=\"omfile\" file=\"/a\" filecreatemode=\"06448\")\n"), file, "no file mode"},
		{"six digits", conf("action(type=\"omfile\" file=\"/a\" filecreatemode=\"064444\")\n"), file, "no file mode"},
	})
}
