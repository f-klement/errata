package plugin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/provider"
)

// unusable is the extractor of an entry whose plugin errata could not run:
// it returns why, so its rule is unknown and names the plugin.
type unusable struct{ err error }

func (u unusable) Extract(context.Context, string) ([]check.Value, error) { return nil, u.err }

func (u unusable) ExtractWith(context.Context, string, map[string][]check.Value) ([]check.Value, error) {
	return nil, u.err
}

// extractor runs one entry of a plugin's kind: it reads the entry's files
// as a built in reader reads them, sends their bytes in one extract
// request, and checks the values the plugin returns.
type extractor struct {
	s     *Spec
	src   core.Source
	files *core.Files
	limit int64
	// walks are the entry's searches as errata walks them (Spec.walks),
	// nil for an entry whose description declares none.
	walks []walk
	// renders is the render the entry reads in place of its files, and
	// provider the provider that renders it; nil for an entry that names
	// no render.
	renders  provider.Rendering
	provider provider.Provider
}

// cannotRun is the extractor that returns why s's plugin cannot run s, and
// whether it cannot: the plugin's error, when errata could not run it at
// all, or the build request's, when it failed. Such an entry loads, and its
// rule is unknown when it runs.
func (s *Spec) cannotRun() (check.Extractor, bool) {
	why := s.plugin.noKind
	if s.res.done {
		why = s.res.failed
	}
	return unusable{why}, why != nil
}

// extractor checks where s reads and returns its extractor. A spec the
// plugin refused is a config error; an entry whose plugin errata could not
// run builds the extractor that returns why. An entry that names a render
// finds its provider among the set's under ctx.
func (s *Spec) extractor(ctx context.Context) (check.Extractor, error) {
	switch {
	case !s.res.done && s.plugin.noKind == nil:
		return nil, fmt.Errorf("%s: the entry was not sent to its plugin in a build request", s.plugin.pin.Name)
	case s.res.refused != nil:
		return nil, s.res.refused
	}
	if x, ok := s.cannotRun(); ok {
		return x, nil
	}
	x := &extractor{s: s, limit: core.MaxBytes(s.where.MaxBytes)}
	if s.render != nil {
		return x, x.rendering(ctx)
	}
	if err := x.where(); err != nil {
		return x, err
	}
	walks, err := s.walks()
	x.walks = walks
	return x, err
}

// where checks the entry's file or files, and keeps them in x. An entry
// whose description declares searches may name neither: it reads what
// its searches find, unless the plugin's describe reply sets needs_file.
func (x *extractor) where() error {
	w, key := x.s.where, x.s.plugin.pin.Name
	switch {
	case w.Files == nil && w.File == "":
		return x.noFileNamed()
	case w.Files == nil:
		src, err := core.CheckSource(key, w.File, w.MaxBytes)
		x.src = src
		return err
	case w.File != "":
		return fmt.Errorf("%s: file and files are both set; write file for one file, or files for the files a list or a glob names", key)
	case len(w.Files) == 0:
		return fmt.Errorf("%s: files lists no entry; name a file or a glob, or write file: for one file", key)
	}
	f, err := core.CheckFiles(key, w.Files, w.MaxBytes)
	x.files = &f
	return err
}

// noFileNamed is where's answer for an entry that names neither file nor
// files: nil when the description declares searches and the plugin does
// not set needs_file, since it reads what they find, and else why the
// entry needs a file.
func (x *extractor) noFileNamed() error {
	key := x.s.plugin.pin.Name
	switch {
	case x.s.plugin.desc.NeedsFile:
		return fmt.Errorf("%s: plugin %s reads the entry's own file, which its searches do not stand in for, and the entry names neither file: nor files:; write file: for the file the tool reads", key, x.s.plugin.exe.label)
	case len(x.s.res.searches) > 0:
		return nil
	}
	_, err := core.CheckSource(key, "", x.s.where.MaxBytes)
	return err
}

// rendering checks the render the entry names in place of its files, as
// an entry of rendered is checked (rendered.CheckSource), and keeps it and
// its provider in x. An entry whose description declares searches is
// refused: they look for a tool's files in the repository, and the
// plugin reads the objects the render returns.
func (x *extractor) rendering(ctx context.Context) error {
	key := x.s.plugin.pin.Name
	if len(x.s.res.searches) > 0 {
		return fmt.Errorf("%s: plugin %s searches the repository for its tool's files, and an entry that names a render is sent the objects the render returns in place of the repository's files; leave out render", key, x.s.plugin.exe.label)
	}
	set := x.s.plugin.set
	if set == nil || set.checkRender == nil {
		return fmt.Errorf("%s: errata was given no way to render here; this is a defect of errata", key)
	}
	r, err := set.checkRender(key, *x.s.render, x.s.where)
	if err != nil {
		return err
	}
	x.renders, x.provider = r, set.provider(ctx, x.s.render.Provider)
	return nil
}

