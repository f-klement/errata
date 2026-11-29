package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/program"
	"github.com/f-klement/errata/internal/report"
)

// The diff base is the commit the change under check starts from: the range
// is base...HEAD, what HEAD changed since its merge base with the base. That
// is the change alone when the base is the commit HEAD was built on: the
// branch's merge base when HEAD is the branch's own commit, or the first
// parent when HEAD merges the change onto its target, as a GitLab merged
// results pipeline and a merge train check out. A branch's tip that moved
// on since gives the same range only in the first case. errata check takes
// the base from --base, or else from the CI system it runs in, by
// baseSources. No check reads it yet; the applied scope will.

// baseSource is one CI system's way of naming the diff base.
type baseSource struct {
	// vars are the environment variables the source reads. detect sees
	// these and no other, so errata reads no variable this table does not
	// name.
	vars []string
	// detect is the revision vars name. A zero baseRev with no error says
	// they name none; an error says they name one errata cannot use.
	detect func(env map[string]string) (baseRev, error)
}

// baseSources is every source of a detected base, in the order errata
// tries them. The first that names a base decides, even when errata
// cannot use what it names: errata never falls back to another.
var baseSources = []baseSource{
	{vars: []string{glEvent, glPipelineBase, glTarget, glDiffBase}, detect: gitlabBase},
	{vars: []string{"GITHUB_EVENT_NAME", "GITHUB_EVENT_PATH"}, detect: githubBase},
	{vars: []string{"CHANGE_TARGET"}, detect: jenkinsBase},
}

// baseRev is a revision a source names, before git resolves it.
type baseRev struct {
	from  string // where it came from, as the user sees it: --base, or a variable
	ref   string // what git resolves: the sha, --base's text, or the remote branch
	fetch string // the command that brings ref into a shallow clone; "" when none is known
	sha   bool   // ref is a full sha, which git must resolve to itself
}

// maxEvent is the most bytes errata reads of a GitHub event payload, more
// than the 25 MB GitHub caps a webhook payload at.
const maxEvent = 25 << 20

// baseTimeout bounds the git that resolves the base, and baseBound its
// output on each stream.
const (
	baseTimeout = time.Minute
	baseBound   = 4096
)

// githubKinds are the GitHub events whose payload names a base sha, each
// with the field that names it. A push names none: its before is the
// branch's last tip, not the start of a change. Nor does
// pull_request_target, though its payload has the pull request's base: the
// run checks out the default branch's tip, not the pull request, so the
// range would hold none of the change.
var githubKinds = map[string]func(githubEvent) string{
	"pull_request":                prBase,
	"pull_request_review":         prBase,
	"pull_request_review_comment": prBase,
	"merge_group":                 func(e githubEvent) string { return e.MergeGroup.BaseSHA },
}

// githubEvent is the part of a GitHub event payload that names a base.
type githubEvent struct {
	PullRequest struct {
		Base struct {
			SHA string `json:"sha"`
		} `json:"base"`
	} `json:"pull_request"`
	MergeGroup struct {
		BaseSHA string `json:"base_sha"`
	} `json:"merge_group"`
}

func prBase(e githubEvent) string { return e.PullRequest.Base.SHA }

// GitLab's variables that name a base, from its page of predefined CI/CD
// variables.
const (
	// glEvent is the kind of merge request pipeline: detached, merged_result
	// or merge_train.
	glEvent = "CI_MERGE_REQUEST_EVENT_TYPE"
	// glPipelineBase is "the SHA of the target branch commit that the
	// pipeline is based on", in every kind, behind a feature flag.
	glPipelineBase = "CI_MERGE_REQUEST_PIPELINE_BASE_SHA"
	// glTarget is set only where HEAD merges the change onto its target, a
	// merged results pipeline or a merge train, and names the commit the
	// merge is built on, its first parent: GitLab's pipeline.target_sha,
	// which glPipelineBase takes first too.
	glTarget = "CI_MERGE_REQUEST_TARGET_BRANCH_SHA"
	// glDiffBase is the merge request's merge base, the base of a detached
	// pipeline, whose HEAD is the source branch's commit.
	glDiffBase = "CI_MERGE_REQUEST_DIFF_BASE_SHA"
)

