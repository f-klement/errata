package ini

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// The fail2ban dialect reads fail2ban's configuration as fail2ban 1.1's
// ConfigReader and SafeConfigParserWithIncludes read it, from
// fail2ban/client/configreader.py and configparserinc.py:
//
//   - each file as Python's configparser reads it in strict mode, with keys
//     in lower case, sections as written, no key before the first header,
//     and a ; that white space comes before starting a comment, as
//     fail2ban's inline_comment_prefixes make it; a key or a section written
//     twice in one file and a line with no = or : are refused, as fail2ban
//     refuses them; so is a file that is not UTF-8, which fail2ban logs and
//     passes over, starting without its values;
//   - with files:, the files of one jail or fail2ban configuration in
//     fail2ban's order, the last write winning: jail.conf, jail.d/*.conf by
//     name, jail.local, jail.d/*.local by name;
//   - every section has the keys of [DEFAULT] it does not set itself;
//   - %(name)s is resolved against the section, then [DEFAULT], %(sec/key)s
//     against another section, %(default/key)s against [DEFAULT], and
//     %(__name__)s is the section's name, all as BasicInterpolationWithName
//     resolves them, on the values every file left; %% is %;
//   - [INCLUDES] before and after read the files they name before and after
//     the file, each followed by the .local beside it when there is one.
//
// A value whose %(name)s errata cannot resolve is returned as written and
// marked not literal: a name no file sets, one under known/, which fail2ban
// fills from the jail's filter at run time, fail2ban_version and
// fail2ban_confpath, which fail2ban-client sets, and %(__name__)s in
// [DEFAULT], which each jail resolves to its own name. A value that refers
// past configparser's ten levels, as a name that refers to itself does, and
// a % that is not %% or %(name)s, are refused, as fail2ban refuses them; so
// is a %(known/key)s whose fallback fail2ban refuses (probeKnown).
//
// The host always holds the family's base file, jail.conf or fail2ban.conf,
// which the package ships and the other files override. When the files read
// do not hold it, a value the section takes from [DEFAULT] is not literal:
// the base file may set the key in the section, as Debian's jail.conf sets
// [sshd] port = ssh (f2bStore.baseUnseen). Nor is a value a .conf drop-in
// wrote last, since the host may hold a drop-in that sorts after it, as
// Debian's jail.d/defaults-debian.conf sorts after jail.d/custom.conf
// (f2bValue.dropIn). A section's own key a .local file wrote is literal:
// every .local is read after every .conf.
var fail2banDialect = &iniDialect{
	name:  "fail2ban",
	files: func(file string) bool { _, ok := f2bPlaceOf(file); return ok },
	query: fail2banQuery,
	read: func(data []byte, m *core.Meter, visit func(*core.Entry) error) error {
		return readConfigparser(data, configparser{fail2ban: true}, m, visit)
	},
}

// f2bFamilies are the names fail2ban-client reads configuration under:
// jail for the jails, fail2ban for the server's own settings.
var f2bFamilies = []string{"jail", "fail2ban"}

// f2bLocalExt is the extension of a file that overrides the .conf beside
// it, and f2bKnownPrefix the prefix of a name such as %(known/key)s, whose
// value the jail's filter sets at run time.
const (
	f2bLocalExt    = ".local"
	f2bKnownPrefix = "known/"
)

// The places of a family's files in fail2ban's order (ConfigReaderUnshared.read),
// from 1: a file of no family has none.
const (
	f2bConf      = iota + 1 // jail.conf
	f2bDropConf             // jail.d/*.conf
	f2bLocal                // jail.local
	f2bDropLocal            // jail.d/*.local
	f2bUnread               // a file of jail.d fail2ban does not read
)

// f2bPlace is where a file stands among its family's: the directory that
// stands for /etc/fail2ban, the family, its place in the order and its
// name, without a template suffix.
type f2bPlace struct {
	dir, family string
	order       int
	name        string
}

// f2bPlaceOf is the place of file, by its name once a template suffix is
// taken off, and false for a file of no family: a file in jail.d or
// fail2ban.d, of which fail2ban's glob reads a .conf or .local whose name
// does not start with a dot, or jail.conf, jail.local, fail2ban.conf or
// fail2ban.local.
func f2bPlaceOf(file string) (f2bPlace, bool) {
	p := path.Clean(filepath.ToSlash(core.Untemplated(file)))
	dir, base := path.Dir(p), path.Base(p)
	for _, fam := range f2bFamilies {
		if path.Base(dir) != fam+".d" {
			continue
		}
		pl := f2bPlace{dir: path.Dir(dir), family: fam, order: f2bUnread, name: base}
		switch {
		case strings.HasPrefix(base, "."):
		case strings.HasSuffix(base, ".conf"):
			pl.order = f2bDropConf
		case strings.HasSuffix(base, f2bLocalExt):
			pl.order = f2bDropLocal
		}
		return pl, true
	}
	for _, fam := range f2bFamilies {
		switch base {
		case fam + ".conf":
			return f2bPlace{dir: dir, family: fam, order: f2bConf, name: base}, true
		case fam + f2bLocalExt:
			return f2bPlace{dir: dir, family: fam, order: f2bLocal, name: base}, true
		}
	}
	return f2bPlace{}, false
}

