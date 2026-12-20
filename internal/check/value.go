package check

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check/acted"
)

// Location is a place in a file of the repository: a path relative to the
// repository root, and a line counted from 1. It is where an extractor found
// a value, or where a check is written in the config file.
type Location struct {
	File string
	Line int
	// Outside marks a config file outside the repository, such as one given
	// with -c from another directory. File then names it as the user gave
	// it, which is no path from the root, so a report names the file and
	// places nothing in the repository.
	Outside bool
	// Missing marks a path where no file is: the place of an exists value
	// that is false. File names the path as the config wrote it, so a
	// message can name it, but a report that places a result in a file,
	// as SARIF does, does not place one there.
	Missing bool
}

// Inside reports whether l is a path inside the repository, as every
// value's location must be: not empty, not absolute, and with no .. that
// leaves the root, as Linux reads it and as Windows does (local). It reads
// no file, so a link is not followed.
func (l Location) Inside() bool {
	return !l.Outside && local(l.File, false) && local(l.File, true)
}

// OutsideOnWindows reports whether l is outside the repository only as
// Windows reads it: where a slash alone separates names and a drive means
// nothing, as on Linux, it is inside, but a backslash that climbs out or a
// drive such as C: puts it outside. Inside refuses it on every OS, and a
// message says why, since on Linux the file is in the repository.
func (l Location) OutsideOnWindows() bool {
	return !l.Outside && local(l.File, false) && !local(l.File, true)
}

// local reports whether p is a path that stays inside the root, read as
// text and the same on every OS. Without windows it reads p as Linux does: a
// slash separates two names, and a path that starts with one is absolute.
// With windows it reads p as Windows does: a backslash separates two names
// too, and a path is absolute when it starts with either, or when its first
// name, once . and .. are resolved, is a drive such as C: (C:x, ./C:x and
// a/../C:x alike). Both readings refuse a .. that leaves the root. Inside
// asks both, so a path that is absolute or climbs out under either is
// refused on every OS: a\b/../.. climbs out on Linux, and a\..\..\x on
// Windows. Nothing else is refused.
//
// It judges the ASCII separators, the ASCII dot and the ASCII drive
// letters alone. A name such as 1:x, which is no drive, passes, and so
// does a Unicode lookalike of . or /, such as U+2024 ONE DOT LEADER,
// U+2215 DIVISION SLASH or the fullwidth U+FF0F, which local reads as part
// of a name. A value's location is never opened, and a file: entry is
// opened only after filepath.IsLocal passes it on the OS that opens it, so
// neither escapes the repository.
//
// It is not filepath.IsLocal, which on Windows also refuses the names
// Windows keeps for devices (NUL, CON, PRN, AUX, COM1 and the like, with
// any extension), so a repository's aux.yaml would be outside it on Windows
// alone. A location is a name a report prints, and the rule never opens it;
// a reader that opens a file checks that file when it opens it.
func local(p string, windows bool) bool {
	sep := func(r rune) bool { return r == '/' || windows && r == '\\' }
	if p == "" || sep(rune(p[0])) {
		return false
	}
	depth := 0
	for _, n := range strings.FieldsFunc(p, sep) {
		if depth = depthAfter(n, depth, windows); depth < 0 {
			return false
		}
	}
	return true
}

// depthAfter is how deep below the root a path is after its name n, given
// depth before it; below 0 when n leaves the root, by .. or by a drive at
// the root on Windows.
func depthAfter(n string, depth int, windows bool) int {
	switch {
	case n == ".":
		return depth
	case n == "..":
		return depth - 1
	case windows && depth == 0 && isDrive(n):
		return -1
	}
	return depth + 1
}

// isDrive reports whether the name n starts with a drive, an ASCII letter
// and a colon, as C:x does.
func isDrive(n string) bool {
	return len(n) > 1 && n[1] == ':' && ('a' <= n[0] && n[0] <= 'z' || 'A' <= n[0] && n[0] <= 'Z')
}

