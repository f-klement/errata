package xcconfig

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// assignment is one assignment Xcode reads, with the file and line it is
// written at.
type assignment struct {
	statement
	file string
}

// The bounds of one load: how deep includes may nest, and how many times a
// file may be read in all, includes counted. Nesting has no limit in Xcode
// but its cycle check; errata refuses a cycle, and a file reached through
// two paths, as a link inside the repository makes it, could still nest
// without end.
const (
	maxDepth = 64
	maxReads = 1000
)

// loader reads a root file and the files it includes, in Xcode's order,
// into the assignments of each setting, oldest first.
type loader struct {
	s        spec
	x        *sent.Files
	ascii    bool              // every path the request holds is ASCII
	dirs     map[string]string // each directory a sent file lies below, by its name in lower case
	parsed   map[string][]statement
	byName   map[string][]assignment
	reads    int
	bytes    int64
	maxBytes int64
	open     []string // the files being read, outermost first
}

// newLoader is a loader of the files x holds, for spec s.
func newLoader(s spec, x *sent.Files, maxBytes int64) *loader {
	l := &loader{s: s, x: x, ascii: true, dirs: map[string]string{}, parsed: map[string][]statement{}, byName: map[string][]assignment{}, maxBytes: maxBytes}
	for _, n := range x.Names() {
		if !isASCII(n) {
			l.ascii = false
		}
		for d := path.Dir(n); d != "."; d = path.Dir(d) {
			l.dirs[strings.ToLower(d)] = d
		}
	}
	return l
}

// load reads f, whose includes Xcode looks for in each of dirs after f's
// own directory, the directories of the files that include it, nearest
// first.
func (l *loader) load(f wire.File, dirs []string) error {
	name := path.Clean(f.Path)
	if err := l.admit(name, len(f.Data)); err != nil {
		return err
	}
	statements, err := l.statements(name, f.Data)
	if err != nil {
		return err
	}
	l.open = append(l.open, name)
	defer func() { l.open = l.open[:len(l.open)-1] }()
	dirs = append([]string{path.Dir(name)}, dirs...)
	for _, st := range statements {
		if !st.include {
			l.byName[st.name] = append(l.byName[st.name], assignment{st, f.Path})
			continue
		}
		g, found, err := l.resolve(st, dirs)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", f.Path, st.line, err)
		}
		if found {
			if err := l.load(g, dirs); err != nil {
				return err
			}
		}
	}
	return nil
}

// admit counts one more read of name, size bytes long, and refuses it when
// name is open already, which is a cycle, or a bound is passed.
func (l *loader) admit(name string, size int) error {
	switch {
	case slices.Contains(l.open, name):
		return fmt.Errorf("%s includes itself through %s; Xcode skips such an include with a warning, and errata reads no file whose includes form a cycle", name, strings.Join(l.open, ", "))
	case len(l.open) >= maxDepth:
		return fmt.Errorf("%s: includes nest deeper than %d, past which errata reads no include", name, maxDepth)
	case l.reads >= maxReads:
		return fmt.Errorf("%s: the includes read files %d times in all, past which errata reads no include", name, maxReads)
	}
	l.reads++
	if l.bytes += int64(size); l.bytes > 4*l.maxBytes {
		return fmt.Errorf("%s: the includes read %d bytes in all, more than four times the max_bytes of the entry's files", name, l.bytes)
	}
	return nil
}

