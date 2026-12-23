// Package provider defines how errata talks to a live system. A provider is
// a plugin that speaks protocol 2 (ADR 0023), and a live or applied check
// names the one it needs. The engine asks Reach whether that provider is
// installed and has the operation the check's scope needs, so a check the
// run cannot reach is skipped by name instead of passing silently.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/check"
)

// Capabilities lists the operations a provider implements. See GLOSSARY.md
// for render, read and predict.
type Capabilities struct {
	Render  bool
	Read    bool
	Predict bool
}

// Reconciler is what a provider's read says of the reconciler that applies
// one object it read, such as the Argo CD Application that tracks it: the
// reconciler model's facts (ADR 0034). Kind, Namespace and Name name the
// reconciler. Unread, when set, is why the provider could not read it, such
// as no permission or an Application that is gone, and the other facts are
// then empty. Sources are the repositories it applies, each with the
// revision it applies from there. Automated says it syncs on its own,
// SelfHeals that it repairs a change made by hand, and Prunes that it
// deletes objects git no longer holds. Sync is the object's own sync
// status, Synced or OutOfSync, as the reconciler reports it; Phase is the
// phase of its last operation, such as Succeeded or Failed. AnyRevision
// says its auto-sync may count that operation as one of any revision, so
// as the checked commit's whatever revision it ran for, as Argo CD does
// for an Application with the annotation
// argocd.argoproj.io/manifest-generate-paths and for an operation that
// completed with no result. Interval is how often it reconciles, 0 where
// the provider cannot read it.
type Reconciler struct {
	Kind, Namespace, Name string
	Unread                string
	Sources               []ReconcilerSource
	Automated, SelfHeals  bool
	Prunes                bool
	Sync, Phase           string
	AnyRevision           bool
	Interval              time.Duration
}

// ReconcilerSource is one repository a reconciler applies: Repository, as
// the reconciler names it, Revision, the commit it applies from there,
// Operated, the commit its last operation ran for, "" when none did, and
// Compared, the commit it last compared the live objects with, "" when it
// does not say, of which its orphans are (Query.Orphans).
type ReconcilerSource struct {
	Repository, Revision, Operated, Compared string
}

// Provider is one kind of live system. Render turns files into the objects
// they describe, with no cluster and no network; a provider whose
// Capabilities say Render is false returns an error from it. A provider
// that predicts is a Predictor too. Read is sent by the plugin's own type
// (plugin.Provider) until a caller in core needs it here.
type Provider interface {
	Name() string
	Capabilities() Capabilities
	Render(ctx context.Context, src Source) ([]Object, error)
}

// File is one file a render reads: its path relative to the root, with /
// between names, as messages print it, and its bytes. errata reads the
// file, with the checks a reader's file gets, and a provider never opens one.
// A file of a FilesReader's reply may carry Marks: RFC 6901 pointers into
// its JSON document, each naming a value the provider cannot read for
// sure, which errata reads as not literal (Spans names where each is).
type File struct {
	Path  string
	Data  []byte
	Marks []string
}

// Setting is one of the provider's own settings for a render, such as a
// Helm release name or a values file, in the order the config writes them,
// since a later values file overrides an earlier one.
type Setting struct {
	Key, Value string
}

// Source is what one render reads. Dir is the directory to render, a Helm
// chart or a kustomization, relative to the root; Files are every file the
// render may read, under Dir or beside it, such as a kustomization's base.
// A file it would need that Files does not hold, such as a chart dependency
// not vendored under the chart's charts directory or a remote base, is not
// fetched: the render fails. MaxBytes bounds the work as an extractor
// entry's max_bytes does. Applied is set when errata sends the objects to
// the provider's predict next, and Predict are then that predict's
// settings, so the provider renders for where the objects are applied: a
// chart's namespace is the provider's to hold to the predict's, since the
// settings of both are its own (ADR 0026).
type Source struct {
	Dir      string
	Files    []File
	Settings []Setting
	MaxBytes int64
	Applied  bool
	Predict  []Setting
}