// ActedOn reports whether a terminal or a viewer acts on r rather than
// showing it: a control character (C0, DEL and C1), such as a newline; a
// direction control (U+061C, U+200E, U+200F, U+202A to U+202E and U+2066
// to U+2069); or the line or paragraph separator, U+2028 and U+2029. It is
// the one set errata refuses in a path (HoldsControl) and in a version
// (core.CheckVersion), in a plugin entry's label (wire.CheckLabel), and
// that the reports escape (report.QuoteControls), so the guard and the
// escape cannot drift apart. The set is acted.On, which wire imports
// without check.
func ActedOn(r rune) bool {
	return acted.On(r)
}

// HoldsControl reports whether s holds a rune ActedOn names. A path that
// holds one is refused wherever errata meets it, in a config's file:, a
// glob's match and a value's location. A message or the text report would
// print a control character as it is, and a newline in a file's name would
// print a line that reads as an erratum or a verdict of its own. The text
// report escapes the other two, but a SARIF viewer decodes the JSON escape,
// so there a direction control could reorder the line a reviewer reads and
// a separator could break it.
func HoldsControl(s string) bool {
	return strings.ContainsFunc(s, ActedOn)
}

// String is l as a message names it: the file and the line, as f.yaml:3, or
// the file alone for a line below 1, which a value has when it holds for the
// file as a whole, such as whether the file exists.
func (l Location) String() string {
	if l.Line < 1 {
		return l.File
	}
	return l.File + ":" + strconv.Itoa(l.Line)
}

// Value is one value an extractor returned, in its string form, with the
// place it was found. A rule compares values; the text and SARIF reports
// point at their locations.
type Value struct {
	Text string
	At   Location
	// NotLiteral marks a value the file only computes, such as $(cmd) in a
	// shell script, ${{ expr }} in a CI file, a reference or a function
	// call: Text is what the file wrote, not what it evaluates to. A rule
	// never compares such a value as text. It is unknown, or, for an
	// extractor that skip_not_literal lists, it leaves the value out. The
	// zero value is literal, so a reader whose every value is literal never
	// sets it.
	NotLiteral bool
	// NotLiteralWhy is why a not literal value is one, for a reader that
	// knows a cause other than the file computing it, such as a gitops
	// value file whose source errata cannot tie to this repository; ""
	// for any other. The rule's message names it beside the value, in
	// place of that cause.
	NotLiteralWhy string
	// Key is the name the file sets the value under, such as API_PORT for
	// the line API_PORT=8080 of an env file, for a reader whose values
	// carry one; "" for any other. A report names it beside the location
	// (KeyNote).
	Key string
	// HasKey marks a value whose reader names its key, so the empty key,
	// which an env file line =x sets, prints as key "" and not as no key.
	HasKey bool
	// Condition is what must hold for a job to see the value, for a reader
	// that returns one value for each case a file chooses between, such as
	// a GitLab CI rule's "if $CI_COMMIT_TAG" or a parallel:matrix instance
	// "build: [a]"; "" for a value that always holds. A rule compares it as
	// any other value; a report names it beside the location
	// (ConditionNote).
	Condition string
	// Origin is the reader that found the value and the part of its file
	// the value holds for, for a value an env extractor returned, such as
	// `gitlab-ci job "deploy"` or `shell`; "" for any other. Its reader
	// quotes the file's text in it, so a report writes it as it is
	// (OriginNote).
	Origin string
	// Host is the host a live entry read the value on, for an entry that
	// reads each host of a list (by_host); "" for any other. A report
	// names it beside the location (HostNote).
	Host string
	// Data is the value whole, for an extractor that hands assert each
	// mapping its path selects (as: map); nil for a flat value. Text is
	// then Data's Show, cut at ShownBytes, for a message and a report.
	Data *Data
	// Shown is how a report names a value handed over whole, as the rule's
	// message shows it: Data after the rule's normalize, cut at ShownBytes.
	// The rule sets it in its result; an extractor leaves it "", and so
	// does the rule for a flat value, whose text a report quotes.
	Shown string
}

