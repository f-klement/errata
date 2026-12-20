package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "jsonl", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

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

// errata runs the built plugin from the lock's pin, and the rule follows
// the fixture: it holds when every audit is at the schema's level, and
// fails naming the event's file and line when one is not; a line errata
// cannot vouch for makes the rule unknown, naming it. Planted breaks:
// Version left at its default, which the lock's 0.1.0 refused; shift
// removed, which named line 1; lineEnds passing a blank line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	schema := "audit: {level: info}\n"
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"testdata/events.jsonl": events, "schema.yaml": schema}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	warn := events[:strings.LastIndex(events, "info")] + "warn\"}\n"
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"testdata/events.jsonl": warn, "schema.yaml": schema}))
	if code != cli.ExitErrata || !strings.Contains(out, "testdata/events.jsonl:3") || !strings.Contains(out, "warn") {
		t.Fatalf("exit %d, want 1 naming testdata/events.jsonl:3 and warn:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"testdata/events.jsonl": events + "\n", "schema.yaml": schema}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "testdata/events.jsonl:4: a blank line") {
		t.Fatalf("exit %d, want 1 with the rule unknown at testdata/events.jsonl:4:\n%s", code, out)
	}
}
