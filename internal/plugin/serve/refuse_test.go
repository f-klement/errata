package serve

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// described is the spec of a kind whose entry chooses its own
// description: "label:x" is labelled x, "path:x" searches for x, and
// anything else is labelled with itself.
type described struct {
	F string `json:"f"`
}

// describedKind is a kind of protocols 1 and 3 whose entries describe
// themselves as their spec says (described).
func describedKind() Kind[described] {
	return Kind[described]{Name: "t", Version: "1.2.3", Speaks: []int{wire.Protocol, wire.Protocol3}, Where: wire.WhereFiles,
		Fields: []wire.Field{{Name: "f", Type: wire.TypeString}},
		Parse: func(raw json.RawMessage) (described, error) {
			var s described
			err := json.Unmarshal(raw, &s)
			return s, err
		},
		Written: func(s described) json.RawMessage {
			out, _ := json.Marshal(s)
			return out
		},
		Description: func(s described) wire.Description {
			return description(s.F)
		},
		Extract: func(described, wire.ExtractRequest) wire.ExtractReply {
			return wire.ExtractReply{Values: []wire.Value{}}
		}}
}

// description is the description of an entry whose f is f, with the
// defaults serve writes out, as errata reads it.
func description(f string) wire.Description {
	d := wire.Description{Label: f, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
	if path, ok := strings.CutPrefix(f, "path:"); ok {
		d.Label, d.Searches = "p", []wire.Search{{Names: []string{path}}}
	} else if label, ok := strings.CutPrefix(f, "label:"); ok {
		d.Label = label
	}
	return d
}

// spec is the spec of an entry whose f is f, as a request carries it.
func spec(f string) string {
	return accepttest.JSON(described{F: f})
}

// An entry whose label or search errata would refuse is refused alone,
// with errata's own reason after the rule it belongs to, so the reply is
// one errata takes; a label or a path errata takes builds. Each class
// errata refuses is here: in a label, empty, a C0 control, DEL, a C1
// control, a direction control and a line or paragraph separator; in a
// search's path, one past MaxPath, a \, a C0 or C1 control, and an empty,
// . or .. name; and searches in protocol 1, which has none. Planted breaks:
// each class left out of acted.On, wire.CheckLabel or wire.CheckPath;
// serve's check of the description dropped; the rule left out of the
// refusal.
func TestAnEntryErrataWouldRefuseIsRefusedAlone(t *testing.T) {
	p := accepttest.Plugin{Respond: describedKind().Respond, Protocol: wire.Protocol3}
	refused := []string{
		"label:", "label:a\nb", "label:\x1b[2J", "label:\x7f", "label:\u0085", "label:\u009f",
		"label:x\u202e", "label:\u2066", "label:\u061c", "label:\u200f",
		"label:a\u2028b", "label:\u2029",
		"path:" + strings.Repeat("a", wire.MaxPath+1), `path:a\b`, "path:a\nb", "path:\u0080", "path:\u009f/a",
		"path:", "path:/a", "path:a/", "path:a//b", "path:.", "path:a/./b", "path:..", "path:../a",
	}
	for _, f := range refused {
		host := errata(t, description(f), wire.Protocol3)
		want := `errata-ext-t describes the entry of rule "r" with what errata refuses: ` + host
		if got := p.Refusal(t, spec(f)); got != want {
			t.Errorf("%q: the build refuses with %q, want %q", f, got, want)
		}
	}
	old := accepttest.Plugin{Respond: describedKind().Respond, Protocol: wire.Protocol}
	host := errata(t, description("path:a"), wire.Protocol)
	if got, want := old.Refusal(t, spec("path:a")), `errata-ext-t describes the entry of rule "r" with what errata refuses: `+host; got != want {
		t.Errorf("searches in protocol 1: the build refuses with %q, want %q", got, want)
	}
	for _, f := range []string{"label:é", "label:\u00a0", "label:a\\nb", "label:\u200d", "path:a/b", "path:" + strings.Repeat("a", wire.MaxPath), "path:a.b/..c"} {
		if got := p.Refusal(t, spec(f)); got != "" {
			t.Errorf("%q: the build refuses with %q, which errata takes", f, got)
		}
	}
}

// errata is why errata refuses d in protocol, failing t when it takes d.
func errata(t *testing.T, d wire.Description, protocol int) string {
	t.Helper()
	_, err := plugin.AcceptBuilt(d, protocol)
	if err == nil {
		t.Fatalf("errata takes %+v in protocol %d", d, protocol)
	}
	return err.Error()
}

// An entry refused for its description leaves the others of the request
// to answer: errata takes the reply, each other entry keeps its
// description, and each refused one names its own rule. Planted breaks:
// serve's check of the description dropped, so errata refuses the reply;
// the rule left out of the refusal.
func TestAnEntryRefusedForItsDescriptionLeavesTheOthersToAnswer(t *testing.T) {
	k := describedKind()
	p := accepttest.Plugin{Respond: k.Respond, Protocol: wire.Protocol3}
	entries := []wire.Entry{
		{Rule: "a", Spec: json.RawMessage(spec("one"))},
		{Rule: "b", Spec: json.RawMessage(spec("label:a\nb"))},
		{Rule: "c", Spec: json.RawMessage(spec("path:x/y"))},
		{Rule: "d", Spec: json.RawMessage(spec("path:../x"))},
	}
	out := p.Send(t, wire.BuildRequest{Protocol: wire.Protocol3, Op: wire.OpBuild, Entries: entries})
	built, err := plugin.AcceptBuild(p.Describe(t), out, len(entries))
	if err != nil {
		t.Fatalf("errata refuses the build reply %s: %v", out, err)
	}
	for i, e := range entries {
		b := built[i]
		switch e.Rule {
		case "a", "c":
			var s described
			if b.Error != nil || json.Unmarshal(e.Spec, &s) != nil || b.Description.Label != description(s.F).Label {
				t.Errorf("entry %s: got %s, want its description", e.Rule, accepttest.JSON(b))
			}
		default:
			if b.Error == nil || !strings.HasPrefix(*b.Error, `errata-ext-t describes the entry of rule "`+e.Rule+`" with what errata refuses: `) {
				t.Errorf("entry %s: got %s, want a refusal naming its rule", e.Rule, accepttest.JSON(b))
			}
		}
	}
}
