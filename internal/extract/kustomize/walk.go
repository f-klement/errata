package kustomize

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
)

// noted is the YAML parser the facade hands the kind, which notes each
// scalar's tag and whether it is plain.
type noted = func(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), meaningful ...string) ([]*core.Node, int, error)

// extractor reads the kustomization file File names, or the one in the
// directory it names, and the files it leads to.
type extractor struct {
	core.Source
	spec  Spec
	parse noted
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the kustomization file under root and the files it leads
// to in the order kustomize build accumulates them, and returns the value
// the build gives the field on each object a file makes.
func (x extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	substitutes, err := gitopsres.Substitutes(ctx, root, func(data []byte, expanded int) ([]*core.Node, int, error) { return x.parse(data, expanded, nil) })
	if err != nil {
		return nil, err
	}
	w := &walk{x: x, reader: r, left: x.Limit, objLeft: x.Limit, parsed: map[string]*kfile{}, envs: map[string][]check.Value{}, found: map[string]target{},
		manifests: map[string]manifest{}, substitutes: substitutes}
	file, dir := x.File, path.Dir(x.File)
	if info, err := r.Stat(x.Source); err == nil && info.IsDir() {
		dir = x.File
		if file, err = w.kustomizationIn(dir); err != nil {
			return nil, err
		}
	}
	real, err := r.Resolved(core.Source{File: dir})
	if err != nil {
		return nil, err
	}
	ss, err := w.accumulate(level{file: file, dir: real}, "", nil, 0)
	if err != nil {
		return nil, err
	}
	return w.result(ss)
}

// walk is one read of a kustomization file and the files it leads to.
type walk struct {
	x      extractor
	reader *core.Reader
	left   int64 // the bytes the files still to read may hold
	files  int   // the files read
	work   int   // the steps taken over the objects so far
	spent  core.Spent
	// parsed are the kustomization files read, by the path their links
	// resolve to and by the path the walk reached them at, and envs the values each env file gives the key.
	parsed map[string]*kfile
	envs   map[string][]check.Value
	// found are the targets of the paths the files name, by the directory
	// they are relative to and the path.
	found map[string]target
	// on are the directories, their links resolved, of the files on the
	// way from the first to the one being read: kustomize's loader chain.
	on []string
	// charts are the versions the files state, each file's once.
	charts []check.Value
	// remote are the remote resources and components met, as a message
	// names them.
	remote []string
	// manifests are the manifest files read, by path; objLeft and objFiles
	// the bytes the manifests and patches still to read may hold, and the
	// count of them read.
	manifests map[string]manifest
	objLeft   int64
	objFiles  int
	// loose is whether an entry that kustomize refuses the build on when it
	// matches no object, or more than one, matches objects errata cannot
	// read or tell the ids of, or a patch changes a field of an object,
	// which kustomize refuses where the object holds the field in another
	// kind, or an object holds a scalar where a builtin transformer's
	// field spec walks on (breaks), so no value is literal.
	loose bool
	// substitutes is whether Flux may substitute the ${name} of the
	// repository's manifests (gitopsres.Substitutes), so a value that
	// holds one is not literal (result).
	substitutes bool
}

// level is a kustomization file and the directory kustomize roots it at,
// with its links resolved, which the paths it names are relative to.
type level struct{ file, dir string }

// The keys a kustomization file names another under, which decide the kind
// it must be.
const (
	underResources  = "resources"
	underComponents = "components"
)

// maxDepth is how deep kustomization files may lead to one another.
const maxDepth = 64

// maxWork is how many steps over the objects one read may take, counting
// a step for each file on each route the tree leads along, so a tree that
// names one base on many routes is refused rather than followed for long.
const maxWork = 1 << 20

// spend counts n steps of work at file, and refuses the read past maxWork.
func (w *walk) spend(file string, n int) error {
	if w.work += n; w.work > maxWork {
		return fmt.Errorf("%s: following the kustomization files takes more than %d steps, the limit", file, maxWork)
	}
	return nil
}

// accumulate is kustomize's accumulateTarget for the file l, named under
// key ("" for the first) at depth, over the objects ss that the
// accumulator holds already (none for a resource, its parent's for a
// component): the file's resources, then its generators, then its
// components, then its own transformers. It returns the objects.
func (w *walk) accumulate(l level, key string, ss []*stream, depth int) ([]*stream, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%s: the kustomization files lead to one another more than %d deep, the limit", l.file, maxDepth)
	}
	if err := w.spend(l.file, 1+len(ss)); err != nil {
		return nil, err
	}
	k, err := w.load(l)
	if err != nil {
		return nil, err
	}
	if err := checkKind(l.file, key, k.kind); err != nil {
		return nil, err
	}
	w.on = append(w.on, l.dir)
	defer func() { w.on = w.on[:len(w.on)-1] }()
	ss, err = w.build(l, k, ss, depth)
	if err != nil {
		return nil, err
	}
	for _, r := range k.components {
		if ss, err = w.component(l, r, ss, depth); err != nil {
			return nil, err
		}
	}
	return ss, w.transform(l, k, ss)
}