// Size is what v counts against the bounds on an extractor's values: one
// node and the bytes of its text, or the nodes and bytes of its Data.
func (v Value) Size() (nodes int, bytes int64) {
	if v.Data != nil {
		return v.Data.Size()
	}
	return 1, int64(len(v.Text))
}

// AnyText reports whether f holds for v's text, or for a key or a scalar
// of its Data: the Text of a value handed over whole is the map shown and
// cut, so a test of it would miss what lies past the cut.
func (v Value) AnyText(f func(string) bool) bool {
	if v.Data != nil {
		return v.Data.AnyText(f)
	}
	return f(v.Text)
}

// maxNote is the most bytes of a key or a condition a note quotes.
const maxNote = 64

// KeyNote is what a report writes after a value's location to name its
// key, such as ` key "API_PORT"`, cut as note says. It is "" for a value
// with no key.
func (v Value) KeyNote() string {
	if !v.HasKey && v.Key == "" {
		return ""
	}
	return note(" key ", v.Key)
}

// Notes are what a report writes after a value's location: its key, its
// origin and its condition, each "" when the value has none.
func (v Value) Notes() string {
	return v.HostNote() + v.KeyNote() + v.OriginNote() + v.ConditionNote()
}

// HostNote is what a report writes after a value's location to name the
// host it was read on, such as ` on host "nas1"`, cut as note says. It is
// "" for a value read on no host of a list.
func (v Value) HostNote() string {
	if v.Host == "" {
		return ""
	}
	return note(" on host ", v.Host)
}

// OriginNote is what a report writes after a value's location to name the
// reader and the part of the file it came from, such as
// ` from gitlab-ci job "deploy"`. It is "" for a value with no origin.
func (v Value) OriginNote() string {
	if v.Origin == "" {
		return ""
	}
	return " from " + v.Origin
}

// ConditionNote is what a report writes after a value's location to name
// its condition, such as ` when "if $CI_COMMIT_TAG"`, cut as note says. It
// is "" for a value with none.
func (v Value) ConditionNote() string {
	if v.Condition == "" {
		return ""
	}
	return note(" when ", v.Condition)
}

// note is label and s quoted. An s longer than maxNote is cut to its first
// maxNote bytes, back to the start of a character, and ends in "...".
func note(label, s string) string {
	if len(s) <= maxNote {
		return label + strconv.Quote(s)
	}
	n := maxNote
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return label + strconv.Quote(s[:n]) + "..."
}

// NoValue is the error an extractor returns when it found no value and
// can say where the value may be instead, such as a variable that only a
// GitLab project's settings could set. The rule treats it as an empty list,
// so allow_empty still decides, and names Reason when the extractor is
// unknown for it.
type NoValue struct {
	Reason string
}

func (e *NoValue) Error() string { return e.Reason }

// Unreached is the error of an extractor that could not reach the live
// system it reads at all, such as a cluster no kubeconfig names or one that
// refuses the read: Gap is why, as the provider gave it. The rule is then
// skipped with that gap, as a check whose provider is not installed is,
// rather than unknown, since the run lacked the system and found no fault.
type Unreached struct {
	Gap string
}

func (e *Unreached) Error() string { return e.Gap }

// Incomplete is the error of an extractor that read some of what it reads
// and not the rest, such as a live entry over a list of hosts that one of
// them did not answer: Values are what it read, each with its host, and
// Why names each part it could not read, or is "" when it read every
// part. Empty names the parts it read that gave no value, such as
// `1 of the 3 hosts: host "web2"`, or is "". The rule shows the values and
// is unknown with Why, never true, since the claim was not tested where
// the read failed; a part with no value makes it unknown as well, unless
// allow_empty lists the extractor, as an extractor that found no value at
// all does.
type Incomplete struct {
	Values []Value
	Why    string
	Empty  string
}

