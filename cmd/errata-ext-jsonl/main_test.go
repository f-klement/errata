package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags;
// syms the functions it calls and base the functions the baseline program
// in testdata/baseline calls, as go tool nm lists them in a build for
// linux/amd64 with inlining off in errata's packages.
var (
	bin  []byte
	syms []string
	base []string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-jsonl-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	err = build(dir)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// build builds the plugin into dir as the release does and reads it into
// bin, and lists into syms the functions the plugin calls and into base
// the ones the baseline program calls, both built alike.
func build(dir string) error {
	path := filepath.Join(dir, "errata-ext-jsonl")
	ldflags := "-X github.com/f-klement/errata/internal/ext/jsonl.Version=" + version
	if err := goBuild(path, ".", nil, "-ldflags", ldflags); err != nil {
		return err
	}
	var err error
	if syms, err = called(filepath.Join(dir, "jsonl-calls"), "."); err != nil {
		return err
	}
	if base, err = called(filepath.Join(dir, "baseline-calls"), "./testdata/baseline"); err != nil {
		return err
	}
	bin, err = os.ReadFile(path)
	return err
}

// goBuild builds the package pkg into path with the environment and build
// flags given, with cgo off, as the release builds a plugin.
func goBuild(path, pkg string, env []string, flags ...string) error {
	args := append(append([]string{"build"}, flags...), "-o", path, pkg)
	b := exec.CommandContext(context.Background(), "go", args...)
	b.Env = append(append(os.Environ(), "CGO_ENABLED=0"), env...)
	if out, err := b.CombinedOutput(); err != nil {
		return fmt.Errorf("building %s: %w\n%s", pkg, err, out)
	}
	return nil
}

// called builds the package pkg into path with inlining off in errata's
// packages and lists the functions the executable holds: each function of
// the standard library that errata's code calls is one of them, even one a
// release build inlines, as it inlines core's call of syscall.Openat into a
// call of syscall.openat, which the plugin links anyway to open nothing but
// its standard streams. The standard library is built as the release builds
// it, from the build cache. The build is for linux/amd64 on every machine,
// so the plugin and the baseline are compared on the same target wherever
// the test runs.
func called(path, pkg string) ([]string, error) {
	env := []string{"GOOS=linux", "GOARCH=amd64"}
	if err := goBuild(path, pkg, env, "-gcflags=github.com/f-klement/errata/...=-l"); err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(context.Background(), "go", "tool", "nm", path).Output()
	if err != nil {
		return nil, fmt.Errorf("go tool nm: %w", err)
	}
	var fns []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) >= 3 && (f[1] == "T" || f[1] == "t") {
			fns = append(fns, f[2])
		}
	}
	return fns, nil
}

// reachesOut matches the functions of the packages through which a
// program opens, creates, stats, lists or changes a path, starts a program
// or reaches the network: os and the packages below it, syscall,
// golang.org/x/sys and the runtime's own syscall and poll packages, io/fs,
// io/ioutil, path/filepath, net and crypto/tls. Every function of these is
// held to the baseline's, since a name list of the ones that reach out
// misses one it does not name, such as syscall.Openat.
var reachesOut = regexp.MustCompile(`^(os[./]|syscall\.|golang\.org/x/sys/|internal/(poll|syscall)[./]|io/(fs|ioutil)\.|path/filepath\.|net[./]|crypto/tls\.|vendor/golang\.org/x/net/)`)

// The plugin links errata's json reader and core, and core also holds the
// json kind's reads of files, which import os, syscall and path/filepath;
// the linker leaves out every function the plugin cannot call. So the
// plugin is held to the functions of reachesOut that the baseline program
// links: the ones Go's runtime and os link into every program, the reads
// and writes of the standard streams, os.Exit, and path/filepath.init. A
// function of those packages that the baseline does not link fails, so a
// call through core that reaches out fails here. So does one the baseline
// links and the plugin does not, which keeps the baseline as small as what
// the plugin does. The same toolchain builds both, so a Go release moves
// them together and the test needs no edit on a bump; the baseline sits
// beside the test, so no other plugin's change can widen it.
//
// The symbols cannot show a raw system call: syscall.Syscall and
// syscall.Syscall6, and their Raw forms, are linked by both, since writing
// the reply goes through them, and a call of them in core opens a socket
// as well as a file. forbidigo's pattern for them in .golangci.yml refuses
// that call in every package, under any import name, and its pattern
// ^time\.LoadLocation$ a read of the machine's zone files. depguard's
// jsonl-is-offline holds the plugin's own package to its imports.
//
// The test finds main.main and jsonl.Main among the plugin's functions,
// and main.main and encoding/json.Unmarshal among the baseline's, first,
// so a list that read nothing passes no executable. Planted breaks: main
// reading a file with os.Open, and dialing with net.Dial, before it
// answers; core.CheckPath calling syscall.Openat; the baseline reading a
// file with os.ReadFile; the baseline without path/filepath.
func TestTheExecutableLinksNothingThatReachesOut(t *testing.T) {
	holds(t, "the plugin", syms, "main.main", "github.com/f-klement/errata/internal/ext/jsonl.Main")
	holds(t, "the baseline", base, "main.main", "encoding/json.Unmarshal")
	plugin, baseline := outward(syms), outward(base)
	for _, s := range slices.Sorted(maps.Keys(plugin)) {
		if !baseline[s] {
			t.Errorf("the plugin links %s, which the baseline program does not: a function of a package that can reach out of the request", s)
		}
	}
	for _, s := range slices.Sorted(maps.Keys(baseline)) {
		if !plugin[s] {
			t.Errorf("the baseline program links %s, which the plugin does not; keep testdata/baseline to what the plugin does", s)
		}
	}
}

