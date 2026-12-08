package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/program"
	"github.com/f-klement/errata/internal/provider"
)

const (
	shaA = "0123456789abcdef0123456789abcdef01234567"
	shaB = "89abcdef0123456789abcdef0123456789abcdef"
)

// env is a lookup over vars, as os.LookupEnv is over the environment.
func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// payload writes body to a file and returns its path.
func payload(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// detected is the base vars name, which must name one.
func detected(t *testing.T, vars map[string]string) baseRev {
	t.Helper()
	rev, ok, err := detectBase("", env(vars))
	if err != nil || !ok {
		t.Fatalf("detectBase(%v) = %+v, %v, %v; want a base", vars, rev, ok, err)
	}
	return rev
}

func refused(t *testing.T, flag string, vars map[string]string, want string) {
	t.Helper()
	rev, ok, err := detectBase(flag, env(vars))
	if err == nil || !ok || !strings.Contains(err.Error(), want) {
		t.Fatalf("detectBase(%q, %v) = %+v, %v, %v; want a refusal with %q", flag, vars, rev, ok, err, want)
	}
}

// The GitLab source is the commit HEAD was built on, fetched by its sha:
// the merge base in a detached pipeline, whose HEAD is the source branch's
// commit, and the target's sha in a merged results pipeline or a merge
// train, whose HEAD merges the change onto that commit. Planted breaks: the
// variable's name misspelt in gitlabBase; the merge base taken before the
// target's sha.
func TestBaseFromGitLab(t *testing.T) {
	for _, c := range []struct {
		vars map[string]string
		from string
	}{
		{map[string]string{glDiffBase: shaA}, glDiffBase},
		{map[string]string{glEvent: "detached", glDiffBase: shaA}, glDiffBase},
		{map[string]string{glEvent: "merged_result", glTarget: shaA, glDiffBase: shaB}, glTarget},
		{map[string]string{glEvent: "merge_train", glTarget: shaA, glDiffBase: shaB}, glTarget},
		{map[string]string{glEvent: "merge_train", glPipelineBase: shaA, glTarget: shaB, glDiffBase: shaB}, glPipelineBase},
		{map[string]string{glEvent: "detached", glPipelineBase: shaA, glDiffBase: shaB}, glPipelineBase},
	} {
		got := detected(t, c.vars)
		want := baseRev{from: c.from, ref: shaA, fetch: "git fetch origin " + shaA, sha: true}
		if got != want {
			t.Errorf("%v: got %+v, want %+v", c.vars, got, want)
		}
	}
	refused(t, "", map[string]string{glDiffBase: "main"}, `CI_MERGE_REQUEST_DIFF_BASE_SHA names "main", which is no commit sha`)
}

// Where HEAD is a merge and GitLab names no commit it merges onto, errata
// takes no base rather than the merge base, which would count the target
// branch's commits since as the change's. Planted break: the event type's
// test dropped, so the merge base is taken.
func TestBaseFromGitLabRefusesTheMergeBaseOfAMerge(t *testing.T) {
	for _, kind := range []string{"merged_result", "merge_train"} {
		refused(t, "", map[string]string{glEvent: kind, glDiffBase: shaA},
			"CI_MERGE_REQUEST_EVENT_TYPE is "+kind+", and neither CI_MERGE_REQUEST_PIPELINE_BASE_SHA nor CI_MERGE_REQUEST_TARGET_BRANCH_SHA names the commit HEAD merges onto")
	}
	if rev, ok, err := detectBase("", env(map[string]string{glEvent: "detached"})); ok || err != nil {
		t.Fatalf("a detached pipeline with no sha: detectBase = %+v, %v, %v; want no base", rev, ok, err)
	}
}

// The GitHub source reads the base sha from the payload of each event kind
// that carries one. Planted break: merge_group read from pull_request.base.
func TestBaseFromGitHub(t *testing.T) {
	pr := payload(t, `{"before": "`+shaB+`", "pull_request": {"base": {"sha": "`+shaA+`"}}}`)
	group := payload(t, `{"merge_group": {"base_sha": "`+shaA+`", "head_sha": "`+shaB+`"}}`)
	for kind, path := range map[string]string{
		"pull_request": pr, "pull_request_review": pr,
		"pull_request_review_comment": pr, "merge_group": group,
	} {
		got := detected(t, map[string]string{"GITHUB_EVENT_NAME": kind, "GITHUB_EVENT_PATH": path})
		want := baseRev{from: "GITHUB_EVENT_PATH (" + kind + ")", ref: shaA, fetch: "git fetch origin " + shaA, sha: true}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", kind, got, want)
		}
	}
}

