package plugin

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// AcceptBuilt reads a description as errata reads a build result it keeps:
// the shape as check holds it, and a refusal of an empty label or of
// searches in a protocol that has none. Planted breaks: AcceptBuilt
// skipping description's checks; AcceptBuilt skipping CheckSearches.
func TestAcceptBuiltReadsADescriptionAsErrataDoes(t *testing.T) {
	d, err := AcceptBuilt(wire.Description{Label: "l", Shape: wire.ShapeRecord, Fields: []string{"a"}}, wire.Protocol)
	if err != nil || d.Label != "l" || d.Shape != check.ShapeRecord || len(d.Fields) != 1 || d.Fields[0] != "a" {
		t.Fatalf("got %+v, %v", d, err)
	}
	searches := []wire.Search{{Names: []string{"a.toml"}}}
	for _, c := range []struct {
		d        wire.Description
		protocol int
		want     string
	}{
		{wire.Description{Shape: wire.ShapeFlat}, wire.Protocol, "the label"},
		{wire.Description{Label: "l", Shape: wire.ShapeFlat, Searches: searches}, wire.Protocol, "protocol 1 has no member searches"},
	} {
		if d, err := AcceptBuilt(c.d, c.protocol); err == nil || !strings.Contains(err.Error(), c.want) || d.Label != "" {
			t.Errorf("%+v in protocol %d: got %+v, %v, want the refusal %q", c.d, c.protocol, d, err, c.want)
		}
	}
	if _, err := AcceptBuilt(wire.Description{Label: "l", Shape: wire.ShapeFlat, Searches: searches}, wire.Protocol3); err != nil {
		t.Errorf("searches in protocol 3: %v", err)
	}
}

// AcceptExtract takes a reply errata takes, with its values as check holds
// them, and refuses one errata refuses, with errata's reason: a value on a
// line past the file's last, in a file the request did not send, or past
// max_bytes, and a reply that does not decode. A reply with an error has
// no values and no refusal. Planted breaks: value's line check off by one;
// reply checking the values of an error reply; reply skipping the decode's
// error.
func TestAcceptExtractReadsAReplyAsErrataDoes(t *testing.T) {
	flat := check.Description{Label: "l", Shape: check.ShapeFlat}
	files := []wire.File{{Path: "f", Data: []byte("a\nb")}}
	reply, got, err := AcceptExtract(flat, []byte(`{"values": [{"file": "f", "line": 2, "text": "b"}]}`), files, 1<<20)
	if err != nil || len(reply.Values) != 1 || len(got) != 1 || got[0].At != (check.Location{File: "f", Line: 2}) || got[0].Text != "b" {
		t.Fatalf("got %+v, %+v, %v", reply, got, err)
	}
	for out, want := range map[string]string{
		`{"values": [{"file": "f", "line": 3, "text": "b"}]}`:  "its line 3 is not in f, which has 2 lines",
		`{"values": [{"file": "g", "line": 1, "text": "b"}]}`:  `its file "g" is none of the request's files`,
		`{"values": [{"file": "f", "line": 1, "text": "ab"}]}`: "more than 1 bytes",
		`{"values": 1}`: "values",
	} {
		if _, got, err := AcceptExtract(flat, []byte(out), files, 1); err == nil || !strings.Contains(err.Error(), want) || got != nil {
			t.Errorf("%s: got %+v, %v, want the refusal %q", out, got, err, want)
		}
	}
	reply, got, err = AcceptExtract(flat, []byte(`{"error": "f:1: no"}`), files, 1)
	if err != nil || reply.Error == nil || *reply.Error != "f:1: no" || got != nil {
		t.Fatalf("an error reply: got %+v, %+v, %v", reply, got, err)
	}
}

// AcceptBuild reads a build reply as errata reads the build reply of a
// plugin it runs: it returns each result, a refused entry as it is, and
// refuses a reply that does not decode, does not hold one result for each
// entry, or whose spec written out holds a member the describe reply does
// not declare or one of another type, naming the result. Planted breaks:
// AcceptBuild returning the first result for each; acceptBuild taking any
// count of results; checkBuilt skipping builtFields.
func TestAcceptBuildReadsABuildReplyAsErrataDoes(t *testing.T) {
	desc := wire.DescribeReply{Protocol: wire.Protocol, Where: wire.WhereFile, Fields: []wire.Field{{Name: "k", Type: wire.TypeInt}}}
	flat := `"description": {"label": "l", "shape": "flat", "not_literal": false, "fields": [], "reads": []}`
	got, err := AcceptBuild(desc, []byte(`{"built": [{"error": "no"}, {"spec": {"k": 1}, `+flat+`}]}`), 2)
	if err != nil || len(got) != 2 || got[0].Error == nil || *got[0].Error != "no" || string(got[1].Spec) != `{"k": 1}` {
		t.Fatalf("got %+v, %v", got, err)
	}
	for out, want := range map[string]string{
		`{"built": 1}`:                "built",
		`{"built": [{"error": "a"}]}`: "it holds 1 results for 2 entries",
		`{"built": [{"error": "a"}, {"spec": {"j": 1}, ` + flat + `}]}`:   `result 1: its spec holds "j", which the plugin does not declare`,
		`{"built": [{"error": "a"}, {"spec": {"k": "1"}, ` + flat + `}]}`: "result 1: its spec's k: an integer is required",
	} {
		if got, err := AcceptBuild(desc, []byte(out), 2); err == nil || !strings.Contains(err.Error(), want) || got != nil {
			t.Errorf("%s: got %+v, %v, want the refusal %q", out, got, err, want)
		}
	}
}