// build is ss with the objects k, the file of l at depth, makes: its
// resources' and its generators'. It refuses a path of k that names no
// file kustomize reads, and two objects of one id.
func (w *walk) build(l level, k *kfile, ss []*stream, depth int) ([]*stream, error) {
	ss, own, err := w.resources(l, k, ss, depth)
	if err == nil {
		ss, err = w.generate(l, k, ss, own)
	}
	if err == nil {
		err = w.paths(l, k)
	}
	if err == nil {
		err = w.distinct(l.file, ss)
	}
	return ss, err
}

// checkKind refuses a kustomization file of a kind kustomize refuses under
// key: a Component under resources, and any other kind under components.
func checkKind(file, key, kind string) error {
	switch {
	case key == underResources && kind == kindComponent:
		return fmt.Errorf("%s: is a Component, which kustomize reads only under components", file)
	case key == underComponents && kind != kindComponent:
		return fmt.Errorf("%s: is no Component, the one kind kustomize reads under components", file)
	}
	return nil
}

// load is the kustomization file of l, read once in a read. kustomize
// loads it through the default load restrictor, which refuses a file whose
// links lead out of its directory.
func (w *walk) load(l level) (*kfile, error) {
	if k := w.parsed[l.file]; k != nil {
		return k, nil
	}
	real, err := w.reader.Resolved(core.Source{File: l.file})
	if err != nil {
		return nil, err
	}
	if k := w.parsed[real]; k != nil {
		return k, nil
	}
	if !below(real, l.dir) {
		return nil, fmt.Errorf("%s: leads to %s, outside its directory %s, which kustomize's default load restrictor refuses", l.file, core.Quote(real), core.Quote(l.dir))
	}
	data, err := w.read(l.file)
	if err != nil {
		return nil, err
	}
	k, err := w.x.parseFile(l.file, data, &w.spent)
	if err != nil {
		return nil, err
	}
	w.parsed[real], w.parsed[l.file] = k, k
	if len(w.charts)+len(k.charts) > core.MaxValues {
		return nil, core.TooManyValues(l.file)
	}
	w.charts = append(w.charts, k.charts...)
	return k, nil
}

// read reads file to the bytes the files before it left, and refuses it
// past the files one read may take.
func (w *walk) read(file string) ([]byte, error) {
	if w.files++; w.files > core.MaxFiles {
		return nil, fmt.Errorf("%s: the kustomization files and the files they name are more than %d, the limit", file, core.MaxFiles)
	}
	data, err := w.reader.Read(core.Source{File: file, Limit: w.left})
	switch {
	case errors.Is(err, core.ErrTooLarge) && w.left < w.x.Limit:
		return nil, fmt.Errorf("%w; the files the extractor reads hold at most max_bytes, %d, in all", err, w.x.Limit)
	case err != nil:
		return nil, err
	}
	w.left -= int64(len(data))
	return data, nil
}

