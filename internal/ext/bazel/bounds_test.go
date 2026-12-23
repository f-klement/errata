package bazel

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bazel-contrib/buildtools/v10/build"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A file may make max_bytes/16 tokens, as tokens counts them, and is
// refused past that before it is parsed, naming the count and the limit.
// "f(v = 1)\n" counts 10: f, (, v, a blank, =, a blank, 1, ), the line end
// and the file's end. Planted breaks: the comparison taken with >=; the
// limit max_bytes itself; read never counting.
func TestAFileTooDenseForMaxBytesIsAnError(t *testing.T) {
	f := accepttest.File("BUILD", "f(v = 1)\n")
	same(t, ext.Within(160).Extract(t, specOf(t, "f", "v", ""), f), "BUILD:1=1 key v")
	same(t, ext.Within(159).Extract(t, specOf(t, "f", "v", ""), f), "error: BUILD: may make 10 tokens, past the limit of 9, one for every 16 bytes of max_bytes; raise max_bytes to read a file this dense")
}

// tokens counts a run of name bytes once, bytes past ASCII among them,
// and a digit after a letter in the same run; a run of blanks once; every
// other byte once; and one for the file's end. Planted breaks: kind
// taking a byte past ASCII as other; tokens counting each blank.
func TestTokensCountsRunsOnce(t *testing.T) {
	for data, want := range map[string]int{"": 1, "abc1é": 2, "a  \tb": 4, "((": 3, "a\r\nb": 5, `"x y"`: 6} {
		if got := tokens([]byte(data)); got != want {
			t.Errorf("tokens(%q) = %d, want %d", data, got, want)
		}
	}
}