func (e *Incomplete) Error() string {
	switch {
	case e.Empty == "":
		return e.Why
	case e.Why == "":
		return "no value on " + e.Empty
	}
	return e.Why + "; no value on " + e.Empty
}

// Unsettled is the error of an extractor that read its values from a live
// system whose reconciler has not settled what it reads, such as an object
// Argo CD has not yet synced to the checked commit. Values are what the
// extractor read, and the rule compares them as it compares any other
// extractor's; State is the reconciler's state that leaves the drift
// unsettled, as the provider gave it. A live rule those values make false
// is pending instead, with State in its message, unless it is still false
// with them set aside; one they make true or unknown keeps that verdict,
// and a rule of any other scope ignores State (ADR 0032). Becomes is what
// such a false becomes: pending, its zero, or for a reconciler whose state
// cannot judge the drift a skip or an unknown (ADR 0034).
//
// Objects, set by an extractor that judges each object of its read alone,
// is the drift of each object whose reconciler has not settled it, by the
// file its values are at (Value.At.File); Becomes is then the furthest of
// them. A value at a file Objects does not name came from an object whose
// drift is an erratum, and the rule never sets it aside. Settled says the
// read holds such an object, which may have given no value at all. An
// Unsettled without Objects sets every value aside, at Becomes (ADR 0034,
// A read of several objects).
//
// Awaits says that every object whose drift is unknown is unknown only
// until its reconciler compares the checked commit, which the extractor
// has told the check of (Await): a rule unknown for those drifts alone
// waits on them (Awaiting).
type Unsettled struct {
	Values  []Value
	State   string
	Becomes Drift
	Objects map[string]Drift
	Settled bool
	Awaits  bool
}

// Drift is what a live rule becomes when values its reconciler has not
// settled make it false (Unsettled).
type Drift int

const (
	// DriftPending makes the rule pending: the reconciler will apply the
	// checked commit, or repair the drift, on its own.
	DriftPending Drift = iota
	// DriftSkipped skips the rule with State as its gap: the reconciler
	// runs a commit that is not the checked one or an ancestor of it, or
	// applies no repository that is this one, so the run cannot test the
	// claim.
	DriftSkipped
	// DriftUnknown makes the rule unknown: the object names a reconciler
	// errata could not read, so it cannot tell whether the drift will be
	// repaired.
	DriftUnknown
)

func (e *Unsettled) Error() string { return e.State }

// Refused is the error of an extractor whose live system refuses what the
// repository would have it do, such as an apply the API server refuses on
// a dry run, for a reason every retry meets again: Why is the system's
// word, naming the refused objects the extractor reads, as the provider
// gave it. The rule is then false, an erratum with Why as its message,
// whatever the others returned, since the claim is about what the system
// would hold there and the system will not hold it. An extractor returns
// it only of objects it reads: a refusal of others says nothing of them.
type Refused struct {
	Why string
}

func (e *Refused) Error() string { return e.Why }

// Extractor gets values from one place in the repository. An empty list is
// not an error: the rule decides whether finding nothing is unknown. An error
// means the extractor could not read its source, and the rule is unknown.
// Its kind tells beforehand what it returns and which extractors of its rule
// it reads (Description). ctx is the run's: an extractor that waits on
// something outside errata, as a plugin's process does, stops when it ends.
// A built in reader reads files in process under ADR 0003's bounds and
// ignores ctx.
type Extractor interface {
	Extract(ctx context.Context, root string) ([]Value, error)
	// ExtractWith is Extract given the values of each extractor its
	// Description's Reads names, which is how a rule runs it: their literal
	// values, after skip_not_literal, in the order they were found, with
	// the text the file holds, before normalize. A lowered value would miss
	// the text it came from, so a search that should ignore case says so
	// in its own pattern, with (?i). An extractor that reads no other
	// extractor's values ignores values and returns what Extract does.
	ExtractWith(ctx context.Context, root string, values map[string][]Value) ([]Value, error)
}
