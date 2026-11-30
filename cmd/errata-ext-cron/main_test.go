package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags.
var bin []byte

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-cron-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-cron")
	ldflags := "-X github.com/f-klement/errata/internal/ext/cron.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-cron: %v\n%s", err, out)
		os.Exit(1)
	}
	bin, err = os.ReadFile(path)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// config holds one rule: the backup job of a crontab runs on the schedule
// the deployment's values name.
const config = `checks:
  - id: backup-schedule
    reason: the crontab and the values name one schedule for the backup
    scope: repo
    extract:
      crontab: {cron: {file: deploy/backup.cron, format: user, command: backup}}
      values: {yaml: {file: values.yaml, path: backup.schedule}}
    agree: [crontab, values]
`

const crontab = "MAILTO=ops@example.org\n# nightly\n0 3 * * * /usr/local/bin/backup --full\n"

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "cron", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "cron "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	if _, ok := files["errata.yaml"]; !ok {
		write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	}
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

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the job's schedule: it
// holds when the crontab's schedule is the values', and fails naming the
// job's file and line when it is not. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; read numbering lines from 0,
// which named the wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"deploy/backup.cron": crontab, "values.yaml": "backup: {schedule: '0 3 * * *'}\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"deploy/backup.cron": crontab, "values.yaml": "backup: {schedule: '0 4 * * *'}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "deploy/backup.cron:3") || !strings.Contains(out, "0 3 * * *") {
		t.Fatalf("exit %d, want 1 naming deploy/backup.cron:3 and 0 3 * * *:\n%s", code, out)
	}
}

// A file cron reads otherwise than errata would makes the rule unknown,
// with the plugin's message naming the file and the line. Planted break:
// sameInBusybox passing a command with a %, which held the rule.
func TestAFileCronReadsOtherwiseMakesTheRuleUnknown(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"deploy/backup.cron": "0 3 * * * backup > /var/log/b-$(date +\\%F)\n", "values.yaml": "backup: {schedule: '0 3 * * *'}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "deploy/backup.cron:1: the command holds a %") {
		t.Fatalf("exit %d, want 1 with the rule unknown at deploy/backup.cron:1:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "backup.cron")
	write(t, outside, crontab, 0o644)
	text := strings.Replace(config, "file: deploy/backup.cron", "file: ../backup.cron", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "values.yaml": "backup: {schedule: '0 3 * * *'}\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"values.yaml": "backup: {schedule: '0 3 * * *'}\n"})
	if err := os.MkdirAll(filepath.Join(root, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "deploy", "backup.cron")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