// Object is one object a render produced. File is the path of the Source
// file it came from, a chart's template or a kustomization's resource, and
// a value read from it is at that file's line 0, since a rendered line is
// not a line of the file. Doc is the object as YAML decodes it. NotLiteral
// marks an object the provider cannot vouch for, such as one a template
// wrote a random value or the time into: every value read from it is not
// literal (check.Value.NotLiteral). Marks, when NotLiteral is not set, are
// the RFC 6901 pointers into Doc of the values the provider cannot vouch
// for, such as a random annotation: a value read there is not literal, and
// one read elsewhere in the object may be (ADR 0041). Reconciler is what
// a read says of the reconciler that applies the object, nil when none
// does or the object came from a render or a predict.
type Object struct {
	File       string
	APIVersion string
	Kind       string
	Namespace  string
	Name       string
	Doc        map[string]any
	NotLiteral bool
	Marks      []string
	Reconciler *Reconciler
}

// Varies reports whether o holds any value the provider cannot vouch for:
// it is not literal, or it has marks.
func (o Object) Varies() bool { return o.NotLiteral || len(o.Marks) > 0 }

// Check holds the objects a render returned to src, as errata holds a
// plugin's values to its request: each object came from one of src's files
// and names its kind and name, the two fields every selector reads.
func (src Source) Check(objs []Object) error {
	return checkObjects("rendered", "render", src.Files, objs)
}

// Predictor is a provider that predicts: Predict asks the live system what
// it would store if the objects of p were applied, by a dry run, and
// returns those objects. errata never applies anything, and a Predictor
// never does: an apply that is not a dry run is a defect of the provider
// (ADR 0023). gap is set instead when the live system cannot be reached at
// all, such as no cluster configured or no permission, which skips the
// check that asked rather than making it unknown. err is a *Refused when
// the live system says it would refuse the apply of some of the objects,
// such as a change to a field it holds immutable, which makes false the checks that select one of those objects
// (ADR 0027).
type Predictor interface {
	Predict(ctx context.Context, p Prediction) (objs []Object, gap string, err error)
}

// Prediction is what one predict sends. Files are the objects an apply
// would send, each a file of YAML documents under the path of the file
// they came from: a manifest as the repository holds it, or a render's
// objects under the template or resource each came from. A predict never
// renders, so it reads no chart and no kustomization. Settings are the
// provider's own, such as the field manager of Kubernetes' dry run, and
// MaxBytes bounds the reply as Source's bounds a render's. Render are the
// settings of the render the files came from, none for manifests, so the
// provider can apply a chart where it was rendered for.
type Prediction struct {
	Files    []File
	Settings []Setting
	MaxBytes int64
	Render   []Setting
}

// Check holds the objects a predict returned to p as Source.Check holds a
// render's.
func (p Prediction) Check(objs []Object) error {
	return checkObjects("predicted", "predict", p.Files, objs)
}

// Refused is a predict's error when the live system says it would refuse
// the apply of Objects, each for a reason every apply of it meets again
// (ADR 0027). Source names who says so, such as "plugin kubernetes".
type Refused struct {
	Source  string
	Objects []Refusal
}

// Refusal is one object the live system would refuse to apply: the object
// as the predict was sent it, with no Doc, Index its place in its file,
// from 1, and Message the system's own words.
type Refusal struct {
	Object
	Index   int
	Message string
}

// Error names each refused object, one a line, with the system's message.
func (r *Refused) Error() string {
	return r.Source + " says the live system would refuse the apply:\n" + lines(r.Objects)
}

// lines are refusals, one a line: the file, the object's place there, its
// kind and name, and the system's message, as it wrote it.
func lines(refusals []Refusal) string {
	out := make([]string, len(refusals))
	for i, o := range refusals {
		out[i] = fmt.Sprintf("%s: object %d, %s %s: %s", o.File, o.Index, o.Kind, o.Name, o.Message)
	}
	return strings.Join(out, "\n")
}

// CheckRefused holds r to p as Check holds the objects a predict returned:
// each refused object came from one of p's files, at a place from 1, and
// names its kind and name.
func (p Prediction) CheckRefused(r *Refused) error {
	objs := make([]Object, len(r.Objects))
	for i, o := range r.Objects {
		if o.Index < 1 {
			return fmt.Errorf("refused object %d (%s %s) is at place %d of its file, and a place counts from 1", i+1, o.Kind, o.Name, o.Index)
		}
		objs[i] = o.Object
	}
	return checkObjects("refused", "predict", p.Files, objs)
}