// A file may nest 1000 levels and is refused past that before it is
// parsed, naming its line. Each bracket counts two, one for its level
// and one in the chain of the level around it; each operator, dot and
// chaining keyword one until its expression ends, at a comma, a
// semicolon or a line end outside brackets, but for a line end after a
// backslash, which joins the line to the next. An elif, or an else
// before if, that starts a line counts one that no line end resets, until
// a statement other than its chain's elif or else starts a line no deeper
// than the chain's if; a chain inside a branch adds to the one around it,
// and a deeper line or a plain else keeps the chain counted. A line's
// depth is its spaces, as buildtools measures it, a tab counting none. A
// CR or a backslash before a line end, which buildtools skips as blanks,
// before the elif or between else and if, leaves it counted. Strings and comments count
// nothing, a triple quoted string holding a line end and a quote
// included, and a close with nothing open nothing; an escaped quote in a
// triple quoted string does not end it. Planted breaks: the
// continuation taken as a line end; skipTriple taking no escape; elif
// left uncounted; a CR, or a continuation, ending the line's start;
// startsIf skipping only spaces and tabs; a statement at the first column inside brackets, or a
// comment, ending the elif chain; a chain never ended inside a def; a
// deeper line ending the chain; a plain else ending it; a chain inside a
// branch merged into it; a tab counted as a space; a line's spaces kept
// past its end; a blank line ending the chain; the
// comparison taken with >=; a comma ending no chain; a line end ending
// the chain inside brackets; a bracket counting one; skipString ending a
// triple quoted string at one quote; skipString taking no escape;
// skipLine never ending; the keywords left uncounted.
func TestAFileNestedPastTheLimitIsAnError(t *testing.T) {
	rep := strings.Repeat
	parens := func(n int) string { return "x = " + rep("(", n) + "1" + rep(")", n) }
	for _, row := range []struct {
		data    string
		refused bool
	}{
		{parens(499), false},
		{parens(500), true},
		{"x = 1" + rep("+1", 999), false},
		{"x = 1" + rep("+1", 1000), true},
		{"x = a" + rep(".b", 1000), true},
		{"x = " + rep("not ", 1000) + "a", true},
		{"x = " + rep("a if b else ", 500) + "c", true},
		{"x = [" + rep("1+1, ", 2000) + "]", false},
		{"x = [" + rep("1+1; ", 2000) + "]", false},
		{rep("x = 1+1+1\n", 2000), false},
		{"x = (" + rep("1+\n", 1000) + "1)", true},
		{"x = 1" + rep("+\\\n1", 1000), true},
		{"if 1:a\n" + rep("elif 1:a\n", 1000), false},
		{"if 1:a\n" + rep("elif 1:a\n", 1001), true},
		{"def f():\n if 1:a\n" + rep(" elif 1:a\n", 1001), true},
		{"if 1:a\n" + rep("else  if 1:a\n", 1000), true},
		{"def f():\n if 1:a\n" + rep(" elif 1:x = [\n1]\n", 1000), true},
		{"def f():\n if 1:a\n" + rep("# c\n elif 1:a\n", 1001), true},
		{rep("if 1:a\nelif 1:a\n", 1000), false},
		{"if 1:a\n" + rep("else:a\nelse ifx\n", 1000), false},
		{"if 1:a\n" + rep("\relif 1:a\n", 1001), true},
		{"if 1:a\n" + rep("\\\nelif 1:a\n", 1001), true},
		{"def f():\n if 1:a\n" + rep(" \relif 1:a\n", 1001), true},
		{"if 1:a\n" + rep("else\rif 1:a\n", 1001), true},
		{"if 1:a\n" + rep("else \\\nif 1:a\n", 1001), true},
		{rep("if 1:a\n\\\nelif 1:a\n", 1000), false},
		{"def f():\n" + rep(" if 1:a\n elif 1:a\n", 1001), false},
		{"def f():\n if 1:a\n" + rep(" elif 1:a\n", 999) + " x = [1]\n", false},
		{"def f():\n if 1:a\n" + rep(" elif 1:\n  a\n", 1001), true},
		{"if 1:a\n" + rep("elif 1:a\n", 998) + "else:\n x = [1]\n", true},
		{"def f():\n if 1:a\n" + rep(" elif 1:a\n", 600) + " elif 1:\n  if 1:a\n" + rep("  elif 1:a\n", 399), false},
		{"def f():\n if 1:a\n" + rep(" elif 1:a\n", 600) + " elif 1:\n  if 1:a\n" + rep("  elif 1:a\n", 400), true},
		{"def f():\n if 1:a\n elif 1:\n  if 1:a\n" + rep("  elif 1:a\n", 600) + rep(" elif 1:a\n", 600), false},
		{"if 1:a\n" + rep("elif 1:a\n", 600) + "\tx\n" + rep("elif 1:a\n", 600), false},
		{"if 1:a\n" + rep(" \nelif 1:a\n", 1001), true},
		{"x = \"\"\"\\\"\"\"\"" + rep("(", 500) + "1" + rep(")", 500), true},
		{"x = '" + rep("(", 2000) + "'", false},
		{"x = \"\"\"a\n\"" + rep("(", 2000) + "\"\"\"", false},
		{"x = '\\'" + rep("(", 2000) + "'", false},
		{"# " + rep("(", 2000) + "\nx = 1", false},
		{rep(")", 2000) + "x", false},
	} {
		if deep := nestAt([]byte(row.data), 1<<40).deep; deep != row.refused {
			t.Errorf("%.40q...: refused %v, want %v", row.data, deep, row.refused)
		}
	}
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "a = 1\n"+parens(500)+"\n")), "error: BUILD:2: nested more than 1000 levels deep, the limit, counting each bracket and, until its expression ends, each operator, dot and keyword")
}

