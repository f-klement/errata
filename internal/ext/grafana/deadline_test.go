package grafana

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// An extract request whose files are still being read at the plugin's
// deadline is answered with an error reply naming the file and the
// deadline, and the plugin exits 0, so errata makes the rule unknown with
// the plugin's message and reports no crash and no timeout of its own.
// The deadline is set to a nanosecond here, which any parse passes.
// Planted breaks: extract waiting on no deadline; the deadline fixed at
// 20 s.
func TestAnExtractPastTheDeadlineIsAnErrorReply(t *testing.T) {
	was := deadline
	deadline = time.Nanosecond
	t.Cleanup(func() { deadline = was })
	spec := ext.Build(t, `{"key": "a"}`).Spec
	req, err := json.Marshal(wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: spec, Files: []wire.File{accepttest.File("p.yml", "apiVersion: 1\na: 1\nc:\n"+strings.Repeat("  - 1\n", 20000))}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := Main(bytes.NewReader(req), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var reply wire.ExtractReply
	if err := wire.Decode(stdout.Bytes(), &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", stdout.Bytes(), err)
	}
	const want = "error: p.yml: not read within 1ns, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another"
	if got := shown(reply); len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for end := time.Now().Add(time.Minute); serve.Reads() > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the read's goroutine still runs a minute after the deadline")
		}
	}
}

// The plugin's deadline is at least 10 s below wire.ExtractTimeout,
// errata's wait for an extract reply, so a slow file is refused with the
// plugin's message before errata kills the plugin. Planted break: the
// default raised to 21 s.
func TestTheDeadlineIsBelowErratasTimeout(t *testing.T) {
	if deadline > wire.ExtractTimeout-10*time.Second {
		t.Fatalf("deadline %v, errata's extract timeout %v", deadline, wire.ExtractTimeout)
	}
}