// checkObjects holds objs, which the operation op returned, to files, the
// files it was sent: each object came from one of them and names its kind
// and name. what names the objects in a message.
func checkObjects(what, op string, files []File, objs []Object) error {
	paths := make(map[string]bool, len(files))
	for _, f := range files {
		paths[f.Path] = true
	}
	for i, o := range objs {
		if !paths[o.File] {
			return fmt.Errorf("%s object %d (%s %s) names the file %q, which the %s was not given", what, i+1, o.Kind, o.Name, o.File, op)
		}
		if o.Kind == "" || o.Name == "" {
			return fmt.Errorf("%s object %d from %s has no kind or no name", what, i+1, o.File)
		}
	}
	return nil
}

// Query is what one read selects in the live system: the objects of Kind,
// in the group and version APIVersion names when it is set, in Namespace,
// every namespace when it is "", and Name alone when it is set, as the k8s
// reader's object selects them in a manifest. MaxBytes bounds the reply as
// Source's does a render's. Orphans asks instead for the reconciler the
// query names, such as an Argo CD Application, and the objects it tracks
// in the live system that the revision it compared no longer holds: the
// reconciler first, with its own facts, then each orphan.
type Query struct {
	APIVersion string `json:"apiVersion,omitempty"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name,omitempty"`
	Orphans    bool   `json:"orphans,omitempty"`
	MaxBytes   int64  `json:"-"`
}

// Reader is a provider that reads objects from its live system. ReadObjects
// returns the objects q selects, each with File the path of the reply's
// file it came in, which names no file of the repository, or gap, why the
// system cannot be reached at all.
type Reader interface {
	ReadObjects(ctx context.Context, q Query) (objs []Object, gap string, err error)
}

// FilesReader is a provider that reads its live system by a spec of its
// own, as a live entry of a provider other than kubernetes names it.
// ReadFiles sends spec, the entry's object as the config wrote it, as the
// read's spec, unchanged, and returns the reply's files, each under a path
// the provider chose, which names no file of the repository, at most
// maxBytes in all; or gap, why the system cannot be reached at all.
type FilesReader interface {
	ReadFiles(ctx context.Context, spec json.RawMessage, maxBytes int64) (files []File, gap string, err error)
}

// SpecChecker is a provider that was asked at load whether it reads the
// object of each live entry that names it, under the reader that reads
// the reply (protocol 4's spec request). Checked is what it said of
// object under reader, the reader's key: refused, why it would not read
// it, which is a config error; failed, why errata could not ask, which
// makes the entry unknown when it runs. Both are nil for an object it
// takes, and for a provider errata cannot run, whose read says why. A
// plugin that provides read in protocol 2 or 3 refuses every object, since
// only protocol 4 asks.
type SpecChecker interface {
	Checked(object json.RawMessage, reader string) (refused, failed error)
}

// SpecAsker is a provider that can be asked while a rule runs whether it
// reads objects no load could carry: a live entry's object on each host
// another extractor of the rule gave. Ask sends the objects it was not
// asked about before in one spec request, keeps each result, so a read of
// an object it took runs as one the load took, and returns what it said:
// refused, its refusal of each object in order, nil for one it takes; and
// failed, why errata could not ask, which leaves refused nil.
type SpecAsker interface {
	Ask(ctx context.Context, objects []json.RawMessage, reader string) (refused []error, failed error)
}

// Check holds the objects a read returned to q: each names its kind and
// name, and those q names are q's. With Orphans, q names the first alone,
// and the orphans after it are of any kind (checkOrphans).
func (q Query) Check(objs []Object) error {
	if q.Orphans {
		return q.checkOrphans(objs)
	}
	for i, o := range objs {
		switch {
		case o.Kind == "" || o.Name == "":
			return fmt.Errorf("read object %d from %s has no kind or no name", i+1, o.File)
		case o.Kind != q.Kind, q.Namespace != "" && o.Namespace != q.Namespace, q.Name != "" && o.Name != q.Name:
			return fmt.Errorf("read object %d from %s is %s %s/%s, which the read did not select", i+1, o.File, o.Kind, o.Namespace, o.Name)
		}
	}
	return nil
}

// checkOrphans holds the objects a read of q's orphans returned to it: the
// reconciler q names first, as Check holds an object to its selector, then
// each orphan with a kind and a name. A read with no reconciler is
// refused, so it is never read as no orphans.
func (q Query) checkOrphans(objs []Object) error {
	if len(objs) == 0 {
		return fmt.Errorf("the read of the orphans of %s %s/%s returned no %s", q.Kind, q.Namespace, q.Name, q.Kind)
	}
	if err := (Query{APIVersion: q.APIVersion, Kind: q.Kind, Namespace: q.Namespace, Name: q.Name}).Check(objs[:1]); err != nil {
		return err
	}
	for i, o := range objs[1:] {
		if o.Kind == "" || o.Name == "" {
			return fmt.Errorf("read object %d from %s has no kind or no name", i+2, o.File)
		}
	}
	return nil
}

