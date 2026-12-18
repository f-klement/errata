package etc

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// The apt dialect, for apt.conf and the files of apt.conf.d, as apt-pkg
// reads them: apt.conf(5), and where it is silent ReadConfigFile in
// apt-pkg/contrib/configuration.cc and GetListOfFilesInDir in fileutl.cc,
// apt 3.0. A statement ends at a ; { or } outside double quotes and may run
// over lines. Tag::Name "value"; and Tag { Name "value"; }; set one full
// name, matched in any case; a value with no name inside a scope is a
// member of the scope's list. #clear erases a name and every name below
// it, and #include reads a file, or a directory when its path ends in /, in
// place.
var aptDialect = &dialect{
	name:     "apt",
	names:    func(dirs []string, base string) bool { return base == aptConf || inDir(dirs, aptConfDir) },
	read:     readApt,
	foldKey:  func(s string) string { return string(lower(nil, []byte(strings.TrimSpace(s)))) },
	checkKey: checkAptKey,
	wants:    sameKey,
	includes: map[string]includeKind{aptInclude: includeApt},
	homes:    aptHomes,
	set:      true,
	order:    aptOrder,
	scoped:   true,
	// ReadConfigFile refuses an #include in a file read at a depth past
	// 10, so the deepest file apt reads is 11 includes down.
	depth:   11,
	expands: true,
	// unattended-upgrades runs the members of its origin lists through
	// Python's string.Template, which substitutes $name and ${name}, reads
	// $$ as $ and fails on any other $: a value with a $ is not the text
	// it reads.
	notLiteral: func(e *entry) bool { return bytes.IndexByte(e.value, '$') >= 0 },
	main:       aptMain,
}

// The keys of the entries of apt's two directives. A name that starts with
// # is refused (aptReader.set), so no name is either.
const (
	aptClear   = "#clear"
	aptInclude = "#include"
)

// aptConf is the name of apt's main file, and aptConfDir that of the
// directory of its parts.
const (
	aptConf    = "apt.conf"
	aptConfDir = "apt.conf.d"
)

// checkAptKey refuses a key that names no option apt-pkg can look up: one
// that starts with #, or whose tags, cut as Lookup cuts them, hold an empty
// one anywhere but at the end, where it asks for the list (aptKey).
func checkAptKey(k string) error {
	if strings.HasPrefix(k, "#") {
		return fmt.Errorf("key %s starts with #, which apt reads as a directive, not a name", core.Quote(k))
	}
	if _, _, ok := aptKey(k); !ok {
		return fmt.Errorf("key %s has an empty name before or between ::; a list's key ends in one ::, as Unattended-Upgrade::Origins-Pattern:: does", core.Quote(k))
	}
	return nil
}

// aptKey is key's tags, and whether key asks for the list below it rather
// than its own value: a key that ends in ::, the form apt writes a member
// in, reads every name below it, as python-apt's value_list does, and
// another key its own value, as apt's Find does. ok is false for a key with
// an empty tag elsewhere, which names no option.
func aptKey(key string) (tags []string, list, ok bool) {
	tags = aptTags(key)
	if n := len(tags); n > 1 && tags[n-1] == "" {
		tags, list = tags[:n-1], true
	}
	return tags, list, !slices.Contains(tags, "")
}

// aptTags are the tags of name as apt-pkg's Lookup cuts it: at each ::,
// but a : right after a :: never starts the next one, so A:::: is A and a
// tag named ::. An empty last tag is a new member of a list.
func aptTags(name string) []string {
	var tags []string
	start := 0
	for i := 0; len(name)-i >= 2; i++ {
		if name[i] == ':' && name[i+1] == ':' {
			tags = append(tags, name[start:i])
			start = i + 2
			i = start // the loop's i++ then looks at the byte after it, as Lookup's TagEnd++ does
		}
	}
	return append(tags, name[start:])
}

