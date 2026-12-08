package live

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/program"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/repourl"
)

// reconcile is the settling of a kubernetes entry: the reconciler model's
// verdict table, the same for every provider, applied to the facts the
// read reply gives each object (ADR 0034). Each object gets its own row
// (judge). An object no reconciler applies, or whose reconciler will not
// repair its drift, is settled: its values stay, and a false they give is
// an erratum. Each other object's drift goes in the judgement's objects,
// by the file of its values, so the rule sets aside only its values
// (check.Unsettled). The read's state joins those objects' states, each
// once, and its becomes is the furthest from false of them: an unknown
// before a skip before pending. A read with no unsettled object is
// settled whole, a zero judgement.
func reconcile(ctx context.Context, root string, objs []provider.Object) judgement {
	rows := make([]judgement, len(objs))
	kept := map[string]bool{}
	for i, o := range objs {
		rows[i] = judge(ctx, root, o)
		if rows[i].state == "" {
			kept[o.File] = true
		}
	}
	out := combined(objs, rows, kept)
	var waits []provider.Object
	for i, o := range objs {
		if d, ok := out.objects[o.File]; ok && (d == check.DriftPending || rows[i].awaits) {
			waits = append(waits, o)
		}
	}
	if len(waits) > 0 {
		awaited(ctx, root, waits)
	}
	return out
}

// combined is the judgement of a read of objs, whose rows are rows, from
// the objects' rows that are unsettled. An object that shares its file
// with one in kept, the files of the settled objects, is settled with it:
// its values cannot be told apart from an erratum's, so they stay. kept is
// a set, so a read of many objects costs one lookup an object. The read
// awaits its reconcilers when each of its unknown rows does, and it has
// one.
func combined(objs []provider.Object, rows []judgement, kept map[string]bool) judgement {
	out := judgement{objects: map[string]check.Drift{}, settled: len(kept) > 0}
	var states []string
	unknowns, awaiting := 0, 0
	for i, j := range rows {
		if j.state == "" || kept[objs[i].File] {
			continue
		}
		if !slices.Contains(states, j.state) {
			states = append(states, j.state)
		}
		out.objects[objs[i].File] = max(out.objects[objs[i].File], j.becomes)
		out.becomes = max(out.becomes, j.becomes)
		if j.becomes == check.DriftUnknown {
			unknowns++
			if j.awaits {
				awaiting++
			}
		}
	}
	if len(states) == 0 {
		return judgement{}
	}
	out.state = strings.Join(states, "; ")
	out.awaits = unknowns > 0 && awaiting == unknowns
	return out
}

// awaited tells the check of ctx (check.Await) of the reconciler of each
// of objs, the objects of a read whose own drift is pending or unknown
// until the reconciler compares the checked commit, which it waits on for
// the checked commit. An object no reconciler applies awaits
// nothing. A checked commit errata cannot read here was read by judge a
// moment before; failing now, it names nothing, and the verdict stands.
func awaited(ctx context.Context, root string, objs []provider.Object) {
	repo, err := check.Shared(ctx, repoKey{root, check.Base(ctx)}, func() (repository, error) { return readRepository(ctx, root) })
	if err != nil {
		return
	}
	for _, o := range objs {
		if o.Reconciler == nil {
			continue
		}
		check.Await(ctx, check.Awaited{Reconciler: nameOf(o.Reconciler), Commit: repo.checked()})
	}
}

// judge is the row of the verdict table that o's reconciler meets, for
// drift in o: none when no reconciler applies o, else an unknown when the
// provider could not read it, a skip when it applies no repository that is
// this one, and otherwise what the revision it applies from this one says
// (byRevision). A reconciler that names no repository for a source it
// syncs from, or no source at all, may sync from this one: that is an
// unknown, never the skip.
func judge(ctx context.Context, root string, o provider.Object) judgement {
	r := o.Reconciler
	if r == nil {
		return judgement{}
	}
	if r.Unread != "" {
		return judgement{state: fmt.Sprintf("%s, which %s %s names as its reconciler, cannot be read: %s", nameOf(r), o.Kind, o.Name, r.Unread), becomes: check.DriftUnknown}
	}
	repo, err := check.Shared(ctx, repoKey{root, check.Base(ctx)}, func() (repository, error) { return readRepository(ctx, root) })
	if err != nil {
		return judgement{state: fmt.Sprintf("%s applies %s %s, and errata cannot read the checked commit: %v", nameOf(r), o.Kind, o.Name, err), becomes: check.DriftUnknown}
	}
	src, ok := repo.source(r.Sources)
	if !ok && unnamed(r.Sources) {
		return judgement{state: nameOf(r) + " reports no repository for what it syncs from, so errata cannot tell whether it applies this one", becomes: check.DriftUnknown}
	}
	if !ok {
		return judgement{state: fmt.Sprintf("%s syncs from %s, and none of them is this repository, %s", nameOf(r), repositories(sourcesOf(r.Sources)), repositories(repo.remotes)), becomes: check.DriftSkipped}
	}
	return byRevision(ctx, root, repo, *r, src)
}

