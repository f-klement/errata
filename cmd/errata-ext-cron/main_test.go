package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "cron", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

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

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the job's schedule: it
// holds when the crontab's schedule is the values', and fails naming the
// job's file and line when it is not. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; read numbering lines from 0,
// which named the wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"deploy/backup.cron": crontab, "values.yaml": "backup: {schedule: '0 3 * * *'}\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"deploy/backup.cron": crontab, "values.yaml": "backup: {schedule: '0 4 * * *'}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "deploy/backup.cron:3") || !strings.Contains(out, "0 3 * * *") {
		t.Fatalf("exit %d, want 1 naming deploy/backup.cron:3 and 0 3 * * *:\n%s", code, out)
	}
}

// A file cron reads otherwise than errata would makes the rule unknown,
// with the plugin's message naming the file and the line. Planted break:
// sameInBusybox passing a command with a %, which held the rule.
func TestAFileCronReadsOtherwiseMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"deploy/backup.cron": "0 3 * * * backup > /var/log/b-$(date +\\%F)\n", "values.yaml": "backup: {schedule: '0 3 * * *'}\n"}))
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
	plugintest.Write(t, outside, crontab, 0o644)
	text := strings.Replace(config, "file: deploy/backup.cron", "file: ../backup.cron", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "values.yaml": "backup: {schedule: '0 3 * * *'}\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"values.yaml": "backup: {schedule: '0 3 * * *'}\n"})
	if err := os.MkdirAll(filepath.Join(root, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "deploy", "backup.cron")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