// A push names no base, though its payload has a before sha, nor does
// pull_request_target, whose run checks out the default branch and not the
// pull request, and an event errata does not know names none: the payload
// is not even read. Planted breaks: push added to githubKinds as before;
// pull_request_target added back.
func TestBaseFromGitHubIgnoresOtherEvents(t *testing.T) {
	for _, kind := range []string{"push", "pull_request_target", "workflow_dispatch", ""} {
		vars := map[string]string{"GITHUB_EVENT_NAME": kind, "GITHUB_EVENT_PATH": filepath.Join(t.TempDir(), "absent.json")}
		if rev, ok, err := detectBase("", env(vars)); ok || err != nil {
			t.Errorf("%q: detectBase = %+v, %v, %v; want no base", kind, rev, ok, err)
		}
	}
}

// A pull request event whose payload errata cannot use is refused, by
// name. Planted break: githubBase returning no base when the payload has
// no sha.
func TestBaseFromGitHubRefusesABadPayload(t *testing.T) {
	for want, path := range map[string]string{
		"names no payload":                     "",
		"no such file":                         filepath.Join(t.TempDir(), "absent.json"),
		"invalid character":                    payload(t, `{"pull_request":`+"\x00"),
		`(pull_request) names "", which is no`: payload(t, `{"pull_request": {"base": {}}}`),
	} {
		refused(t, "", map[string]string{"GITHUB_EVENT_NAME": "pull_request", "GITHUB_EVENT_PATH": path}, want)
	}
}

// readEvent reads a payload of limit bytes and refuses one byte more.
// Planted break: the test >= limit.
func TestReadEventIsBounded(t *testing.T) {
	body := `{"merge_group": {"base_sha": "` + shaA + `"}}`
	path := payload(t, body)
	if got, err := readEvent(path, int64(len(body))); err != nil || got.MergeGroup.BaseSHA != shaA {
		t.Fatalf("readEvent at the limit = %+v, %v", got, err)
	}
	if _, err := readEvent(path, int64(len(body)-1)); err == nil || !strings.Contains(err.Error(), "holds more than") {
		t.Fatalf("readEvent past the limit = %v, want a refusal", err)
	}
}