// fail2banQuery checks a fail2ban spec: a section, since fail2ban reads no
// key outside one, and a key in lower case, as configparser keeps it. A
// key fail2ban sets at run time is refused, since no file holds its value,
// and so is a section KNOWN/<s>, which fail2ban fills as it reads.
func fail2banQuery(i Spec) (core.Query, error) {
	if err := onlyDialect(i, false, false); err != nil {
		return core.Query{}, err
	}
	if i.Section == "" {
		return core.Query{}, errors.New("section is required: fail2ban reads a key only under a section; write section: DEFAULT for the defaults")
	}
	if i.Key == "" {
		return core.Query{}, errors.New("key is required")
	}
	if strings.HasPrefix(i.Section, "KNOWN/") {
		return core.Query{}, fmt.Errorf("section %s is one fail2ban fills as it reads, with the values later files override, so errata does not read the value fail2ban gives it", core.Quote(i.Section))
	}
	key := strings.ToLower(i.Key)
	if f2bRunTimeDefault(key) || strings.HasPrefix(key, f2bKnownPrefix) {
		return core.Query{}, fmt.Errorf("key %s is one fail2ban sets at run time, from its own build or the jail's filter, so no file errata reads holds its value", core.Quote(i.Key))
	}
	return core.Query{Section: []byte(i.Section), Key: []byte(key), HasKey: true}, nil
}

// f2bRunTimeDefault reports a name fail2ban-client adds to [DEFAULT] before
// it reads a jail (JailReader.getOptions), over any value a file gives it.
func f2bRunTimeDefault(name string) bool {
	return name == "fail2ban_version" || name == "fail2ban_confpath"
}

// f2bExtractor is a built fail2ban extractor: the file it reads, or the
// files a files: key names, and the section and key, the key in lower case.
type f2bExtractor struct {
	core.Source
	files   core.Files
	limit   int64
	section string
	key     string
}

// buildFail2ban is the extractor of a fail2ban spec, whose names q holds.
func buildFail2ban(i Spec, q core.Query) (check.Extractor, error) {
	x := f2bExtractor{section: string(q.Section), key: string(q.Key)}
	var err error
	switch {
	case i.File != "" && i.Files != nil:
		return nil, errors.New("ini: file and files are both set; write file for one file and what it includes, or files for a jail's files")
	case i.Files != nil:
		x.files, err = core.CheckFiles(Kind.Key, i.Files, i.MaxBytes)
		x.limit = core.MaxBytes(i.MaxBytes)
	default:
		x.Source, err = core.CheckSource(Kind.Key, i.File, i.MaxBytes)
		x.limit = x.Limit
	}
	if err != nil {
		return nil, err
	}
	return x, nil
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x f2bExtractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the file, or the files of files: in fail2ban's order, with
// the files they include, under root, and returns the value fail2ban
// resolves for the key in the section, if any.
func (x f2bExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	tops, home, err := x.tops(core.NewTracked(ctx, root))
	if err != nil {
		return nil, err
	}
	l := newF2bLoader(diskF2b{r}, home, x.limit, core.NewMeter(len(x.section)+len(x.key)))
	l.store.baseUnseen = f2bBaseUnseen(tops)
	if err := l.load(tops); err != nil {
		return nil, err
	}
	return l.store.value(x.section, x.key, l.meter)
}

// tops are the files the spec names, in fail2ban's order, and the directory
// that stands for /etc/fail2ban, under which an absolute include is read.
// With file:, the file alone, whose directory stands for it, or for a file
// of jail.d the directory above.
func (x f2bExtractor) tops(tracked *core.Tracked) ([]string, string, error) {
	if x.File != "" {
		home := path.Dir(filepath.ToSlash(x.File))
		if p, ok := f2bPlaceOf(x.File); ok {
			home = p.dir
		}
		return []string{x.File}, home, nil
	}
	named, err := tracked.List(x.files)
	if err != nil {
		return nil, "", err
	}
	var names []string
	for _, n := range named {
		names = append(names, n.File)
	}
	return f2bFamilyFiles(tracked, names)
}

// f2bBaseUnseen reports whether tops, the files an extraction reads, are
// files of a family that do not hold its base file, jail.conf or
// fail2ban.conf, which the host holds and they override. A file of no
// family stands alone.
func f2bBaseUnseen(tops []string) bool {
	family := false
	for _, f := range tops {
		p, ok := f2bPlaceOf(f)
		if p.order == f2bConf {
			return false
		}
		family = family || ok
	}
	return family
}

// f2bFamilyFiles are the files fail2ban reads with the files names holds:
// those of names fail2ban reads, and every other file of their family that
// git tracks in their directory, since fail2ban reads them all and a later
// one overrides what names sets. They are in fail2ban's order, with the
// directory that stands for /etc/fail2ban. A file of no family, two
// families or two directories, and two files that stand for one file of
// the host, as jail.local and jail.local.j2 do, are refused.
func f2bFamilyFiles(tracked *core.Tracked, names []string) ([]string, string, error) {
	if len(names) == 0 {
		return nil, "", nil
	}
	var first f2bPlace
	for i, f := range names {
		p, ok := f2bPlaceOf(f)
		switch {
		case !ok:
			return nil, "", fmt.Errorf("ini: fail2ban: files names %s, which is no file of a jail or of fail2ban's own settings; fail2ban reads jail.conf, jail.local, fail2ban.conf, fail2ban.local and the .conf and .local files of jail.d and fail2ban.d, and the files they include", core.Quote(f))
		case i == 0:
			first = p
		case p.family != first.family:
			return nil, "", fmt.Errorf("ini: fail2ban: files names %s and %s, which fail2ban reads apart, as the %s and the %s configuration; name the files of one", core.Quote(names[0]), core.Quote(f), first.family, p.family)
		case p.dir != first.dir:
			return nil, "", fmt.Errorf("ini: fail2ban: files names %s and %s, which are in two directories, %s and %s, where fail2ban reads one, /etc/fail2ban; keep them in one, or read each with a file key of its own", core.Quote(names[0]), core.Quote(f), core.Quote(first.dir), core.Quote(p.dir))
		}
	}
	listed, err := trackedGlob(tracked, path.Join(first.dir, first.family+".*"), path.Join(first.dir, first.family+".d", "*"))
	if err != nil {
		return nil, "", err
	}
	return f2bOrder(append(names, listed...), first)
}

// f2bOrder is the files of files that fail2ban reads in the family of fam,
// each once, in fail2ban's order: by place, and in a drop-in directory by
// name, as Python sorts a glob's paths. Two files that stand for one name
// on the host are refused.
func f2bOrder(files []string, fam f2bPlace) ([]string, string, error) {
	keep, err := f2bKeep(files, fam)
	if err != nil {
		return nil, "", err
	}
	slices.SortFunc(keep, comparePlaced)
	out := make([]string, len(keep))
	for i, k := range keep {
		out[i] = k.file
	}
	return out, fam.dir, nil
}

// f2bPlaced is a file and its place.
type f2bPlaced struct {
	file string
	p    f2bPlace
}

// f2bKeep is the files fail2ban reads in the family of fam, each once.
// Two files that stand for one name on the host are refused.
func f2bKeep(files []string, fam f2bPlace) ([]f2bPlaced, error) {
	var keep []f2bPlaced
	held := map[string]string{}
	for _, f := range files {
		p, ok := f2bPlaceOf(f)
		if !ok || !p.readWith(fam) {
			continue
		}
		key := fmt.Sprint(p.order, "/", p.name)
		switch other, dup := held[key]; {
		case dup && other == f:
			continue
		case dup:
			return nil, fmt.Errorf("ini: fail2ban: %s and %s both stand for %s on the host, which holds one of them; errata cannot tell which fail2ban reads", core.Quote(other), core.Quote(f), core.Quote(p.name))
		}
		held[key] = f
		keep = append(keep, f2bPlaced{f, p})
	}
	return keep, nil
}

// readWith reports whether fail2ban reads the file at p with the family
// of fam: in its directory, and at a place it reads.
func (p f2bPlace) readWith(fam f2bPlace) bool {
	return p.family == fam.family && p.dir == fam.dir && p.order != f2bUnread
}

// comparePlaced orders files by place, and in a drop-in directory by name,
// as Python sorts a glob's paths.
func comparePlaced(a, b f2bPlaced) int {
	if a.p.order != b.p.order {
		return a.p.order - b.p.order
	}
	return strings.Compare(a.p.name, b.p.name)
}

// trackedGlob is the files git tracks that the globs match.
func trackedGlob(tracked *core.Tracked, globs ...string) ([]string, error) {
	f, err := core.CheckFiles(Kind.Key, globs, 0)
	if err != nil {
		return nil, err
	}
	named, err := tracked.List(f)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(named))
	for _, n := range named {
		out = append(out, n.File)
	}
	return out, nil
}