// byRevision is the row of the verdict table that r meets by src, the
// source of r that is this repository: a last operation for the checked
// commit that failed (false), no revision applied that r reports
// (unknown), the checked commit applied (atChecked), an ancestor of it
// (pending, or unknown where r may count its last operation as the checked
// commit's: lastCounts), or another commit (skipped). The failed operation
// comes first: a sync of the checked commit that failed leaves the
// revision r applied behind it, and that drift is no one's to repair. A
// revision r does not report is no commit errata can place, and may be the
// checked one or an ancestor of it, so it is never the skip.
func byRevision(ctx context.Context, root string, repo repository, r provider.Reconciler, src provider.ReconcilerSource) judgement {
	if strings.EqualFold(src.Operated, repo.commit) && (r.Phase == "Failed" || r.Phase == "Error") {
		return judgement{}
	}
	if src.Revision == "" {
		return judgement{state: fmt.Sprintf("%s reports no revision it applied from this repository, so errata cannot place it against the checked commit %s", nameOf(&r), repo.checked()), becomes: check.DriftUnknown}
	}
	if strings.EqualFold(src.Revision, repo.commit) {
		return atChecked(ctx, root, repo, r, src)
	}
	p, err := check.Shared(ctx, ancestorKey{root, repo.commit, src.Revision}, func() (placing, error) {
		ancestor, why, err := repo.ancestor(ctx, root, src.Revision)
		return placing{ancestor, why}, err
	})
	ancestor, why := p.ancestor, p.why
	switch {
	case err != nil:
		return judgement{state: fmt.Sprintf("%s applied %s, and errata cannot tell whether it is an ancestor of the checked commit %s: %v", nameOf(&r), src.Revision, repo.checked(), err), becomes: check.DriftUnknown}
	case ancestor:
		applied := fmt.Sprintf("%s applied %s, an ancestor of the checked commit %s", nameOf(&r), src.Revision, repo.checked())
		if how := lastCounts(repo, r, src); how != "" {
			return counted(ctx, root, repo, src, applied, how)
		}
		return judgement{state: applied, becomes: check.DriftPending}
	}
	return judgement{state: fmt.Sprintf("%s applied %s, which is neither the checked commit %s nor an ancestor of it%s", nameOf(&r), src.Revision, repo.checked(), why), becomes: check.DriftSkipped}
}

// atChecked is the row of r, which applied the checked commit from src:
// drift is pending only when r reports the object OutOfSync and
// self-heals, since it repairs that on its own, and unknown where r may
// count a failed last operation as the checked commit's (lastCounts). An
// object r reports Synced holds a field git does not write or r ignores,
// and a reconciler that does not sync and self-heal on its own leaves the
// drift: each is an erratum.
func atChecked(ctx context.Context, root string, repo repository, r provider.Reconciler, src provider.ReconcilerSource) judgement {
	if r.Sync != "OutOfSync" || !r.Automated || !r.SelfHeals {
		return judgement{}
	}
	applied := fmt.Sprintf("%s applied the checked commit %s and self-heals", nameOf(&r), repo.checked())
	if how := lastCounts(repo, r, src); how != "" {
		return counted(ctx, root, repo, src, applied, how)
	}
	return judgement{state: applied + ", and the object is out of sync", becomes: check.DriftPending}
}

