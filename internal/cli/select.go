package cli

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/f-klement/errata/internal/check"
)

// selection is what --scope and --only choose from a config: errata check
// runs the checks it chooses and errata list prints them. With neither flag
// it chooses every check. A flag that chooses nothing is refused, never read
// as a run of no checks, which would pass.
type selection struct {
	scopes []string
	only   []string
}

// add declares --scope and --only on cmd, whose verb, run or list, the help
// of each says, and what --only takes with the check: errata check runs
// its witnesses too.
func (s *selection) add(cmd *cobra.Command, verb, with string) {
	cmd.Flags().StringArrayVar(&s.scopes, "scope", nil, verb+" only the checks of `SCOPE`: repo, live or applied; repeatable")
	cmd.Flags().StringArrayVar(&s.only, "only", nil, verb+" only the check `ID`"+with+"; repeatable")
}

// String names the flags as given, "--scope repo --only a", or "" when
// none is.
func (s selection) String() string {
	var parts []string
	for _, sc := range s.scopes {
		parts = append(parts, "--scope "+sc)
	}
	for _, id := range s.only {
		parts = append(parts, "--only "+id)
	}
	return strings.Join(parts, " ")
}

// chosen is the checks s chooses from checks, in the config's order, and
// the ones it leaves out. It refuses a scope that is no scope, a scope no
// check of the config is of, an id no check has, and an id whose check
// --scope leaves out, naming what the config holds in each case.
func (s selection) chosen(checks []check.Check) (in, out []check.Check, err error) {
	if len(s.scopes) == 0 && len(s.only) == 0 {
		return checks, nil, nil
	}
	if err := errors.Join(append(s.scopeErrors(checks), s.onlyErrors(checks)...)...); err != nil {
		return nil, nil, err
	}
	for _, c := range checks {
		if s.chooses(c) {
			in = append(in, c)
		} else {
			out = append(out, c)
		}
	}
	return in, out, nil
}

// chooses reports whether c is of a scope --scope names and has an id
// --only names, each when the flag is given.
func (s selection) chooses(c check.Check) bool {
	return (len(s.scopes) == 0 || slices.Contains(s.scopes, string(c.Scope))) &&
		(len(s.only) == 0 || slices.Contains(s.only, c.ID))
}

// scopeErrors refuses each scope --scope names that is no scope, or that no
// check of checks is of.
func (s selection) scopeErrors(checks []check.Check) []error {
	held := heldScopes(checks)
	var errs []error
	for _, sc := range unique(s.scopes) {
		switch {
		case !slices.Contains(check.Scopes, check.Scope(sc)):
			errs = append(errs, fmt.Errorf("--scope %q is no scope: the scopes are repo, live and applied", sc))
		case !slices.Contains(held, sc):
			errs = append(errs, fmt.Errorf("--scope %s chooses no check: the config's checks are of scope %s", sc, andList(held)))
		}
	}
	return errs
}

// heldScopes is each scope a check of checks is of, in the order of
// check.Scopes.
func heldScopes(checks []check.Check) []string {
	var held []string
	for _, sc := range check.Scopes {
		if slices.ContainsFunc(checks, func(c check.Check) bool { return c.Scope == sc }) {
			held = append(held, string(sc))
		}
	}
	return held
}

// onlyErrors refuses the ids --only names that no check of checks has,
// in one error that names every id the config holds, and each id whose
// check is of a scope --scope does not name. An id is not judged against
// a --scope that is no scope, which scopeErrors refuses on its own.
func (s selection) onlyErrors(checks []check.Check) []error {
	var errs []error
	var unknown []string
	for _, id := range unique(s.only) {
		i := slices.IndexFunc(checks, func(c check.Check) bool { return c.ID == id })
		switch {
		case i < 0:
			unknown = append(unknown, strconv.Quote(id))
		case len(s.scopes) > 0 && allScopes(s.scopes) && !slices.Contains(s.scopes, string(checks[i].Scope)):
			errs = append(errs, fmt.Errorf("--only %s is a check of scope %s, which %s leaves out", id, checks[i].Scope, scopeFlags(s.scopes)))
		}
	}
	if len(unknown) > 0 {
		ids := make([]string, len(checks))
		for i, c := range checks {
			ids[i] = c.ID
		}
		errs = append(errs, fmt.Errorf("--only names no check the config holds: %s; the config's checks are %s", strings.Join(unknown, ", "), strings.Join(ids, ", ")))
	}
	return errs
}

// allScopes reports whether each of names is a scope.
func allScopes(names []string) bool {
	return !slices.ContainsFunc(names, func(n string) bool { return !slices.Contains(check.Scopes, check.Scope(n)) })
}

// scopeFlags is the --scope flags as given, "--scope repo --scope live".
func scopeFlags(scopes []string) string {
	return selection{scopes: scopes}.String()
}

// unique is names without a name it has before, in order.
func unique(names []string) []string {
	var out []string
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// andList joins names as a sentence does: "a, b and c".
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// requiredOf is the ids of required that a check of in has, in required's
// order: what errata list prints as the required list of a selection. The
// loader holds required to the config's ids, so an id of a check the
// selection left out is neither missing nor extra.
func requiredOf(required []string, in []check.Check) []string {
	if required == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(required), func(id string) bool {
		return !slices.ContainsFunc(in, func(c check.Check) bool { return c.ID == id })
	})
}