// walk is one search as errata walks it: the directories it looks in,
// nearest first, the names it tries in each, the names it reports when
// each is a directory (wire.Search's Dirs), the patterns it matches in
// each after them, and the stop names whose presence in a directory ends
// the walk after that directory.
type walk struct {
	dirs, names, dirNames, stop []string
	patterns                    []pattern
}

// walks are the entry's searches as errata walks them, in their order, nil
// when the description declares no search. Every path a walk may look at,
// each name and each stop name in each of its directories, is checked
// when the config loads (checkPaths).
func (s *Spec) walks() ([]walk, error) {
	var out []walk
	seen := map[string]bool{}
	for _, search := range s.res.searches {
		dirs, err := s.dirs(search)
		if err != nil {
			return nil, err
		}
		patterns, err := s.patterns(search)
		if err != nil {
			return nil, err
		}
		w := walk{dirs: dirs, names: search.Names, dirNames: search.Dirs, stop: search.Stop, patterns: patterns}
		if err := s.checkPaths(seen, w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// dirs are the directories search looks in, nearest first: its dir, or
// the directory of the entry's file when it names none, and when it walks
// up, each directory above that to the root.
func (s *Spec) dirs(search wire.Search) ([]string, error) {
	var start string
	switch {
	case search.Dir != nil:
		start = *search.Dir
	case s.where.File != "":
		start = path.Dir(path.Clean(filepath.ToSlash(s.where.File)))
	default:
		return nil, fmt.Errorf("%s: plugin %s searches from the directory of the entry's file, and the entry names no file:; write file: for the file the tool starts from", s.plugin.pin.Name, s.plugin.exe.label)
	}
	dirs := []string{start}
	for search.Up && start != "." {
		start = path.Dir(start)
		dirs = append(dirs, start)
	}
	return dirs, nil
}

// checkPaths adds to seen each path w may look at that seen does not hold
// yet, so a path two searches name counts once, a pattern as its text. It
// refuses a path an entry's file could not be (core.CheckSource), so no
// path leaves the root, and more than wire.MaxCandidates paths in all.
func (s *Spec) checkPaths(seen map[string]bool, w walk) error {
	texts := make([]string, len(w.patterns))
	for i, p := range w.patterns {
		texts[i] = p.text
	}
	for _, d := range w.dirs {
		for _, n := range slices.Concat(w.names, w.dirNames, texts, w.stop) {
			p := path.Join(d, n)
			if seen[p] {
				continue
			}
			if len(seen) == wire.MaxCandidates {
				return fmt.Errorf("%s: plugin %s searches more than %d paths for the entry", s.plugin.pin.Name, s.plugin.exe.label, wire.MaxCandidates)
			}
			if _, err := core.CheckSource(s.plugin.pin.Name, p, s.where.MaxBytes); err != nil {
				return fmt.Errorf("plugin %s searches a path errata does not read: %w", s.plugin.exe.label, err)
			}
			seen[p] = true
		}
	}
	return nil
}

// Extract is ExtractWith with no other extractor's values.
func (x *extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith reads the entry's files under root and returns the values the
// plugin finds in them, given values, the values of each extractor its
// description reads. A files entry that names no file returns no value
// without starting the plugin, unless its description declares a search:
// the plugin then says what its tool does when it finds no file, such as
// where it looks next (a no_value reply), which an empty answer would hide.
//
// An entry that names a render sends the plugin the objects the render
// returns, as files under the paths of the files they came from
// (provider.Rendering), and each value the plugin returns is then at
// that file's line 0, since a rendered line is no line of the file, and
// not literal where the render says so (provider.Rendered).
func (x *extractor) ExtractWith(ctx context.Context, root string, values map[string][]check.Value) ([]check.Value, error) {
	files, seen, r, err := x.sources(ctx, root)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 && x.walks == nil {
		return []check.Value{}, nil
	}
	sent, err := x.values(values)
	if err != nil {
		return nil, err
	}
	req := wire.ExtractRequest{Protocol: x.s.plugin.desc.Protocol, Op: wire.OpExtract, Spec: object(x.s.res.fields), Files: files, Values: sent, MaxBytes: x.limit}
	if req.Protocol >= wire.Protocol7 {
		req.NotDirs = seen.notDirs
	}
	// dirs is empty below protocol 8, which has no search with dirs
	// (wire.Description.CheckSearches).
	req.Dirs = seen.dirs
	out, stderr, err := x.s.plugin.exe.run(ctx, req, limits{timeout: extractTimeout, stdout: x.stdoutBound(files)})
	if err != nil {
		return nil, err
	}
	got, err := x.answer(out, stderr, files)
	if err != nil || r == nil {
		return got, err
	}
	return fromRender(got, r), nil
}

// sources are the files the extract request sends: the entry's own, read
// under root, with what its searches saw of directories (read), or for an
// entry that names a render, the objects the render returns as files,
// with what the render says of them.
func (x *extractor) sources(ctx context.Context, root string) ([]wire.File, looked, provider.Rendered, error) {
	if x.renders == nil {
		files, seen, err := x.read(ctx, root)
		return files, seen, nil, err
	}
	r, err := x.renders.Render(ctx, root, x.provider)
	if err != nil || r == nil {
		return nil, looked{}, nil, err
	}
	files := make([]wire.File, len(r.Files()))
	for i, f := range r.Files() {
		files[i] = wire.File{Path: f.Path, Data: f.Data}
	}
	return files, looked{}, r, nil
}

// looked is what an entry's searches saw of directories, each path in the
// order the walks met it and once: the paths they looked in as a
// directory and found to be none, the request's not_dirs, and the paths
// of a search's dirs that are directories, the request's dirs.
type looked struct {
	notDirs, dirs []string
}

// fromRender is vs, values the plugin read in r's files, each at its
// file's line 0, every node of its data too, and not literal where r says
// its object is. r judges a map's or a record's every scalar and key as
// well as its text, which shows only its first 256 bytes.
func fromRender(vs []check.Value, r provider.Rendered) []check.Value {
	for i := range vs {
		v := &vs[i]
		notLiteral := func(s string) bool { return r.NotLiteral(v.At.File, v.At.Line, s) }
		v.NotLiteral = v.NotLiteral || notLiteral(v.Text) || anyScalar(v.Data, notLiteral)
		v.At.Line = 0
		atLine0(v.Data)
	}
	return vs
}

// anyScalar reports whether f holds for a scalar or a key of d or below it.
func anyScalar(d *check.Data, f func(string) bool) bool {
	if d == nil {
		return false
	}
	if d.Kind == check.DataScalar {
		return f(d.Text)
	}
	return slices.ContainsFunc(d.Keys, f) || slices.ContainsFunc(d.Items, func(it *check.Data) bool { return anyScalar(it, f) })
}

// atLine0 puts d and every node below it at line 0 of its file.
func atLine0(d *check.Data) {
	if d == nil {
		return
	}
	d.At.Line = 0
	for _, it := range d.Items {
		atLine0(it)
	}
}

// answer is the values of out, the plugin's extract reply to a request
// that sent files, or its error or no_value, and the refusal of a reply
// errata does not take, with stderr, what the plugin wrote there.
func (x *extractor) answer(out, stderr []byte, files []wire.File) ([]check.Value, error) {
	reply, got, err := x.reply(out, files)
	switch {
	case err != nil:
		return nil, x.s.plugin.refuse("extract", err, stderr)
	case reply.Error != nil:
		return nil, fmt.Errorf("plugin %s could not read its files: %s", x.s.plugin.exe.label, strconv.Quote(*reply.Error))
	case reply.NoValue != nil:
		return nil, &check.NoValue{Reason: "plugin " + x.s.plugin.exe.label + " says " + strconv.Quote(*reply.NoValue)}
	}
	return got, nil
}

// reply reads out, an extract reply to a request that sent files, and
// returns it with its values as check holds them, or why errata does not
// take it. A reply that holds an error or no_value has no values to check.
func (x *extractor) reply(out []byte, files []wire.File) (wire.ExtractReply, []check.Value, error) {
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		return reply, nil, err
	}
	if reply.Error != nil || reply.NoValue != nil {
		return reply, nil, nil
	}
	got, err := x.check(reply.Values, files)
	return reply, got, err
}

// stdoutBound is the most of an extract reply's stdout errata holds: 6
// times max_bytes, 160 bytes and 6 times the longest path of the request
// for each of MaxValues values, and 64 KiB (docs/plugin-protocol.md,
// Bounds).
func (x *extractor) stdoutBound(files []wire.File) int64 {
	longest := 0
	for _, f := range files {
		longest = max(longest, len(f.Path))
	}
	return 6*x.limit + int64(check.MaxValues)*(160+6*int64(longest)) + 64<<10
}

// read reads the entry's files under root with every check a built in
// reader's files get, and then each path its searches name that is there,
// the files of a set or a search at most max_bytes in all, and returns
// them with what the searches saw of directories.
func (x *extractor) read(ctx context.Context, root string) ([]wire.File, looked, error) {
	if x.files == nil && x.walks == nil {
		data, err := x.src.Read(ctx, root)
		if err != nil {
			return nil, looked{}, err
		}
		return []wire.File{{Path: x.src.File, Data: data}}, looked{}, nil
	}
	if err := x.checkRoot(root); err != nil {
		return nil, looked{}, err
	}
	named, err := x.named(ctx, root)
	if err != nil || len(named) == 0 && x.walks == nil {
		return nil, looked{}, err
	}
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, looked{}, err
	}
	defer r.Close()
	return x.readSet(r, named)
}

// globBytes are the bytes a tool may read as glob syntax in the absolute
// path of the root: { } [ ] , and \.
const globBytes = "{}[],\\"

// checkRoot refuses an entry that searches when the absolute path of root,
// or that path with its links resolved, holds one of globBytes.
// EditorConfig's core-py and core-js build a section's glob from the
// absolute directory of its file, so under a directory such as {a,b} or
// [x] they match other sections than a plugin does, which sees only paths
// inside the repository. errata cannot tell which tools do that, so it
// refuses every search there: a refusal leaves the rule unknown, where an
// answer could be a wrong value. Both paths count. The absolute one keeps
// the links of a root given with them, and joins a relative root to the
// working directory as $PWD names it, the name a shell and Emacs build
// paths from. The resolved one is what the core reader opens and what a
// tool's getcwd returns. A root errata knows by clean names alone cannot
// know other names its directory has, such as a link or a mount named
// {a,b} that an editor opens it through. On Windows the separator \ is
// read as /, so only a \ in a name counts.
func (x *extractor) checkRoot(root string) error {
	if x.walks == nil {
		return nil
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if err := x.refuseGlobByte(abs, ""); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}
	return x.refuseGlobByte(resolved, ", with its links resolved,")
}

// refuseGlobByte refuses a search in the root at path when path holds one
// of globBytes, naming the byte and path; how says which of the root's
// paths it is.
func (x *extractor) refuseGlobByte(path, how string) error {
	slashed := filepath.ToSlash(path)
	i := strings.IndexAny(slashed, globBytes)
	if i < 0 {
		return nil
	}
	return fmt.Errorf("%s: plugin %s searches for its tool's files, and the repository's root%s %s holds `%c`; errata searches in no root whose path, as given or with its links resolved, holds { } [ ] , or \\, since a tool may read that path as a glob and find other settings than the plugin; move the checkout to a path without them", x.s.plugin.pin.Name, x.s.plugin.exe.label, how, path, slashed[i])
}

// named are the entry's own files: the files its files name, its file, or
// none for an entry that only searches. Its file is cleaned, as the files
// a list or a glob names are and as a search joins its paths: the file a
// search names in another spelling, such as ./src/.editorconfig for
// src/.editorconfig, then reaches the plugin once and under the searched
// name, which the plugin looks it up by.
func (x *extractor) named(ctx context.Context, root string) ([]core.Named, error) {
	if x.files != nil {
		return x.files.List(ctx, root)
	}
	if x.src.File == "" {
		return nil, nil
	}
	return []core.Named{{File: path.Clean(filepath.ToSlash(x.src.File))}}, nil
}

// readSet reads each of named with r, and then walks each search, each
// file to what the files before it left of max_bytes. It returns the
// files with what the walks saw of directories.
func (x *extractor) readSet(r *core.Reader, named []core.Named) ([]wire.File, looked, error) {
	// files is [] and never nil, which the request would write as null.
	s := sending{files: []wire.File{}, left: x.limit, at: map[string]bool{}, sent: map[string]bool{}, listed: maxListed, once: map[string]bool{}}
	for _, n := range named {
		if err := x.add(r, &s, n.File); err != nil {
			return nil, looked{}, err
		}
	}
	for _, w := range x.walks {
		if err := x.search(r, &s, w); err != nil {
			return nil, looked{}, err
		}
	}
	return s.files, s.looked, nil
}

// sending is what an extract request's files hold so far: the files, what
// is left of max_bytes, where each of the entry's own files is once the
// links on its way are followed, each path sent, the entries the listings
// of patterns may still read (core.Reader.Matching), the files patterns
// matched, the directories the walks of deep patterns entered, and what
// the walks saw of directories so far, with once holding each path
// recorded there, keyed by its member.
type sending struct {
	files   []wire.File
	left    int64
	at      map[string]bool
	sent    map[string]bool
	listed  int
	matches int
	entered int
	looked
	once map[string]bool
}

// notDir records dir, a path a walk looked in as a directory and found to
// be none, once.
func (s *sending) notDir(dir string) {
	if !s.once["not_dirs "+dir] {
		s.once["not_dirs "+dir] = true
		s.notDirs = append(s.notDirs, dir)
	}
}

// dir records dir, a path of a search's dirs that is a directory, once.
func (s *sending) dir(dir string) {
	if !s.once["dirs "+dir] {
		s.once["dirs "+dir] = true
		s.dirs = append(s.dirs, dir)
	}
}

// put sends data as the file at file, a clean path.
func (s *sending) put(file string, data []byte) {
	s.left -= int64(len(data))
	s.sent[file] = true
	s.files = append(s.files, wire.File{Path: file, Data: data})
}

// add reads file, one of the entry's own, with r to what is left of
// max_bytes and sends it, unless a file of the entry before it led to the
// same file. A file that is not there is refused, as a built in reader
// refuses it.
func (x *extractor) add(r *core.Reader, s *sending, file string) error {
	if at, err := r.Resolved(core.Source{File: file}); err == nil {
		if s.at[at] {
			return nil
		}
		s.at[at] = true
	}
	data, err := r.Read(core.Source{File: file, Limit: s.left})
	if err != nil {
		return x.readError(err)
	}
	s.put(file, data)
	return nil
}

// search sends each path w names that is there, and each file its
// patterns match, a directory at a time, nearest first, and ends after a
// directory that holds one of w's stop names, as the tool ends its walk
// there. Its start must be a directory of the repository (checkStart).
func (x *extractor) search(r *core.Reader, s *sending, w walk) error {
	if err := x.checkStart(r, w.dirs[0]); err != nil {
		return err
	}
	for _, d := range w.dirs {
		if err := x.searchIn(r, s, w, d); err != nil {
			return err
		}
		if stop, err := stopsAt(r, d, w.stop); err != nil || stop {
			return err
		}
	}
	return nil
}

// searchIn sends each path w names in the directory d that is there, in
// w's order, then records each of w's dir names there that is a
// directory, then sends each file w's patterns match there, pattern by
// pattern. A name w's dir names hold too is not read when it is a
// directory.
func (x *extractor) searchIn(r *core.Reader, s *sending, w walk, d string) error {
	for _, n := range w.names {
		if slices.Contains(w.dirNames, n) && isDir(r, path.Join(d, n)) {
			continue
		}
		if err := x.addSearched(r, s, path.Join(d, n)); err != nil {
			return err
		}
	}
	for _, n := range w.dirNames {
		if err := lookDir(r, s, d, n); err != nil {
			return err
		}
	}
	for _, p := range w.patterns {
		if err := x.matchIn(r, s, d, d, p, p.names); err != nil {
			return err
		}
	}
	return nil
}

// addSearched reads the searched path p with r to what is left of
// max_bytes and sends it, unless p itself was sent before. A path that is
// not there, or that runs through a file where a directory would be, is
// passed over, as the tool passes over it, and the name on its way that is
// no directory is recorded (notDirOn); any other error refuses the entry,
// so the plugin never answers from a later file when errata could not
// read the tool's first. A file two paths lead to is sent under each,
// since the tool takes it by one name, and an entry's file that is a link
// to it must not hide that name from the plugin.
func (x *extractor) addSearched(r *core.Reader, s *sending, p string) error {
	return x.addSearchedAs(r, s, p, p)
}

// addSearchedAs is addSearched of p read by real, the path of the same
// file with links on the way resolved.
func (x *extractor) addSearchedAs(r *core.Reader, s *sending, p, real string) error {
	if s.sent[p] {
		return nil
	}
	data, err := r.Read(core.Source{File: real, Limit: s.left})
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		notDirOn(r, s, p)
		return nil
	case notThere(err):
		return nil
	case err != nil:
		return x.readError(err)
	}
	s.put(p, data)
	return nil
}

// notDirOn records the directory on the way to p, a path a read found to
// run through something that is no directory, that is there and is no
// directory, as a read looks at it, links followed. Nothing below it is
// there, so it is the one such name on the way. A search's directories
// are directories (checkStart), so only a name it joins to them can be
// the one.
func notDirOn(r *core.Reader, s *sending, p string) {
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		if noDir(r, d) {
			s.notDir(d)
			return
		}
	}
}