// The Jenkins source names a branch: the base is origin's copy of it, and
// the fetch brings that ref. Planted break: ref set to the bare branch name.
func TestBaseFromJenkins(t *testing.T) {
	got := detected(t, map[string]string{"CHANGE_TARGET": "release/1.x"})
	want := baseRev{from: "CHANGE_TARGET", ref: "refs/remotes/origin/release/1.x",
		fetch: "git fetch origin +refs/heads/release/1.x:refs/remotes/origin/release/1.x"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	got = detected(t, map[string]string{"CHANGE_TARGET": "x;curl${IFS}e|sh"})
	if want := `git fetch origin '+refs/heads/x;curl${IFS}e|sh:refs/remotes/origin/x;curl${IFS}e|sh'`; got.fetch != want {
		t.Fatalf("fetch %s, want %s", got.fetch, want)
	}
	refused(t, "", map[string]string{"CHANGE_TARGET": "main^{tree}"}, "CHANGE_TARGET names main^{tree}, which git takes for no branch name")
}

// isBranch takes what git check-ref-format --branch takes and refuses the
// rest, revision expressions among them. Planted breaks: the character set
// without ^; the ".." test dropped; the component test dropped.
func TestIsBranch(t *testing.T) {
	for name, want := range map[string]bool{
		"main": true, "release/1.x": true, "x;curl${IFS}e|sh": true, "it's": true, "a@b": true,
		"main^{tree}": false, "main~1": false, "a..b": false, "a@{1}": false, "@": false, "a:b": false,
		"a b": false, "a\x1bb": false, "a?": false, "a*": false, "a[b": false, "a\\b": false, "-x": false,
		"a.": false, "/a": false, "a/": false, "a//b": false, ".a": false, "a/.b": false, "a.lock": false, "a.lock/b": false,
	} {
		if got := isBranch(name); got != want {
			t.Errorf("isBranch(%q) = %v, want %v", name, got, want)
		}
	}
}

// The printed fetch is safe to paste: a shell reads its refspec back as
// the one word errata wrote, whatever the branch holds. Planted break:
// fetchCmd not quoting.
func TestFetchCmdIsOneWordToAShell(t *testing.T) {
	for _, refspec := range []string{"+refs/heads/main:refs/remotes/origin/main", "+refs/heads/x;curl${IFS}e|sh:x", "it's $(id) `id` \"a\" & b", shaA} {
		line := fetchCmd(refspec)
		args, ok := strings.CutPrefix(line, "git fetch origin ")
		if !ok {
			t.Fatalf("fetchCmd(%q) = %q", refspec, line)
		}
		out, err := exec.CommandContext(t.Context(), "sh", "-c", "printf '%s|' "+args).Output()
		if err != nil || string(out) != refspec+"|" {
			t.Errorf("fetchCmd(%q) = %q, which sh reads as %q, %v", refspec, line, out, err)
		}
	}
	if got := fetchCmd(shaA); got != "git fetch origin "+shaA {
		t.Errorf("fetchCmd(%s) = %q, want it unquoted", shaA, got)
	}
}

// --base wins over every source, and errata then reads no variable at all.
// Planted break: the flag tried after the sources.
func TestBaseFlagWins(t *testing.T) {
	read := 0
	lookup := func(string) (string, bool) { read++; return shaA, true }
	rev, ok, err := detectBase("HEAD~2", lookup)
	if err != nil || !ok || rev != (baseRev{from: "--base", ref: "HEAD~2"}) || read != 0 {
		t.Fatalf("detectBase = %+v, %v, %v after %d reads; want --base's HEAD~2 and none", rev, ok, err, read)
	}
	refused(t, "--verify", nil, `--base "--verify": a revision does not start with -`)
}

// The first source that names a base decides, even one errata refuses: it
// never falls back to the next. Planted break: detectBase going on past a
// source's error.
func TestBaseFirstSourceDecides(t *testing.T) {
	both := map[string]string{"CI_MERGE_REQUEST_DIFF_BASE_SHA": shaA, "CHANGE_TARGET": "main"}
	if got := detected(t, both); got.from != "CI_MERGE_REQUEST_DIFF_BASE_SHA" {
		t.Fatalf("got %+v, want the GitLab base", got)
	}
	both["CI_MERGE_REQUEST_DIFF_BASE_SHA"] = "not-a-sha"
	refused(t, "", both, "CI_MERGE_REQUEST_DIFF_BASE_SHA")
	if rev, ok, err := detectBase("", env(nil)); ok || err != nil {
		t.Fatalf("detectBase with no source = %+v, %v, %v; want none", rev, ok, err)
	}
}

// errata reads no variable the table does not name. Planted break: githubBase
// reading GITHUB_SHA.
func TestBaseReadsOnlyTheTable(t *testing.T) {
	var table, read []string
	for _, s := range baseSources {
		table = append(table, s.vars...)
	}
	lookup := func(name string) (string, bool) { read = append(read, name); return "", false }
	if _, ok, _ := detectBase("", lookup); ok {
		t.Fatal("an empty environment named a base")
	}
	for _, name := range read {
		if !slices.Contains(table, name) {
			t.Errorf("read %s, which baseSources does not name", name)
		}
	}
	if !slices.Equal(read, table) {
		t.Errorf("read %v, want every variable of the table, in order: %v", read, table)
	}
}

// repo is a git repository, made by git init with initArgs, with one
// commit, which origin's main also names, and returns its root and the
// commit.
func repo(t *testing.T, initArgs ...string) (root, head string) {
	t.Helper()
	root = t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(append([]string{"init", "-q"}, initArgs...)...)
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("tag", "-a", "-m", "annotated", "t1")
	return root, git("rev-parse", "HEAD")
}

// tagSHA is the name of the annotated tag t1 that repo makes, the tag
// object and not its commit.
func tagSHA(t *testing.T, root string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", "rev-parse", "refs/tags/t1")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// A base resolves to the commit it names, a branch through origin's ref,
// and a commit's message search too. A source's sha of an annotated tag
// resolves to the tag's commit. Planted breaks: resolve returning the
// ref, not git's answer; ^{commit} joined to the revision's text; the
// sha compared with the peeled commit, not with the object git read.
func TestBaseResolves(t *testing.T) {
	root, head := repo(t)
	tag := tagSHA(t, root)
	if tag == head {
		t.Fatalf("t1 names %s, the commit, want an annotated tag", tag)
	}
	for _, rev := range []baseRev{
		{from: glDiffBase, ref: tag, sha: true},
		{from: "--base", ref: "HEAD"}, {from: "--base", ref: head[:12]}, {from: "--base", ref: ":/one"},
		{from: "CHANGE_TARGET", ref: "refs/remotes/origin/main"}, {from: glDiffBase, ref: strings.ToUpper(head), sha: true},
	} {
		if got, err := rev.resolve(t.Context(), root); err != nil || got != head {
			t.Errorf("resolve(%s) = %q, %v; want %s", rev.ref, got, err, head)
		}
	}
}

// A base the checkout does not have is refused with the fetch that brings
// it, never resolved to another commit. Planted break: the exit 1 case
// dropped, which reports git's error without the fetch.
func TestBaseRefusesWhatTheCheckoutLacks(t *testing.T) {
	root, _ := repo(t)
	for rev, want := range map[baseRev]string{
		{from: "CI_MERGE_REQUEST_DIFF_BASE_SHA", ref: shaA, fetch: "git fetch origin " + shaA}:                                        "CI_MERGE_REQUEST_DIFF_BASE_SHA names " + shaA + ", which is no commit this checkout has, as in a shallow clone: run git fetch origin " + shaA + " and run again",
		{from: "CHANGE_TARGET", ref: "refs/remotes/origin/next", fetch: "git fetch origin +refs/heads/next:refs/remotes/origin/next"}: "run git fetch origin +refs/heads/next:refs/remotes/origin/next and run again",
		{from: "--base", ref: "v9"}: "--base names v9, which names no commit this checkout has: fetch it and run again",
	} {
		if got, err := rev.resolve(t.Context(), root); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("resolve(%s) = %q, %v; want %q", rev.ref, got, err, want)
		}
	}
}

// A revision git reads, but as a range or as an object that is no commit,
// is refused as that, never as one the checkout lacks. Planted breaks: the
// output of rev-parse's exit 1 ignored; cat-file's type ignored.
func TestBaseRefusesWhatIsNoCommit(t *testing.T) {
	root, _ := repo(t)
	for ref, want := range map[string]string{
		"HEAD..HEAD":  "--base names HEAD..HEAD, which git reads as more than one revision, not one commit",
		"HEAD...HEAD": "--base names HEAD...HEAD, which git reads as more than one revision",
		"HEAD^{tree}": "--base names HEAD^{tree}, which is a tree, not a commit",
	} {
		if got, err := (baseRev{from: "--base", ref: ref}).resolve(t.Context(), root); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("resolve(%s) = %q, %v; want %q", ref, got, err, want)
		}
	}
}