// resources accumulates the resources k, the file of l, names onto ss, and
// returns the objects of its manifest files and its remotes, which enter
// the build at l.
func (w *walk) resources(l level, k *kfile, ss []*stream, depth int) ([]*stream, held, error) {
	var own held
	for _, r := range k.resources {
		t, err := w.target(l, underResources, r)
		if err != nil {
			return nil, held{}, err
		}
		switch {
		case t.remote:
			own.direct = true
			ss, err = w.join(l.file, ss, w.unseen(l.file, "the objects of the remote "+core.Quote(r.text)+", which {} names"))
		case t.file:
			own.direct = true
			err = own.add(w.manifest(t.path))
		default:
			var sub []*stream
			if sub, err = w.accumulate(t.level, underResources, nil, depth+1); err == nil {
				ss, err = w.join(t.level.file, ss, sub)
			}
		}
		if err != nil {
			return nil, held{}, err
		}
	}
	return ss, own, nil
}

// held is what the resources of a file hold that enter the build at it:
// whether it names a manifest file or a remote, the objects of its
// manifest files, and whether one holds objects errata cannot read.
type held struct {
	direct bool
	objs   []resource
	opaque bool
}

// add adds the objects of m, or refuses err.
func (h *held) add(m manifest, err error) error {
	h.objs = append(h.objs, m.objs...)
	h.opaque = h.opaque || m.opaque
	return err
}

// component accumulates the component r, which the file of l names, onto
// ss. A remote one, which errata never fetches, may change every object
// and add its own.
func (w *walk) component(l level, r ref, ss []*stream, depth int) ([]*stream, error) {
	t, err := w.target(l, underComponents, r)
	switch {
	case err != nil:
		return nil, err
	case t.remote:
		unsure(ss)
		return w.join(l.file, ss, w.unseen(l.file, "the objects of the remote component "+core.Quote(r.text)+", which {} names"))
	case t.file:
		return nil, fmt.Errorf("%s:%d: components names %s, a file, where kustomize reads a component's directory", l.file, r.line, core.Quote(r.text))
	}
	return w.accumulate(t.level, underComponents, ss, depth+1)
}

// target is what r, a path the file of l names under key, is: a remote, a
// manifest file, or a directory and its kustomization file.
type target struct {
	remote, file bool
	level        level
	// path is the file's, for a manifest file.
	path string
}

// target finds what r, a path the file of l names under key, is, looked
// up once in a read. A path a template computes, one outside the
// repository, one the repository does not hold that is no remote, a file
// outside l's directory, a directory that is or holds one on the way to
// l, and one with no kustomization file or with two are refused, as
// kustomize refuses them.
func (w *walk) target(l level, key string, r ref) (target, error) {
	at := fmt.Sprintf("%s:%d: %s names %s", l.file, r.line, key, core.Quote(r.text))
	id := key + "\x00" + l.dir + "\x00" + r.text
	t, ok := w.found[id]
	if !ok {
		var err error
		if t, err = w.find(at, l, key, r); err != nil {
			return target{}, err
		}
		w.found[id] = t
		if t.remote {
			w.remote = append(w.remote, core.Quote(r.text)+fmt.Sprintf(" at %s:%d", l.file, r.line))
		}
	}
	if t.remote || t.file {
		return t, nil
	}
	for _, on := range w.on {
		if below(on, t.level.dir) || on == t.level.dir {
			return target{}, fmt.Errorf("%s, the directory %s, which is or holds %s on the way to it: kustomize refuses that as a cycle", at, core.Quote(t.level.dir), core.Quote(on))
		}
	}
	return t, nil
}

// find is what r, a path the file of l names under key, is, in the order
// kustomize tries: for a resource, a file it fetches over HTTP and then a
// file of the repository (accumulateFile), and for either a git remote
// (FileLoader.New asks git.NewRepoSpecFromURL first) and then a directory
// of the repository. A directory a remote's form names is fetched, though
// the repository holds it, and a file a remote's form names is refused
// (fileResource). at names r for a message.
func (w *walk) find(at string, l level, key string, r ref) (target, error) {
	p, err := local(at, l.dir, r)
	if err != nil {
		return target{}, err
	}
	if key == underResources && httpFile(r.text) {
		return target{remote: true}, nil
	}
	info, err := w.reader.Stat(core.Source{File: p})
	switch {
	case err == nil && !info.IsDir() && key == underResources:
		return w.fileResource(at, l, r, p)
	case gitRemote(r.text):
		return target{remote: true}, nil
	}
	return w.onDisk(at, r, p, info, err)
}

