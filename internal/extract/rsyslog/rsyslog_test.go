package rsyslog

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// show lists values as file:line text, with the condition and a not
// literal mark when a value has them.
func show(vs []check.Value) string {
	var parts []string
	for _, v := range vs {
		s := fmt.Sprintf("%s:%d %s", v.At.File, v.At.Line, v.Text)
		if v.Condition != "" {
			s += " [" + v.Condition + "]"
		}
		if v.NotLiteral {
			s += " !lit"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " | ")
}

// extract builds s and reads it from a repository of files git tracks.
func extract(t *testing.T, files map[string]string, s Spec) (string, error) {
	t.Helper()
	x, err := Build(s)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Tracked(t, files))
	return show(vs), err
}

type readCase struct {
	name  string
	files map[string]string
	spec  Spec
	want  string
}

func runReads(t *testing.T, cases []readCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := extract(t, c.files, c.spec)
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

type refusedCase struct {
	name  string
	files map[string]string
	spec  Spec
	want  string
}

func runRefused(t *testing.T, cases []refusedCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := extract(t, c.files, c.spec)
			if err == nil {
				t.Fatalf("read %q, want the refusal %q", got, c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("refused with %q, want %q", err, c.want)
			}
		})
	}
}

// conf is a repository holding body as etc/rsyslog.conf.
func conf(body string) map[string]string { return map[string]string{"etc/rsyslog.conf": body} }

// param is the spec of one parameter of a module's actions in
// etc/rsyslog.conf.
func param(module, p string) Spec {
	return Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Action: module, Param: p}
}

// An omfwd action gives its target, port and protocol, the legacy forms as
// action() writes them, with port 514 over udp where the line leaves them
// out. Planted break: @@ read as udp.
func TestForwardsGiveTargetPortAndProtocol(t *testing.T) {
	body := "*.* @10.0.0.1\n*.* @@(o,z5)collector.lan:6514;RSYSLOG_ForwardFormat\n" +
		"*.* @[fe80::1]:601\naction(type=\"omfwd\" target=\"10.0.0.9\" port=\"1514\" protocol=\"tcp\")\n" +
		"action(type=\"omfwd\" target=\"a\")\n"
	runReads(t, []readCase{
		{"targets", conf(body), param("omfwd", "target"), "etc/rsyslog.conf:1 10.0.0.1 [*.*] | etc/rsyslog.conf:2 collector.lan [*.*] | etc/rsyslog.conf:3 fe80::1 [*.*] | etc/rsyslog.conf:4 10.0.0.9 | etc/rsyslog.conf:5 a"},
		{"ports", conf(body), param("omfwd", "port"), "etc/rsyslog.conf:1 514 [*.*] | etc/rsyslog.conf:2 6514 [*.*] | etc/rsyslog.conf:3 601 [*.*] | etc/rsyslog.conf:4 1514 | etc/rsyslog.conf:5 514"},
		{"protocols", conf(body), param("omfwd", "protocol"), "etc/rsyslog.conf:1 udp [*.*] | etc/rsyslog.conf:2 tcp [*.*] | etc/rsyslog.conf:3 udp [*.*] | etc/rsyslog.conf:4 tcp | etc/rsyslog.conf:5 udp"},
		{"framing", conf(body), param("omfwd", "tcp_framing"), "etc/rsyslog.conf:2 octet-counted [*.*]"},
	})
}

// A program-name route gives the file it writes to, with its condition as
// written, whether a legacy property filter or an if writes it. Planted
// break: the property filter's condition dropped.
func TestProgramRoutesGiveTheirFile(t *testing.T) {
	body := ":programname, startswith, \"fail2ban\" /var/log/fail2ban.log\n& stop\n" +
		"if $programname startswith 'sshd' then action(type=\"omfile\" file=\"/var/log/sshd.log\")\n" +
		"if $programname == 'cron' then {\n  /var/log/cron.log\n  stop\n}\n*.info;mail.none -/var/log/messages\n"
	runReads(t, []readCase{
		{"files", conf(body), param("omfile", "file"),
			`etc/rsyslog.conf:1 /var/log/fail2ban.log [:programname, startswith, "fail2ban"] | ` +
				`etc/rsyslog.conf:3 /var/log/sshd.log [if $programname startswith 'sshd'; unless :programname, startswith, "fail2ban"] | ` +
				`etc/rsyslog.conf:5 /var/log/cron.log [if $programname == 'cron'; unless :programname, startswith, "fail2ban"] | ` +
				`etc/rsyslog.conf:8 /var/log/messages [*.info;mail.none; unless :programname, startswith, "fail2ban"; unless if $programname == 'cron']`},
	})
}