// lookDir records the path of n, a name of a search's dirs, in the
// directory d when it is a directory, links followed, as a stop name is
// looked at. A name that is not there, or is something else, is passed
// over; one that runs through a file records the name on its way that is
// no directory, as addSearched does. A name errata cannot look at, such
// as a link out of the repository, refuses the entry: the plugin would
// read it as no directory.
func lookDir(r *core.Reader, s *sending, d, n string) error {
	p := path.Join(d, n)
	info, err := r.Stat(core.Source{File: p})
	switch {
	case err == nil && info.IsDir():
		s.dir(p)
	case notThere(err) && strings.Contains(n, "/"):
		notDirOn(r, s, p)
	case err != nil && !notThere(err):
		return err
	}
	return nil
}

// isDir reports whether p is there and is a directory, as a read looks at
// it, links followed.
func isDir(r *core.Reader, p string) bool {
	info, err := r.Stat(core.Source{File: p})
	return err == nil && info.IsDir()
}

// noDir reports whether p is there and is no directory, as a read looks
// at it, links followed.
func noDir(r *core.Reader, p string) bool {
	info, err := r.Stat(core.Source{File: p})
	return err == nil && !info.IsDir()
}

// readError is err, the error of a read of one of the entry's files or a
// searched one, saying that max_bytes bounds them together when the read
// passed it.
func (x *extractor) readError(err error) error {
	if errors.Is(err, core.ErrTooLarge) {
		return fmt.Errorf("%s: %w; the files the extractor reads hold at most max_bytes, %d, in all", x.s.plugin.pin.Name, err, x.limit)
	}
	return err
}

