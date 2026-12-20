// Package plugintest is the end to end test setup of a plugin of this
// repository, and the one guard that holds its executable offline. The
// tests of a cmd/errata-ext-<name> build the plugin once, as its release
// builds it (Plugin.Main), make git repositories that vendor and pin it as
// errata plugin install --vendor leaves one (Plugin.Repo), run errata check
// in them as a user runs it (Plugin.Check), and hold what the executable
// links to the reviewed rows beside them (Plugin.HoldOffline). Only test
// files import it, so no plugin links it.
package plugintest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// Version is the release the tests build each plugin as, set the way the
// release sets it.
const Version = "0.1.0"

// extPrefix is the import path below which each plugin's own package sits.
const extPrefix = "github.com/f-klement/errata/internal/ext/"

// Plugin is a plugin of this repository under test, its main the package
// the test runs in. The fields say what differs between plugins; the
// rest is set when Main builds it.
type Plugin struct {
	// Name is the plugin's name, as errata.lock and the vendored path spell
	// it, such as "cron".
	Name string
	// Versioned is the package whose Version the release sets; empty is
	// internal/ext/<Name>.
	Versioned string
	// Config is the errata.yaml Repo writes when the files it is given hold
	// none; empty writes none.
	Config string
	// Env are the variables the lock grants the plugin, as errata plugin
	// install writes them after env=.
	Env []string
	// Prepare, when set, runs before the build with the directory the build
	// goes in, which the tests keep until the end, and returns more ldflags
	// for the build, such as a program's path that the tests put there.
	Prepare func(dir string) (ldflags string, err error)

	dir, path, sum, objects string
}

// Main builds the plugin, runs the tests, removes the build and exits with
// the tests' status. A plugin's TestMain is a call of it.
func (p *Plugin) Main(m *testing.M) { os.Exit(p.run(m)) }

// runner is what Main needs of testing.M, so a test can run it on a fake.
type runner interface{ Run() int }

// run is Main without the exit: the tests' status, or 1 when the build
// fails, which it prints.
func (p *Plugin) run(m runner) int {
	dir, err := os.MkdirTemp("", "errata-ext-"+p.Name+"-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	if err := p.setUp(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

// versioned is the package whose Version the release sets.
func (p *Plugin) versioned() string {
	if p.Versioned != "" {
		return p.Versioned
	}
	return extPrefix + p.Name
}

// setUp builds the plugin into dir, and writes it as a blob into a git
// object store there, which every repository Repo makes borrows from. A
// repository's git add then finds the blob there and writes none:
// compressing the kubernetes plugin's 57 MB into each repository's own
// objects cost 3.1 s of CPU, and finding it 0.5 s, and its tests make 27
// repositories.
func (p *Plugin) setUp(dir string) error {
	p.dir = dir
	var ldflags string
	if p.Prepare != nil {
		var err error
		if ldflags, err = p.Prepare(dir); err != nil {
			return err
		}
	}
	var err error
	if p.path, p.sum, err = Build(dir, p.Name, ".", p.versioned(), ldflags); err != nil {
		return err
	}
	store := filepath.Join(dir, "objects.git")
	p.objects = filepath.Join(store, "objects")
	if err := git(context.Background(), dir, "init", "-q", "--bare", store); err != nil {
		return err
	}
	return git(context.Background(), dir, "--git-dir", store, "hash-object", "-w", p.path)
}

// Path is the plugin's build, which the tests may run themselves.
func (p *Plugin) Path() string { return p.path }

// Dir is the directory the build is in, removed after the tests, where a
// test may build or write what it needs for the whole run.
func (p *Plugin) Dir() string { return p.dir }

// Build builds the plugin name, whose main is the package main, into dir as
// its release builds it: with cgo off, and with Version of the package
// versioned set to Version, then ldflags. It returns the build's path and
// its sha256 in hex.
func Build(dir, name, main, versioned, ldflags string) (path, sum string, err error) {
	path = filepath.Join(dir, "errata-ext-"+name)
	flags := strings.TrimSpace("-X " + versioned + ".Version=" + Version + " " + ldflags)
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", flags, "-o", path, main)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("building errata-ext-%s: %w\n%s", name, err, out)
	}
	sum, err = sha256Of(path)
	return path, sum, err
}

// sha256Of is the sha256 of the file at path, in hex.
func sha256Of(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Repo is a git repository holding files, and the plugin's Config as
// errata.yaml unless files hold their own, with the plugin vendored at
// its sum and pinned in errata.lock, as errata plugin install --vendor
// leaves one. A file of files named errata.lock takes the pin's place.
func (p *Plugin) Repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	Pin(t, root, p.Name, p.path, p.sum, p.Env)
	if p.Config != "" {
		Write(t, filepath.Join(root, "errata.yaml"), p.Config, 0o644)
	}
	for name, text := range files {
		Write(t, filepath.Join(root, name), text, 0o644)
	}
	Git(t, root, "init", "-q")
	Write(t, filepath.Join(root, ".git", "objects", "info", "alternates"), p.objects+"\n", 0o644)
	Git(t, root, "add", "-A")
	return root
}

// Pin vendors the build at path, whose sha256 is sum, into root as the
// plugin name, and adds its pin to root's errata.lock, granting env.
func Pin(t *testing.T, root, name, path, sum string, env []string) {
	t.Helper()
	vendor(t, path, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), name, Version, plugin.Platform(), sum))
	lock := filepath.Join(root, plugin.LockFile)
	old, err := os.ReadFile(lock)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	line := name + " " + Version + " " + plugin.Platform() + " sha256:" + sum
	if len(env) > 0 {
		line += " env=" + strings.Join(env, ",")
	}
	Write(t, lock, string(old)+line+"\n", 0o644)
}

// vendor puts the build at to as a hard link to from, so every repository
// of the run shares one file and its pages in memory: the kubernetes
// plugin's copies, 57 MB each, filled the page cache of a runner pod near
// its memory limit. A link is a regular file to errata, as a copy is.
// Where from is on another file system, to gets a copy.
func vendor(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil { //nolint:gosec // a repository's vendored directory, as errata plugin install --vendor makes it
		t.Fatal(err)
	}
	if os.Link(from, to) == nil {
		return
	}
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	Write(t, to, string(data), 0o755)
}

// Write writes text to path with mode, making the directories above it.
func Write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // a test repository's directory, as git makes it
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil { //nolint:gosec // the path and mode the calling test names

		t.Fatal(err)
	}
}

// Git runs git with args in dir, with no configuration of the system's or
// the user's.
func Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := git(t.Context(), dir, args...); err != nil {
		t.Fatal(err)
	}
}

// git is Git, returning the error.
func git(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

// execute is errata's command line, which a test of Check replaces.
var execute = cli.Execute

// Check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote. A check in which the plugin ran past one of
// errata's timeouts, such as describe's 10 s, runs again, up to three
// tries: on a loaded runner pod at its memory limit a describe of the
// kubernetes plugin took more than its 10 s, and a test that is not about
// time failed on it. A plugin that is slow every time still fails all
// three.
func (p *Plugin) Check(t *testing.T, root string) (code int, out string) {
	t.Helper()
	timedOut := "plugin errata-ext-" + p.Name + " " + Version + " did not finish within"
	for range 3 {
		var b bytes.Buffer
		code = execute(t.Context(), []string{"check", "--root", root}, &b, &b)
		if out = b.String(); !strings.Contains(out, timedOut) {
			break
		}
	}
	return code, out
}