// fileResource is the file p, which r, a resource the file of l names,
// names. A path gitRemote also takes is refused: kustomize's
// accumulateResources builds the remote whenever the file fails to
// accumulate, for any reason but an HTTP error, and errata reads no
// manifest, so it cannot tell which of the two the build holds.
func (w *walk) fileResource(at string, l level, r ref, p string) (target, error) {
	if gitRemote(r.text) {
		return target{}, fmt.Errorf("%s, which reads two ways: the repository's file %s, and the git remote %s, which kustomize clones whenever the file fails to accumulate; errata reads no manifest, so it cannot tell which the build holds", at, core.Quote(p), core.Quote(r.text))
	}
	return target{file: true, path: p}, w.inDir(at, l, p)
}

// onDisk is what p, the path r names, is in the repository, which Stat
// answered with info and err: none is refused, as kustomize refuses it.
func (w *walk) onDisk(at string, r ref, p string, info fs.FileInfo, err error) (target, error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return target{}, fmt.Errorf("%s, which the repository does not hold; kustomize refuses it", at)
	case err != nil:
		return target{}, fmt.Errorf("%s: %w", at, err)
	case !info.IsDir():
		return target{file: true, path: p}, nil
	}
	return w.directory(at, r, p)
}

// local is where in the repository r, a path the file in the directory dir
// names, is. A path a template computes, and one outside the repository,
// are refused; at names r for the message.
func local(at, dir string, r ref) (string, error) {
	if r.notLiteral {
		return "", fmt.Errorf("%s, which a template engine computes, so errata cannot tell which files it reads", at)
	}
	p := path.Join(dir, r.text)
	if _, err := core.CheckSource(kindKey, p, 0); err != nil || path.IsAbs(r.text) {
		return "", fmt.Errorf("%s, outside the repository, which errata does not read", at)
	}
	return p, nil
}

// inDir refuses p, a file the file of l names, when its links lead out of
// l's directory: kustomize's default load restrictor refuses it.
func (w *walk) inDir(at string, l level, p string) error {
	real, err := w.reader.Resolved(core.Source{File: p})
	if err != nil {
		return fmt.Errorf("%s: %w", at, err)
	}
	if !below(real, l.dir) {
		return fmt.Errorf("%s, a file outside the kustomization file's directory %s, which kustomize's default load restrictor refuses", at, core.Quote(l.dir))
	}
	return nil
}

// directory is the level of p, the directory r names, with its links
// resolved as kustomize's loader resolves them. A path with a name that
// holds .. and is no .., which kustomize reads as ambiguous, is refused.
func (w *walk) directory(at string, r ref, p string) (target, error) {
	for name := range strings.SplitSeq(r.text, "/") {
		if name != ".." && strings.Contains(name, "..") {
			return target{}, fmt.Errorf("%s, a path kustomize refuses as ambiguous", at)
		}
	}
	real, err := w.reader.Resolved(core.Source{File: p})
	if err != nil {
		return target{}, fmt.Errorf("%s: %w", at, err)
	}
	k, err := w.kustomizationIn(real)
	if err != nil {
		return target{}, fmt.Errorf("%s: %w", at, err)
	}
	return target{level: level{file: k, dir: real}}, nil
}