// notThere reports whether err says nothing is at a path: no file, or a
// name on the way that is a file where a directory would be, which core's
// Read leaves as ENOTDIR.
func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// stopsAt reports whether dir holds one of stop. errata looks at each as
// a read looks at a file, following links, and reads none of them, so a
// .git directory and a submodule's .git file count, a link that leads
// nowhere is not there, as it is to the tools, and a stop name that errata
// cannot look at, such as a link out of the repository, refuses the entry:
// walking on past it could send a file from above the tool's root.
func stopsAt(r *core.Reader, dir string, stop []string) (bool, error) {
	for _, n := range stop {
		_, err := r.Stat(core.Source{File: path.Join(dir, n)})
		if err == nil {
			return true, nil
		}
		if !notThere(err) {
			return false, err
		}
	}
	return false, nil
}

// checkStart refuses a search whose start, dir, is no directory of the
// repository. The tool cannot run in a directory that is not there, so an
// answer from a file above it describes no run of the tool, and a mistyped
// dir would pass unseen; an entry's file: that is not there is refused
// too. A start that runs through a link is refused as well: one tool walks
// up from the path as written, as EditorConfig's cores do, another from
// the directory the link leads to, as ruff does, and the parents of the
// two are not the same directories.
func (x *extractor) checkStart(r *core.Reader, dir string) error {
	if dir == "." {
		return nil
	}
	at, err := r.Resolved(core.Source{File: dir})
	var info fs.FileInfo
	if err == nil {
		info, err = r.Stat(core.Source{File: at})
	}
	switch {
	case err != nil && !notThere(err):
		return err
	case err != nil || !info.IsDir():
		return fmt.Errorf("%s: plugin %s searches from %s, which is no directory of the repository; write a dir that is there", x.s.plugin.pin.Name, x.s.plugin.exe.label, dir)
	}
	return x.unlinked(dir, filepath.ToSlash(at))
}