// f2bSource reads the files of one extraction: fs.ErrNotExist for a file
// that is not there, and core.ErrDirectory for a directory.
type f2bSource interface {
	read(file string, limit int64) ([]byte, error)
}

// diskF2b reads the repository's files.
type diskF2b struct{ r *core.Reader }

func (d diskF2b) read(file string, limit int64) ([]byte, error) {
	return d.r.Read(core.Source{File: file, Limit: limit})
}

// f2bMaxIncludeDepth is how deep errata follows includes. fail2ban has no
// limit of its own and stops only at a file it is already inside, by the
// path as written, so a file that includes itself by another path, such
// as ./jail.conf, nests until Python's recursion limit ends the read.
const f2bMaxIncludeDepth = 32

// f2bLoader reads the files of one extraction and merges them.
type f2bLoader struct {
	src   f2bSource
	home  string // the directory that stands for /etc/fail2ban
	left  int64  // the bytes the files still to read may hold
	limit int64
	meter *core.Meter
	reads int // the files merged, each time it is
	// parsed are the files read, by path: fail2ban reads a file again
	// for each include that names it, and errata merges it again, but reads
	// it once.
	parsed map[string]*f2bFile
	store  f2bStore
}

func newF2bLoader(src f2bSource, home string, limit int64, m *core.Meter) *f2bLoader {
	return &f2bLoader{src: src, home: home, left: limit, limit: limit, meter: m, parsed: map[string]*f2bFile{},
		store: f2bStore{defaults: map[string]f2bValue{}, sections: map[string]*f2bSection{}, known: map[string]map[string]f2bValue{}}}
}

// f2bRead is one file in the order fail2ban merges them, by path, and
// whether an include inside a template's block named it, so the engine may
// leave it out.
type f2bRead struct {
	file      string
	templated bool
	dropIn    bool
}

// load reads tops, each with the files it includes as fail2ban orders them
// (expand), and merges them in that order.
func (l *f2bLoader) load(tops []string) error {
	var order []f2bRead
	for _, f := range tops {
		got, err := l.expand(f, nil, false, 0)
		if err != nil {
			return err
		}
		p, _ := f2bPlaceOf(f)
		for i := range got {
			got[i].dropIn = l.store.baseUnseen && p.order == f2bDropConf
		}
		order = append(order, got...)
	}
	for _, rd := range order {
		if err := l.merge(rd); err != nil {
			return err
		}
	}
	return nil
}

// expand is resource with its includes, as __getIncludesUncached lists
// them: the files [INCLUDES] before names, then resource, then those after
// names, each followed by the .local beside it, each with its own
// includes. seen are the files resource is included from, by the path as
// written, which fail2ban passes over; templated marks a resource an
// include inside a template's block named.
func (l *f2bLoader) expand(resource string, seen []string, templated bool, depth int) ([]f2bRead, error) {
	if depth > f2bMaxIncludeDepth {
		return nil, fmt.Errorf("%s: includes nest more than %d deep, errata's limit; a file that includes itself by another path, such as ./jail.conf, does", resource, f2bMaxIncludeDepth)
	}
	file, err := l.place(resource)
	if err != nil {
		return nil, err
	}
	f, err := l.parse(file, depth > 0)
	if f == nil || err != nil {
		return nil, err
	}
	var lists [2][]f2bRead
	for i, inc := range f.includes {
		for _, line := range inc.paths {
			got, err := l.expandOne(pyJoin(pyDirname(resource), line), append(slices.Clip(seen), resource), templated || inc.templated, depth)
			if err != nil {
				return nil, err
			}
			lists[i] = append(lists[i], got...)
		}
	}
	return append(append(lists[0], f2bRead{file: file, templated: templated}), lists[1]...), nil
}

