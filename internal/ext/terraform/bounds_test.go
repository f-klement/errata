package terraform

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A JSON file is held to the native syntax's bounds before hcl/v2 parses
// it: nesting past 1000 levels, which its parser follows with no limit of
// its own until the stack overflows and kills the plugin; a number past
// 1000 bytes, which cty reads in time that grows with the square of its
// length; and more tokens than max_bytes / 16, here {, "v", :, [, 601
// numbers, 600 commas, ], } and the end. Each refusal names the
// line. A string's brackets and quotes count nothing. Planted breaks:
// jsonBounded never counting a bracket's depth; numberEnd stopping at the
// first digit.
func TestAJSONFileIsBoundedBeforeItIsParsed(t *testing.T) {
	deep := "{\"v\":\n" + strings.Repeat("[", 1001) + strings.Repeat("]", 1001) + "}"
	long := "{\n\"v\": " + strings.Repeat("9", 1001) + "}"
	quoted := "{\"v\": \"" + strings.Repeat("[\\\"", 2000) + "\"}"
	main := accepttest.File("main.tf", "variable \"v\" {}\n")
	for _, c := range []struct{ data, want string }{
		{deep, "error: terraform.tfvars.json:2: nested more than 1000 levels deep, the limit, counting each bracket and brace"},
		{long, "error: terraform.tfvars.json:2: a number longer than 1000 bytes, the limit, since reading one takes time that grows with the square of its length"},
		{quoted, "terraform.tfvars.json:1=" + strings.Repeat("[\"", 2000)},
	} {
		got := read(t, `{"dir": ".", "variable": "v"}`, main, accepttest.File("terraform.tfvars.json", c.data))
		if got != c.want {
			t.Errorf("got %.200q, want %.200q", got, c.want)
		}
	}
	dense := "{\"v\": [" + strings.Repeat("1,", 600) + "1]}"
	reply := ext.Within(16*1000).Extract(t, `{"dir": ".", "variable": "v"}`, main, accepttest.File("terraform.tfvars.json", dense))
	want := "error: terraform.tfvars.json: may make 1208 tokens, past the limit of 1000, one for every 16 bytes of max_bytes; raise max_bytes to read a file this dense"
	if got := strings.Join(shown(reply), ""); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A JSON file's read takes time linear in its size: a list of 40000
// one-number lists, each with 100 blanks after it, takes at most eight
// times the CPU time of one of 10000 and a pause (extracttest.WithinTime).
// The blanks make the file long and cost the parse little, so a scan of the
// file at each bracket outweighs the parse many times over while the heap
// stays far below the mutation run's cap (internal/heapcap): 200000 lists
// with no blanks came within a few MiB of it. Planted break: jsonBounded
// scanning from the start of the file again at each bracket.
func TestAJSONFileReadsInLinearTime(t *testing.T) {
	run := func(n int) func() {
		list := "{\"v\": [" + strings.Repeat("[1],"+strings.Repeat(" ", 100), n) + "1]}"
		fs := []wire.File{accepttest.File("main.tf", "variable \"v\" {}\n"), accepttest.File("terraform.tfvars.json", list)}
		return func() { read(t, `{"dir": ".", "variable": "v"}`, fs...) }
	}
	extracttest.WithinTime(t, 0, run(40000), run(10000))
}
