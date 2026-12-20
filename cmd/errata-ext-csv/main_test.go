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
var plug = &plugintest.Plugin{Name: "csv", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the ip of the host named builder in a CSV file
// agrees with the inventory's.
const config = `checks:
  - id: builder-ip
    reason: the inventory and the hosts table name one address for builder
    scope: repo
    extract:
      table: {csv: {file: data/hosts.csv, column: ip, where: {name: builder}}}
      inventory: {yaml: {file: inventory.yaml, path: builder.ip}}
    agree: [table, inventory]
`

const hostsCSV = "name,ip\nweb,10.0.0.6\nbuilder,10.0.0.5\n"

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the cell: it holds when the
// table's address is the inventory's, and fails naming the cell's file and
// line when it is not. Planted breaks: Version left at its default, which
// the lock's 0.1.0 refused; table.line returning the row's index, which
// named the wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"data/hosts.csv": hostsCSV, "inventory.yaml": "builder: {ip: 10.0.0.5}\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"data/hosts.csv": hostsCSV, "inventory.yaml": "builder: {ip: 10.0.0.9}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "data/hosts.csv:3") || !strings.Contains(out, "10.0.0.5") {
		t.Fatalf("exit %d, want 1 naming data/hosts.csv:3 and 10.0.0.5:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: read skipping the
// rows encoding/csv refuses, which held the rule.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"data/hosts.csv": hostsCSV + "cache,10.0.0.7,extra\n", "inventory.yaml": "builder: {ip: 10.0.0.5}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "data/hosts.csv:4: a row of 3 cells, and the first row has 2") {
		t.Fatalf("exit %d, want 1 with the rule unknown at data/hosts.csv:4:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "hosts.csv")
	plugintest.Write(t, outside, hostsCSV, 0o644)
	text := strings.Replace(config, "file: data/hosts.csv", "file: ../hosts.csv", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "inventory.yaml": "builder: {ip: 10.0.0.5}\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"inventory.yaml": "builder: {ip: 10.0.0.5}\n"})
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "data", "hosts.csv")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