// lastCounts is how the last operation of r ended, from src, when r may
// count it as the checked commit's whatever revision it ran for
// (provider.Reconciler.AnyRevision), and then never syncs again on its
// own: it failed, or it succeeded and r does not self-heal (argo-cd
// v3.7.0 controller/appcontroller.go, autoSync after alreadyAttemptedSync).
// It is "" for a reconciler that does not, for an operation of the checked
// commit itself, which byRevision judges, and for any other phase, such as
// an operation still running or none at all, after which r syncs.
func lastCounts(repo repository, r provider.Reconciler, src provider.ReconcilerSource) string {
	if !r.AnyRevision || strings.EqualFold(src.Operated, repo.commit) {
		return ""
	}
	switch {
	case r.Phase == "Failed" || r.Phase == "Error":
		return "failed"
	case r.Phase == "Succeeded" && !r.SelfHeals:
		return "succeeded, and it does not self-heal"
	}
	return ""
}

// counted is the row of a reconciler that may count its last operation,
// from src, which ended as how (lastCounts), as the checked commit's: the
// drift is unknown, since errata cannot tell whether it does and never
// syncs again, or syncs the checked commit. applied says what it applied.
// While it has not compared the checked commit, its last comparison of an
// ancestor of it, it decides that at its next comparison, so the row
// awaits it (judgement.awaits).
func counted(ctx context.Context, root string, repo repository, src provider.ReconcilerSource, applied, how string) judgement {
	op := "its last operation"
	if src.Operated != "" {
		op += ", for " + src.Operated + ","
	}
	j := judgement{state: fmt.Sprintf("%s, and %s %s, which it may count as an operation of the checked commit and then not sync again on its own, so errata cannot tell whether it will", applied, op, how), becomes: check.DriftUnknown}
	if src.Compared == "" || strings.EqualFold(src.Compared, repo.commit) {
		return j
	}
	p, err := check.Shared(ctx, ancestorKey{root, repo.commit, src.Compared}, func() (placing, error) {
		ancestor, why, err := repo.ancestor(ctx, root, src.Compared)
		return placing{ancestor, why}, err
	})
	if err == nil && p.ancestor {
		j.state += "; it last compared " + src.Compared + ", and has not compared the checked commit yet"
		j.awaits = true
	}
	return j
}

// nameOf names r in a message: its kind, namespace and name.
func nameOf(r *provider.Reconciler) string {
	if r.Namespace == "" {
		return r.Kind + " " + r.Name
	}
	return r.Kind + " " + r.Namespace + "/" + r.Name
}

// unnamed reports whether srcs hold no source, or one with no repository.
func unnamed(srcs []provider.ReconcilerSource) bool {
	return len(srcs) == 0 || slices.ContainsFunc(srcs, func(s provider.ReconcilerSource) bool { return s.Repository == "" })
}

// repositories lists urls for a message, each without its user and
// password (redacted), or says there is none.
func repositories(urls []string) string {
	if len(urls) == 0 {
		return "no repository"
	}
	out := make([]string, len(urls))
	for i, u := range urls {
		out[i] = redacted(u)
	}
	return strings.Join(out, ", ")
}

// redacted is url without the user and password its authority may hold,
// in a URL or an scp-like address: a CI checkout's remote holds the job's
// token, as gitlab-ci-token:<token>@host, and a message goes into reports
// that are kept and uploaded. Each URL errata prints in a message goes
// through it.
func redacted(url string) string {
	scheme, rest, ok := strings.Cut(url, "://")
	if !ok {
		scheme, rest = "", url
	}
	end := strings.IndexByte(rest, '/')
	if !ok {
		// An scp-like address, user@host:path, ends its authority at the :.
		if colon := strings.IndexByte(rest, ':'); colon >= 0 && (end < 0 || colon < end) {
			end = colon
		}
	}
	if end < 0 {
		end = len(rest)
	}
	at := strings.LastIndexByte(rest[:end], '@')
	if at < 0 {
		return url
	}
	if ok {
		return scheme + "://" + rest[at+1:]
	}
	return rest[at+1:]
}

// sourcesOf are the repositories of srcs.
func sourcesOf(srcs []provider.ReconcilerSource) []string {
	out := make([]string, len(srcs))
	for i, s := range srcs {
		out[i] = s.Repository
	}
	return out
}

// repoKey keys the repository a run reads at root with the diff base base
// (check.Shared).
type repoKey struct{ root, base string }

// ancestorKey keys where a run placed rev against the checked commit
// commit of the repository at root (check.Shared): every object a read
// holds at one revision, and a read the run repeats, asks git once.
type ancestorKey struct{ root, commit, rev string }