// statements are the statements of the file name holds, parsed once.
func (l *loader) statements(name string, data []byte) ([]statement, error) {
	if st, ok := l.parsed[name]; ok {
		return st, nil
	}
	st, err := parseFile(data)
	if err != nil {
		var le lineError
		if errors.As(err, &le) {
			return nil, fmt.Errorf("%s:%d: %s", name, le.line, le.msg)
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	l.parsed[name] = st
	return st, nil
}

// resolve is the file an include names and whether Xcode finds it, as
// MacroConfigFileLoader looks for it: a path not starting with / in each
// of dirs in turn, then in the source root, and in each directory first
// the name as written, then, when its last name has no extension, with
// .xcconfig added. A missing #include? reads nothing; a missing #include
// is an error in Xcode, and here.
func (l *loader) resolve(st statement, dirs []string) (wire.File, bool, error) {
	written := st.name
	if err := checkInclude(written); err != nil {
		return wire.File{}, false, err
	}
	tries := []string{written}
	if !strings.Contains(path.Base(written), ".") {
		tries = append(tries, written+".xcconfig")
	}
	if f, found, err := l.find(dirs, tries); err != nil || found {
		return f, found, err
	}
	if l.s.srcroot == "" {
		return wire.File{}, false, fmt.Errorf("the include %s is in none of %s, and Xcode looks for it last in the project's source root; give the project's source root, the directory that holds the .xcodeproj unless projectDirPath moves it, as srcroot", strconv.Quote(written), strings.Join(dirs, ", "))
	}
	if f, found, err := l.find([]string{l.s.srcroot}, tries); err != nil || found {
		return f, found, err
	}
	if !st.optional {
		return wire.File{}, false, fmt.Errorf("the file %s it includes is not there, which fails Xcode's build", strconv.Quote(written))
	}
	return wire.File{}, false, nil
}

// find is the first of tries that is there in the first of dirs that holds
// one, each directory tried in turn with every name of tries.
func (l *loader) find(dirs, tries []string) (wire.File, bool, error) {
	for _, dir := range dirs {
		for _, w := range tries {
			f, found, err := l.lookup(dir, w)
			if err != nil || found {
				return f, found, err
			}
		}
	}
	return wire.File{}, false, nil
}

// checkInclude refuses the name of an include whose file errata cannot
// name or Xcode reads outside the repository: an empty name, which Xcode
// fails to read as a file; one starting with / or <DEVELOPER_DIR>; one
// with a \, which macOS reads as part of a name; and one whose last name
// starts or ends with a dot, to which Xcode adds .xcconfig in some of its
// versions and not in others.
func checkInclude(w string) error {
	base := path.Base(w)
	switch {
	case w == "" || strings.HasSuffix(w, "/"):
		return fmt.Errorf("the include %s names no file", strconv.Quote(w))
	case strings.HasPrefix(w, "/") || strings.HasPrefix(w, "<DEVELOPER_DIR>"):
		return fmt.Errorf("the include %s names a file outside the repository, which errata never reads", strconv.Quote(w))
	case strings.Contains(w, `\`):
		return fmt.Errorf("the include %s holds a \\, which macOS reads as part of a name and errata does not", strconv.Quote(w))
	case strings.HasPrefix(base, ".") || strings.HasSuffix(base, "."):
		return fmt.Errorf("the include %s ends in a name that starts or ends with a dot, to which some versions of Xcode add .xcconfig and others do not", strconv.Quote(w))
	}
	return nil
}

// lookup is the file written names in dir and whether it is there: the
// request holds it, or the request shows it is not there, since includes
// names it and errata sent every file includes matches. A path the
// request cannot show either way is an error.
//
// A directory is there too. Xcode asks only whether something has the
// name (FileManager.fileExists, true for a directory), takes a directory,
// and fails to read it, even for #include?, and never tries the name
// with .xcconfig added. So a name a sent file lies below is an error, in
// any case, as macOS may match it. A name includes matches that no sent
// file lies below is no directory either: errata refuses an entry whose
// search matches a directory (docs/plugin-protocol.md, Patterns), so the
// request can show it, and protocol 8's dirs would add nothing. Without
// this check the kind read Shared.xcconfig for #include "Shared" beside a
// directory Shared, where Xcode reads nothing (cases opt-dir*).
func (l *loader) lookup(dir, written string) (wire.File, bool, error) {
	name, err := sent.Name(dir, written)
	if err != nil {
		return wire.File{}, false, err
	}
	if err := l.throughDirs(dir, written); err != nil {
		return wire.File{}, false, err
	}
	if f, ok := l.x.File(name); ok {
		return f, true, nil
	}
	if d, ok := l.dirs[strings.ToLower(name)]; ok {
		return wire.File{}, false, fmt.Errorf("the next path Xcode tries for the include is %s, and the request holds files below %s, a directory Xcode takes for the include and fails to read", name, d)
	}
	switch g, ok := l.x.Fold(name); {
	case ok:
		return wire.File{}, false, fmt.Errorf("the next path Xcode tries for the include is %s, and %s differs from it in case alone, which Xcode opens on a file system that ignores case and not on one that does", name, g.Path)
	case !l.s.listed(name):
		return wire.File{}, false, fmt.Errorf("the next path Xcode tries for the include is %s, which includes does not name, so errata cannot tell whether it is there; add it to includes", name)
	case !l.ascii || !isASCII(name):
		return wire.File{}, false, fmt.Errorf("the next path Xcode tries for the include is %s, and a name beyond ASCII may match another spelling on macOS, which errata cannot rule out", name)
	}
	return wire.File{}, false, nil
}

// throughDirs refuses written, an include's name joined to dir, when a
// name of it that a .. follows is not a directory the request shows, as
// spelt: one a sent file lies below. A .. after the top itself leaves the
// repository, which sent.Name has refused already.
// sent.Name cleans the path, so nope/../Inc.xcconfig would name
// Inc.xcconfig, but Xcode asks fileExists of the path as written, and the
// kernel resolves each name before a .., failing when it is not there
// (ENOENT) or is a file (ENOTDIR). Without a file below it the request
// cannot tell a missing directory from one with nothing errata sent.
// Spelt in another case, the directory matches on macOS's default file
// system and not on one that minds case, so that is refused too.
func (l *loader) throughDirs(dir, written string) error {
	names := strings.Split(written, "/")
	for i := range len(names) - 1 {
		if names[i+1] != ".." {
			continue
		}
		at := path.Join(dir, path.Join(names[:i+1]...))
		if d, ok := l.dirs[strings.ToLower(at)]; !ok || d != at {
			return fmt.Errorf("the include %s goes through %s before a .., and the request holds no file below %s, so errata cannot tell whether it is a directory; Xcode fails on a path through a name that is not one", strconv.Quote(written), at, at)
		}
	}
	return nil
}

// isASCII reports whether s holds ASCII alone.
func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