// expandOne is the include r and the .local beside it, each with its
// includes, as _getIncludes reads one: r is passed over when a file that
// includes it is r, and the .local is read only when it is there.
func (l *f2bLoader) expandOne(r string, seen []string, templated bool, depth int) ([]f2bRead, error) {
	if slices.Contains(seen, r) {
		return nil, nil
	}
	out, err := l.expand(r, seen, templated, depth+1)
	if err != nil {
		return nil, err
	}
	local := pySplitext(r) + f2bLocalExt
	if local == r {
		return out, nil
	}
	// An included .local that is not there is passed over (parse).
	more, err := l.expand(local, seen, templated, depth+1)
	return append(out, more...), err
}

// place is where in the repository the path fail2ban reads is: a path
// under /etc/fail2ban below the directory that stands for it, any other as
// it is, relative to the root. An absolute path under no such directory,
// and one that climbs out of the repository, are refused, since what they
// set is not in it.
func (l *f2bLoader) place(p string) (string, error) {
	file := p
	if strings.HasPrefix(p, "/") {
		rest, ok := strings.CutPrefix(p, "/etc/fail2ban/")
		if !ok {
			return "", fmt.Errorf("an include names %s, outside the repository, whose values errata cannot read; only a relative path and one under /etc/fail2ban, which %s stands for, are read inside it", core.Quote(p), core.Quote(l.home))
		}
		file = path.Join(l.home, rest)
	}
	if strings.HasSuffix(file, "/") {
		return file, nil // a directory, which fail2ban cannot open and passes over
	}
	file = path.Clean(file)
	if _, err := core.CheckSource(Kind.Key, file, 0); err != nil {
		return "", fmt.Errorf("an include names %s, outside the repository, whose values errata cannot read: %w", core.Quote(p), err)
	}
	return file, nil
}