// placing is what repository.ancestor said of a revision: whether it is
// an ancestor of the checked commit, and why it is not.
type placing struct {
	ancestor bool
	why      string
}

// repository is what the verdict table reads of the repository errata runs
// in: commit, the checked commit, which is the diff base when the run has
// one and HEAD otherwise, as from says, and remotes, the URL of each of its
// remotes.
type repository struct {
	commit, from string
	remotes      []string
}

// checked names the checked commit and which of the two it is.
func (r repository) checked() string {
	return r.commit + " (" + r.from + ")"
}

// The bounds on each git errata runs for the verdict table.
const (
	gitTimeout = 30 * time.Second
	gitBound   = 1 << 20
)

// readRepository reads the checked commit and the remotes of the
// repository at root: the diff base of ctx's run, else HEAD.
func readRepository(ctx context.Context, root string) (repository, error) {
	repo := repository{commit: check.Base(ctx), from: "the diff base"}
	if repo.commit == "" {
		head, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return repository{}, err
		}
		repo.commit, repo.from = head, "HEAD"
	}
	urls, err := git(ctx, root, "config", "--get-regexp", `^remote\..*\.url$`)
	if err != nil && !exited(err, 1) {
		return repository{}, err
	}
	for line := range strings.Lines(urls) {
		if _, url, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			repo.remotes = append(repo.remotes, url)
		}
	}
	return repo, nil
}

// source is the source of srcs whose repository is one of r's remotes, as
// Argo CD compares them (repourl.Normal), and whether there is one.
func (r repository) source(srcs []provider.ReconcilerSource) (provider.ReconcilerSource, bool) {
	for _, s := range srcs {
		for _, remote := range r.remotes {
			if repourl.Normal(s.Repository) == repourl.Normal(remote) {
				return s, true
			}
		}
	}
	return provider.ReconcilerSource{}, false
}

// ancestor reports whether rev is an ancestor of the checked commit. A
// rev that is no commit sha, or that the checkout does not have, is none,
// and so is one git finds no ancestor; why ends the message of each, with
// what errata can say of the commit the cluster runs. A shallow clone may
// have cut the history between the two, and then why says that in place of
// "a later or an unrelated commit". A git that fails otherwise is err.
func (r repository) ancestor(ctx context.Context, root, rev string) (bool, string, error) {
	const elsewhere = ": the cluster runs a later or an unrelated commit"
	if !isSHA(rev) {
		return false, elsewhere, nil
	}
	present, err := has(ctx, root, rev)
	if err != nil {
		return false, "", err
	}
	if !present {
		return false, ", and this checkout does not have it (a shallow clone leaves old commits out)", nil
	}
	_, err = git(ctx, root, "merge-base", "--is-ancestor", rev, r.commit)
	if err == nil {
		return true, "", nil
	}
	if !exited(err, 1) {
		return false, "", err
	}
	shallow, err := git(ctx, root, "rev-parse", "--is-shallow-repository")
	switch {
	case err != nil:
		return false, "", err
	case shallow == "true":
		return false, ", as far as this checkout shows: it is a shallow clone, whose history may be cut between the two", nil
	}
	return false, elsewhere, nil
}

// has reports whether the checkout at root has the commit rev. A git that
// fails otherwise than by not finding it is err.
func has(ctx context.Context, root, rev string) (bool, error) {
	_, err := git(ctx, root, "cat-file", "-e", rev+"^{commit}")
	switch {
	case err == nil:
		return true, nil
	case exited(err, 1, 128):
		return false, nil
	}
	return false, err
}

// exited reports whether err is a git that exited on its own with one of
// codes.
func exited(err error, codes ...int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && slices.Contains(codes, exit.ExitCode())
}

// isSHA reports whether s is a full SHA-1 or SHA-256 object name, so it
// reaches git as a commit and never as an option.
func isSHA(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

// git runs git with args in root, bounded, and returns its output trimmed,
// or its error: an *exec.ExitError for a git that exited on its own.
func git(ctx context.Context, root string, args ...string) (string, error) {
	s := program.Git(root, args...)
	s.Timeout, s.Bound = gitTimeout, gitBound
	p := program.Run(ctx, s)
	if p.Err != nil && (p.Cancelled || p.TimedOut || p.OverBound != "") {
		return "", fmt.Errorf("git %s did not finish: %w", args[0], p.Err)
	}
	return strings.TrimSpace(string(p.Stdout)), p.Err
}