// In a SHA-256 repository a source's 40 hex sha is a prefix, which git
// expands; errata refuses the longer commit rather than take it. Planted
// break: the comparison with the ref dropped.
func TestBaseRefusesAPrefixOfALongerName(t *testing.T) {
	root, head := repo(t, "--object-format=sha256")
	rev := baseRev{from: glDiffBase, ref: head[:40], sha: true}
	if got, err := rev.resolve(t.Context(), root); err == nil || !strings.Contains(err.Error(), "which this repository reads as a prefix of "+head) {
		t.Fatalf("resolve(%s) = %q, %v; want the prefix refused", rev.ref, got, err)
	}
	rev.ref = head
	if got, err := rev.resolve(t.Context(), root); err != nil || got != head {
		t.Fatalf("resolve(%s) = %q, %v; want it", head, got, err)
	}
}

// Outside a git repository the base is refused with git's own reason, not
// as a missing commit. Planted break: every failure read as exit 1.
func TestBaseOutsideARepository(t *testing.T) {
	_, err := baseRev{from: "--base", ref: "HEAD"}.resolve(t.Context(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "--base: git rev-parse HEAD") || strings.Contains(err.Error(), "shallow") {
		t.Fatalf("resolve outside a repository = %v, want git's error", err)
	}
}

// diffBase names the base and its source on stderr. A --base it cannot
// use exits 2; a detected base it cannot use only says so, and the run
// goes on without one. Planted break: the flag != "" case dropped.
func TestDiffBase(t *testing.T) {
	root, head := repo(t)
	cases := []struct {
		flag    string
		vars    map[string]string
		want    string
		said    string
		refused string
	}{
		{vars: nil},
		{flag: "HEAD", vars: map[string]string{"CHANGE_TARGET": "next"}, want: head, said: "errata: diff base " + head + " from --base (HEAD)\n"},
		{vars: map[string]string{"CI_MERGE_REQUEST_DIFF_BASE_SHA": head}, want: head, said: "errata: diff base " + head + " from CI_MERGE_REQUEST_DIFF_BASE_SHA\n"},
		{vars: map[string]string{"CHANGE_TARGET": "main"}, want: head, said: "errata: diff base " + head + " from CHANGE_TARGET (refs/remotes/origin/main)\n"},
		{vars: map[string]string{"CI_MERGE_REQUEST_DIFF_BASE_SHA": shaA}, said: "errata: no diff base: CI_MERGE_REQUEST_DIFF_BASE_SHA names " + shaA + ", which is no commit this checkout has, as in a shallow clone: run git fetch origin " + shaA + " and run again\n"},
		{vars: map[string]string{"CHANGE_TARGET": "a\x1bb"}, said: `errata: no diff base: CHANGE_TARGET names a\x1bb, which git takes for no branch name`},
		{flag: shaA, refused: "--base names " + shaA},
		{flag: "-x", refused: "a revision does not start with -"},
	}
	for _, c := range cases {
		var w bytes.Buffer
		got, err := diffBase(t.Context(), root, c.flag, env(c.vars), &w)
		switch {
		case c.refused != "":
			if err == nil || !strings.Contains(err.Error(), c.refused) || got != "" || w.Len() > 0 {
				t.Errorf("%q %v: diffBase = %q, %v, said %q; want the refusal %q", c.flag, c.vars, got, err, w.String(), c.refused)
			}
		case err != nil || got != c.want || !strings.HasPrefix(w.String(), c.said) || (c.said == "" && w.Len() > 0):
			t.Errorf("%q %v: diffBase = %q, %v, said %q; want %q, saying %q", c.flag, c.vars, got, err, w.String(), c.want, c.said)
		}
	}
}

// The base and the config's providers reach the engine that runs the
// checks, and so does each flag that makes a run fail, apart from the
// other. Planted breaks: Base left unset; the providers dropped;
// PendingFails taken from --fail-on-skip.
func TestNewEngineTakesTheBase(t *testing.T) {
	providers := make([]provider.Provider, 1)
	e := newEngine("/r", providers, fails{skips: true}, shaA)
	if e.Root != "/r" || !e.SkipsFail || e.PendingFails || e.Base != shaA || e.Run == nil || len(e.Providers) != 1 {
		t.Fatalf("newEngine = %+v", e)
	}
	if e := newEngine("/r", providers, fails{pending: true}, ""); e.SkipsFail || !e.PendingFails {
		t.Fatalf("newEngine under --fail-on-pending = %+v", e)
	}
}

// A source's sha is a full SHA-1 or SHA-256 name, in hex. Planted break:
// the length 64 left out.
func TestIsSHA(t *testing.T) {
	for s, want := range map[string]bool{
		shaA: true, strings.ToUpper(shaA): true, shaA + shaB[:24]: true,
		shaA[:39]: false, shaA + "0": false, shaA[:39] + "g": false, "": false,
	} {
		if got := isSHA(s); got != want {
			t.Errorf("isSHA(%q) = %v, want %v", s, got, want)
		}
	}
}

// exitOf is the error of sh running script, as exec.Cmd.Run returns it.
func exitOf(t *testing.T, script string) error {
	t.Helper()
	err := exec.CommandContext(t.Context(), "sh", "-c", script).Run()
	if err == nil {
		t.Fatalf("sh -c %q exited 0", script)
	}
	return err
}

// A git that errata stopped is refused as stopped, never read as a
// missing commit, though a killed cat-file exits too, and a timeout is
// named. A git a signal killed has no exit code and is not missing either.
// Planted breaks: the check of how errata stopped git dropped; the
// timeout's case dropped; the bound's case dropped; cat-file's missing
// taken for any exit.
func TestBaseReadsHowGitEnded(t *testing.T) {
	r := baseRev{from: "--base", ref: "main"}
	exit1, killed, exit128 := exitOf(t, "exit 1"), exitOf(t, "kill -KILL $$"), exitOf(t, "exit 128")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("interrupted"))
	for _, tc := range []struct {
		sub     string
		ended   program.Ended
		missing bool
		want    string
	}{
		{"cat-file", program.Ended{Err: exit1, TimedOut: true}, false, "--base: git cat-file main: did not finish within 1m0s"},
		{"rev-parse", program.Ended{Err: killed, TimedOut: true}, false, "did not finish within 1m0s"},
		{"cat-file", program.Ended{Err: exit1, Cancelled: true}, false, "--base: git cat-file main: cancelled: interrupted"},
		{"cat-file", program.Ended{Err: killed, OverBound: "stdout"}, false, "wrote more than 4096 bytes to stdout"},
		{"cat-file", program.Ended{Err: killed}, false, "signal: killed"},
		{"cat-file", program.Ended{Err: exit128}, true, ""},
		{"rev-parse", program.Ended{Err: exit1}, true, ""},
		{"rev-parse", program.Ended{Err: exit128}, false, "exit status 128"},
	} {
		_, missing, err := r.ended(ctx, tc.sub, "main", tc.ended)
		if missing != tc.missing || (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ended(%s, %+v) = %v, %v; want missing %v and %q", tc.sub, tc.ended, missing, err, tc.missing, tc.want)
		}
	}
}