// parse is file read and parsed once, or nil for a file fail2ban passes
// over: a directory, and an included .local that is not there, which is
// an override fail2ban's own files name without shipping, as
// paths-debian.conf names paths-overrides.local. Any other included file
// that is not there is refused: fail2ban passes over it too, but it is a
// file the host holds, as paths-debian.conf is, and the repository does
// not.
func (l *f2bLoader) parse(file string, included bool) (*f2bFile, error) {
	if l.reads++; l.reads > core.MaxFiles {
		return nil, fmt.Errorf("%s: the files and the files they include are read more than %d times in all, the limit", file, core.MaxFiles)
	}
	if f, ok := l.parsed[file]; ok {
		return f, nil
	}
	data, err := l.src.read(file, l.left)
	if err != nil || strings.HasSuffix(file, "/") {
		return nil, l.readError(file, included, err)
	}
	l.left -= int64(len(data))
	l.meter.Budget += core.WorkPerByte * int64(len(data))
	f, err := parseF2b(file, data, l.meter)
	if errors.Is(err, core.ErrWork) {
		return nil, f2bTooMuchWork(file)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	l.parsed[file] = f
	return f, nil
}

// readError is the error a failed read of file gives, or nil for a file
// fail2ban passes over: a directory, and an included .local that is not
// there.
func (l *f2bLoader) readError(file string, included bool, err error) error {
	switch {
	case errors.Is(err, core.ErrDirectory) || strings.HasSuffix(file, "/"):
		return nil
	case included && errors.Is(err, fs.ErrNotExist):
		return missingInclude(file)
	case errors.Is(err, core.ErrTooLarge) && l.left < l.limit:
		return fmt.Errorf("%w; the files the extractor reads hold at most max_bytes, %d, in all", err, l.limit)
	}
	return err
}

// missingInclude is the error an included file that is not there gives,
// or nil for a .local, which fail2ban's own files name without shipping.
func missingInclude(file string) error {
	if strings.HasSuffix(file, f2bLocalExt) {
		return nil
	}
	return fmt.Errorf("an include names %s, which the repository does not hold; fail2ban passes over a missing file, but the host may hold it, as a package's paths-*.conf, so what it sets is unknown: add it to the repository", core.Quote(file))
}

// f2bTooMuchWork refuses a read that spent its work budget.
func f2bTooMuchWork(file string) error {
	return fmt.Errorf("%s: reading the files and resolving the value take more than %d units of work for each byte of them, the limit; narrow the spec", file, core.WorkPerByte)
}

// merge merges the file rd names into the store, as read() merges each file
// fail2ban reads: its defaults over the defaults, and each section's keys
// over the section's.
func (l *f2bLoader) merge(rd f2bRead) error {
	f := l.parsed[rd.file]
	if err := l.mergeKeys(l.store.defaults, f.defaults, rd, "DEFAULT"); err != nil {
		return err
	}
	for name, s := range f.sections {
		into := l.store.sections[name]
		if into == nil {
			into = &f2bSection{keys: map[string]f2bValue{}}
			l.store.sections[name] = into
		}
		into.sure = into.sure || s.sure && !rd.templated
		if err := l.mergeKeys(into.keys, s.keys, rd, name); err != nil {
			return err
		}
	}
	return nil
}

// mergeKeys sets the keys of from in into, the keys of section, not
// literal where rd is read from inside a template's block, and keeps each
// value it overrides (remember).
func (l *f2bLoader) mergeKeys(into, from map[string]f2bValue, rd f2bRead, section string) error {
	for k, v := range from {
		if err := l.meter.Charge(mapWork); err != nil {
			return f2bTooMuchWork(rd.file)
		}
		v.notLiteral = v.notLiteral || rd.templated
		v.dropIn = rd.dropIn
		if old, ok := into[k]; ok {
			l.store.remember(section, k, old, v)
		}
		into[k] = v
	}
	return nil
}

// f2bValue is a value a file sets: its text as written, where, and whether
// a template's marks or blocks make it not literal, or why else it is not.
// dropIn marks a value a .conf of the family's drop-in directory wrote,
// read with the base file unseen: a drop-in only the host holds may sort
// after that file and override it, so the value is not literal.
type f2bValue struct {
	text       string
	at         check.Location
	notLiteral bool
	why        string
	dropIn     bool
}

// unseenDropIn is v, not literal for f2bDropInWhy where a drop-in wrote it
// (f2bValue.dropIn).
func (v f2bValue) unseenDropIn() f2bValue {
	if v.dropIn {
		v.notLiteral, v.why = true, f2bDropInWhy
	}
	return v
}

// f2bShadowWhy is why a value is not literal when the base file is unseen
// (f2bStore.baseUnseen), for the rule's message.
const f2bShadowWhy = "the host's jail.conf or fail2ban.conf, which errata did not read, may set a key it reads in the section"

// f2bDropInWhy is why a value a .conf drop-in wrote is not literal when the
// base file is unseen (f2bValue.dropIn), for the rule's message.
const f2bDropInWhy = "a .conf drop-in only the host holds, which errata did not read, may sort after the one that sets it; a .local file overrides every .conf"

// f2bSection is a section's keys, and whether a header outside any
// template's block writes it, so the rendered file holds it.
type f2bSection struct {
	keys map[string]f2bValue
	sure bool
}

// f2bFile is one file as configparser reads it: its defaults, its sections
// and what its [INCLUDES] before and after name.
type f2bFile struct {
	defaults map[string]f2bValue
	sections map[string]*f2bSection
	includes [2]f2bInclude
}

// f2bInclude is the paths one of before and after names, a line each, and
// whether its line is inside a template's block.
type f2bInclude struct {
	paths     []string
	templated bool
}

// parseF2b reads data, the file named file, in the fail2ban dialect.
func parseF2b(file string, data []byte, m *core.Meter) (*f2bFile, error) {
	f := &f2bFile{defaults: map[string]f2bValue{}, sections: map[string]*f2bSection{}}
	blocks, err := core.TemplateBlocks(file, data, m)
	if err != nil {
		return nil, err
	}
	p := f2bParse{f: f, file: file, blocks: blocks, marks: core.TemplateNotLiteral(file, nil)}
	if err := readConfigparser(data, configparser{fail2ban: true, header: p.header}, m, p.entry); err != nil {
		return nil, err
	}
	return f, f.readIncludes()
}

// f2bParse is the state of parseF2b: the file it fills, and the template's
// blocks and marks.
type f2bParse struct {
	f      *f2bFile
	file   string
	blocks *core.Blocks
	marks  func(*core.Entry) bool
}

// header adds the section a header names, sure when the header is outside
// any template's block. A conditional section is refused.
func (p f2bParse) header(section []byte, line int) error {
	if f2bConditional(string(section)) {
		return core.LineError(line, "the section %s is conditional, which fail2ban reads in action and filter files; errata does not read it", core.Quote(string(section)))
	}
	inBlock, err := p.blocks.Holds(line)
	if err != nil || string(section) == "DEFAULT" {
		return err
	}
	s := p.f.sections[string(section)]
	if s == nil {
		s = &f2bSection{keys: map[string]f2bValue{}}
		p.f.sections[string(section)] = s
	}
	s.sure = s.sure || !inBlock
	return nil
}

// entry adds the value of e to its section, or to the defaults.
func (p f2bParse) entry(e *core.Entry) error {
	inBlock, err := p.blocks.Holds(e.Line)
	if err != nil {
		return err
	}
	e.InBlock = inBlock
	v := f2bValue{text: string(e.Value), at: check.Location{File: p.file, Line: e.Line}, notLiteral: p.marks != nil && p.marks(e)}
	if string(e.Section) == "DEFAULT" {
		p.f.defaults[string(e.Key)] = v
		return nil
	}
	p.f.sections[string(e.Section)].keys[string(e.Key)] = v
	return nil
}

// readIncludes reads what [INCLUDES] before and after name, when the file
// has the section: its own key, or one [DEFAULT] gives it, as
// parser.options reads them. fail2ban interpolates the value in the file
// alone, which errata does not, so a % in it is refused; so is a template's
// tag, which computes the paths.
func (f *f2bFile) readIncludes() error {
	s, ok := f.sections["INCLUDES"]
	if !ok {
		return nil
	}
	for i, key := range []string{"before", "after"} {
		v, ok := s.keys[key]
		if !ok {
			v, ok = f.defaults[key]
		}
		switch {
		case !ok:
			continue
		case strings.Contains(v.text, "%"):
			return fmt.Errorf("line %d: [INCLUDES] %s is %s, whose %% fail2ban resolves in the file alone; errata does not, so write the paths as they are", v.at.Line, key, core.Quote(v.text))
		case core.HasJinja([]byte(v.text)):
			return fmt.Errorf("line %d: [INCLUDES] %s names files a template engine computes, which errata cannot read", v.at.Line, key)
		}
		f.includes[i] = f2bInclude{paths: strings.Split(v.text, "\n"), templated: v.notLiteral}
	}
	return nil
}

// f2bConditional reports a section name fail2ban reads as conditional,
// name?condition, whose keys it renames (CONDITIONAL_RE, ^(\w+)(\?.+)$).
func f2bConditional(name string) bool {
	word, cond, ok := strings.Cut(name, "?")
	return ok && word != "" && cond != "" && pyWord(word)
}

// pyWord reports whether s is all characters of Python's \w, as a str
// pattern reads it: letters, digits and numbers of any script, and _.
func pyWord(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' {
			return false
		}
	}
	return true
}

// pyDirname is os.path.dirname of p: the part before its last /, without
// the slashes it ends in, unless it is all slashes.
func pyDirname(p string) string {
	head := p[:strings.LastIndexByte(p, '/')+1]
	if trimmed := strings.TrimRight(head, "/"); trimmed != "" {
		return trimmed
	}
	return head
}