// Where a name sits in apt's tree against a key: elsewhere, the key
// itself, a child of the key, or a name below a child, which makes that
// child as Lookup does when it sets the name.
const (
	aptOther = iota
	aptOwn
	aptChild
	aptBelowChild
)

// aptPlace is where the name of tags sits against the key of key's tags,
// and the child's tag, "" for a list member, when it is one or below one.
func aptPlace(tags, key []string) (int, string) {
	switch {
	case len(tags) < len(key) || !slices.Equal(tags[:len(key)], key):
		return aptOther, ""
	case len(tags) == len(key):
		return aptOwn, ""
	case len(tags) == len(key)+1:
		return aptChild, tags[len(key)]
	}
	return aptBelowChild, tags[len(key)]
}

// aptHeld is what apt-pkg's tree holds at a key as the files are read:
// the key's own value, and the names directly below it in the order apt
// made them, each holding one of the loader's hits. A #clear empties a
// name's value and drops every name below it (Configuration::Clear), so a
// child it clears stays in the list with the empty value.
type aptHeld struct {
	key  []string
	list bool
	own  *hit
	// child is the index in the loader's hits of each named child; a
	// member, which has no name, is never looked up.
	child map[string]int
}

// newAptHeld is an empty tree at key, folded.
func newAptHeld(key string) *aptHeld {
	tags, list, _ := aptKey(key)
	return &aptHeld{key: tags, list: list, child: map[string]int{}}
}

// aptClearOf is what #clear target does at the key: nothing, erase the key
// and every child, or empty one child's value. Lookup finds no item for a
// name with an empty tag, and none needs a test here: the key holds no
// empty tag, and a member, the one child with an empty tag, is never
// looked up by name (aptHeld.child).
func (a *aptHeld) aptClearOf(target string) (int, string) {
	t := aptTags(target)
	if len(t) <= len(a.key) && slices.Equal(a.key[:len(t)], t) {
		return aptOwn, ""
	}
	if place, c := aptPlace(t, a.key); place == aptChild {
		return aptChild, c
	}
	return aptOther, ""
}

// values are the hits the key reads of the loader's hits, children: its
// own value, as apt's Find reads it (ownValue), or for a list's key the
// children's, as value_list reads them. A list's key that holds a value of
// its own too is an error, since apt's FindVector reads that value, split
// at commas, in place of the children, and errata cannot tell which reader
// a key has.
func (a *aptHeld) values(children []hit) ([]hit, error) {
	switch {
	case a == nil:
		return nil, nil
	case !a.list:
		return a.ownValue(children)
	case a.own != nil && a.own.value != "":
		return nil, fmt.Errorf("%s: %s holds the value %s of its own as well as any names below it; apt's FindVector reads that value split at commas and python-apt's value_list the names below, and errata cannot tell which one reads this key: read its own value with the key without the :: at the end", a.own.at, strings.Join(a.key, "::"), core.Quote(a.own.value))
	}
	return children, nil
}

// ownValue is what a key without :: reads: the name's own value, or none.
// A name that holds names below it and no value of its own, or an empty
// one, is an error: Find's empty answer is no rule's meaning there, and a
// rule that allows an empty result, or a deny rule over the empty value,
// would pass whatever the list holds. An empty value written beside a list
// may stand for either reader's form, and refusing it is the side that
// cannot pass.
func (a *aptHeld) ownValue(children []hit) ([]hit, error) {
	switch {
	case len(children) > 0 && (a.own == nil || a.own.value == ""):
		return nil, fmt.Errorf("%s: %s holds names below it and no value of its own, or an empty one; read them as a list with the key %s:: instead", children[0].at, strings.Join(a.key, "::"), strings.Join(a.key, "::"))
	case a.own != nil:
		return []hit{*a.own}, nil
	}
	return nil, nil
}

// aptHomes are apt's: /etc/apt is the directory above apt.conf.d for a
// drop-in, and the directory of any other file.
func aptHomes(file string) []home {
	dir := fileDir(file)
	if dirs, _ := core.FileParts(core.Untemplated(file)); inDir(dirs, aptConfDir) {
		dir = path.Dir(dir)
	}
	return []home{{host: "/etc/apt", repo: dir}}
}