// reachesOut matches a function of each package through which a program
// reaches out, and none of a package that cannot. Planted break:
// golang.org/x/sys left out of it, whose calls the plugin would then link
// unchecked but for the syscall functions they happen to jump to.
func TestReachesOutNamesEachWayOut(t *testing.T) {
	for _, s := range []string{
		"os.Open", "os/exec.Command", "syscall.Openat", "golang.org/x/sys/unix.Openat",
		"internal/poll.(*FD).Read", "internal/syscall/unix.Fcntl", "io/fs.ReadFile",
		"io/ioutil.ReadFile", "path/filepath.Walk", "net.Dial", "net/http.Get", "crypto/tls.Dial",
		"vendor/golang.org/x/net/dns/dnsmessage.(*Parser).Start",
	} {
		if !reachesOut.MatchString(s) {
			t.Errorf("reachesOut does not match %s", s)
		}
	}
	for _, s := range []string{"encoding/json.Unmarshal", "strings.Cut", "github.com/f-klement/errata/internal/extract/core.CheckPath"} {
		if reachesOut.MatchString(s) {
			t.Errorf("reachesOut matches %s, which reaches nothing", s)
		}
	}
}

// outward is the set of fns that reachesOut matches.
func outward(fns []string) map[string]bool {
	set := map[string]bool{}
	for _, s := range fns {
		if reachesOut.MatchString(s) {
			set[s] = true
		}
	}
	return set
}

// holds fails the test unless fns, the functions of the executable what
// names, holds each of names.
func holds(t *testing.T, what string, fns []string, names ...string) {
	t.Helper()
	for _, name := range names {
		if !slices.Contains(fns, name) {
			t.Fatalf("go tool nm lists no %s among the %d functions of %s", name, len(fns), what)
		}
	}
}

// config holds one rule: every audit event of a fixture is at the level
// the schema sets for audits.
const config = `checks:
  - id: audit-level
    reason: the audit events a test replays are at the level the schema sets for audits
    scope: repo
    extract:
      events: {jsonl: {file: testdata/events.jsonl, path: level, where: {type: audit}}}
      schema: {yaml: {file: schema.yaml, path: audit.level}}
    agree: [events, schema]
`

const events = `{"type": "audit", "level": "info"}
{"type": "trace", "level": "debug"}
{"type": "audit", "level": "info"}
`

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "jsonl", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "jsonl "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Dir = root
		git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote.
func check(t *testing.T, root string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
	return code, out.String()
}

// errata runs the built plugin from the lock's pin, and the rule follows
// the fixture: it holds when every audit is at the schema's level, and
// fails naming the event's file and line when one is not; a line errata
// cannot vouch for makes the rule unknown, naming it. Planted breaks:
// Version left at its default, which the lock's 0.1.0 refused; shift
// removed, which named line 1; lineEnds passing a blank line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	schema := "audit: {level: info}\n"
	code, out := check(t, repo(t, map[string]string{"testdata/events.jsonl": events, "schema.yaml": schema}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	warn := events[:strings.LastIndex(events, "info")] + "warn\"}\n"
	code, out = check(t, repo(t, map[string]string{"testdata/events.jsonl": warn, "schema.yaml": schema}))
	if code != cli.ExitErrata || !strings.Contains(out, "testdata/events.jsonl:3") || !strings.Contains(out, "warn") {
		t.Fatalf("exit %d, want 1 naming testdata/events.jsonl:3 and warn:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"testdata/events.jsonl": events + "\n", "schema.yaml": schema}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "testdata/events.jsonl:4: a blank line") {
		t.Fatalf("exit %d, want 1 with the rule unknown at testdata/events.jsonl:4:\n%s", code, out)
	}
}