// unlinked refuses a search whose start, dir, resolves to at, another
// path: a link on the way leads there. Its message names at and does not
// advise writing it, since a tool that walks up from the path as written
// reads other files from at.
func (x *extractor) unlinked(dir, at string) error {
	if at == path.Clean(dir) {
		return nil
	}
	return fmt.Errorf("%s: plugin %s searches from %s, which a symlink leads to %s; errata searches from no path a symlink is on, since a tool may walk up from either path and the two can find different files", x.s.plugin.pin.Name, x.s.plugin.exe.label, dir, at)
}

// values are the values of each extractor the description reads, as a
// request carries them. A value that is not valid UTF-8 is refused before
// the plugin starts, since JSON would carry it only with each bad byte
// replaced.
func (x *extractor) values(values map[string][]check.Value) (map[string][]wire.Value, error) {
	out := map[string][]wire.Value{}
	for _, name := range x.s.res.desc.Reads {
		vs := make([]wire.Value, 0, len(values[name]))
		for _, v := range values[name] {
			w, ok := toWire(v)
			if !ok {
				return nil, fmt.Errorf("the value of extractor %q at %s holds a byte that is not UTF-8, which plugin %s cannot be sent", name, v.At, x.s.plugin.exe.label)
			}
			vs = append(vs, w)
		}
		out[name] = vs
	}
	return out, nil
}

