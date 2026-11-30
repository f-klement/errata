package cli

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/extract"
)

// The scripts in testdata/script are the API tests: each one runs the errata
// binary as a user or CI would and asserts its output and exit code. The
// exit codes and output formats are the contract, so these tests guard it.
//
// errata-computed is errata with a fake reader in front of every extractor:
// a value holding $( or ${ is marked not literal, as a shell or CI reader
// marks a command substitution or an expression. No extractor errata has yet
// returns such a value, so the scripts run the not literal paths with it.
//
// Under -race each of those child processes that exits 0 sleeps a second
// first (the race runtime's atexit_sleep_ms), and the scripts start 347 of
// them. TestMain shortens the sleep for the children, which testscript hands
// GORACE to; the test binary has read GORACE already and keeps its own value.
// Measured on builder on 2026-11-28, the package's run under make cover's
// flags fell from 43 s to 19 s, with coverage unchanged.
func TestMain(m *testing.M) {
	parentRace = os.Getenv("GORACE")
	if err := os.Setenv("GORACE", childRace(parentRace)); err != nil {
		panic(err)
	}
	testscript.Main(outsideCI{m}, map[string]func(){
		"errata": func() { os.Exit(Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) },
		"errata-computed": func() {
			os.Exit(execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr, computedLoad))
		},
	})
}

// outsideCI runs the tests as on a machine outside CI: a merge request
// pipeline sets a variable of baseSources, which would give each run of
// errata in this process a diff base. Run is the tests' run alone, so a
// script's errata, a process testscript.Main starts for a command, keeps
// the variables the script sets with env. Planted break: the loop setting
// CI_MERGE_REQUEST_DIFF_BASE_SHA rather than unsetting the table's
// variables, which TestExampleRunsGreen fails on.
type outsideCI struct{ *testing.M }

func (m outsideCI) Run() int {
	for _, s := range baseSources {
		for _, v := range s.vars {
			_ = os.Unsetenv(v)
		}
	}
	return m.M.Run()
}

func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{Dir: "testdata/script"})
}

// TestScriptChildrenSleepNoSecondAtExit holds TestMain to the GORACE it
// hands the scripts' children, which testscript passes on from the
// environment: without the short exit sleep the package's run under -race
// sits at a third of the gate's 2 minutes, and near all of it on a loaded node.
func TestScriptChildrenSleepNoSecondAtExit(t *testing.T) {
	if got, want := os.Getenv("GORACE"), childRace(parentRace); got != want {
		t.Errorf("GORACE = %q, want %q", got, want)
	}
}

// TestMainReadsTheCallersGORACE holds TestMain to the GORACE the binary
// started with, which /proc/self/environ keeps and os.Setenv does not change.
// It runs the test binary again under a GORACE of its own choosing, so the
// check has a value to keep whatever the caller set, and runs
// TestScriptChildrenSleepNoSecondAtExit there too, which then sees the
// caller's options reach the children. Each must print its PASS line: a
// child that skips, or whose -test.run matches nothing, exits 0 as well.
// Planted breaks: parentRace read as ""; TestMain handing the children
// childRace(""); the child's start environment unreadable; the child's
// -test.run naming no test.
func TestMainReadsTheCallersGORACE(t *testing.T) {
	const marker = "ERRATA_TEST_GORACE_CHILD"
	if os.Getenv(marker) == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^(TestMainReadsTheCallersGORACE|TestScriptChildrenSleepNoSecondAtExit)$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), marker+"=1", "GORACE=halt_on_error=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("the binary run under GORACE=halt_on_error=1: %v\n%s", err, out)
		}
		for _, name := range []string{"TestMainReadsTheCallersGORACE", "TestScriptChildrenSleepNoSecondAtExit"} {
			if !strings.Contains(string(out), "--- PASS: "+name+" ") {
				t.Errorf("the binary run under GORACE=halt_on_error=1 printed no PASS for %s:\n%s", name, out)
			}
		}
		return
	}
	environ, err := os.ReadFile("/proc/self/environ")
	if err != nil {
		t.Skipf("no start environment to compare with: %v", err)
	}
	var started string
	for _, kv := range strings.Split(string(environ), "\x00") {
		if v, ok := strings.CutPrefix(kv, "GORACE="); ok {
			started = v
		}
	}
	if parentRace != started {
		t.Errorf("parentRace = %q, want the GORACE the binary started with, %q", parentRace, started)
	}
}

func TestChildRace(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", "atexit_sleep_ms=10"},
		{"halt_on_error=1", "halt_on_error=1 atexit_sleep_ms=10"},
		{"atexit_sleep_ms=500", "atexit_sleep_ms=500"},
		{"halt_on_error=1 atexit_sleep_ms=0", "halt_on_error=1 atexit_sleep_ms=0"},
	} {
		if got := childRace(c.in); got != c.want {
			t.Errorf("childRace(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// parentRace is the GORACE the test binary started with.
var parentRace string

// childRace is the GORACE the script's child processes run under: gorace,
// with the exit sleep cut to 10 ms unless gorace sets one itself. The 10 ms
// keep a short window for a goroutine still running at exit to show a race.
func childRace(gorace string) string {
	if strings.Contains(gorace, "atexit_sleep_ms=") {
		return gorace
	}
	return strings.TrimSpace(gorace + " atexit_sleep_ms=10")
}

// computedLoad is config.Load with each extractor behind computedReader.
func computedLoad(ctx context.Context, root, path string) (config.Config, error) {
	return config.LoadWith(ctx, root, path, func(s extract.Spec) (check.Extractor, check.Description, error) {
		x, d, err := config.BuiltIn(s)
		if err != nil {
			return nil, d, err
		}
		d.NotLiteral = true
		return computedReader{x}, d, nil
	})
}

// computedReader marks each value of the extractor it wraps that holds $(
// or ${ as not literal, which computedLoad describes it as returning, so a
// rule may list it in skip_not_literal.
type computedReader struct{ check.Extractor }

func (r computedReader) ExtractWith(ctx context.Context, root string, values map[string][]check.Value) ([]check.Value, error) {
	return r.marked(r.Extractor.ExtractWith(ctx, root, values))
}

func (r computedReader) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return r.marked(r.Extractor.Extract(ctx, root))
}

// marked is values with each that holds $( or ${ marked not literal.
func (computedReader) marked(values []check.Value, err error) ([]check.Value, error) {
	for i, v := range values {
		if strings.Contains(v.Text, "$(") || strings.Contains(v.Text, "${") {
			values[i].NotLiteral = true
		}
	}
	return values, err
}