// Explained is a provider that says itself why it cannot run or what it
// lacks, as a plugin the lock pins or a check names does (plugin.Provider,
// which asserts that it is one). Reach takes its word over Capabilities,
// so the plugin host alone names plugins and the commands that install
// them.
type Explained interface {
	// Fault is why errata found the provider and cannot run it, or nil.
	Fault() error
	// Lacks is why the provider cannot do op, which the gap gives after
	// the operation, or "" when it can.
	Lacks(op string) string
}

// operations names each operation the scope of a check needs: none for
// repo, read for live, and predict for applied, which asks what an apply
// would produce and never applies.
var operations = map[check.Scope]string{
	check.ScopeRepo:    "",
	check.ScopeLive:    "read",
	check.ScopeApplied: "predict",
}

// has reports whether caps holds op, one of operations' values.
func (caps Capabilities) has(op string) bool {
	switch op {
	case "read":
		return caps.Read
	case "predict":
		return caps.Predict
	}
	return true
}

// names lists the operations caps holds, or says it holds none.
func (caps Capabilities) names() string {
	var ops []string
	for _, op := range []struct {
		name string
		has  bool
	}{{"render", caps.Render}, {"read", caps.Read}, {"predict", caps.Predict}} {
		if op.has {
			ops = append(ops, op.name)
		}
	}
	if len(ops) == 0 {
		return "none of render, read and predict"
	}
	return strings.Join(ops, ", ")
}

// Reach says whether a check of scope, which names the providers names
// (check.Check.Providers), can run with ps, the providers installed
// (ADR 0023). It returns the gap when it cannot: the operation the scope
// needs and each named plugin that would provide it and cannot, which the
// check is skipped with. fault is set instead when the check names a
// provider errata found and cannot run, such as a plugin whose build
// differs from its pin, whose Fault says so (Explained): the check is then
// unknown, since the run did not lack the system, and errata could not
// tell. A check of several providers (ADR 0038) runs only when each of
// them can: one that cannot leaves the rest half a comparison. A fault of
// any of them outweighs a gap of another, as an unknown fails the run and
// a skip does not.
func Reach(ps []Provider, names []string, scope check.Scope) (gap string, fault error) {
	op, known := operations[scope]
	if !known {
		return "unknown scope " + string(scope), nil
	}
	if op == "" {
		return "", nil
	}
	if len(names) == 0 {
		// A check the load would refuse, built by hand: no provider
		// named is no provider reached, never a check that runs.
		return gapOf(op, "the check names no provider"), nil
	}
	var whys []string
	var faults []error
	for _, name := range names {
		why, err := reachOne(ps, name, op)
		switch {
		case err != nil:
			faults = append(faults, err)
		case why != "":
			whys = append(whys, why)
		}
	}
	switch {
	case len(faults) > 0:
		return "", errors.Join(faults...)
	case len(whys) > 0:
		return gapOf(op, strings.Join(whys, "; and ")), nil
	}
	return "", nil
}

// reachOne is why the provider name cannot do op, of ps, the providers
// installed, or "", or its fault.
func reachOne(ps []Provider, name, op string) (string, error) {
	for _, p := range ps {
		if p.Name() == name {
			return reach(p, op)
		}
	}
	return "no provider named " + name + " was loaded", nil
}

// reach is why p, a provider a check names, cannot do op, the operation
// its scope needs: an Explained provider's own word, else what its
// Capabilities hold; or its fault.
func reach(p Provider, op string) (string, error) {
	if e, ok := p.(Explained); ok {
		if f := e.Fault(); f != nil {
			return "", f
		}
		return e.Lacks(op), nil
	}
	if caps := p.Capabilities(); !caps.has(op) {
		return "provider " + p.Name() + " provides " + caps.names(), nil
	}
	return "", nil
}

// gap is the gap of a check whose scope needs op, which no provider gives
// for why.
func gapOf(op, why string) string {
	return "no installed plugin provides " + op + ": " + why
}
