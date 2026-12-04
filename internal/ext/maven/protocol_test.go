package maven

import (
	"bytes"
	"encoding/json"
	"errors"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// describe offers protocol 1 and the plugin chooses it, naming itself
// maven at its version, with its two fields, path required. Planted break: Where
// set to file, which a files entry then could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name)
		if f.Required != (f.Name == "path") || (f.Type == wire.TypeStrings) != (f.Name == "context") {
			t.Errorf("the field %+v", f)
		}
	}
	if d.Protocol != 1 || d.Name != "maven" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "path context" {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak. Planted break: describe choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "maven" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr. Planted breaks: checkProtocol passing protocol 2;
// Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 2, "op": "build", "entries": []}`:                                                     "written in protocol 2, and errata-ext-maven speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:           "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                         "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"path": "version"}, "files": []}`:                        `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"path": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: path is ""`,
		`{"op": "describe", "protocols": null}`:                                                             "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-maven: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0. Planted break: Main
// writing the request back instead of the reply.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "maven" {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
	}
}

// Main fails on a stdin it cannot read, and on a stdout it cannot write.
// Planted break: Main ignoring the write's error.
func TestMainFailsOnABrokenStream(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(failing{}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdin: exit %d, stderr %q", code, stderr.String())
	}
	stderr.Reset()
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), failing{}, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdout: exit %d, stderr %q", code, stderr.String())
	}
}

// failing is a stream that fails every read and write.
type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }

var errBroken = errors.New("broken")

// An extract request whose files are still being read at the plugin's
// deadline is answered with an error reply naming the file and the
// deadline, and Main exits 0, so errata makes the rule unknown with the
// plugin's message and reports no crash and no timeout of its own. The
// deadline is set to a nanosecond here, which any parse passes. Planted
// breaks: extract waiting on no deadline; the deadline fixed at 20 s.
func TestAnExtractPastTheDeadlineIsAnErrorReply(t *testing.T) {
	was := deadline
	deadline = time.Nanosecond
	t.Cleanup(func() { deadline = was })
	spec := buildOne(t, `{"path": "version"}`).Spec
	req, err := json.Marshal(wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: spec, Files: []wire.File{file("f.yaml", pomText("<version>1</version>"+strings.Repeat("<x/>", 20000)))}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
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
	const want = "error: f.yaml: not read within 1ns, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another"
	if reply.Error == nil || "error: "+*reply.Error != want {
		t.Errorf("got %v, want %q", reply, want)
	}
}

// The plugin's deadline is at least 10 s below wire.ExtractTimeout,
// errata's wait for an extract reply, so a slow file is refused with the
// plugin's message before errata kills the plugin. The 10 s cover the
// plugin's start, the request's decoding and the reply. Planted break:
// the default raised to 21 s.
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
		_, err := within(expired, []wire.File{file("f.yaml", "")}, func() ([]wire.Value, error) { <-release; return nil, nil })
		got <- err
	}()
	select {
	case err := <-got:
		if err == nil || !strings.HasPrefix(err.Error(), "f.yaml: not read within ") {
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

// readsRunning reports whether a goroutine within started is still
// running.
func readsRunning() bool {
	var b strings.Builder
	if err := pprof.Lookup("goroutine").WriteTo(&b, 2); err != nil {
		panic(err)
	}
	return strings.Contains(b.String(), "maven.within.func")
}

// A message names the one file of a request by its path, and more by how
// many. Planted break: filesText naming the first of many.
func TestFilesTextNamesTheFiles(t *testing.T) {
	if got := filesText([]wire.File{file("a.yaml", ""), file("b.yaml", "")}); got != "the 2 files" {
		t.Errorf("got %q", got)
	}
}
