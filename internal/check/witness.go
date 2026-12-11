package check

import (
	"context"
	"fmt"
	"path"
	"strings"
)

// WitnessDir is where a check's witnesses live, relative to the
// repository root and written with slashes: each fixture is a directory
// below it, named as the check's witness key names it (ADR 0015). The
// globs and walks of a run pass over every directory of this name, so no
// planted break reads as a claim of the repository.
const WitnessDir = ".errata/witness"

// MaxWitnesses is the most fixtures one check may name.
const MaxWitnesses = 8

// WitnessesIn reports whether the directory name in the directory parent
// is a directory of witnesses: witness in .errata, each name in any case.
// macOS and Windows open .Errata/Witness as .errata/witness, so a fixture
// spelt that way runs as a witness there; every OS passes over it, so one
// repository reads the same everywhere.
func WitnessesIn(parent, name string) bool {
	return strings.EqualFold(parent, ".errata") && strings.EqualFold(name, "witness")
}

// Witnessed reports whether path, relative to a root and written with
// slashes, is in a directory of witnesses (WitnessesIn), wherever that is.
// A glob of a run leaves such a path out, as a walk does not enter the
// directory.
func Witnessed(p string) bool {
	prev, rest := "", p
	for {
		seg, after, below := strings.Cut(rest, "/")
		if !below {
			return false
		}
		if WitnessesIn(prev, seg) {
			return true
		}
		prev, rest = seg, after
	}
}

// Fixture is the directory of the witness name, relative to the
// repository root and written with slashes.
func Fixture(name string) string { return path.Join(WitnessDir, name) }

// validateWitnesses returns every problem with c's witness key: at most
// MaxWitnesses names, each an id as ValidID takes it, so it is one segment
// with no dot, slash or space, none named twice, on a check of scope repo
// or a live rule (witnessScope). An empty key is the loader's to refuse, since a check cannot tell it
// from one that names none.
func validateWitnesses(c Check) []error {
	if len(c.Witness) == 0 {
		return nil
	}
	var errs []error
	if err := witnessScope(c); err != nil {
		errs = append(errs, err)
	}
	if len(c.Witness) > MaxWitnesses {
		errs = append(errs, fmt.Errorf("witness names %d fixtures, over the limit of %d; a fixture may plant more than one break", len(c.Witness), MaxWitnesses))
	}
	named := map[string]bool{}
	for _, w := range c.Witness {
		if !ValidID(w) {
			errs = append(errs, fmt.Errorf("witness %q must be lower-case words joined by single hyphens, the name of a directory in %s", w, WitnessDir))
			continue
		}
		if named[w] {
			errs = append(errs, fmt.Errorf("witness names %q twice", w))
		}
		named[w] = true
	}
	return errs
}

// witnessScope refuses a witness on c unless c is of scope repo or a rule
// of scope live. A fixture stands in for a live system only through the
// replies a live rule's entries read (ReplyDir): a program check of scope
// live reaches the system itself, and an applied check asks a predict,
// whose reply depends on what it is sent, so no recorded reply stands in
// for either (ADR 0037).
func witnessScope(c Check) error {
	_, rule := c.Kind.(*Rule)
	switch {
	case c.Scope == ScopeRepo, c.Scope == ScopeLive && rule:
		return nil
	case c.Scope == ScopeLive:
		return fmt.Errorf("witness on scope %q: a program check reaches the live system itself, so no fixture can stand in for it; only a rule of scope live, whose live entries read a reply a fixture records, or a check of scope repo names one", c.Scope)
	}
	return fmt.Errorf("witness on scope %q: a predict's reply depends on what errata sends it, so no fixture can stand in for it; only a rule of scope live, whose live entries read a reply a fixture records, or a check of scope repo names one", c.Scope)
}

// realRootKey is the context key of a witness's run.
type realRootKey struct{}

// OnWitness is ctx for a run of a check on a witness. The runner is given
// the fixture as its root, and real is the repository's root: a program
// starts there, and a glob reads its index, cut to the fixture's files.
func OnWitness(ctx context.Context, real string) context.Context {
	return context.WithValue(ctx, realRootKey{}, real)
}

// RealRoot is the repository's root on a run of a witness, which ctx holds,
// and false on any other run, whose root is the repository's.
func RealRoot(ctx context.Context) (string, bool) {
	real, ok := ctx.Value(realRootKey{}).(string)
	return real, ok
}

// WorkDir is the directory a program of a check starts in when the
// runner is given root: the repository's root, also on a witness's run,
// whose root is the fixture, so a run such as [python3, scripts/x.py]
// finds its script as on any run.
func WorkDir(ctx context.Context, root string) string {
	if real, ok := RealRoot(ctx); ok {
		return real
	}
	return root
}

// Name is how a report names r: the check's id, and for a result on a
// witness the fixture after it, as id [witness name].
func (r Result) Name() string {
	if r.Witness == "" {
		return r.Check.ID
	}
	return fmt.Sprintf("%s [witness %s]", r.Check.ID, r.Witness)
}

// WitnessesHeld counts the witnesses on which their check reported false,
// as it must.
func (r Report) WitnessesHeld() (held, ran int) {
	for _, res := range r.Results {
		if res.Witness == "" {
			continue
		}
		ran++
		if res.Verdict == VerdictTrue {
			held++
		}
	}
	return held, ran
}