// The depth at each byte the scan takes is summed, and a file whose sum
// passes max_bytes << 2 is refused before it is parsed, naming the line
// where it passes: buildtools places each comment by asking every
// expression for its span, which asks the ones inside it, so a file of
// long chains costs the chains' lengths squared. "a = b+c\n" sums 7: the
// = counts 1 from there on, the blank and b 1 each, the + makes it 2,
// and c 2; "a = b+\\\nc\n" sums 9, the backslash and its line end 2
// and c 2, since the line goes on. Planted breaks: the comparison taken
// with >=; the cost never summed; the limit max_bytes itself; the
// continuation taken as a line end.
func TestAFileNestedTooOftenIsAnError(t *testing.T) {
	if n := nestAt([]byte("a = b+c\n"), 7); n.costly {
		t.Errorf("a sum of 7 passes a limit of 7: %+v", n)
	}
	if n := nestAt([]byte("a = b+c\n"), 6); !n.costly || n.deep || n.at != 6 {
		t.Errorf("a sum of 7 at a limit of 6: %+v, want costly at byte 6", n)
	}
	if n := nestAt([]byte("a = b+\\\nc\n"), 8); !n.costly {
		t.Errorf("a line joined by a backslash sums 9, the chain kept, at a limit of 8: %+v", n)
	}
	data := "\nf(v = " + strings.Repeat("(", 400) + "1" + strings.Repeat(")", 400) + ")\n"
	got := shown(ext.Within(16<<10).Extract(t, specOf(t, "f", "v", ""), accepttest.File("BUILD", data)))
	if want := "error: BUILD:2: nested so deep, so often, that its depth summed over its tokens passes 65536, 4 for every byte of max_bytes, past which placing its comments takes too long; raise max_bytes to read it"; len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := shown(ext.Within(1<<20).Extract(t, specOf(t, "f", "v", ""), accepttest.File("BUILD", data))); len(got) != 1 || !strings.HasPrefix(got[0], "BUILD:2=((") {
		t.Errorf("at max_bytes 1 MiB: got %.60q", got)
	}
}

// A string that is not closed runs to the line end, where buildtools
// refuses it, or for a triple quoted one, or one that ends in a
// backslash, to the file's end. Planted
// break: skipString running past the line end.
func TestAnOpenStringEndsAtItsLine(t *testing.T) {
	for data, want := range map[string]int{"'ab\nc": 3, `"""a` + "\n": 5, "'a\\": 3} {
		if got := skipString([]byte(data), 0); got != want {
			t.Errorf("skipString(%q) = %d, want %d", data, got, want)
		}
	}
}

// The values' text may take max_bytes in all, which errata holds a
// reply's values to; past that the read is an error naming the line, and
// copies no more than it can hold. Calls nested in one another's arg
// each return the text of the ones inside, which grows with the square
// of the file. A string of 1000 bytes counts 12 tokens in its call, so
// max_bytes 512 reads its file and holds 512 bytes of text. Planted
// breaks: add never checking the text; add checking the file's own text
// alone, not what earlier files took; text copying a whole expression
// past the room left.
func TestTheValuesTextIsHeldToMaxBytes(t *testing.T) {
	f := accepttest.File("defs.bzl", "f(v = f(v = f(v = 1)))\n")
	same(t, ext.Within(1<<10).Extract(t, specOf(t, "f", "v", ""), f),
		"defs.bzl:1=f(v = f(v = 1)) (not literal) key v",
		"defs.bzl:1=f(v = 1) (not literal) key v",
		"defs.bzl:1=1 key v")
	long := strings.Repeat("a", 1000)
	const want = "error: defs.bzl:2: the values' text passes the request's max_bytes, the most errata takes of a reply's values in all; narrow where or the files, or raise max_bytes"
	same(t, ext.Within(512).Extract(t, specOf(t, "f", "v", ""), accepttest.File("defs.bzl", "\nf(v = g(\""+long+"\"))\n")), want)
	same(t, ext.Within(512).Extract(t, specOf(t, "f", "v", ""), accepttest.File("defs.bzl", "\nf(v = \""+long+"\")\n")), want)
	half := strings.Repeat("a", 300)
	same(t, ext.Within(512).Extract(t, specOf(t, "f", "v", ""), accepttest.File("a.bzl", "f(v = \""+half+"\")\n"), accepttest.File("defs.bzl", "\nf(v = \""+half+"\")\n")), want)
	r := &reader{f: f, left: room{values: 1, text: 3}}
	start := strings.Index(string(f.Data), "f(v = 1)")
	if got := r.text(&build.LiteralExpr{Start: build.Position{Byte: start}, Token: "f(v = 1)"}); got != "f(v " {
		t.Errorf("text past the room copied %q, want its first 4 bytes", got)
	}
}