// aptOrder is the order apt reads files in: the drop-ins apt reads
// (aptParts), then apt.conf.
func aptOrder(files []string) []string {
	var parts, main []string
	for _, f := range files {
		if dirs, base := core.FileParts(core.Untemplated(f)); base == aptConf && !inDir(dirs, aptConfDir) {
			main = append(main, f)
			continue
		}
		parts = append(parts, f)
	}
	return append(aptParts(parts), main...)
}

// aptMain is the apt.conf apt reads after the drop-ins of a file in an
// apt.conf.d, the file beside that directory: pkgInitConfig reads
// Dir::Etc::parts, then Dir::Etc::main, so its values come last. "" for a
// file in no apt.conf.d.
func aptMain(file string) string {
	if dirs, _ := core.FileParts(core.Untemplated(file)); !inDir(dirs, aptConfDir) {
		return ""
	}
	return path.Join(path.Dir(fileDir(file)), aptConf)
}

// aptParts are the files of a drop-in directory apt reads, in its order:
// by name, as std::sort orders the names of one directory, without the
// names aptReads refuses. A template is the file it renders.
func aptParts(files []string) []string {
	untemplated := func(f string) string { return baseName(core.Untemplated(f)) }
	kept := slices.DeleteFunc(slices.Clone(files), func(f string) bool { return !aptReads(untemplated(f)) })
	slices.SortStableFunc(kept, func(a, b string) int { return strings.Compare(untemplated(a), untemplated(b)) })
	return kept
}