// pyJoin is os.path.join(dir, p): p when it is absolute or dir is empty,
// else the two with a / between them unless dir ends in one.
func pyJoin(dir, p string) string {
	switch {
	case strings.HasPrefix(p, "/") || dir == "":
		return p
	case strings.HasSuffix(dir, "/"):
		return dir + p
	}
	return dir + "/" + p
}

// pySplitext is p without the extension os.path.splitext takes off: from
// the last dot of its name, unless the name is only dots before it.
func pySplitext(p string) string {
	slash := strings.LastIndexByte(p, '/')
	dot := strings.LastIndexByte(p, '.')
	if dot <= slash {
		return p
	}
	if strings.TrimLeft(p[slash+1:dot], ".") == "" {
		return p
	}
	return p[:dot]
}

// f2bStore is what the files fail2ban read leave: the defaults, each
// section's keys, and the value of each section's key before the last file
// that set it, which fail2ban keeps in KNOWN/<section>. baseUnseen is set
// when the files read do not hold the family's base file, so a value from
// [DEFAULT] in a section, and a %(sec/key)s name, which the base file could
// shadow with a key of that name, are not literal.
type f2bStore struct {
	defaults   map[string]f2bValue
	sections   map[string]*f2bSection
	known      map[string]map[string]f2bValue
	baseUnseen bool
}

// remember keeps old, the value of key in section that v overrides, as
// fail2ban's read keeps it in KNOWN/section; not literal where either is,
// since a template may leave the override out. [DEFAULT] has no KNOWN.
func (s *f2bStore) remember(section, key string, old, v f2bValue) {
	if section == "DEFAULT" {
		return
	}
	m := s.known[section]
	if m == nil {
		m = map[string]f2bValue{}
		s.known[section] = m
	}
	old.notLiteral = old.notLiteral || v.notLiteral
	m[key] = old
}

// value is the value fail2ban reads for key in section, resolved, or none
// when the section is not there or neither it nor [DEFAULT] sets the key.
// A value errata cannot resolve is the text as written, not literal.
func (s *f2bStore) value(section, key string, m *core.Meter) ([]check.Value, error) {
	v, ok := s.lookup(section, key)
	if !ok {
		return nil, nil
	}
	out := check.Value{Text: v.text, At: v.at, NotLiteral: v.notLiteral, NotLiteralWhy: v.why}
	if v.notLiteral {
		return []check.Value{out}, nil
	}
	r := &f2bResolver{s: s, section: section, m: m}
	err := r.some(v.text, 1, nil)
	switch {
	case errors.Is(err, core.ErrWork):
		return nil, f2bTooMuchWork(v.at.File)
	case err != nil:
		return nil, fmt.Errorf("%s: line %d: %s in section %s: %w", v.at.File, v.at.Line, key, core.Quote(section), err)
	case r.notLiteral:
		out.NotLiteral, out.NotLiteralWhy = true, r.why
	default:
		out.Text = r.out.String()
	}
	return []check.Value{out}, nil
}

// lookup is the raw value of key in section: the section's own, or the
// one [DEFAULT] gives it, not literal when only a header inside a
// template's block writes the section, or the base file is unseen and the
// value is [DEFAULT]'s or a .conf drop-in's.
func (s *f2bStore) lookup(section, key string) (f2bValue, bool) {
	if section == "DEFAULT" {
		v, ok := s.defaults[key]
		return v.unseenDropIn(), ok
	}
	sec, ok := s.sections[section]
	if !ok {
		return f2bValue{}, false
	}
	if v, ok := sec.keys[key]; ok {
		return v.unseenDropIn(), true
	}
	v, ok := s.defaults[key]
	v = v.unseenDropIn()
	switch {
	case v.notLiteral:
	case !sec.sure:
		v.notLiteral = true
	case s.baseUnseen:
		v.notLiteral, v.why = true, f2bShadowWhy
	}
	return v, ok
}

// f2bMaxDepth is how deep configparser resolves %(name)s inside the value
// of a name (MAX_INTERPOLATION_DEPTH).
const f2bMaxDepth = 10

// f2bResolver resolves one value in a section, as BasicInterpolation's
// _interpolate_some does with fail2ban's names, into out. notLiteral is set
// at a name errata cannot resolve, after which it stops, as configparser
// stops at a name it cannot find, or at a name fail2ban sets at run time,
// after which it reads on. why is the cause of the first not literal name
// that has one other than a template. probing is set in a resolver of a
// %(known/key)s fallback (probeKnown), whose refusal the outermost one
// names.
type f2bResolver struct {
	s          *f2bStore
	section    string
	m          *core.Meter
	out        strings.Builder
	notLiteral bool
	stopped    bool
	why        string
	probing    bool
}

// errF2bDepth and errF2bSyntax are the values configparser refuses.
var (
	errF2bDepth  = fmt.Errorf("the value refers through more than %d levels of %%(name)s, configparser's limit, which fail2ban refuses; a name that refers to itself, as %%(a)s in a does, never ends", f2bMaxDepth)
	errF2bSyntax = errors.New("a % is not followed by % or (name)s, which fail2ban refuses; write %% for a %")
)

// f2bScope is the %(sec/key)s names fail2ban's _map_section_options adds,
// as written, for one level of a resolution, before configparser reads
// that level's text; a level below sees the names of the levels above.
type f2bScope struct {
	up    *f2bScope
	names map[string]f2bFound
}

// f2bFound is a name's value and how it resolves.
type f2bFound struct {
	v   f2bValue
	how int
}

// find is the value the scope or a scope above holds for name.
func (sc *f2bScope) find(name string) (f2bFound, bool) {
	for ; sc != nil; sc = sc.up {
		if f, ok := sc.names[name]; ok {
			return f, true
		}
	}
	return f2bFound{}, false
}

