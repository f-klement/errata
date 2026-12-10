package cli

import (
	"slices"
	"testing"

	"github.com/f-klement/errata/internal/check"
)

// selectable is a config of two repo checks and a live one, in an order
// that is not grouped by scope.
var selectable = []check.Check{
	{ID: "lint", Scope: check.ScopeRepo},
	{ID: "synced", Scope: check.ScopeLive},
	{ID: "docs", Scope: check.ScopeRepo},
}

func ids(checks []check.Check) []string {
	var out []string
	for _, c := range checks {
		out = append(out, c.ID)
	}
	return out
}

// A selection chooses the checks of the scopes --scope names that have an
// id --only names, each when given, in the config's order, and leaves out
// the rest; with neither flag it chooses every check and leaves out none.
// Planted breaks: --only and --scope joined by or; the order of the flags
// in place of the config's.
func TestSelectionChooses(t *testing.T) {
	cases := []struct {
		s       selection
		in, out []string
		flags   string
	}{
		{selection{}, []string{"lint", "synced", "docs"}, nil, ""},
		{selection{scopes: []string{"repo"}}, []string{"lint", "docs"}, []string{"synced"}, "--scope repo"},
		{selection{scopes: []string{"live", "repo"}}, []string{"lint", "synced", "docs"}, nil, "--scope live --scope repo"},
		{selection{only: []string{"docs", "lint", "docs"}}, []string{"lint", "docs"}, []string{"synced"}, "--only docs --only lint --only docs"},
		{selection{scopes: []string{"repo"}, only: []string{"docs"}}, []string{"docs"}, []string{"lint", "synced"}, "--scope repo --only docs"},
	}
	for _, c := range cases {
		in, out, err := c.s.chosen(selectable)
		if err != nil || !slices.Equal(ids(in), c.in) || !slices.Equal(ids(out), c.out) || c.s.String() != c.flags {
			t.Errorf("%q chose %v, left out %v, err %v; want %v and %v", c.s.String(), ids(in), ids(out), err, c.in, c.out)
		}
	}
}

// A selection that would choose nothing, or names what the config does not
// hold, is refused, and the message names what the config holds; an id
// given twice is named once. Planted breaks: each refusal removed, which
// runs no check, or the rest.
func TestSelectionRefuses(t *testing.T) {
	cases := []struct {
		s    selection
		want string
	}{
		{selection{scopes: []string{"bogus"}}, `--scope "bogus" is no scope: the scopes are repo, live and applied`},
		{selection{scopes: []string{"applied"}}, "--scope applied chooses no check: the config's checks are of scope repo and live"},
		{selection{scopes: []string{"applied", "applied"}}, "--scope applied chooses no check: the config's checks are of scope repo and live"},
		{selection{scopes: []string{"bogus"}, only: []string{"synced"}}, `--scope "bogus" is no scope: the scopes are repo, live and applied`},
		{selection{only: []string{"nope", "gone", "nope"}}, `--only names no check the config holds: "nope", "gone"; the config's checks are lint, synced, docs`},
		{selection{scopes: []string{"repo"}, only: []string{"synced"}}, "--only synced is a check of scope live, which --scope repo leaves out"},
		{selection{scopes: []string{"live", "applied"}, only: []string{"x"}}, "--scope applied chooses no check: the config's checks are of scope repo and live\n" +
			`--only names no check the config holds: "x"; the config's checks are lint, synced, docs`},
	}
	for _, c := range cases {
		in, out, err := c.s.chosen(selectable)
		if err == nil || err.Error() != c.want || in != nil || out != nil {
			t.Errorf("%q: chose %v, left out %v, err %v; want the refusal %q", c.s.String(), ids(in), ids(out), err, c.want)
		}
	}
	if _, _, err := (selection{scopes: []string{"live"}}).chosen(selectable[1:2]); err != nil {
		t.Errorf("a config of one live check refuses --scope live: %v", err)
	}
	if _, _, err := (selection{scopes: []string{"repo"}}).chosen(selectable[1:2]); err == nil || err.Error() != "--scope repo chooses no check: the config's checks are of scope live" {
		t.Errorf("a config of one live check under --scope repo: %v", err)
	}
}

// errata list prints the ids of required whose checks a selection chose,
// in required's order, and no list for a config without required. Planted
// break: the whole list printed.
func TestRequiredOfASelection(t *testing.T) {
	if got := requiredOf([]string{"docs", "synced", "lint"}, selectable[1:]); !slices.Equal(got, []string{"docs", "synced"}) {
		t.Errorf("required of a selection = %v, want [docs synced]", got)
	}
	if got := requiredOf(nil, selectable); got != nil {
		t.Errorf("required of a config without it = %v, want nil", got)
	}
}