// gitlabBase is the commit a merge request pipeline's HEAD was built on.
// In a merged results pipeline or a merge train HEAD is a merge, and the
// merge base would count the target branch's commits since as the
// change's, so errata takes no base there rather than that one.
func gitlabBase(env map[string]string) (baseRev, error) {
	for _, v := range []string{glPipelineBase, glTarget} {
		if env[v] != "" {
			return shaBase(v, env[v])
		}
	}
	if kind := env[glEvent]; kind == "merged_result" || kind == "merge_train" {
		return baseRev{}, fmt.Errorf("%s is %s, and neither %s nor %s names the commit HEAD merges onto; %s, the merge base, would count the target branch's commits since as the change's",
			glEvent, kind, glPipelineBase, glTarget, glDiffBase)
	}
	if env[glDiffBase] == "" {
		return baseRev{}, nil
	}
	return shaBase(glDiffBase, env[glDiffBase])
}

// githubBase is the base sha of the event GitHub Actions runs for, read
// from its payload when the event is of a kind that names one.
func githubBase(env map[string]string) (baseRev, error) {
	kind := env["GITHUB_EVENT_NAME"]
	field, ok := githubKinds[kind]
	if !ok {
		return baseRev{}, nil
	}
	path := env["GITHUB_EVENT_PATH"]
	if path == "" {
		return baseRev{}, fmt.Errorf("GITHUB_EVENT_NAME is %s, and GITHUB_EVENT_PATH names no payload", kind)
	}
	event, err := readEvent(path, maxEvent)
	if err != nil {
		return baseRev{}, err
	}
	return shaBase("GITHUB_EVENT_PATH ("+kind+")", field(event))
}

