package audit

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

// The values are held to the value limit, a record counting each of its
// nodes, and the files to max_bytes in all. Planted breaks: values without
// its limit; lines without the budget of the files in all.
func TestLimits(t *testing.T) {
	x, err := Build(Spec{Where: core.Where{File: "a.rules"}, Rules: "watch"})
	if err != nil {
		t.Fatal(err)
	}
	e := x.(extractor)
	e.valueLimit = 2
	root := extracttest.Tracked(t, map[string]string{"a.rules": "-w /a\n-w /b\n-w /c\n", "d/rules.d/a.rules": "-w /a\n", "d/rules.d/b.rules": "-w /b\n"})
	_, err = e.Extract(t.Context(), root)
	extracttest.WantError(t, err, "a.rules")
	extracttest.WantError(t, err, "values")
	x, err = Build(Spec{Where: core.Where{Files: []string{"d/rules.d/*"}, MaxBytes: 10}, Rules: "watch"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = x.Extract(t.Context(), root)
	extracttest.WantError(t, err, "hold at most max_bytes, 10, in all")
	_, err = extracttest.Run(t, Build, Spec{Where: core.Where{File: "gone.rules"}, Rules: "watch"}, root)
	extracttest.WantError(t, err, "gone.rules")
}

// -D -k reads every rule loaded, so a file of many rules and many of them
// costs its square, and stops at the work budget of the file's bytes.
// Planted break: deleteKey charging nothing.
func TestDeletesByKeyStopAtTheWorkBudget(t *testing.T) {
	var b strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&b, "-w /w/%d -k k\n", i)
	}
	b.WriteString(strings.Repeat("-D -k nosuch\n", 3000))
	_, err := extract(t, map[string]string{"audit.rules": b.String()}, Spec{Where: core.Where{File: "audit.rules"}, Rules: "watch"})
	extracttest.WantError(t, err, "reading the audit rules takes more than 128 units of work for each byte of them")
}

// A read is linear in the file (ADR 0003): m watches, m syscall rules of
// keys and fields, and m settings, each a line, and a rules.d of m files.
// Four times the input takes at most eight times the CPU time, and a
// tenth of a second (extracttest.WithinTime).
func TestAuditReadsAreLinear(t *testing.T) {
	slowOnly(t)
	for _, c := range []struct {
		name  string
		shape func(m int) map[string]string
		spec  Spec
	}{
		{"watches", func(m int) map[string]string {
			var b strings.Builder
			for i := range m {
				fmt.Fprintf(&b, "-w /w/%d/ -p wa -k a -k b\n", i)
			}
			return map[string]string{"audit.rules": b.String()}
		}, Spec{Where: core.Where{File: "audit.rules"}, Rules: "watch", As: "record"}},
		{"syscall rules", func(m int) map[string]string {
			var b strings.Builder
			for i := range m {
				fmt.Fprintf(&b, "-a always,exit -F arch=b64 -S openat,execve -F auid>=%d -F exit=-EACCES -k k\n", i)
			}
			return map[string]string{"audit.rules": b.String()}
		}, Spec{Where: core.Where{File: "audit.rules"}, Rules: "syscall", As: "record"}},
		{"settings", func(m int) map[string]string {
			return map[string]string{"audit.rules": strings.Repeat("-b 8192\n-e 1\n", m)}
		}, Spec{Where: core.Where{File: "audit.rules"}, Option: "e"}},
		{"a rules.d", func(m int) map[string]string {
			files := map[string]string{}
			for i := range m / 10 {
				files[fmt.Sprintf("r/rules.d/%d.rules", i)] = fmt.Sprintf("-w /w/%d\n-e 1\n", i)
			}
			return files
		}, Spec{Where: core.Where{Files: []string{"r/rules.d/*"}}, Rules: "watch"}},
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
