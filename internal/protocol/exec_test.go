package protocol

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
)

func sh(script string) check.Check {
	return check.Check{ID: "c", Reason: "r", Scope: check.ScopeRepo, Kind: &check.Program{Run: []string{"sh", "-c", script}}, Timeout: time.Minute}
}

func TestRunVerdicts(t *testing.T) {
	cases := []struct {
		name, script string
		want         check.Verdict
		wantMsg      string
	}{
		{"exit 0 is true", "echo fine", check.VerdictTrue, "fine"},
		{"exit 1 is false", "echo 'node atlas is gone'; exit 1", check.VerdictFalse, "node atlas is gone"},
		{"exit 2 is error", "echo boom >&2; exit 2", check.VerdictUnknown, "boom"},
		{"json message", `echo '{"message":"from json","extra":1}'; exit 1`, check.VerdictFalse, "from json"},
		{"json without message is text", `echo '{"other":1}'`, check.VerdictTrue, `{"other":1}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Run(context.Background(), t.TempDir(), sh(tc.script))
			if res.Verdict != tc.want {
				t.Fatalf("verdict = %s, want %s (message %q)", res.Verdict, tc.want, res.Message)
			}
			if tc.want != check.VerdictUnknown && res.Message != tc.wantMsg {
				t.Errorf("message = %q, want %q", res.Message, tc.wantMsg)
			}
			if !strings.Contains(res.Message, tc.wantMsg) {
				t.Errorf("message = %q, want it to contain %q", res.Message, tc.wantMsg)
			}
		})
	}
}

// A program check runs in the root and gets errata's whole environment,
// since it is the repository's own code, with ERRATA_ROOT, ERRATA_CHECK_ID
// and ERRATA_SCOPE added. Planted break: os.Environ() dropped from run's
// Env, which program.Run reads as no variable of errata's.
func TestRunEnvironmentAndDir(t *testing.T) {
	t.Setenv("ERRATA_PROTOCOL_TEST", "kept")
	root := t.TempDir()
	c := sh(`[ "$PWD" = "$ERRATA_ROOT" ] && [ "$ERRATA_CHECK_ID" = c ] && [ "$ERRATA_SCOPE" = repo ] && [ "$ERRATA_PROTOCOL_TEST" = kept ]`)
	if res := Run(context.Background(), root, c); res.Verdict != check.VerdictTrue {
		t.Fatalf("environment not as documented: %+v", res)
	}
}

// A program check that prints past check.DefaultMaxBytes and exits 0 is
// true: errata holds the bound's worth of stdout, drops the rest, lets the
// program run on to write ran-on, and marks the message cut. Planted
// breaks: the bound made to stop the program, which killed it before
// ran-on and made it unknown; the cut line left off the message.
func TestRunCutsAProgramCheckPastTheBound(t *testing.T) {
	root := t.TempDir()
	c := sh(fmt.Sprintf("head -c %d /dev/zero | tr '\\0' x; echo ran on > ran-on", check.DefaultMaxBytes+1))
	c.Timeout = 30 * time.Second
	res := Run(context.Background(), root, c)
	want := fmt.Sprintf("(errata cut stdout at %d bytes, the most it holds of a program check's stream, and dropped the rest)", check.DefaultMaxBytes)
	if res.Verdict != check.VerdictTrue || !strings.HasSuffix(res.Message, "\n"+want) {
		t.Fatalf("verdict %s, message ending %q, want true ending %q", res.Verdict, res.Message[max(0, len(res.Message)-200):], want)
	}
	if held := strings.TrimSuffix(res.Message, "\n"+want); held != strings.Repeat("x", check.DefaultMaxBytes) {
		t.Fatalf("held %d bytes of stdout, want %d", len(held), check.DefaultMaxBytes)
	}
	if _, err := os.Stat(filepath.Join(root, "ran-on")); err != nil {
		t.Fatalf("the check did not run on past the bound: %v", err)
	}
}

// The cut line names each stream errata cut and the bound it was given,
// after whatever the message said, and a run that cut nothing keeps its
// message. Planted breaks: the stream's name left out of the line; the
// line naming check.DefaultMaxBytes in place of the bound passed.
func TestWithCut(t *testing.T) {
	line := func(s string) string {
		return fmt.Sprintf("(errata cut %s at 1000 bytes, the most it holds of a program check's stream, and dropped the rest)", s)
	}
	if got := withCut("exit status 2\nboom", []string{"stderr"}, 1000); got != "exit status 2\nboom\n"+line("stderr") {
		t.Fatalf("stderr cut: %q", got)
	}
	if got := withCut("", []string{"stdout", "stderr"}, 1000); got != line("stdout")+"\n"+line("stderr") {
		t.Fatalf("both cut: %q", got)
	}
	if got := withCut("fine", nil, 1000); got != "fine" {
		t.Fatalf("none cut: %q", got)
	}
}

func TestRunTimeout(t *testing.T) {
	c := sh("sleep 30")
	c.Timeout = 50 * time.Millisecond
	start := time.Now()
	res := Run(context.Background(), t.TempDir(), c)
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "did not finish") {
		t.Fatalf("got %+v, want a timeout error", res)
	}
	// The timeout bounds the check, children included: the shell's `sleep`
	// must not hold the run open until it exits on its own. The bound is
	// far past any load and far short of the sleep, so only a run that
	// waited for the sleep crosses it.
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("a 50ms timeout took %s to return", took)
	}
}

// A program check whose run errata cancels, as an interrupt does, says so,
// with no timeout and with one it has not reached, where it said it did not
// finish within its timeout, 0s for none. Planted break: the case for a
// cancelled run dropped, which read it as one that failed.
func TestRunCancelledIsNoTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, time.Minute} {
		c := sh("sleep 30")
		c.Timeout = timeout
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		res := Run(ctx, t.TempDir(), c)
		cancel()
		want := "cancelled: errata's run stopped before the program finished (context canceled)"
		if res.Verdict != check.VerdictUnknown || res.Message != want {
			t.Fatalf("timeout %s: got %s %q, want unknown and %q", timeout, res.Verdict, res.Message, want)
		}
	}
}

func TestRunZeroTimeoutMeansNoLimit(t *testing.T) {
	c := sh("sleep 0.05")
	c.Timeout = 0
	if res := Run(context.Background(), t.TempDir(), c); res.Verdict != check.VerdictTrue {
		t.Fatalf("zero timeout cut the check short: %+v", res)
	}
}

func TestRunMissingProgram(t *testing.T) {
	c := sh("")
	c.Kind = &check.Program{Run: []string{"errata-no-such-program"}}
	if res := Run(context.Background(), t.TempDir(), c); res.Verdict != check.VerdictUnknown {
		t.Fatalf("verdict = %s, want error", res.Verdict)
	}
}

func TestRunRecordsDuration(t *testing.T) {
	res := Run(context.Background(), t.TempDir(), sh("sleep 0.01"))
	if res.Duration < 10*time.Millisecond {
		t.Fatalf("duration = %s, want at least 10ms", res.Duration)
	}
	if res.Check.ID != "c" {
		t.Fatalf("result lost its check: %+v", res.Check)
	}
}

func TestTail(t *testing.T) {
	in := "1\n2\n3\n4\n5\n6\n7\n"
	if got := tail(in); got != "3\n4\n5\n6\n7" {
		t.Fatalf("tail = %q", got)
	}
}

// Plain text that is not a JSON object comes back trimmed and otherwise intact.
func TestPropertyPlainMessageRoundTrips(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.StringMatching(`[a-zA-Z0-9 .:/]{0,60}`).Draw(t, "text")
		if got, want := message([]byte(s)), strings.TrimSpace(s); got != want {
			t.Fatalf("message(%q) = %q, want %q", s, got, want)
		}
	})
}

func FuzzMessage(f *testing.F) {
	f.Add([]byte(`{"message":"x"}`))
	f.Add([]byte("plain"))
	f.Add([]byte(`{"message":null}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		got := message(b)
		if got != strings.TrimSpace(got) {
			t.Fatalf("message not trimmed: %q", got)
		}
	})
}

// A program check's output has no bound: errata holds all of it until #191
// decides one. Planted break: the program check run with a bound of 65536,
// which stopped it.
func TestRunHoldsAProgramChecksWholeOutput(t *testing.T) {
	res := Run(context.Background(), t.TempDir(), sh("head -c 200000 /dev/zero | tr '\\0' x; exit 1"))
	if res.Verdict != check.VerdictFalse || len(res.Message) != 200000 {
		t.Fatalf("verdict %s, %d bytes of message, want false and all 200000", res.Verdict, len(res.Message))
	}
}
