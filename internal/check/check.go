// Package check holds the domain model: a check, its scope and its result.
// It imports nothing from the rest of errata, so every other package can
// depend on it without a cycle.
package check

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Scope says what a check needs in order to run. See GLOSSARY.md.
type Scope string

// The three scopes, in the order of what they need: nothing, read access,
// read access plus a dry run.
const (
	ScopeRepo    Scope = "repo"
	ScopeLive    Scope = "live"
	ScopeApplied Scope = "applied"
)

// Scopes lists every scope, from the one that reads only the repository to
// the one that asks the running system what an apply would change.
var Scopes = []Scope{ScopeRepo, ScopeLive, ScopeApplied}

// known reports whether s is one of Scopes.
func (s Scope) known() bool { return slices.Contains(Scopes, s) }

// Check is one test of one claim. Its Kind makes it a program check, a rule
// or a generated check; Validate refuses a check with none, so every check
// the loader returns holds one, and errata list and the engine read Kind
// without asking whether it is nil.
type Check struct {
	ID     string
	Reason string
	Scope  Scope
	// Timeout bounds a program check's program and a generated check's
	// generator. A rule takes none.
	Timeout time.Duration
	Kind    Kind
	// At is where the check is written: the config file and the line its
	// entry starts on. The loader sets it; a line of 0 is not known.
	At Location
	// Witness names the fixtures, each a directory in WitnessDir, on which
	// the check must report false (ADR 0015). Every run runs the check on
	// each of them after its own run.
	Witness []string
	// InPlace keeps a program or generated check in the repository, alone,
	// where any other may run in a copy of the tree on the pool (ADR 0019).
	// A rule only reads and takes none.
	InPlace bool
	// Providers are the names of the plugins a live or applied check
	// needs, each errata-ext-<name>, which must each provide the operation
	// the scope needs (ADR 0023), in the order the config lists them. A
	// repo check names none, and only a rule of scope live names more than
	// one, each read by one of its live entries (ADR 0038).
	Providers []string
}

var idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidID reports whether id is lower-case letters and digits in words joined
// by single hyphens, the form Validate accepts. Such an id holds no slash, dot,
// space or leading hyphen, so it can be put into an argument of a command.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Validate returns every problem with c joined into one error, its kind's
// among them. A check that fails validation does not load.
func (c Check) Validate() error { return c.validate(true) }

// ValidateKeys returns every problem with the keys c holds whatever its
// kind: its id, reason, scope, timeout and witnesses. It is for a check
// whose kind was refused before it was built, such as a check whose entry
// wrote the keys of two kinds. Such a check holds no kind, and Validate
// would refuse it a second time as one with no run. A nil error does not
// make c loadable: only Validate says that.
func (c Check) ValidateKeys() error { return c.validate(false) }

// validate is Validate, which asks for the kind's problems too, and
// ValidateKeys, which does not. The errors keep the order of the keys.
func (c Check) validate(withKind bool) error {
	var errs []error
	if !ValidID(c.ID) {
		errs = append(errs, fmt.Errorf("id %q must be lower-case words joined by single hyphens", c.ID))
	}
	if strings.TrimSpace(c.Reason) == "" {
		errs = append(errs, errors.New("reason is required: say why the check exists and what breaks without it"))
	}
	if !c.Scope.known() {
		errs = append(errs, fmt.Errorf("scope %q must be one of repo, live, applied", c.Scope))
	} else if err := c.providerError(); err != nil {
		errs = append(errs, err)
	}
	if withKind {
		// ValidateKeys leaves the kind out, so only Validate asks for its
		// problems.
		errs = append(errs, c.kindErrors()...)
	}
	if c.Timeout < 0 {
		errs = append(errs, errors.New("timeout must not be negative"))
	}
	errs = append(errs, validateWitnesses(c)...)
	if len(errs) > 0 {
		return fmt.Errorf("check %q: %w", c.ID, errors.Join(errs...))
	}
	return nil
}

var providerPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// providerError is the problem with c's providers, for a known scope: one
// left out on a live or applied check, one a repo check names, a name no
// plugin can have, a name listed twice, and several on a check other than
// a rule of scope live, the one kind that reads each through an entry of
// its own (ADR 0038).
func (c Check) providerError() error {
	switch {
	case c.Scope == ScopeRepo && len(c.Providers) > 0:
		return errors.New("provider is for a live or applied check, which needs a plugin to reach the running system; a repo check reads only files")
	case c.Scope != ScopeRepo && len(c.Providers) == 0:
		return fmt.Errorf("provider is required on a check of scope %s: name the plugin that reaches the running system, such as provider: kubernetes for errata-ext-kubernetes", c.Scope)
	}
	if err := namesError(c.Providers); err != nil {
		return err
	}
	if _, rule := c.Kind.(*Rule); len(c.Providers) > 1 && (!rule || c.Scope != ScopeLive) {
		return fmt.Errorf("provider lists %d plugins, and only a rule of scope live reads more than one, each through its own live entries; name one", len(c.Providers))
	}
	return nil
}

// namesError is the problem with the providers names lists: a name no
// plugin can have, or one listed twice.
func namesError(names []string) error {
	for i, p := range names {
		switch {
		case !providerPattern.MatchString(p):
			return fmt.Errorf("provider %q must be a plugin's name: lower case ASCII letters, digits, _ and -, starting with a letter, at most 64 bytes", p)
		case slices.Contains(names[:i], p):
			return fmt.Errorf("provider lists %q twice", p)
		}
	}
	return nil
}

// ProviderNames is c's providers as a config writes them, joined by
// commas, or "" for a repo check.
func (c Check) ProviderNames() string { return strings.Join(c.Providers, ", ") }

// kindErrors are the problems with c's kind: none, a scope it refuses, and
// its own.
func (c Check) kindErrors() []error {
	if c.Kind == nil {
		return []error{errNoKind}
	}
	var errs []error
	if c.Scope.known() {
		// An unknown scope is refused once, by validate.
		if why := c.Kind.ScopeRefusal(c.Scope); why != "" {
			errs = append(errs, fmt.Errorf("scope %q: %s", c.Scope, why))
		}
	}
	return append(errs, c.Kind.Validate(c)...)
}

// Verdict is the result of a check that ran.
type Verdict string

const (
	// VerdictTrue means the claim holds.
	VerdictTrue Verdict = "true"
	// VerdictFalse means the claim is false. It goes into the errata.
	VerdictFalse Verdict = "false"
	// VerdictUnknown means the check could not evaluate. It is not an
	// erratum, since the claim was not shown false, but it fails the run: a
	// check that fails open lets a suite go green on a subset.
	VerdictUnknown Verdict = "unknown"
	// VerdictPending means a live rule found drift its reconciler has not
	// settled yet (check.Unsettled, ADR 0032). It is no erratum, since the
	// reconciler may still repair it, and it passes the run unless the
	// report's PendingFails is set.
	VerdictPending Verdict = "pending"
)

// Result is what one check produced. Exactly one of Verdict and Gap is set:
// a skipped check has no verdict, only its gap in the coverage.
type Result struct {
	Check   Check
	Verdict Verdict
	Message string
	// Note is what a rule that held says about how it held, such as an
	// agree rule with compare: semver that compared ranges alone. Only a
	// rule sets it: a program check's output is its Message, which the
	// text output prints only for a check that failed.
	Note string
	Gap  string
	// At is the place in the repository a result that is not a rule's
	// points at, such as the line where a generated file first differs
	// from what its generator prints. A File of "" is no place: a report
	// then points at the check in the config.
	At       Location
	Duration time.Duration
	// Extracted holds the raw values a rule evaluated, one entry per
	// extractor that ran without an error, in the order the rule ran them.
	// Rule.Normalized gives the form they were compared in. A program check
	// leaves it empty.
	Extracted []Extracted
	// Blamed is the value of Extracted that a false rule blames, where a
	// report points the erratum; nil when the rule blames none.
	Blamed *Blame
	// Witness is the fixture this result ran the check on, "" for the
	// check's own run. Its Verdict is the witness's: true when the check
	// reported false there, as it must, false, an erratum, when the check
	// held there, and unknown when it could not evaluate.
	Witness string
	// Awaits is what a pending result's reads wait on (Await), which
	// errata check --wait-for-reconciler prints, or an unknown result's
	// when it is unknown only until the reconcilers it names compare the
	// checked commit (Awaiting); nil for any other result.
	Awaits []Awaited
}

