package editorconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The keys whose values the specification defines and every core lowers.
// tab_width is not among them: editorconfig-core-py and -js keep its case.
var lowered = map[string]bool{
	"charset": true, "end_of_line": true, "indent_size": true, "indent_style": true,
	"insert_final_newline": true, "trim_trailing_whitespace": true,
}

// The keys of indentation, whose values the cores derive from each other
// once every file is read.
const (
	indentStyle = "indent_style"
	indentSize  = "indent_size"
	tabWidth    = "tab_width"
)

// matchCost is how much matching work, as the length of a glob's
// expression times the length of the path, a read may do for each byte
// of max_bytes. A file of a few sections costs a few thousand; a file of
// max_bytes in sections of long globs passes it after a few hundred
// sections.
const matchCost = 8

// jsonish is a value editorconfig-core-js hands on as JSON reads it and
// the others as written; such a value is refused unless JSON writes it as
// written.
var jsonish = regexp.MustCompile(`^(true|false|null|0|-?[1-9][0-9]{0,14})$`)

// setting is the value a pair gives a key, at its file and line, and
// whether the cores derive it from another key's pair.
type setting struct {
	value   string
	file    string
	line    int
	derived bool
}

// reading is the state of one extract: the spec, the settings of the keys
// it reads so far, and the matching work left.
type reading struct {
	s        spec
	settings map[string]setting
	budget   int64
}

// resolve is the reply to an extract of files: the value EditorConfig
// gives s.key for s.path, an error when the files do not show it, or no
// value, saying why. Protocol 3's search sends every .editorconfig there is
// from the path's directory up to the root, so one files lacks is not
// there.
func (s spec) resolve(files []wire.File, maxBytes int64) wire.ExtractReply {
	chain, rooted, err := s.chain(files)
	if err == nil {
		r := reading{s: s, settings: map[string]setting{}, budget: maxBytes * matchCost}
		var reply wire.ExtractReply
		if reply, err = r.read(chain, rooted); err == nil {
			return reply
		}
	}
	msg := err.Error()
	return wire.ExtractReply{Error: &msg}
}

// chain is the files a core reads for s.path, nearest first: the
// .editorconfig of the path's directory and of each directory above it
// that files holds, up to the first whose preamble says root = true, or to
// the root. rooted is whether that file was found. A file of another name,
// such as .EditorConfig or one the entry lists, is no file a core reads
// for the path, and is passed over. errata may send a file under a path
// not written clean, such as ./src/.editorconfig, which chain finds under
// its clean name and whose values name it as sent.
func (s spec) chain(files []wire.File) ([]ecFile, bool, error) {
	sent := map[string]wire.File{}
	for _, f := range files {
		sent[path.Clean(f.Path)] = f
	}
	var chain []ecFile
	for dir := path.Dir(s.path); ; dir = path.Dir(dir) {
		if f, ok := sent[path.Join(dir, fileName)]; ok {
			ec, err := parseFile(f, dir)
			if err != nil {
				return nil, false, err
			}
			chain = append(chain, ec)
			if ec.root {
				return chain, true, nil
			}
		}
		if dir == "." {
			return chain, false, nil
		}
	}
}

// read is the reply for the chain, nearest file first: the settings of
// every section that matches the path, from the farthest file to the
// nearest and in each file from the top, so the last pair read wins.
func (r *reading) read(chain []ecFile, rooted bool) (wire.ExtractReply, error) {
	keys := relevant(r.s.key)
	for i := len(chain) - 1; i >= 0; i-- {
		for _, sec := range chain[i].sections {
			if err := r.section(chain[i], sec, keys); err != nil {
				return wire.ExtractReply{}, fmt.Errorf("%s:%w", chain[i].path, err)
			}
		}
	}
	return r.reply(chain, rooted)
}

// relevant is the keys whose pairs decide key's value: the key, and for
// indent_size and tab_width the three keys the cores derive one from.
func relevant(key string) map[string]bool {
	if key == indentSize || key == tabWidth {
		return map[string]bool{indentStyle: true, indentSize: true, tabWidth: true}
	}
	return map[string]bool{key: true}
}