// aptReads reports whether apt reads a file of this name in a drop-in
// directory, as GetListOfFilesInDir with the extension conf and none
// allowed decides: not hidden, with no extension or .conf, only letters,
// digits, _, -, : and ., and no . at the end, which the extension check
// refuses as an empty extension. apt.conf(5) leaves out the :, which the
// code takes; apt-config 3.0.4 read a drop-in named 60a:b.
func aptReads(name string) bool {
	if name == "" || name[0] == '.' {
		return false
	}
	if ext := path.Ext(name); ext != "" && ext != ".conf" {
		return false
	}
	for _, c := range []byte(name) {
		if !isAlnum(c) && !strings.ContainsRune("_-:.", rune(c)) {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// cSpace reports a byte C's isspace takes in the C locale, of those a line
// of apt's reader can hold: aptReader.line expands each tab to spaces, and
// a line holds no LF, and no CR, which eachLine cuts before the LF and
// readAptFile refuses anywhere else.
func cSpace(c byte) bool { return c == ' ' || c == '\v' || c == '\f' }

// trimC is b without the bytes cSpace takes at either end.
func trimC(b []byte) []byte {
	for len(b) > 0 && cSpace(b[0]) {
		b = b[1:]
	}
	for len(b) > 0 && cSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}

// aptError is a refusal of a file apt's reader reads, at the line it
// names.
func aptError(n int, format string, args ...any) error {
	return &aptRefusal{line: n, why: fmt.Sprintf(format, args...)}
}

// aptRefusal is a refusal of apt's grammar: the line and why.
type aptRefusal struct {
	line int
	why  string
}

func (e *aptRefusal) Error() string { return fmt.Sprintf("line %d: %s", e.line, e.why) }

// readApt reads a file of the apt dialect (readAptFile), and names a
// template's tag where one stands outside quotes on the line refused: an
// Ansible role's {{ ansible_managed }} or {% for %} line is no statement of
// apt's, and the grammar's own word for it, a block with no name, hides why.
func readApt(data []byte, m *core.Meter, visit func(*entry) error) error {
	err := readAptFile(data, m, visit)
	var refused *aptRefusal
	if errors.As(err, &refused) && aptTemplateTag([]byte(core.LineText(data, refused.line))) {
		return aptError(refused.line, "Jinja template syntax, {%% %%}, {{ }} or {# #}, outside double quotes, which is no part of apt's grammar (apt would read: %s); errata reads a template of an apt file only when each tag stands inside a quoted value", refused.why)
	}
	return err
}

// aptTemplateTag reports whether line holds the start of a Jinja tag
// outside double quotes, the quotes counted from the start of the line,
// before a // comment, which apt never reads. A # comment is not cut, as
// a Jinja comment, {# #}, holds one.
func aptTemplateTag(line []byte) bool {
	line = line[:aptCommentAt(line, "//", nil)]
	for _, tag := range []string{"{{", "{%", "{#"} {
		if aptCommentAt(line, tag, nil) < len(line) {
			return true
		}
	}
	return false
}

// readAptFile reads a file of the apt dialect. It refuses what apt-pkg refuses,
// and, where apt is lenient, a file errata would read short: a block never
// closed, a } that closes none and a /* comment never closed, each of which
// apt passes over at the end of the file. A NUL byte, where apt stops
// reading a statement, and a lone CR, which apt reads as no line end while
// errata numbers lines at it, are refused too.
func readAptFile(data []byte, m *core.Meter, visit func(*entry) error) error {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return aptError(core.LineOf(data, i), "a NUL byte, past which apt reads no more of the statement")
	}
	for i, c := range data {
		if c == '\r' && (i+1 == len(data) || data[i+1] != '\n') {
			return aptError(core.LineOf(data, i), "a carriage return that ends no line, which apt reads as part of the line")
		}
	}
	r := &aptReader{m: m, visit: visit}
	if err := eachLine(data, m, r.line); err != nil {
		return err
	}
	return r.end()
}

// aptReader is where ReadConfigFile is in a file: in a /* comment or not,
// the statement read so far (buf, with the line each piece of it came
// from), and the scopes open, as the full name of the innermost (parent)
// and where each one before it ends in parent.
type aptReader struct {
	m           *core.Meter
	visit       func(*entry) error
	inComment   bool
	commentLine int
	line0       []byte // the line with its tabs expanded
	frag        []byte // the line without its comments
	buf         []byte
	marks       []aptMark
	parent      []byte
	scopes      []aptScope
	item, word  []byte
	e           entry
}

// aptMark is where a piece of the statement starts in buf and the line it
// came from.
type aptMark struct{ off, line int }

// aptScope is an open scope: the length of parent before it opened, and
// the line of its {.
type aptScope struct{ outer, line int }

// line reads line n as ReadConfigFile does: tabs expanded to eight spaces,
// white space at both ends taken off, its comments dropped, and the
// statements it ends read.
func (r *aptReader) line(n int, raw []byte) error {
	r.line0 = r.line0[:0]
	for _, c := range raw {
		if c == '\t' {
			r.line0 = append(r.line0, "        "...)
			continue
		}
		r.line0 = append(r.line0, c)
	}
	s := trimC(r.line0)
	if r.inComment {
		i := bytes.Index(s, []byte("*/"))
		if i < 0 {
			return nil
		}
		s, r.inComment = s[i+2:], false
	}
	s = cutAptLineComment(s)
	r.dropBlockComments(n, s)
	if len(r.frag) == 0 {
		return nil
	}
	return r.fragment(n)
}

// cutAptLineComment is s up to a // or a # outside double quotes, counted
// from the start of s, a # that starts clear, include or
// x-apt-configure-index kept as the directive it opens.
func cutAptLineComment(s []byte) []byte {
	s = s[:aptCommentAt(s, "//", nil)]
	return s[:aptCommentAt(s, "#", aptMagic)]
}

// aptMagic reports a # that opens a directive rather than a comment.
func aptMagic(after []byte) bool {
	for _, m := range []string{"clear", "include", "x-apt-configure-index"} {
		if bytes.HasPrefix(after, []byte(m)) {
			return true
		}
	}
	return false
}

// aptCommentAt is where in s the first mark outside double quotes is that
// skip does not keep, or len(s).
func aptCommentAt(s []byte, mark string, skip func(after []byte) bool) int {
	quotes, counted := 0, 0
	for start := 0; ; {
		i := bytes.Index(s[start:], []byte(mark))
		if i < 0 {
			return len(s)
		}
		i += start
		quotes += bytes.Count(s[counted:i], []byte(`"`))
		counted = i
		if quotes%2 == 0 && (skip == nil || !skip(s[i+len(mark):])) {
			return i
		}
		start = i + 1
	}
}

// dropBlockComments sets frag to s without its /* */ comments outside
// double quotes, the quotes counted from the end of the comment before.
// A comment that runs past the line leaves the reader in it.
func (r *aptReader) dropBlockComments(n int, s []byte) {
	r.frag = r.frag[:0]
	quotes, counted := 0, 0
	for start := 0; ; {
		i := bytes.Index(s[start:], []byte("/*"))
		if i < 0 {
			break
		}
		i += start
		quotes += bytes.Count(s[counted:i], []byte(`"`))
		counted = i
		if quotes%2 != 0 {
			start = i + 2
			continue
		}
		r.frag = append(r.frag, s[:i]...)
		j := bytes.Index(s[i+2:], []byte("*/"))
		if j < 0 {
			r.inComment, r.commentLine, s = true, n, nil
			break
		}
		s, start, quotes, counted = s[i+2+j+2:], 0, 0, 0
	}
	r.frag = append(r.frag, s...)
}

// fragment reads the statements the line's text ends, at each ; { or }
// outside double quotes, the quotes counted from the start of the line,
// and keeps the text after the last for the next line.
func (r *aptReader) fragment(n int) error {
	inQuote, start := false, 0
	for i, c := range r.frag {
		if c == '"' {
			inQuote = !inQuote
		}
		if inQuote || c != '{' && c != ';' && c != '}' {
			continue
		}
		r.add(n, trimC(r.frag[start:i]))
		start = i + 1
		if err := r.statement(n, c); err != nil {
			return err
		}
	}
	r.add(n, trimC(r.frag[start:]))
	return nil
}

// add puts piece, from line n, at the end of the statement, a space
// between it and the text before.
func (r *aptReader) add(n int, piece []byte) {
	if len(piece) == 0 {
		return
	}
	if len(r.buf) > 0 {
		r.buf = append(r.buf, ' ')
	}
	r.marks = append(r.marks, aptMark{len(r.buf), n})
	r.buf = append(r.buf, piece...)
}

// lineAt is the line the byte of the statement at off came from.
func (r *aptReader) lineAt(off int) int {
	line := 0
	for _, m := range r.marks {
		if m.off > off {
			break
		}
		line = m.line
	}
	return line
}

// statement reads the statement term ends on line n.
func (r *aptReader) statement(n int, term byte) error {
	if len(r.buf) == 0 {
		if term == '{' {
			return aptError(n, "a block opens with no name")
		}
		if term == '}' {
			return r.close(n)
		}
		return nil
	}
	err := r.parsed(n, term)
	r.buf, r.marks = r.buf[:0], r.marks[:0]
	if err == nil && term == '}' {
		err = r.close(n)
	}
	return err
}

// parsed reads the statement in buf, which term ends on line n: its tag
// and its word, as ParseQuoteWord and ParseCWord read them, a scope opened
// for a {, and the name set or the directive run.
func (r *aptReader) parsed(n int, term byte) error {
	tag, pos, ok := parseQuoteWord(r.buf, 0, nil)
	if !ok {
		return aptError(n, "a name with a \" or a [ that does not close")
	}
	tag = slices.Clone(tag)
	at, noWord := pos, false
	word, end, ok := parseCWord(r.buf, pos, r.word[:0])
	if !ok {
		word, end, ok = parseQuoteWord(r.buf, pos, r.word[:0])
	}
	if !ok {
		end = pos
		if term == '{' {
			noWord = true
		} else {
			word, tag, at = tag, nil, 0 // a value with no name: a member of the scope's list
		}
	}
	r.word = word
	if end < len(r.buf) {
		return aptError(n, "more after the value %s", core.Quote(string(r.buf[end:])))
	}
	if term == '{' {
		if err := r.open(n, tag); err != nil {
			return err
		}
		tag = nil
	}
	return r.apply(n, term, tag, word, noWord, r.lineAt(at))
}

// open opens the scope tag, below the scope open, on line n.
func (r *aptReader) open(n int, tag []byte) error {
	r.scopes = append(r.scopes, aptScope{len(r.parent), n})
	if len(r.parent) > 0 {
		r.parent = append(r.parent, "::"...)
	}
	r.parent = append(r.parent, tag...)
	return r.charge(r.parent)
}

// charge charges the meter for a full name built, whose bytes a deep
// scope copies again at each name and each scope inside it.
func (r *aptReader) charge(name []byte) error { return r.m.Charge(len(name)) }

// close closes the innermost scope on line n.
func (r *aptReader) close(n int) error {
	if len(r.scopes) == 0 {
		return aptError(n, "a } closes no block")
	}
	last := r.scopes[len(r.scopes)-1]
	r.parent, r.scopes = r.parent[:last.outer], r.scopes[:len(r.scopes)-1]
	return nil
}

// apply runs the directive tag names, or sets the name of tag below the
// scope open to word, whose value starts on line at.
func (r *aptReader) apply(n int, term byte, tag, word []byte, noWord bool, at int) error {
	if len(tag) > 0 && tag[0] == '#' {
		return r.directive(n, string(tag[1:]), word, at)
	}
	if len(tag) == 0 && !noWord && string(word) == aptClear {
		return aptError(n, "#clear names no option to clear")
	}
	if noWord {
		return nil
	}
	r.name(term, tag)
	return r.set(n, at, word)
}

// name sets item to the full name a statement that term ends sets, tag
// below the scope open: the scope itself for a { with no tag left.
func (r *aptReader) name(term byte, tag []byte) {
	r.item = r.item[:0]
	if len(r.parent) == 0 {
		r.item = append(r.item, tag...)
		return
	}
	r.item = append(r.item, r.parent...)
	if term != '{' || len(tag) > 0 {
		r.item = append(append(r.item, "::"...), tag...)
	}
}

// set visits the value word of the name in item.
func (r *aptReader) set(n, at int, word []byte) error {
	if err := r.charge(r.item); err != nil {
		return err
	}
	if len(r.item) > 0 && r.item[0] == '#' {
		return aptError(n, "the name %s starts with #, which apt reads as a name only after a {; errata refuses it rather than read a directive as a name", core.Quote(string(r.item)))
	}
	r.item = lower(r.item, r.item)
	r.e = entry{key: r.item, value: word, line: at}
	return r.visit(&r.e)
}

// directive runs the directive name, at the top level only, with the
// argument word.
func (r *aptReader) directive(n int, name string, word []byte, at int) error {
	if len(r.scopes) > 0 {
		return aptError(n, "#%s inside a block, where apt runs no directive", name)
	}
	switch name {
	case "clear":
		r.e = entry{key: []byte(aptClear), value: lower(nil, word), line: at}
	case "include":
		r.e = entry{key: []byte(aptInclude), value: word, line: at}
	case "x-apt-configure-index":
		return nil // loads the types of options apt checks, and sets none
	default:
		return aptError(n, "#%s, a directive apt does not know", name)
	}
	return r.visit(&r.e)
}

// end refuses what the file leaves open at its end: a statement with no ;,
// at the line it starts on, and, which apt passes over, a block or a /*
// comment.
func (r *aptReader) end() error {
	switch {
	case len(r.buf) > 0:
		return aptError(r.marks[0].line, "the statement %s has no ; to end it", core.Quote(string(r.buf)))
	case len(r.scopes) > 0:
		return aptError(r.scopes[len(r.scopes)-1].line, "a block that opens here never closes; apt reads it to the end of the file, errata refuses it")
	case r.inComment:
		return aptError(r.commentLine, "a /* comment that opens here never closes; apt reads it to the end of the file, errata refuses it")
	}
	return nil
}

// parseQuoteWord is ParseQuoteWord on s from pos: the word to white space,
// a "" or a [] span taken whole, with each %XX read as its byte and the "
// dropped, appended to res; the position after the white space that
// follows; and false for no word, or a " or [ that does not close.
//
// ParseQuoteWord and ParseCWord skip spaces before the word; no byte at pos
// is white space here, so neither parser does. The statement in buf starts
// with a piece trimC trimmed (aptReader.add), and every later pos is the
// one this parser returns, past the white space after the tag.
func parseQuoteWord(s []byte, pos int, res []byte) ([]byte, int, bool) {
	c := pos
	if c == len(s) {
		return nil, pos, false
	}
	c, ok := quoteWordEnd(s, c)
	if !ok {
		return nil, pos, false
	}
	res = unquote(s[pos:c], res)
	for c < len(s) && cSpace(s[c]) {
		c++
	}
	return res, c, true
}

// quoteWordEnd is where the word at c ends, at white space, a "" or a []
// span taken whole, and false for a " or [ that does not close.
func quoteWordEnd(s []byte, c int) (int, bool) {
	for ; c < len(s) && !cSpace(s[c]); c++ {
		if s[c] != '"' && s[c] != '[' {
			continue
		}
		closer := byte(']')
		if s[c] == '"' {
			closer = '"'
		}
		j := bytes.IndexByte(s[c+1:], closer)
		if j < 0 {
			return c, false
		}
		c += 1 + j
	}
	return c, true
}

// unquote is w with each %XX read as its byte and each " dropped, appended
// to res.
func unquote(w, res []byte) []byte {
	for i := 0; i < len(w); i++ {
		if w[i] == '%' && i+2 < len(w) && isHex(w[i+1]) && isHex(w[i+2]) {
			res = append(res, hexVal(w[i+1])<<4|hexVal(w[i+2]))
			i += 2
			continue
		}
		if w[i] != '"' {
			res = append(res, w[i])
		}
	}
	return res
}

func isHex(c byte) bool { return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' }

func hexVal(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	}
	return c - 'a' + 10
}

// parseCWord is ParseCWord on s from pos: the rest of s when it is quoted
// strings and white space alone, the strings kept as written and each run
// of white space between them one space, appended to res; and false when
// the rest holds a byte outside quotes that is no white space, or a quote
// that does not close. The byte at pos is no white space (parseQuoteWord).
func parseCWord(s []byte, pos int, res []byte) ([]byte, int, bool) {
	c := pos
	if c == len(s) {
		return nil, pos, false
	}
	var prev byte
	for ; c < len(s); c++ {
		var ok bool
		if res, c, ok = cWordStep(s, c, prev, res); !ok {
			return nil, pos, false
		}
		prev = s[c]
	}
	return res, c, true
}

// cWordStep reads the byte of s at c for parseCWord, after the byte prev:
// a quoted string appended as written, a space for the first of a run of
// white space, and false for a byte outside quotes that is no white space,
// or a quote that does not close. It returns where it stopped, the closing
// quote of a string. ParseCWord also asks whether c is where it started,
// which white space never is here, so prev, 0 at the start, is all it needs.
func cWordStep(s []byte, c int, prev byte, res []byte) ([]byte, int, bool) {
	switch {
	case s[c] == '"':
		j := bytes.IndexByte(s[c+1:], '"')
		if j < 0 {
			return res, c, false
		}
		return append(res, s[c+1:c+1+j]...), c + 1 + j, true
	case !cSpace(s[c]):
		return res, c, false
	case !cSpace(prev):
		res = append(res, ' ')
	}
	return res, c, true
}

// errAptRelative refuses an #include of a relative path.
var errAptRelative = errors.New("a relative path, which apt opens from the directory it runs in, not beside the file; errata cannot tell which file that is, so name it from /")