// some resolves rest at depth, which past f2bMaxDepth is refused, in the
// scope of the levels above.
func (r *f2bResolver) some(rest string, depth int, up *f2bScope) error {
	if depth > f2bMaxDepth {
		return errF2bDepth
	}
	sc, err := r.scope(rest, up)
	if err != nil {
		return err
	}
	for rest != "" && !r.stopped {
		p := strings.IndexByte(rest, '%')
		if p < 0 {
			return r.write(rest)
		}
		if err := r.write(rest[:p]); err != nil {
			return err
		}
		if rest, err = r.percent(rest[p:], depth, sc); err != nil {
			return err
		}
	}
	return nil
}

// percent resolves the % rest starts with, %% or %(name)s, and returns
// what follows it. Any other % is refused.
func (r *f2bResolver) percent(rest string, depth int, sc *f2bScope) (string, error) {
	switch {
	case strings.HasPrefix(rest, "%%"):
		return rest[2:], r.write("%")
	case strings.HasPrefix(rest, "%("):
		return r.ref(rest, depth, sc)
	}
	return "", errF2bSyntax
}

// ref resolves the %(name)s rest starts with and returns what follows it.
func (r *f2bResolver) ref(rest string, depth int, sc *f2bScope) (string, error) {
	end := strings.IndexByte(rest[2:], ')')
	if end < 1 || !strings.HasPrefix(rest[2+end:], ")s") {
		return "", errF2bSyntax
	}
	if err := r.m.Charge(mapWork + end); err != nil {
		return "", err
	}
	name := strings.ToLower(rest[2 : 2+end])
	return rest[2+end+2:], r.use(name, r.name(name, sc), depth, sc)
}

// use writes f, the value of name, into the value, resolving the names it
// holds at depth+1, or marks the value not literal.
func (r *f2bResolver) use(name string, f f2bFound, depth int, sc *f2bScope) error {
	switch {
	case f.how == f2bUnknown:
		r.notLiteral, r.stopped = true, true
		r.why = cmp.Or(r.why, f.v.why)
	case f.how == f2bKnown:
		return r.probeKnown(name, f.v, depth, sc)
	case f.how == f2bRunTime || f.v.notLiteral:
		r.notLiteral = true
	case strings.Contains(f.v.text, "%"):
		return r.some(f.v.text, depth+1, sc)
	default:
		return r.write(f.v.text)
	}
	return nil
}

// probeKnown resolves v, the value of the name %(known/key)s where the
// jail's filter does not set key (known), at depth+1, as fail2ban resolves
// it, and refuses what fail2ban would refuse. The value is not literal
// either way, since the filter may set key. The resolution reads on, as
// fail2ban's does with the filter's value or this one, unless this one
// holds a name errata cannot resolve, at which configparser stops.
func (r *f2bResolver) probeKnown(name string, v f2bValue, depth int, sc *f2bScope) error {
	r.notLiteral = true
	if v.notLiteral {
		return nil
	}
	probe := &f2bResolver{s: r.s, section: r.section, m: r.m, probing: true}
	err := probe.some(v.text, depth+1, sc)
	r.stopped = probe.stopped
	if err == nil || r.probing {
		return err
	}
	return fmt.Errorf("%%(%s)s is %s where the jail's filter does not set %s, which fail2ban refuses: %w", name, core.Quote(v.text), strings.TrimPrefix(name, f2bKnownPrefix), err)
}

// write appends text to the value.
func (r *f2bResolver) write(text string) error {
	if err := r.m.Charge(len(text)); err != nil {
		return err
	}
	r.out.WriteString(text)
	return nil
}

// How a name resolves.
const (
	f2bFoundIt = iota
	f2bRunTime // fail2ban sets it at run time: not literal, read on
	f2bUnknown // errata cannot tell: not literal, stop
	f2bKnown   // a %(known/key)s value: probed, not literal, read on
)

// name is the value of a name, lowered as optionxform lowers it, in the
// section, as configparser looks it up: __name__, the section's name; a
// key of the section, then of [DEFAULT]; then a %(sec/key)s name of the
// scope. One under known/ is known.
func (r *f2bResolver) name(name string, sc *f2bScope) f2bFound {
	switch {
	case name == "__name__" && r.section == "DEFAULT":
		return f2bFound{how: f2bRunTime}
	case name == "__name__":
		return f2bFound{v: f2bValue{text: r.section}}
	case strings.HasPrefix(name, f2bKnownPrefix):
		return r.known(name, sc)
	}
	if f, ok := r.plain(name); ok {
		return f
	}
	if f, ok := sc.find(name); ok {
		return f
	}
	return f2bFound{how: f2bUnknown}
}

// known is the value of %(known/key)s, which the jail's filter sets at run
// time when it sets key, over a key of that name in the files: else that
// key, the section's or [DEFAULT]'s, else the fallback the scope holds
// (knownFallback). Either is probed (probeKnown); a name with neither is
// unknown.
func (r *f2bResolver) known(name string, sc *f2bScope) f2bFound {
	if f, ok := r.plain(name); ok && f.how == f2bFoundIt {
		return f2bFound{v: f.v, how: f2bKnown}
	}
	if f, ok := sc.find(name); ok {
		return f
	}
	return f2bFound{how: f2bUnknown}
}

// plain is the value of a key of the section, then of [DEFAULT], which
// fail2ban-client sets itself for its run-time names. One [DEFAULT] gives a
// section, and one a .conf drop-in wrote (f2bValue.dropIn), is unknown when
// the base file is unseen (shadowed).
func (r *f2bResolver) plain(name string) (f2bFound, bool) {
	if sec, ok := r.s.sections[r.section]; ok {
		if v, ok := sec.keys[name]; ok {
			return r.shadowed(f2bFound{v: v}, v.dropIn), true
		}
	}
	f, ok := r.fromDefaults(name)
	return r.shadowed(f, r.section != "DEFAULT" || f.v.dropIn), ok
}