// readEvent decodes the payload at path, refusing one of more than limit
// bytes.
func readEvent(path string, limit int64) (githubEvent, error) {
	var event githubEvent
	f, err := os.Open(path)
	if err != nil {
		return event, fmt.Errorf("GITHUB_EVENT_PATH: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return event, fmt.Errorf("GITHUB_EVENT_PATH: %w", err)
	}
	if int64(len(data)) > limit {
		return event, fmt.Errorf("GITHUB_EVENT_PATH: %s holds more than %d bytes", path, limit)
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return event, fmt.Errorf("GITHUB_EVENT_PATH: %s: %w", path, err)
	}
	return event, nil
}

// jenkinsBase is the branch a Jenkins multibranch build of a change
// targets. CHANGE_TARGET names a branch, not a commit, so the base is that
// branch as the checkout fetched it from origin, never a local branch of the
// same name, which may be stale or absent. A value git would not take for a
// branch name is refused, so no revision expression such as main^{tree}
// reaches git.
func jenkinsBase(env map[string]string) (baseRev, error) {
	branch := env["CHANGE_TARGET"]
	if branch == "" {
		return baseRev{}, nil
	}
	if !isBranch(branch) {
		return baseRev{}, fmt.Errorf("CHANGE_TARGET names %s, which git takes for no branch name", branch)
	}
	ref := "refs/remotes/origin/" + branch
	return baseRev{from: "CHANGE_TARGET", ref: ref, fetch: fetchCmd("+refs/heads/" + branch + ":" + ref)}, nil
}

// isBranch reports whether git check-ref-format --branch takes name: no
// control character, space or one of ~^:?*[\, no "..", "@{", "//" or
// component that starts with "." or ends with ".lock", and no "-", "/" or
// "." at either end where git refuses one.
func isBranch(name string) bool {
	if name == "@" || strings.HasPrefix(name, "-") || strings.HasSuffix(name, ".") {
		return false
	}
	return !strings.ContainsFunc(name, refRefuses) && !strings.Contains(name, "..") &&
		!strings.Contains(name, "@{") && componentsHold(name)
}

// refRefuses reports whether git refuses r anywhere in a ref name.
func refRefuses(r rune) bool {
	return r <= ' ' || r == 0x7f || strings.ContainsRune(`~^:?*[\`, r)
}

// componentsHold reports whether every component of name, between its
// slashes, is one git takes: not empty, not starting with "." and not
// ending with ".lock".
func componentsHold(name string) bool {
	for c := range strings.SplitSeq(name, "/") {
		if c == "" || strings.HasPrefix(c, ".") || strings.HasSuffix(c, ".lock") {
			return false
		}
	}
	return true
}

// fetchCmd is the git fetch from origin of refspec, as a line a user may
// paste into a shell: a refspec of more than the characters a shell reads
// as plain text is single quoted.
func fetchCmd(refspec string) string {
	const plain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/+:@,-"
	if strings.Trim(refspec, plain) == "" {
		return "git fetch origin " + refspec
	}
	return "git fetch origin '" + strings.ReplaceAll(refspec, "'", `'\''`) + "'"
}

// shaBase is the commit sha a variable names, which must be a full sha.
func shaBase(from, sha string) (baseRev, error) {
	if !isSHA(sha) {
		return baseRev{}, fmt.Errorf("%s names %q, which is no commit sha", from, sha)
	}
	return baseRev{from: from, ref: sha, fetch: fetchCmd(sha), sha: true}, nil
}

// isSHA reports whether s is a full SHA-1 or SHA-256 object name.
func isSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

// detectBase is the revision the run takes as its diff base: --base when
// it is given, which no source overrides, else the first source of
// baseSources that names one. ok is false when none does.
func detectBase(flag string, lookup func(string) (string, bool)) (rev baseRev, ok bool, err error) {
	if flag != "" {
		if strings.HasPrefix(flag, "-") {
			return baseRev{}, true, fmt.Errorf("--base %q: a revision does not start with -", flag)
		}
		return baseRev{from: "--base", ref: flag}, true, nil
	}
	for _, s := range baseSources {
		env := make(map[string]string, len(s.vars))
		for _, v := range s.vars {
			env[v], _ = lookup(v)
		}
		rev, err := s.detect(env)
		if err != nil || rev.from != "" {
			return rev, true, err
		}
	}
	return baseRev{}, false, nil
}

// resolve is the commit rev names in the repository at root. git first
// reads the revision as one object and then peels that object to a commit,
// two calls so that no suffix joins the revision's text, as ^{commit}
// would join the search text of :/text. A revision the checkout does not
// have, as a shallow clone often does not, is refused with the fetch that
// brings it; one git reads as a range, or as an object that is no commit,
// is refused as that. errata never takes another commit in its place.
func (r baseRev) resolve(ctx context.Context, root string) (string, error) {
	obj, err := r.object(ctx, root)
	if err != nil {
		return "", err
	}
	commit, missing, err := r.git(ctx, root, "rev-parse", obj+"^{commit}")
	switch {
	case err != nil:
		return "", err
	case missing:
		return "", r.notCommit(ctx, root, obj)
	}
	return commit, nil
}

// object is the name of the one object git reads rev as, of any type. A
// source's sha must be that name itself: one git expands is a prefix, as a
// 40 hex sha is in a SHA-256 repository. The name is compared before the
// peel, so the sha of an annotated tag resolves to the tag's commit.
func (r baseRev) object(ctx context.Context, root string) (string, error) {
	obj, missing, err := r.git(ctx, root, "rev-parse", r.ref)
	switch {
	case err != nil:
		return "", err
	case missing && obj != "":
		return "", fmt.Errorf("%s names %s, which git reads as more than one revision, not one commit", r.from, r.ref)
	case missing:
		return "", r.missing()
	case r.sha && !strings.EqualFold(obj, r.ref):
		return "", fmt.Errorf("%s names %s, which this repository reads as a prefix of %s: its object names are longer than the sha", r.from, r.ref, obj)
	}
	return obj, nil
}

// notCommit is the refusal of obj, which git read from rev but could not
// peel to a commit: an object of another type, or a full sha of no object
// the checkout has.
func (r baseRev) notCommit(ctx context.Context, root, obj string) error {
	kind, missing, err := r.git(ctx, root, "cat-file", obj)
	switch {
	case missing:
		return r.missing()
	case err != nil:
		return err
	}
	return fmt.Errorf("%s names %s, which is a %s, not a commit", r.from, r.ref, kind)
}

// git runs git rev-parse --verify --quiet, or git cat-file -t, on rev in
// root and returns its output and how it ended, as ended reads them.
func (r baseRev) git(ctx context.Context, root, sub, rev string) (out string, missing bool, err error) {
	args := []string{sub, "--verify", "--quiet", rev}
	if sub == "cat-file" {
		args = []string{sub, "-t", rev}
	}
	s := program.Git(root, args...)
	s.Timeout, s.Bound = baseTimeout, baseBound
	return r.ended(ctx, sub, rev, program.Run(ctx, s))
}

// ended reads how git sub ended on rev. A git that errata stopped, at the
// caller's cancel, at baseTimeout or past baseBound, is refused as that
// before its exit is read, since a killed cat-file exits too. Otherwise
// missing says git found no single object for rev: rev-parse's exit 1, or
// any exit of cat-file's own, which a git a signal killed has not made. Every
// other failure, such as root not being a repository, is git's error with
// git's reason.
func (r baseRev) ended(ctx context.Context, sub, rev string, p program.Ended) (out string, missing bool, err error) {
	out = strings.TrimSpace(string(p.Stdout))
	if p.Err == nil {
		return out, false, nil
	}
	if err := stopped(ctx, p); err != nil {
		return "", false, fmt.Errorf("%s: git %s %s: %w", r.from, sub, rev, err)
	}
	var exit *exec.ExitError
	if errors.As(p.Err, &exit) && (exit.ExitCode() == 1 || sub == "cat-file" && exit.Exited()) {
		return out, true, nil
	}
	return out, false, fmt.Errorf("%s: git %s %s: %w: %s", r.from, sub, rev, p.Err, strings.TrimSpace(string(p.Stderr)))
}

// stopped is why errata stopped the git that ended as p, nil when git ran
// to an end of its own.
func stopped(ctx context.Context, p program.Ended) error {
	switch {
	case p.Cancelled:
		return fmt.Errorf("cancelled: %w", context.Cause(ctx))
	case p.TimedOut:
		return fmt.Errorf("did not finish within %s", baseTimeout)
	case p.OverBound != "":
		return fmt.Errorf("wrote more than %d bytes to %s", baseBound, p.OverBound)
	}
	return nil
}

// missing is the refusal of a revision the checkout does not have.
func (r baseRev) missing() error {
	if r.fetch == "" {
		return fmt.Errorf("%s names %s, which names no commit this checkout has: fetch it and run again", r.from, r.ref)
	}
	return fmt.Errorf("%s names %s, which is no commit this checkout has, as in a shallow clone: run %s and run again", r.from, r.ref, r.fetch)
}

// diffBase is the commit errata check takes as its diff base, "" for none,
// and says on w which source named it. A --base that does not resolve is an
// error, which exits 2. A detected base that does not resolve is not: no
// check reads the base yet, so errata says why it has none and runs.
func diffBase(ctx context.Context, root, flag string, lookup func(string) (string, bool), w io.Writer) (string, error) {
	rev, ok, err := detectBase(flag, lookup)
	if !ok {
		return "", nil
	}
	commit := ""
	if err == nil {
		commit, err = rev.resolve(ctx, root)
	}
	switch {
	case err == nil:
		fmt.Fprintln(w, report.QuoteControls(rev.said(commit)))
		return commit, nil
	case flag != "":
		return "", err
	}
	fmt.Fprintln(w, "errata: no diff base: "+report.QuoteControls(err.Error()))
	return "", nil
}

// said is the line that names the base and its source.
func (r baseRev) said(commit string) string {
	line := "errata: diff base " + commit + " from " + r.from
	if r.ref != commit {
		line += " (" + r.ref + ")"
	}
	return line
}