// files: reads rsyslog.conf, then each include's files sorted by name at
// the place of the include; a * matches no name starting with a dot, as
// glob(3) does. Planted break: the glob's matches read in git's order
// reversed.
func TestIncludesReadInPlaceInNameOrder(t *testing.T) {
	files := map[string]string{
		"etc/rsyslog.conf":         "auth.* /var/log/first\n$IncludeConfig /etc/rsyslog.d/*.conf\nauth.* /var/log/last\n",
		"etc/rsyslog.d/20-b.conf":  "auth.* /var/log/b\n",
		"etc/rsyslog.d/10-a.conf":  "auth.* /var/log/a\ninclude(file=\"/etc/rsyslog.d/sub/\")\n",
		"etc/rsyslog.d/sub/x.conf": "auth.* /var/log/x\n",
		"etc/rsyslog.d/.hidden":    "auth.* /var/log/hidden\n",
		"etc/rsyslog.d/.dot.conf":  "auth.* /var/log/dot\n",
	}
	spec := Spec{Where: core.Where{Files: []string{"etc/rsyslog.conf", "etc/rsyslog.d/*.conf"}}, Action: "omfile", Param: "file"}
	runReads(t, []readCase{
		{"order", files, spec, "etc/rsyslog.conf:1 /var/log/first [auth.*] | etc/rsyslog.d/10-a.conf:1 /var/log/a [auth.*] | etc/rsyslog.d/sub/x.conf:1 /var/log/x [auth.*] | etc/rsyslog.d/20-b.conf:1 /var/log/b [auth.*] | etc/rsyslog.conf:3 /var/log/last [auth.*]"},
	})
}

// A line rsyslogd refuses never reads as a value. Planted break: an
// unknown facility read.
func TestRefusedLinesAreNoValues(t *testing.T) {
	runRefused(t, []refusedCase{
		{"facility", conf("mial.* /var/log/x\n"), param("omfile", "file"), `names the facility "mial"`},
		{"priority", conf("mail.inf /var/log/x\n"), param("omfile", "file"), `names the priority "inf"`},
		{"protocol", conf("action(type=\"omfwd\" target=\"x\" protocol=\"tpc\")\n"), param("omfwd", "target"), `"protocol" is "tpc"`},
		{"syntax", conf("if $msg contains 'x' /var/log/x\n"), param("omfile", "file"), "syntax error"},
		{"unknown parameter", conf("action(type=\"omfwd\" tagret=\"x\" target=\"y\")\n"), param("omfwd", "target"), `no parameter "tagret"`},
		{"empty port", conf("*.* @host:abc\n"), param("omfwd", "port"), "port of no digits"},
		{"missing include", conf("$IncludeConfig /etc/rsyslog.d/50-default.conf\n"), param("omfile", "file"), "which the repository does not hold"},
		{"BSD block", conf("!sshd\n*.* /var/log/x\n"), param("omfile", "file"), "BSD-style block"},
		{"template", conf("*.* /var/log/x;Nope\n"), param("omfile", "file"), `the template "Nope"`},
		{"dollar in double quotes", conf("if $msg == \"$x\" then /var/log/x\n"), param("omfile", "file"), "a $ in double quotes"},
		{"function", conf("if StrLen($msg) > 1 then /var/log/x\n"), param("omfile", "file"), `no function "StrLen"`},
	})
}

// A backtick's value is not literal. Planted break: the computed mark
// dropped.
func TestBackticksAreNotLiteral(t *testing.T) {
	runReads(t, []readCase{
		{"target", conf("action(type=\"omfwd\" target=`echo $COLLECTOR`)\n"), param("omfwd", "target"), "etc/rsyslog.conf:1 echo $COLLECTOR !lit"},
	})
}

// An action's record holds its condition and its parameters by name in
// lower case, an array parameter a list however it is written, and the
// port and protocol omfwd sets when the action leaves them out; an input's
// record holds its parameters alone. Planted break: arrayParam taking no
// parameter as an array.
func TestRecords(t *testing.T) {
	body := "module(load=\"imudp\")\ninput(type=\"imudp\" Port=\"514\")\n" +
		"if $msg contains 'x' then action(type=\"omfwd\" Target=\"h\" port=\"6514\")\n*.* @@h2\n"
	runReads(t, []readCase{
		{"actions", conf(body), Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Action: "omfwd", As: "record"},
			`etc/rsyslog.conf:3 {"condition": "if $msg contains 'x'", "params": {"target": ["h"], "port": ["6514"], "protocol": "udp"}} [if $msg contains 'x'] | ` +
				`etc/rsyslog.conf:4 {"condition": "*.*", "params": {"protocol": "tcp", "target": ["h2"], "port": ["514"]}} [*.*]`},
		{"inputs", conf(body + "*.* /a\n"), Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Input: "imudp", As: "record"},
			`etc/rsyslog.conf:2 {"params": {"port": ["514"]}}`},
	})
}
