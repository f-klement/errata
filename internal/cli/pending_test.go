package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/provider"
)

// reads is a provider that reads, so a live check that names it runs.
type reads struct{}

func (reads) Name() string                        { return "fake" }
func (reads) Capabilities() provider.Capabilities { return provider.Capabilities{Read: true} }
func (reads) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, errors.New("fake does not render")
}

// replicas returns text, at a file of the repository, and with
// check.Unsettled when state is set, as a live read does whose reconciler
// has not settled what it read.
type replicas struct{ text, state string }

func (r replicas) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return r.ExtractWith(ctx, root, nil)
}

func (r replicas) ExtractWith(context.Context, string, map[string][]check.Value) ([]check.Value, error) {
	vs := []check.Value{{Text: r.text, At: check.Location{File: "deploy/web.yaml", Line: 4}}}
	if r.state != "" {
		return nil, &check.Unsettled{Values: vs, State: r.state}
	}
	return vs, nil
}

// replicasLoader answers with one live rule over the provider reads that
// the files' 3 replicas agree with live's.
func replicasLoader(live replicas) loader {
	return func(context.Context, string, string) (config.Config, error) {
		return config.Config{Providers: []provider.Provider{reads{}}, Checks: []check.Check{{
			ID: "web-replicas", Reason: "The chart scales web.", Scope: check.ScopeLive, Providers: []string{"fake"},
			Kind: &check.Rule{Agree: []string{"files", "live"}, Extractors: []check.NamedExtractor{
				{Name: "files", Extractor: replicas{text: "3"}},
				{Name: "live", Extractor: live},
			}},
		}}}, nil
	}
}

// A pending rule passes the run without --fail-on-pending and fails it, exit
// 1, with it; a run with no pending rule passes under the flag. The text
// report counts the pending rule and prints it with the reconciler's state.
// Planted breaks: the flag not reaching the engine; Report.Failed counting
// a pending rule whatever PendingFails says.
func TestFailOnPending(t *testing.T) {
	const state = "Application web applied 1a2b, an ancestor of HEAD 3c4d"
	for _, c := range []struct {
		name string
		live replicas
		args []string
		code int
		says string
	}{
		{"pending", replicas{"2", state}, nil, ExitOK, "0 errata, 0 unknown, 1 pending. Coverage: ran 1, skipped 0.\n"},
		{"pending, --fail-on-pending", replicas{"2", state}, []string{"--fail-on-pending"}, ExitErrata, "0 errata, 0 unknown, 1 pending. Coverage: ran 1, skipped 0. A pending rule fails this run.\n"},
		{"settled, --fail-on-pending", replicas{"3", state}, []string{"--fail-on-pending"}, ExitOK, "0 errata, 0 unknown. Coverage: ran 1, skipped 0.\n"},
	} {
		var out, errOut bytes.Buffer
		args := append([]string{"check", "--root", t.TempDir()}, c.args...)
		if code := execute(t.Context(), args, &out, &errOut, replicasLoader(c.live)); code != c.code || !strings.HasSuffix(out.String(), c.says) {
			t.Errorf("%s: exit %d, stdout\n%s\nstderr %q; want exit %d ending %q", c.name, code, out.String(), errOut.String(), c.code, c.says)
		}
		if c.live.text == "2" && (!strings.HasPrefix(out.String(), "PENDING web-replicas (live)\n") || !strings.Contains(out.String(), state)) {
			t.Errorf("%s: the pending rule is not printed with the reconciler's state:\n%s", c.name, out.String())
		}
	}
}