// shadowed is f, or unknown where the base file is unseen and could set a
// key that configparser finds before f, when could is true. configparser
// would then resolve the base file's value and might stop or refuse in
// it, so errata stops: the value is not literal, and nothing after the
// name is resolved.
func (r *f2bResolver) shadowed(f f2bFound, could bool) f2bFound {
	if could && r.s.baseUnseen && f.how == f2bFoundIt {
		f.how, f.v.why = f2bUnknown, cmp.Or(f.v.unseenDropIn().why, f2bShadowWhy)
	}
	return f
}

// fromDefaults is the value [DEFAULT] gives name.
func (r *f2bResolver) fromDefaults(name string) (f2bFound, bool) {
	if f2bRunTimeDefault(name) {
		return f2bFound{how: f2bRunTime}, true
	}
	v, ok := r.s.defaults[name]
	return f2bFound{v: v}, ok
}

// scope is the scope of rest below up: every %(sec/key)s rest holds, as
// SECTION_OPTSUBST_CRE finds them, a %% before it or not, that neither the
// section, [DEFAULT] nor a scope above holds, under the name as written,
// with the value fail2ban gives it (sectionKey), unknown when the base
// file is unseen, which could set a key of that name (shadowed). configparser looks a name up in lower case, so one
// written with a capital is found only through the same name written in
// lower case, in rest or above it.
func (r *f2bResolver) scope(rest string, up *f2bScope) (*f2bScope, error) {
	sc := &f2bScope{up: up}
	refs := sectionRefs{text: rest, close: -1}
	for {
		name, ok := refs.next()
		if !ok {
			return sc, nil
		}
		if err := r.m.Charge(mapWork + len(name)); err != nil {
			return nil, err
		}
		if _, held := r.plain(name); held {
			continue
		}
		if _, held := sc.find(name); held {
			continue
		}
		if f, found := r.sectionKey(name); found {
			if sc.names == nil {
				sc.names = map[string]f2bFound{}
			}
			sc.names[name] = r.shadowed(f, true)
		}
	}
}

// sectionRefs finds the %(sec/key)s names of text in turn, as findall
// finds the matches of %\(([\w\-]+/([^\)]+))\)s, in one pass: sec is
// letters, digits, _ and -, read only to the first byte that is none, and
// key runs to the first ), which close holds, found once for every %(
// before it.
type sectionRefs struct {
	text  string
	at    int // where the next search starts
	close int // the first ) at or after at, -1 before it is found
}

// next is the next name, and false past the last.
func (s *sectionRefs) next() (string, bool) {
	for {
		p := strings.Index(s.text[s.at:], "%(")
		if p < 0 {
			return "", false
		}
		start := s.at + p + 2
		s.at = s.at + p + 1
		slash, ok := sectionEnd(s.text, start)
		if !ok {
			continue
		}
		if s.close < slash {
			c := strings.IndexByte(s.text[slash:], ')')
			if c < 0 {
				return "", false
			}
			s.close = slash + c
		}
		if s.close == slash+1 || !strings.HasPrefix(s.text[s.close:], ")s") {
			continue
		}
		s.at = s.close + 2
		return s.text[start:s.close], true
	}
}

// sectionEnd is where the section of a %(sec/key)s name that starts at
// start ends, at its /, and false when no section and / are there.
func sectionEnd(text string, start int) (int, bool) {
	slash := start
	for slash < len(text) && sectionByte(text, slash) {
		slash++
	}
	ok := slash != start && slash < len(text) && text[slash] == '/' && pyWord(strings.ReplaceAll(text[start:slash], "-", "_"))
	return slash, ok
}

// sectionByte reports whether the character at text[i] is one of
// [\w\-]: an ASCII letter, digit, _ or -, or a byte of a character that
// is not ASCII, which pyWord decides when the name is looked up.
func sectionByte(text string, i int) bool {
	c := text[i]
	return c == '_' || c == '-' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || isDigit(c) || c >= 0x80
}

// sectionKey is the value _map_section_options gives %(sec/key)s, both as
// written: for default/key [DEFAULT]'s key; for known/key the fallback
// (knownFallback); else sec's key, or [DEFAULT]'s where sec does not set
// it. A section that is not there, and a key neither sets, give none.
func (r *f2bResolver) sectionKey(name string) (f2bFound, bool) {
	sec, key, _ := strings.Cut(name, "/")
	switch strings.ToLower(sec) {
	case "default":
		return r.fromDefaults(key)
	case "known":
		return r.knownFallback(key)
	}
	s, ok := r.s.sections[sec]
	if !ok {
		return f2bFound{}, false
	}
	if v, ok := s.keys[key]; ok {
		return f2bFound{v: v}, true
	}
	f, ok := r.fromDefaults(key)
	f.v.notLiteral = f.v.notLiteral || !s.sure
	return f, ok
}

// knownFallback is the value _map_section_options gives %(known/key)s where
// no key of that name is set: the section's key before the last file that
// set it overrode it, else [DEFAULT]'s key; one fail2ban-client sets at run
// time is probed as the empty text, since its value holds no %. It is none
// with the base file
// unseen, since the base file may set the key in the section and so put
// its own value in KNOWN, and where a file writes the key in a section
// [KNOWN/<section>], whose keys fail2ban mixes with the ones it keeps in
// an order errata does not follow.
func (r *f2bResolver) knownFallback(key string) (f2bFound, bool) {
	if r.s.baseUnseen || r.s.writesKnown(r.section, key) {
		return f2bFound{}, false
	}
	if v, ok := r.s.known[r.section][key]; ok {
		return f2bFound{v: v, how: f2bKnown}, true
	}
	f, ok := r.fromDefaults(key)
	return f2bFound{v: f.v, how: f2bKnown}, ok
}

// writesKnown reports whether a file writes key in the section
// KNOWN/<section>.
func (s *f2bStore) writesKnown(section, key string) bool {
	w, ok := s.sections["KNOWN/"+section]
	if !ok {
		return false
	}
	_, ok = w.keys[key]
	return ok
}
