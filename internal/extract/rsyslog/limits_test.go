package rsyslog

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// slowOnly skips t under -race, -short and Gremlins' mutation tag, as
// extracttest.SlowOnly says; make slow runs it from the Makefile's
// SLOW_TESTS.
func slowOnly(t *testing.T) {
	t.Helper()
	extracttest.SlowOnly(t)
}

// The values are held to the value limit, and the files a config includes
// to max_bytes in all. Planted breaks: values without its limit; push
// without the budget of the files in all.
func TestLimits(t *testing.T) {
	x, err := Build(param("omfile", "file"))
	if err != nil {
		t.Fatal(err)
	}
	e := x.(extractor)
	e.valueLimit = 2
	root := extracttest.Tracked(t, map[string]string{
		"etc/rsyslog.conf":   "*.* /a\n*.* /b\n*.* /c\n",
		"d/rsyslog.conf":     "$IncludeConfig /etc/rsyslog.d/*.conf\n",
		"d/rsyslog.d/a.conf": "*.* /var/log/aaaaaaaa\n",
		"d/rsyslog.d/b.conf": "*.* /var/log/bbbbbbbb\n",
	})
	_, err = e.Extract(t.Context(), root)
	extracttest.WantError(t, err, "etc/rsyslog.conf")
	extracttest.WantError(t, err, "values")
	x, err = Build(Spec{Where: core.Where{File: "d/rsyslog.conf", MaxBytes: 50}, Action: "omfile", Param: "file"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = x.Extract(t.Context(), root)
	extracttest.WantError(t, err, "hold at most max_bytes, 50, in all")
	_, err = extracttest.Run(t, Build, Spec{Where: core.Where{File: "gone.conf"}, Action: "omfile", Param: "file"}, root)
	extracttest.WantError(t, err, "gone.conf")
}

// Includes are read in place and refused where errata cannot place them,
// where the repository does not hold them, and when they include
// themselves. Planted break: mapPath taking a relative path.
func TestIncludesRefused(t *testing.T) {
	runRefused(t, []refusedCase{
		{"relative", conf("$IncludeConfig rsyslog.d/*.conf\n*.* /a\n"), param("omfile", "file"), "only a path under /etc is read"},
		{"outside /etc", conf("include(file=\"/usr/share/rsyslog/x.conf\")\n"), param("omfile", "file"), "errata cannot place in the repository"},
		{"bracket", conf("$IncludeConfig /etc/rsyslog.d/[a-z].conf\n"), param("omfile", "file"), "bracket or backslash"},
		{"climbs", conf("$IncludeConfig /etc/../x.conf\n"), param("omfile", "file"), "climbs through a . or .. segment"},
		{"itself", conf("$IncludeConfig /etc/rsyslog.conf\n*.* /a\n"), param("omfile", "file"), "which is already being read"},
		{"text", conf("include(text=\"*.* /a\")\n"), param("omfile", "file"), "errata does not read include(text=...)"},
		{"mode", conf("include(file=\"/etc/rsyslog.d/*.conf\" mode=\"maybe\")\n"), param("omfile", "file"), `include()'s mode "maybe"`},
		{"computed path", conf("include(file=`echo $X`)\n"), param("omfile", "file"), "include() names no file errata can read"},
		{"no action", conf("$ModLoad imuxsock\n"), param("omfile", "file"), "the config loads no action"},
	})
	runReads(t, []readCase{
		{"glob matching nothing", conf("$IncludeConfig /etc/rsyslog.d/*.conf\n*.* /a\n"), param("omfile", "file"), "etc/rsyslog.conf:2 /a [*.*]"},
		{"optional", map[string]string{"etc/rsyslog.conf": "include(file=\"/etc/rsyslog.d/x.conf\" mode=\"optional\")\n*.* /a\n", "etc/rsyslog.d/x.conf": "*.* /x\n"},
			param("omfile", "file"), "etc/rsyslog.d/x.conf:1 /x [*.*] | etc/rsyslog.conf:2 /a [*.*]"},
	})
}

// Each action carries the stops before it as unless, so a config of m
// conditional stops and m actions after them costs m squared, and stops
// at the work budget of the file's bytes. Planted break: walk.action
// charging nothing.
func TestConditionsStopAtTheWorkBudget(t *testing.T) {
	var b strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&b, ":msg, contains, \"%d\" stop\n", i)
	}
	b.WriteString(strings.Repeat("*.* /a\n", 2000))
	_, err := extract(t, conf(b.String()), param("omfile", "file"))
	extracttest.WantError(t, err, "reading the actions' conditions takes more than 128 units of work")
}

// A read is linear in the files (ADR 0003): m legacy lines, m action()
// objects under conditions, and an rsyslog.d of m files. Stops are left
// out: each action after a stop carries it, which
// TestConditionsStopAtTheWorkBudget bounds. Four times the
// input takes at most eight times the CPU time, and a tenth of a second
// (extracttest.WithinTime).
func TestRsyslogReadsAreLinear(t *testing.T) {
	slowOnly(t)
	for _, c := range []struct {
		name  string
		shape func(m int) map[string]string
		spec  Spec
	}{
		{"legacy lines", func(m int) map[string]string {
			var b strings.Builder
			for i := range m {
				fmt.Fprintf(&b, "mail.info;auth.none -/var/log/f%d\n:programname, startswith, \"p%d\" @@h%d:514\n& /var/log/p%d\n", i, i, i, i)
			}
			return conf(b.String())
		}, param("omfwd", "target")},
		{"actions under conditions", func(m int) map[string]string {
			var b strings.Builder
			for i := range m {
				fmt.Fprintf(&b, "if $programname startswith 'p%d' and $msg contains 'x' then {\n action(type=\"omfwd\" target=\"h%d\" port=\"514\" protocol=\"tcp\")\n} else {\n call rs\n}\n", i, i)
			}
			return conf("ruleset(name=\"rs\") {\n*.* /var/log/r\n}\n" + b.String())
		}, Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Action: "omfwd", As: "record"}},
		{"an rsyslog.d", func(m int) map[string]string {
			files := conf("$IncludeConfig /etc/rsyslog.d/*.conf\n")
			for i := range m / 10 {
				files[fmt.Sprintf("etc/rsyslog.d/%d.conf", i)] = fmt.Sprintf("auth.* /var/log/f%d\n", i)
			}
			return files
		}, param("omfile", "file")},
	} {
		const m = 2000
		t.Run(c.name, func(t *testing.T) {
			big, small := extracttest.Tracked(t, c.shape(4*m)), extracttest.Tracked(t, c.shape(m))
			read := func(root string) func() {
				return func() {
					if _, err := extracttest.Run(t, Build, c.spec, root); err != nil {
						t.Fatal(err)
					}
				}
			}
			extracttest.WithinTime(t, 0, read(big), read(small))
		})
	}
}