// Skipped reports whether the check did not run.
func (r Result) Skipped() bool { return r.Gap != "" }

// Awaiting reports whether errata check --wait-for-reconciler reads r
// again: r is pending, or unknown and waits on a reconciler (Awaits). A
// plain unknown, one that waits on no one, is final.
func (r Result) Awaiting() bool {
	return r.Verdict == VerdictPending || r.Verdict == VerdictUnknown && len(r.Awaits) > 0
}

// Failed reports whether r fails the run: an erratum or an unknown.
func (r Result) Failed() bool { return r.Verdict == VerdictFalse || r.Verdict == VerdictUnknown }

// Report is the output of one run.
type Report struct {
	Results []Result
	// SkipsFail makes a skipped check fail the run, as an unknown does, for
	// a CI gate that must not pass on checks that never ran. errata check
	// sets it with --fail-on-skip. Without it a skip only shows in the
	// coverage.
	SkipsFail bool
	// PendingFails makes a pending rule fail the run, for a deploy job that
	// must not pass while the reconciler has not settled. errata check sets
	// it with --fail-on-pending. Without it a pending rule passes.
	PendingFails bool
	// Selection names the flags that chose which of the config's checks
	// run, such as "--scope repo", and is "" when none did. NotSelected
	// holds the checks the selection left out, in the config's order. They
	// did not run and were not skipped, so Coverage does not count them and
	// SkipsFail never fails the run on one; each output names them, so a
	// run of a subset never reads as a run of the whole config.
	Selection   string
	NotSelected []Check
}

// FailingSkips counts the skipped checks that fail the run: every skip when
// SkipsFail is set, none otherwise. Each output reports these as failures,
// so its summary agrees with the exit code.
func (r Report) FailingSkips() int {
	if !r.SkipsFail {
		return 0
	}
	_, skipped := r.Coverage()
	return skipped
}

// FailingPending counts the pending results that fail the run: every one
// when PendingFails is set, none otherwise.
func (r Report) FailingPending() int {
	if !r.PendingFails {
		return 0
	}
	return len(r.Pending())
}

// Pending returns the results of live rules whose drift the reconciler has
// not settled.
func (r Report) Pending() []Result { return r.with(VerdictPending) }

// Awaiting returns the results errata check --wait-for-reconciler reads
// again (Result.Awaiting).
func (r Report) Awaiting() []Result {
	var out []Result
	for _, res := range r.Results {
		if res.Awaiting() {
			out = append(out, res)
		}
	}
	return out
}

// Errata returns the results whose claim the check showed to be false.
func (r Report) Errata() []Result { return r.with(VerdictFalse) }

// Unknowns returns the results of checks that could not evaluate.
func (r Report) Unknowns() []Result { return r.with(VerdictUnknown) }

// Failed reports whether the run fails: any erratum or any unknown, any
// skip when SkipsFail is set, and any pending result when PendingFails is.
func (r Report) Failed() bool {
	return len(r.Errata())+len(r.Unknowns())+r.FailingSkips()+r.FailingPending() > 0
}

func (r Report) with(v Verdict) []Result {
	var out []Result
	for _, res := range r.Results {
		if res.Verdict == v {
			out = append(out, res)
		}
	}
	return out
}

// Coverage counts the checks that ran and the checks that were skipped. A
// result on a witness is no check of its own, and WitnessesHeld counts it.
func (r Report) Coverage() (ran, skipped int) {
	for _, res := range r.Results {
		if res.Witness != "" {
			continue
		}
		if res.Skipped() {
			skipped++
		} else {
			ran++
		}
	}
	return ran, skipped
}