// toWire is v as a request carries it, and whether its text is all valid
// UTF-8.
func toWire(v check.Value) (wire.Value, bool) {
	w := wire.Value{File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral}
	ok := utf8.ValidString(v.At.File)
	text := func(s string) *string {
		ok = ok && utf8.ValidString(s)
		return &s
	}
	if v.HasKey || v.Key != "" {
		w.Key = text(v.Key)
	}
	if v.Condition != "" {
		w.Condition = text(v.Condition)
	}
	if v.Data == nil {
		w.Text = text(v.Text)
		return w, ok
	}
	n, nodeOK := toNode(v.Data)
	w.Data = n
	return w, ok && nodeOK
}

// toNode is d as a request carries it, and whether its keys and scalars are
// all valid UTF-8.
func toNode(d *check.Data) (*wire.Node, bool) {
	n := &wire.Node{Line: d.At.Line}
	switch d.Kind {
	case check.DataScalar:
		s := d.Text
		n.Scalar = &s
		return n, utf8.ValidString(s)
	case check.DataMap:
		var ok bool
		n.Map, ok = toPairs(d)
		return n, ok
	default:
		var ok bool
		n.List, ok = toNodes(d.Items)
		return n, ok
	}
}

// toPairs are the keys and items of d, a mapping, as a request carries
// them, and whether they are all valid UTF-8.
func toPairs(d *check.Data) ([]wire.Pair, bool) {
	items, ok := toNodes(d.Items)
	pairs := make([]wire.Pair, len(items))
	for i, it := range items {
		pairs[i] = wire.Pair{Key: d.Keys[i], Value: it}
		ok = ok && utf8.ValidString(d.Keys[i])
	}
	return pairs, ok
}

