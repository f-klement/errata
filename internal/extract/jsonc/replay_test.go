package jsonc

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

const deepRefused = "f: line 1: nested more than 1000 levels deep, the limit; a regex extractor can still read the file"

// The inputs the json reader replays, in both dialects, and the shapes
// only these dialects add: a file of comments, and of trailing commas.
// The files of 200000 comments are full, and make slow runs them, each
// held to its quarter of 50000 comments (extracttest.Replay's Quarter).
// make test runs the same shapes at 20000 comments, within
// extracttest.OtherBound like every other case: at 200000 under -race the
// files took 21 to 38 s on a loaded runner node, past the 20 s there, though
// 0.4 s alone. Planted breaks: a /* comment searched for its end in a copy
// of the rest of the file; a copy of the rest made for each // comment.
// Each is quadratic in the comments, and at 200000 took 24 s on the 4 core
// node, where the linear read takes 0.05 s.
func replays(dialect string) []extracttest.Replay[Spec] {
	return []extracttest.Replay[Spec]{
		{Name: dialect + " 1000 levels deep", Spec: Spec{File: "f", Path: "$" + strings.Repeat("[0]", 1000)},
			Body: func() string { return extracttest.Nest(1000, `"x"`) }, Values: 1, Last: "x"},
		{Name: dialect + " 1001 levels deep", Spec: Spec{File: "f", Path: "$"},
			Body: func() string { return extracttest.Nest(1001, "1") }, Refused: deepRefused},
		{Name: "100 KB of " + dialect + " [", Spec: Spec{File: "f", Path: "$"},
			Body: func() string { return strings.Repeat("[", 100000) }, Refused: deepRefused},
		{Name: dialect + " 999 levels around 20000 items", Spec: Spec{File: "f", Path: "$" + strings.Repeat("[0]", 998) + "[-1]"},
			Body: func() string {
				return strings.Repeat("[", 999) + extracttest.List(20000, "1") + strings.Repeat("]", 999)
			}, Values: 1, Last: "1"},
		{Name: dialect + " 200000 block comments", Spec: Spec{File: "f", Path: "$[-1]"},
			Body: func() string { return blockComments(200000) }, Values: 1, Last: "1", Full: true,
			Quarter: func() string { return blockComments(50000) }},
		{Name: dialect + " 20000 block comments", Spec: Spec{File: "f", Path: "$[-1]"},
			Body: func() string { return blockComments(20000) }, Values: 1, Last: "1"},
		{Name: dialect + " 200000 line comments", Spec: Spec{File: "f", Path: "$[-1]"},
			Body: func() string { return lineComments(200000) }, Values: 1, Last: "1", Full: true,
			Quarter: func() string { return lineComments(50000) }},
		{Name: dialect + " 20000 line comments", Spec: Spec{File: "f", Path: "$[-1]"},
			Body: func() string { return lineComments(20000) }, Values: 1, Last: "1"},
	}
}

func TestReplayMeasuredInputs(t *testing.T) {
	extracttest.RunReplays(t, buildC, replays(JSONC), false)
	extracttest.RunReplays(t, build5, replays(JSON5), false)
}

// The full cases, each against its quarter.
func TestReplayMeasuredInputsAtFullSize(t *testing.T) {
	slowOnly(t)
	extracttest.RunReplays(t, buildC, replays(JSONC), true)
	extracttest.RunReplays(t, build5, replays(JSON5), true)
}

// slowOnly skips t under -race, -short and Gremlins' mutation tag, as
// extracttest.SlowOnly says; make slow runs it from the Makefile's
// SLOW_TESTS.
func slowOnly(t *testing.T) {
	t.Helper()
	extracttest.SlowOnly(t)
}

// blockComments is an array of n ones, each after a /* */ comment.
func blockComments(n int) string { return "[" + strings.Repeat("/**/1,", n) + "]" }

// lineComments is an array of n ones, each before a // comment.
func lineComments(n int) string { return "[" + strings.Repeat("1, //\n", n) + "]" }
