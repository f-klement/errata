package editorconfig

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The bounds past which a core reads a file otherwise than as written.
const (
	// maxLine is the longest line, in bytes before its line feed, that
	// errata reads. editorconfig-core-c reads a line into a buffer of
	// about 5000 bytes and fails the whole file on a longer one, where
	// the Python and JavaScript cores read it.
	maxLine = 4950
	// maxValueLen is the longest value the specification makes every
	// core accept. editorconfig-core-c drops a pair with a longer one, so
	// an earlier pair of its key wins there and not in the others.
	maxValueLen = 4096
	// maxSectionLen is the longest section name the specification makes
	// every core accept.
	maxSectionLen = 1024
)

// unescaped finds a ; or # with no \ before it.
var unescaped = regexp.MustCompile(`(^|[^\\])[;#]`)

// fileName is the name of the files a core reads. A core may read another
// case of it on a file system that ignores case; errata reads this one.
const fileName = ".editorconfig"

// pair is one key = value line of a section: the key lower case, the value
// as written, trimmed, and the line it is on.
type pair struct {
	key, value string
	line       int
}

// section is one section of a file: its name, the glob, and its pairs.
type section struct {
	name  string
	line  int
	pairs []pair
}

// ecFile is one .editorconfig file as the cores read it: its path, the
// directory its globs are relative to, whether its preamble says root =
// true, and its sections in order.
type ecFile struct {
	path     string
	dir      string
	root     bool
	sections []section
}

// fileReader is the state of one file's read: the file so far and the
// preamble's root pair, which a second one makes the file unreadable.
type fileReader struct {
	f       ecFile
	rootSet bool
}

// parseFile reads f as every core reads it, or names the line on which a
// core reads it otherwise, or fails.
func parseFile(f wire.File, dir string) (ecFile, error) {
	if !utf8.Valid(f.Data) {
		return ecFile{}, fmt.Errorf("%s is not UTF-8, which the specification requires", f.Path)
	}
	text := strings.TrimPrefix(string(f.Data), "\uFEFF")
	r := fileReader{f: ecFile{path: f.Path, dir: dir}}
	for i, line := range strings.Split(text, "\n") {
		if err := r.line(line, i+1); err != nil {
			return ecFile{}, fmt.Errorf("%s:%d: %w", f.Path, i+1, err)
		}
	}
	return r.f, nil
}

// line reads one line of the file, numbered from 1.
func (r *fileReader) line(raw string, n int) error {
	raw = strings.TrimSuffix(raw, "\r")
	if err := checkLine(raw); err != nil {
		return err
	}
	text := strings.Trim(raw, " \t")
	switch {
	case text == "":
		return nil
	case text[0] == ';' || text[0] == '#':
		if text != raw {
			return errors.New("a comment after blanks, which editorconfig-core-py refuses and the others skip")
		}
		return nil
	case text[0] == '[':
		return r.section(text, n)
	}
	return r.pair(text, n)
}

// checkLine refuses a line a core reads otherwise than errata: too long,
// or holding a CR, a control character other than a tab, or a blank
// outside ASCII, which the cores trim each their own way.
func checkLine(raw string) error {
	if len(raw) > maxLine {
		return fmt.Errorf("a line of %d bytes, past the %d editorconfig-core-c reads", len(raw), maxLine)
	}
	if strings.ContainsRune(raw, '\r') {
		return errors.New("a CR that ends no line, which editorconfig-core-c reads as part of the line and the others as its end")
	}
	bad := strings.IndexFunc(raw, func(c rune) bool {
		return c < 0x20 && c != '\t' || c == 0x7f || c > 0x7f && unicode.IsSpace(c)
	})
	if bad >= 0 {
		return fmt.Errorf("the character %U, which the cores read each their own way", []rune(raw[bad:])[0])
	}
	return nil
}

// section starts a section at the line text, which starts with [.
func (r *fileReader) section(text string, n int) error {
	if !strings.HasSuffix(text, "]") || len(text) < 2 {
		return errors.New("a line that starts with [ and does not end with ], which editorconfig-core-c and -py read as a section and -js does not")
	}
	name := text[1 : len(text)-1]
	switch {
	case name == "":
		return errors.New("a section with no name, which editorconfig-core-py refuses")
	case unescaped.MatchString(name):
		return errors.New("a section whose name holds ; or # with no \\ before it, which editorconfig-core-py refuses")
	}
	if err := checkClasses(name); err != nil {
		return fmt.Errorf("the section [%s]: %w; editorconfig-core-py fails its whole read on most such classes, whatever key the section sets", name, err)
	}
	if err := checkBraces(name, r.f.dir); err != nil {
		return fmt.Errorf("the section [%s]: %w; editorconfig-core-py fails its whole read on it, whatever key the section sets", name, err)
	}
	r.f.sections = append(r.f.sections, section{name: name, line: n})
	return nil
}

// pair reads the line text as a key = value pair, of the preamble or of
// the last section.
func (r *fileReader) pair(text string, n int) error {
	k, v, ok := strings.Cut(text, "=")
	if !ok {
		return errors.New("a line that is no section, pair or comment, which editorconfig-core-c and -py refuse")
	}
	if strings.Contains(k, ":") {
		return errors.New("a : before the first =, where editorconfig-core-c and -py end the key and -js does not")
	}
	k, v = strings.Trim(k, " \t"), strings.Trim(v, " \t")
	if k == "" {
		return errors.New("a pair with no key, which editorconfig-core-py refuses")
	}
	if strings.ContainsFunc(k, func(c rune) bool { return c > 0x7e }) {
		return errors.New("a key that is not ASCII, which the cores lower each their own way")
	}
	p := pair{key: strings.ToLower(k), value: v, line: n}
	if len(r.f.sections) > 0 {
		s := &r.f.sections[len(r.f.sections)-1]
		s.pairs = append(s.pairs, p)
		return nil
	}
	return r.preamble(p)
}

// preamble reads a pair before the first section: root, or a pair no core
// reads. A file whose preamble sets root twice is refused, since
// editorconfig-core-c keeps the first and the others the last.
func (r *fileReader) preamble(p pair) error {
	if p.key != "root" {
		return nil
	}
	if r.rootSet {
		return errors.New("root set twice in the preamble, where editorconfig-core-c keeps the first and -py and -js the last")
	}
	r.rootSet = true
	v, err := checkValue(p)
	if err != nil {
		return err
	}
	r.f.root = strings.EqualFold(v, "true")
	return nil
}