// section reads the pairs of keys in sec, a section of f, when it matches
// the path. A section that sets none of keys is not matched, so a glob
// the cores read differently fails the read only where it counts.
func (r *reading) section(f ecFile, sec section, keys map[string]bool) error {
	pairs := selected(sec.pairs, keys)
	if len(pairs) == 0 {
		return nil
	}
	ok, err := r.matches(f, sec, pairs[0].key)
	if err != nil || !ok {
		return err
	}
	for _, p := range pairs {
		v, err := checkValue(p)
		if err != nil {
			return fmt.Errorf("%d: %w", p.line, err)
		}
		r.settings[p.key] = setting{value: v, file: f.path, line: p.line}
	}
	return nil
}

// selected is the pairs of keys among pairs, in order.
func selected(pairs []pair, keys map[string]bool) []pair {
	var out []pair
	for _, p := range pairs {
		if keys[p.key] {
			out = append(out, p)
		}
	}
	return out
}

// matches is whether the glob of sec, a section of f that sets key,
// matches the path. It charges the match to the budget, and fails past it.
func (r *reading) matches(f ecFile, sec section, key string) (bool, error) {
	g, err := compileGlob(sec.name, f.dir)
	if err == nil {
		r.budget -= int64(len(g.loose.String())) * int64(len(r.s.path)+2)
		if r.budget < 0 {
			return false, fmt.Errorf("%d: matching the sections against %s passes %d times max_bytes of work; raise max_bytes", sec.line, r.s.path, matchCost)
		}
		var ok bool
		if ok, err = g.match(r.s.path); err == nil {
			return ok, nil
		}
	}
	return false, fmt.Errorf("%d: the section [%s] sets %s, and its glob holds %w", sec.line, sec.name, key, err)
}

// checkValue is p's value as the cores hand it on, lower case for a key
// whose values the specification defines, or names why the cores hand it
// on differently.
func checkValue(p pair) (string, error) {
	if err := checkWritten(p.value); err != nil {
		return "", err
	}
	v, err := lowerKnown(p)
	if err != nil {
		return "", err
	}
	return v, checkRead(v)
}

// checkWritten refuses a value whose text a core cuts short.
func checkWritten(v string) error {
	if len(v) > maxValueLen {
		return fmt.Errorf("a value of %d bytes, past the %d every core reads", len(v), maxValueLen)
	}
	if strings.Contains(v, " ;") || strings.Contains(v, "\t;") || strings.Contains(v, " #") || strings.Contains(v, "\t#") {
		return errors.New("a ; or # after a blank in the value, where editorconfig-core-c ends the value and the others do not")
	}
	return nil
}

// lowerKnown is p's value lower case for a key whose values the
// specification defines, and as written for any other.
func lowerKnown(p pair) (string, error) {
	v := p.value
	if !lowered[p.key] {
		return v, nil
	}
	if strings.ContainsFunc(v, func(c rune) bool { return c > 0x7f }) {
		return "", fmt.Errorf("a value of %s that is not ASCII, which the cores lower each their own way", p.key)
	}
	return strings.ToLower(v), nil
}

// checkRead refuses a value v, as lowered, that a core hands on otherwise.
func checkRead(v string) error {
	if json.Valid([]byte(v)) && !jsonish.MatchString(v) {
		return fmt.Errorf("the value %s, which editorconfig-core-js reads as JSON, and so other than the others", strconv.Quote(v))
	}
	if v != "unset" && strings.EqualFold(v, "unset") {
		return fmt.Errorf("the value %s, which the specification's unset may or may not be in another case", strconv.Quote(v))
	}
	return nil
}