// The read takes time in proportion to the file, on lines of calls, the
// common shape. Its CPU time is held to a ratio, so that it holds on a
// loaded node: a quarter of the input is read too, and the whole may
// take at most eight times as long and a pause (extracttest.WithinTime).
// Planted break: line counting each value's line from the file's start.
func TestTheReadIsLinearInTheFile(t *testing.T) {
	lines := func(n int) string { return strings.Repeat("f(n = \"a\", v = \"x\")\n", n) }
	extracttest.WithinTime(t, 0, reading(t, lines(16384)), reading(t, lines(4096)))
}

// A where key's comparison copies no text of a value the file computes:
// calls nested 300 deep in one another's where key, around a string of
// 100 KB, would copy it at each level, 30 MB, where the read allocates
// a few times the file. Planted break: literal taking the text of a
// computed where key.
func TestAWhereKeyCopiesNoComputedText(t *testing.T) {
	data := strings.Repeat("f(n = ", 300) + `"` + strings.Repeat("a", 100_000) + `"` + strings.Repeat(")", 300) + "\n"
	read := reading(t, data)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	read()
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 10<<20 {
		t.Errorf("the read allocated %d bytes, past 10 MiB", got)
	}
}

// reading is a read of v from the calls of f where n = "a" in data, in a
// .bzl file.
func reading(t *testing.T, data string) func() {
	t.Helper()
	s := spec{call: []string{"f"}, arg: "v", where: []wire.KeyValue{{Key: "n", Value: "a"}}}
	return func() {
		if _, err := s.read(wire.File{Path: "defs.bzl", Data: []byte(data)}, room{values: wire.MaxValues, text: 32 << 20}, 32<<20); err != nil {
			t.Fatal(err)
		}
	}
}

// An extract request whose files are still being read at the plugin's
// deadline is answered with an error reply naming the file and the
// deadline, and Main exits 0, so errata makes the rule unknown with the
// plugin's message and reports no crash and no timeout of its own. The
// deadline is set to a nanosecond here, which any parse passes. The
// cleanup waits for the read the deadline abandoned
// (TestTheDeadlineTestLeavesNoReadRunning). Planted breaks: extract
// waiting on no deadline; the deadline fixed at 20 s.
func TestAnExtractPastTheDeadlineIsAnErrorReply(t *testing.T) {
	was := deadline
	deadline = time.Nanosecond
	t.Cleanup(func() {
		deadline = was
		for end := time.Now().Add(time.Minute); readsRunning(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Error("the read abandoned at the deadline still runs a minute after the reply")
				return
			}
		}
	})
	spec := ext.Build(t, specOf(t, "f", "v", "")).Spec
	req, err := json.Marshal(wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: spec, Files: []wire.File{accepttest.File("BUILD", strings.Repeat("f(v = 1)\n", 20000))}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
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
	const want = "error: BUILD: not read within 1ns, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another"
	if got := shown(reply); len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The read the deadline abandons has ended once
// TestAnExtractPastTheDeadlineIsAnErrorReply returns. Left running, it
// parses on into the tests after it, and their measures of allocation
// and CPU time, which count every goroutine of the process, count its
// work too. In shuffled order it took
// TestAWhereKeyCopiesNoComputedText to 13.7 MB against its bound of
// 10 MiB. Planted break: the cleanup waiting for no
// read.
func TestTheDeadlineTestLeavesNoReadRunning(t *testing.T) {
	t.Run("past the deadline", TestAnExtractPastTheDeadlineIsAnErrorReply)
	if readsRunning() {
		t.Fatal("the read abandoned at the deadline still runs after its test")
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
// goroutine ends once the read returns, though nothing waits for it. The
// minute is how long the test waits for a step that takes microseconds.
// Planted breaks: the result channel unbuffered; within waiting on the
// read alone.
func TestAReadPastTheDeadlineEndsWithoutAWaiter(t *testing.T) {
	expired := make(chan time.Time)
	close(expired)
	release := make(chan struct{})
	got := make(chan error, 1)
	go func() {
		_, err := within(expired, "BUILD", func() (found, error) { <-release; return found{}, nil })
		got <- err
	}()
	select {
	case err := <-got:
		if err == nil || !strings.HasPrefix(err.Error(), "BUILD: not read within ") {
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