// toNodes are items as a request carries them, and whether they are all
// valid UTF-8.
func toNodes(items []*check.Data) ([]wire.Node, bool) {
	out := make([]wire.Node, len(items))
	ok := true
	for i, it := range items {
		c, itOK := toNode(it)
		out[i], ok = *c, ok && itOK
	}
	return out, ok
}

// check holds the values of a reply to what the protocol asks of them and
// returns them as check holds them: each in one of the request's files, on
// a line the file has, of the shape the description says, marked not
// literal only when the description allows it, and all of them within
// MaxValues and max_bytes, counting each value's key and condition.
func (x *extractor) check(values []wire.Value, files []wire.File) ([]check.Value, error) {
	lines := make(map[string]int, len(files))
	for _, f := range files {
		lines[f.Path] = core.LineOf(f.Data, len(f.Data))
	}
	b := budget{limit: x.limit}
	out := make([]check.Value, 0, len(values))
	for i, w := range values {
		v, err := x.value(w, lines, &b)
		if err != nil {
			return nil, fmt.Errorf("value %d: %w", i, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// budget is what the values so far hold: nodes against MaxValues and bytes
// against max_bytes.
type budget struct {
	nodes int
	bytes int64
	limit int64
}

// add counts n nodes and b bytes, and refuses the sum past either bound.
func (b *budget) add(n int, bytes int64) error {
	if b.nodes += n; b.nodes > check.MaxValues {
		return fmt.Errorf("the values pass %d, the limit on an extractor's values, each node of a mapping one", check.MaxValues)
	}
	if b.bytes += bytes; b.bytes > b.limit {
		return fmt.Errorf("the values hold more than %d bytes in all, counting each key and condition, the extractor's max_bytes; set max_bytes: higher", b.limit)
	}
	return nil
}

// value checks one value of a reply and returns it as check holds it.
func (x *extractor) value(w wire.Value, lines map[string]int, b *budget) (check.Value, error) {
	last, ok := lines[w.File]
	if !ok {
		return check.Value{}, fmt.Errorf("its file %s is none of the request's files", strconv.Quote(w.File))
	}
	if w.Line < 0 || w.Line > last {
		return check.Value{}, fmt.Errorf("its line %d is not in %s, which has %d lines", w.Line, w.File, last)
	}
	d := x.s.res.desc
	if w.NotLiteral && !d.NotLiteral {
		return check.Value{}, errors.New("it is marked not literal, and the description says no value is")
	}
	v := check.Value{At: check.Location{File: w.File, Line: w.Line}, NotLiteral: w.NotLiteral}
	extra := int64(0)
	if w.Key != nil {
		v.Key, v.HasKey, extra = *w.Key, true, int64(len(*w.Key))
	}
	if w.Condition != nil {
		v.Condition, extra = *w.Condition, extra+int64(len(*w.Condition))
	}
	if err := x.shaped(&v, w, d, last); err != nil {
		return check.Value{}, err
	}
	n, size := v.Size()
	return v, b.add(n, size+extra)
}

// shaped sets v's text or data from w, refusing a value whose shape is not
// the description's.
func (x *extractor) shaped(v *check.Value, w wire.Value, d check.Description, last int) error {
	if d.Shape == check.ShapeFlat {
		if w.Text == nil || w.Data != nil {
			return errors.New("it is no flat value: it needs text and no data")
		}
		v.Text = *w.Text
		return nil
	}
	return whole(v, w, d, last)
}

// whole sets v's data from w, a value handed over whole, refusing one that
// is no mapping or, for a record, whose keys are not the record's fields.
func whole(v *check.Value, w wire.Value, d check.Description, last int) error {
	if w.Text != nil || w.Data == nil || w.Data.Map == nil {
		return errors.New("it is no value handed over whole: it needs data, a mapping, and no text")
	}
	data, err := fromNode(*w.Data, w.File, last)
	if err != nil {
		return err
	}
	if d.Shape == check.ShapeRecord && !equalKeys(data.Keys, d.Fields) {
		return fmt.Errorf("its keys %q are not the record's fields %q", data.Keys, d.Fields)
	}
	v.Data, v.Text = data, data.Show(check.ShownBytes)
	return nil
}

// equalKeys reports whether a and b hold the same keys in the same order.
func equalKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// fromNode is n, a node of a value in file, whose last line is last, as
// check holds it, refusing a node whose line is not in the file.
func fromNode(n wire.Node, file string, last int) (*check.Data, error) {
	if n.Line < 0 || n.Line > last {
		return nil, fmt.Errorf("a node's line %d is not in %s, which has %d lines", n.Line, file, last)
	}
	d := &check.Data{At: check.Location{File: file, Line: n.Line}}
	var err error
	switch {
	case n.Scalar != nil:
		d.Kind, d.Text = check.DataScalar, *n.Scalar
	case n.Map != nil:
		d.Kind = check.DataMap
		if d.Keys, err = keysOf(n.Map); err == nil {
			d.Items, err = fromNodes(n.Map, func(p wire.Pair) wire.Node { return p.Value }, file, last)
		}
	default:
		d.Kind = check.DataList
		d.Items, err = fromNodes(n.List, func(n wire.Node) wire.Node { return n }, file, last)
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

// keysOf are the keys of a mapping node's pairs, refusing a key written
// twice, which no file a built in reader reads yields.
func keysOf(pairs []wire.Pair) ([]string, error) {
	var keys []string
	for _, p := range pairs {
		if slices.Contains(keys, p.Key) {
			return nil, fmt.Errorf("a mapping holds the key %s twice", strconv.Quote(p.Key))
		}
		keys = append(keys, p.Key)
	}
	return keys, nil
}

// fromNodes is the node of each of items, by node, as check holds it.
func fromNodes[T any](items []T, node func(T) wire.Node, file string, last int) ([]*check.Data, error) {
	var out []*check.Data
	for _, it := range items {
		c, err := fromNode(node(it), file, last)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