// reply is the reply for the settings read. The cores then derive the
// keys of indentation from each other, as editorconfig-core-py writes it:
// an indent_style of tab sets an unset indent_size to tab; an indent_size
// other than tab sets an unset tab_width to it; and an indent_size of tab
// takes tab_width's value when tab_width is set.
func (r *reading) reply(chain []ecFile, rooted bool) (wire.ExtractReply, error) {
	derived, err := r.derive(rooted)
	if err != nil {
		return wire.ExtractReply{}, err
	}
	st, ok := derived[r.s.key]
	if !ok {
		return noValue(r.notSet(chain, rooted)), nil
	}
	if st.value == "unset" {
		return noValue(fmt.Sprintf("%s:%d unsets %s for %s", st.file, st.line, r.s.key, r.s.path)), nil
	}
	key := r.s.key
	return wire.ExtractReply{Values: []wire.Value{{Text: &st.value, File: st.file, Line: st.line, Key: &key}}}, nil
}

// derive is the settings once the cores have derived the keys of
// indentation. With no root = true from the path's directory up to the
// root, a file above the root, which errata does not read, may set a key
// a derivation found unset, so a derived value of the key, and an
// indent_size of tab that tab_width would replace, are errors there.
func (r *reading) derive(rooted bool) (map[string]setting, error) {
	out := map[string]setting{}
	for k, v := range r.settings {
		out[k] = v
	}
	if r.s.key != indentSize && r.s.key != tabWidth {
		return out, nil
	}
	styleSetsSize(out)
	sizeSetsWidth(out)
	if err := widthSetsSize(out); err != nil {
		return nil, err
	}
	st, ok := out[r.s.key]
	if !rooted && ok && (st.derived || st.value == "tab") {
		return nil, fmt.Errorf("the cores derive %s for %s from a key no file sets, and no .editorconfig from its directory up to the root says root = true, so one above the root, which errata does not read, may set that key", r.s.key, r.s.path)
	}
	return out, nil
}

// styleSetsSize sets an unset indent_size to tab when indent_style is tab.
func styleSetsSize(m map[string]setting) {
	style, ok := m[indentStyle]
	if _, set := m[indentSize]; !set && ok && style.value == "tab" {
		m[indentSize] = setting{value: "tab", file: style.file, line: style.line, derived: true}
	}
}

// sizeSetsWidth sets an unset tab_width to indent_size, unless that is tab.
func sizeSetsWidth(m map[string]setting) {
	size, ok := m[indentSize]
	if _, set := m[tabWidth]; !set && ok && size.value != "tab" {
		m[tabWidth] = setting{value: size.value, file: size.file, line: size.line, derived: true}
	}
}

// widthSetsSize sets an indent_size of tab to tab_width, when that is
// set. editorconfig-core-c lowers tab_width's value there and the others
// do not, so one with a capital letter is an error.
func widthSetsSize(m map[string]setting) error {
	size, ok := m[indentSize]
	width, set := m[tabWidth]
	if !ok || !set || size.value != "tab" {
		return nil
	}
	if strings.ToLower(width.value) != width.value {
		return fmt.Errorf("%s:%d: indent_size is tab and takes tab_width's %s, which editorconfig-core-c lowers and the others do not", width.file, width.line, strconv.Quote(width.value))
	}
	m[indentSize] = setting{value: width.value, file: width.file, line: width.line, derived: true}
	return nil
}

// notSet is why no file sets the key for the path.
func (r *reading) notSet(chain []ecFile, rooted bool) string {
	names := make([]string, len(chain))
	for i, f := range chain {
		names[len(chain)-1-i] = f.path
	}
	msg := fmt.Sprintf("no section of %s that matches %s sets %s", strings.Join(names, ", "), r.s.path, r.s.key)
	if len(chain) == 0 {
		msg = fmt.Sprintf("there is no .editorconfig from the directory of %s up to the root to set %s", r.s.path, r.s.key)
	}
	if !rooted {
		msg += "; no .editorconfig from its directory up to the root says root = true, so one above the root, which errata does not read, may set it"
	}
	return msg
}

// noValue is a reply of no value, for the reason msg.
func noValue(msg string) wire.ExtractReply { return wire.ExtractReply{NoValue: &msg} }