// httpFile reports whether a resource is a file kustomize fetches over
// HTTP, as its loader's IsRemoteFile does: a URL of the scheme http or
// https.
func httpFile(p string) bool {
	u, err := url.Parse(p)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

// gitRemote reports whether kustomize api v0.21.3's
// git.NewRepoSpecFromURL parses p as a git repository, which kustomize
// clones: after any query and a git:: prefix, a scheme of ssh, https, http
// or file, or a user before an @, or a github.com host; then a host; then
// a repository path that a _git/, a // or a .git ends, or that is two
// names long, the first file one aside, and that does not climb out of
// the repository.
func gitRemote(p string) bool {
	if path.IsAbs(p) {
		return false
	}
	p, _, _ = strings.Cut(p, "?")
	host, rest, ok := gitHost(p)
	if !ok {
		return false
	}
	return repoPath(rest, strings.HasPrefix(host, "file://"))
}

// gitHost splits p into its host, with its scheme and user, and the rest,
// as extractHost does, and reports whether p has one.
func gitHost(p string) (host, rest string, ok bool) {
	p, _ = cutFold(p, "git::")
	scheme, p := gitScheme(p)
	user := gitUser.FindString(p)
	p = p[len(user):]
	github := strings.HasPrefix(strings.ToLower(p), "github.com/") || strings.HasPrefix(strings.ToLower(p), "github.com:")
	scp := scheme == "" && (user != "" || github)
	switch {
	case scheme == "" && !scp:
		return "", "", false
	case scheme == "file://":
		return scheme, user + p, true
	}
	host = p
	if i := hostEnd(p, scp); i >= 0 {
		host, rest = p[:i+1], p[i+1:]
	}
	if github {
		host = "github.com/"
	}
	return scheme + user + host, rest, host != ""
}

// gitScheme is the scheme p starts with, in any case, of those
// extractScheme takes, and the rest of p.
func gitScheme(p string) (scheme, rest string) {
	for _, s := range []string{"ssh://", "https://", "http://", "file://"} {
		if after, found := cutFold(p, s); found {
			return s, after
		}
	}
	return "", p
}

// gitUser is the user extractUsername takes off before a host.
var gitUser = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]*@`)

// hostEnd is where the host of p ends: at its first slash, or for git's
// scp form at a colon before it.
func hostEnd(p string, scp bool) int {
	i := strings.Index(p, "/")
	if c := strings.Index(p, ":"); scp && (i == -1 || c > 0 && c < i) {
		i = c
	}
	return i
}

// cutFold is s after prefix, a prefix in lower case that s starts with in
// any case, and whether it does, as trimPrefixIgnoreCase lowers the bytes
// of s that prefix is long.
func cutFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.ToLower(s[:len(prefix)]) == prefix {
		return s[len(prefix):], true
	}
	return s, false
}

// repoPath reports whether rest, the path after a git remote's host,
// holds a repository, as parsePathParts splits it: up to a _git/ and the
// name after it, up to a //, or up to a .git, or else its first two
// names, or all of it for the file scheme; and whether the path within
// the repository stays in it.
func repoPath(rest string, all bool) bool {
	repo, root := "", ""
	switch {
	case strings.Contains(rest, "_git/"):
		i := strings.Index(rest, "_git/") + len("_git/")
		name, after, _ := strings.Cut(rest[i:], "/")
		repo, root = rest[:i]+name, after
	case strings.Contains(rest, "//"):
		repo, root, _ = strings.Cut(rest, "//")
	case strings.Contains(rest, ".git"):
		i := strings.Index(rest, ".git") + len(".git")
		repo, root = rest[:i], rest[i:]
	case all:
		repo = rest
	default:
		names := strings.Split(rest, "/")
		if len(names) < 2 {
			return false
		}
		repo, root = strings.Join(names[:2], "/"), strings.Join(names[2:], "/")
	}
	return repo != "" && strings.Split(path.Clean(strings.TrimPrefix(root, "/")), "/")[0] != ".."
}

// kustomizationNames are the names kustomize reads a directory's
// kustomization file by.
var kustomizationNames = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// kustomizationIn is the kustomization file of the directory dir. One with
// none, or with two, is refused, as kustomize refuses it.
func (w *walk) kustomizationIn(dir string) (string, error) {
	var found []string
	for _, name := range kustomizationNames {
		p := path.Join(dir, name)
		if info, err := w.reader.Stat(core.Source{File: p}); err == nil && !info.IsDir() {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("the directory %s holds no kustomization file (%s), which kustomize refuses", core.Quote(dir), strings.Join(kustomizationNames, ", "))
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("the directory %s holds both %s and %s, which kustomize refuses", core.Quote(dir), core.Quote(found[0]), core.Quote(found[1]))
}
