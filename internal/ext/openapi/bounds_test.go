package openapi

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fan is a document whose schemas S0 to S<levels> each hold ten
// properties that $ref the next, so a path that steps through every level
// with [*] reaches 10^levels places through few nodes.
func fan(levels int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.1.0\ncomponents:\n  schemas:\n")
	for l := range levels {
		b.WriteString("    S" + strconv.Itoa(l) + ":\n      properties:\n")
		for i := range 10 {
			b.WriteString("        p" + strconv.Itoa(i) + ": {$ref: '#/components/schemas/S" + strconv.Itoa(l+1) + "'}\n")
		}
	}
	b.WriteString("    S" + strconv.Itoa(levels) + ": {type: string}\n")
	return b.String()
}

// The walk is bounded by max_bytes, one visit for every 4 bytes and 1024
// more, so $refs that fan out cost no more than that; a file denser than
// max_bytes allows is refused before it is parsed; and a path selects at
// most wire.MaxValues values. Planted breaks: visit spending nothing;
// nodeCount.check passing every file; add checking no count.
func TestTheWalkAndTheFilesAreBounded(t *testing.T) {
	path := `{"path": "components.schemas.S0.properties[*].properties[*].properties[*].properties[*].x"}`
	d := accepttest.File("o.yaml", fan(4))
	same(t, ext.Extract(t, path, d), "no value: nothing in o.yaml matches the path components.schemas.S0.properties[*].properties[*].properties[*].properties[*].x")
	failsWith(t, ext.Within(4096).Extract(t, path, d), "the walk visits more nodes than max_bytes allows, one for every 4 bytes")
	failsWith(t, ext.Within(64).Extract(t, `{"path": "a"}`, accepttest.File("o.yaml", "openapi: 3.0.0\na: [1, 2, 3, 4, 5, 6, 7, 8, 9]\n")), "o.yaml: may hold 30 nodes, past the limit of 9, one for every 7 bytes of max_bytes")
	failsWith(t, ext.Within(64).Extract(t, `{"path": "a"}`, accepttest.File("o.json", `{"openapi": "3.0.0", "a": [1, 2, 3, 4, 5, 6, 7, 8, 9]}`)), "o.json: may hold 30 nodes, past the limit of 8, one for every 8 bytes")
	var b strings.Builder
	b.WriteString("openapi: 3.0.0\na:\n")
	for i := 0; i <= wire.MaxValues; i++ {
		b.WriteString("  - 1\n")
	}
	failsWith(t, ext.Extract(t, `{"path": "a[*]"}`, accepttest.File("o.yaml", b.String())), "o.yaml:100003: the path selects more than 100000 values, the limit")
}

// A file nested past maxDepth is refused, in YAML and in JSON, rather
// than overflow the stack of the walk. Planted break: convert checking no
// depth.
func TestAFileNestedTooDeepIsRefused(t *testing.T) {
	deep := strings.Repeat("[", maxDepth+2) + strings.Repeat("]", maxDepth+2)
	failsWith(t, ext.Extract(t, `{"path": "a"}`, accepttest.File("o.yaml", "openapi: 3.0.0\na: "+deep+"\n")), "nested more than 1000 levels deep")
	failsWith(t, ext.Extract(t, `{"path": "a"}`, accepttest.File("o.json", `{"openapi": "3.0.0", "a": `+deep+`}`)), "nested more than 1000 levels deep")
}

// An extract request whose files are still being read at the plugin's
// deadline is answered with an error reply naming the file and the
// deadline, and Main exits 0, so errata makes the rule unknown with the
// plugin's message and reports no crash and no timeout of its own. The
// deadline is set to a nanosecond here, which any read passes. Planted
// breaks: extract waiting on no deadline; the deadline fixed at 20 s.
func TestAnExtractPastTheDeadlineIsAnErrorReply(t *testing.T) {
	was := deadline
	deadline = time.Nanosecond
	t.Cleanup(func() { deadline = was })
	spec := ext.Build(t, `{"path": "a"}`).Spec
	req, err := json.Marshal(wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: spec, Files: []wire.File{accepttest.File("o.yaml", "openapi: 3.0.0\na: 1\nc:\n"+strings.Repeat("  - 1\n", 20000))}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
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
	const want = "error: o.yaml: not read within 1ns, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; reading takes longer on a slower or busier machine, so files near this deadline can pass it on one machine and not on another"
	if got := shown(reply); len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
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

// within returns at its deadline while the read goes on, and the read's
// goroutine ends once the read returns, though nothing waits for it, so
// a refused read never keeps the plugin running. The read here blocks
// until the test lets it go; the minute is how long the test waits for
// a step that takes microseconds. Planted breaks: the result channel
// unbuffered, so the goroutine waits forever to hand its result over;
// within waiting on the read alone.
func TestAReadPastTheDeadlineEndsWithoutAWaiter(t *testing.T) {
	expired := make(chan time.Time)
	close(expired)
	release := make(chan struct{})
	got := make(chan error, 1)
	go func() {
		_, err := within(expired, []wire.File{accepttest.File("a.yaml", ""), accepttest.File("b.yaml", "")}, func() ([]wire.Value, error) { <-release; return nil, nil })
		got <- err
	}()
	select {
	case err := <-got:
		if err == nil || !strings.HasPrefix(err.Error(), "the 2 files: not read within ") {
			t.Fatalf("within returned %v", err)
		}
	case <-time.After(time.Minute):
		close(release)
		t.Fatal("within still waits on the read a minute past its deadline")
	}
	close(release)
	for end := time.Now().Add(time.Minute); readsRunning(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the read's goroutine still runs a minute after the read returned")
		}
	}
}

// readsRunning reports whether a read within started is still running.
func readsRunning() bool { return serve.Reads() > 0 }
