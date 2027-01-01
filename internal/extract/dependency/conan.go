package dependency

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/litparse"
)

// conanSections are the sections a conanfile.txt may hold, as Conan 2
// names them, true for those that list references the recipe requires.
// Conan refuses any other, Conan 1's [build_requires] among them, but
// accepts Conan 1's [imports] and ignores it (ConanFileTextLoader in
// conan/internal/loader.py).
var conanSections = map[string]bool{"requires": true, "tool_requires": true, "test_requires": true, "generators": false, "options": false, "layout": false, "imports": false}

// readConanfileTxt reads the references a conanfile.txt's [requires],
// [tool_requires] and [test_requires] list, one a line, as Conan 2's
// ConfigParser reads them: each line with its blanks trimmed, a line that
// starts with # a comment, and the rest of a line from a # cut off, as a
// revision or a comment. Each reference of the package gives its version
// as a range (conanVersion). A file Conan refuses is refused, as measured
// against Conan 2.36: a section Conan does not know or one written twice,
// a line before the first section, and a reference that is not
// name/version. Python splits lines at more than the three line ends
// errata counts, so a file that holds another, or any control character
// but a tab, is refused rather than read with lines Conan counts
// otherwise. Up to two byte order marks at the start are dropped, as
// Conan's loader drops them: load_user_encoded cuts one off the bytes and
// then decodes the rest as utf_8_sig, which drops another. A third, or a
// mark that starts a later line, is text that Python's strip keeps, so
// before the first section it starts a line Conan refuses.
func readConanfileTxt(rd *reading, data []byte) error {
	data = core.DropBOM(core.DropBOM(data))
	if i := bytes.IndexFunc(data, pythonBreak); i >= 0 {
		return core.LineError(core.NewLineCursor(data).At(i), "the line holds a control character or a line end Python splits at and errata does not, so errata does not read it")
	}
	c := conanTxt{rd: rd, seen: map[string]bool{}}
	return eachLine(data, c.line)
}

// conanTxt is the state of a reading of a conanfile.txt: the section the
// lines are in and the sections seen so far.
type conanTxt struct {
	rd      *reading
	section string
	seen    map[string]bool
}

// line reads the line text, line n of the file.
func (c *conanTxt) line(text []byte, n int) error {
	line := strings.TrimFunc(string(text), unicode.IsSpace)
	switch {
	case line == "" || line[0] == '#':
		return nil
	case line[0] == '[':
		return c.header(line, n)
	case c.section == "":
		return core.LineError(n, "%s comes before any section, which Conan refuses", strconv.Quote(line))
	case !conanSections[c.section]:
		return nil
	}
	if _, _, ok := conanParts(line); !ok {
		return core.LineError(n, "%s is no reference of the form name/version, which Conan refuses", strconv.Quote(line))
	}
	return conanReference(c.rd, line, c.section, n, false)
}

// header starts the section the header line, line n, names. Conan reads
// the name up to the first ] and ignores the rest of the line.
func (c *conanTxt) header(line string, n int) error {
	name, _, ok := strings.Cut(line[1:], "]")
	if _, known := conanSections[name]; !ok || !known || strings.ContainsAny(name, "[]") {
		return core.LineError(n, "%s is no section Conan 2 reads, which it refuses", strconv.Quote(line))
	}
	if c.seen[name] {
		return core.LineError(n, "the section [%s] is written twice, which Conan refuses", name)
	}
	c.seen[name], c.section = true, name
	return nil
}

// pythonBreak reports whether r is a byte Python's splitlines splits at
// that errata's lines do not, or another control character but a tab, a
// line feed and a carriage return.
func pythonBreak(r rune) bool {
	return r != '\t' && r != '\n' && r != '\r' && (unicode.IsControl(r) || r == ' ' || r == ' ')
}

// conanReference adds the version the reference ref, a requirement at line
// n, gives the package, under section; computed marks one the file
// computes. A reference is name/version, then @user/channel and #revision
// when given, as Conan's RecipeReference.loads splits it. A range, written
// in brackets, such as [>=1.2 <2], is the text inside them; one that sets
// options after a comma, such as include_prerelease, is not literal. A
// bare version is that version exactly, ==1.2.13.
func conanReference(rd *reading, ref, section string, n int, computed bool) error {
	name, version, ok := conanParts(ref)
	if !ok || !rd.is(name) {
		return nil
	}
	f := found{text: version, section: section, role: Range, line: n, notLiteral: computed}
	if !computed {
		f.text, f.notLiteral = conanVersion(version)
	}
	if f.text == "" {
		f.text, f.notLiteral = version, true
	}
	return rd.add(f)
}

// conanVersion is the version of a Conan reference as errata writes it: a
// range without its brackets, a bare version with ==, and whether it is
// not literal, as a range with a comma, whose options errata does not read.
func conanVersion(version string) (string, bool) {
	inner, isRange := strings.CutPrefix(version, "[")
	switch {
	case isRange && strings.HasSuffix(inner, "]") && !strings.Contains(inner, ","):
		return strings.TrimSpace(strings.TrimSuffix(inner, "]")), false
	case isRange:
		return version, true
	}
	return exactRange(version), false
}

// conanParts splits ref, a Conan reference, into its name and its version,
// as RecipeReference.loads does: a revision after # and a user and channel
// after @ are cut off, and the name is the text before the first /.
func conanParts(ref string) (name, version string, ok bool) {
	ref, _, _ = strings.Cut(ref, "#")
	ref, _, _ = strings.Cut(ref, "@")
	name, version, ok = strings.Cut(ref, "/")
	return name, version, ok && name != "" && version != ""
}

// conanAttributes are the attributes of a ConanFile class that list the
// references a recipe requires.
var conanAttributes = []string{"requires", "tool_requires", "build_requires", "test_requires", "python_requires"}

// python is the lexer's row for Python, which a conanfile.py is.
var python = func() core.Language {
	l, ok := core.LanguageFor("conanfile.py")
	if !ok {
		panic("dependency: the lexer has no row for a conanfile.py")
	}
	return l
}()

// readConanfilePy reads the references a conanfile.py requires, without
// running Python. A class attribute of conanAttributes that the literal
// reader reads as a string, or a list or a tuple in brackets of strings,
// such as requires = "zlib/1.2.13", gives each reference of the package
// its version, as conanReference does. Any other string that names a
// reference of the package in a statement that writes requires, such as
// self.requires("zlib/1.2.13") in requirements(), an f-string or a tuple
// with no brackets, gives its version not literal: Conan runs the method,
// and an if or a loop around the call decides whether it requires anything.
// A requirement written without a string, such as a name a loop holds, is
// not read.
func readConanfilePy(rd *reading, data []byte) error {
	tree, err := litparse.ParseMembers(rd.src.File, python, data)
	if err != nil {
		return named{err}
	}
	code := pyCode(data)
	class, err := conanRecipe(tree.Root, data, code)
	if err != nil {
		return err
	}
	literal := conanLiterals(tree.Root, class)
	headers := conanHeaders(code)
	reqs := conanAttrs{headers: headers, assigned: conanAssigned(code, headers), stmt: map[conanAttr]int{}, refs: map[conanAttr][]conanRef{}}
	p := pyStatements{data: data, at: core.NewLineCursor(data)}
	prev := 0
	for s := range python.Spans(data) {
		if err := core.CheckSpan(rd.src.File, data, s); err != nil {
			return named{err}
		}
		p.code(data[prev:s.Start])
		prev = s.End
		if s.Kind != core.SpanString || !p.requires() {
			continue
		}
		if err := conanString(rd, data, s, p.at.At(s.Start), literal); err != nil {
			return err
		}
		reqs.add(&p, s.Start, string(data[s.BodyStart:s.BodyEnd]))
	}
	return reqs.duplicate()
}

// conanAttr is an attribute of conanAttributes in the class at an index
// of a file's headers.
type conanAttr struct {
	class int
	attr  string
}

// conanRef is a reference an attribute names: the package and the line.
type conanRef struct {
	name string
	line int
}

// conanAttrs follows the references each class's requirement attributes
// assign: assigned is each attribute a class body assigns at all, stmt the
// statement that last assigned it with a reference, since a later
// assignment in the body replaces an earlier one, and refs what it names.
type conanAttrs struct {
	headers  []conanHeader
	assigned map[conanAttr]bool
	stmt     map[conanAttr]int
	refs     map[conanAttr][]conanRef
}

// classAt is the index of the class of headers whose body holds the
// offset off: the last header before it, -1 when none is.
func classAt(headers []conanHeader, off int) int {
	class := -1
	for i, h := range headers {
		if h.at < off {
			class = i
		}
	}
	return class
}

// conanAssigned are the requirement attributes each class of headers
// assigns in its body, with a reference or anything else. A line of a
// method that assigns a local of the same name counts too, which only
// stops errata following the attribute to a base class.
func conanAssigned(code []byte, headers []conanHeader) map[conanAttr]bool {
	out := map[conanAttr]bool{}
	for _, m := range attrLine.FindAllSubmatchIndex(code, -1) {
		if class := classAt(headers, m[0]); class >= 0 {
			out[conanAttr{class, string(code[m[2]:m[3]])}] = true
		}
	}
	return out
}

// attrLine is a line of code that assigns a requirement attribute.
var attrLine = regexp.MustCompile(`(?m)^[ \t]+(requires|tool_requires|test_requires|build_requires)[ \t]*(:[^=\n]*)?=`)

// inherited are the references the attribute attr of the class at index
// i names: its own when its body assigns it, else those of its one base
// when that is a class of the file before it. A class with more than one
// base, or whose base the file does not hold, names none errata knows.
func (c *conanAttrs) inherited(i int, attr string) []conanRef {
	for range c.headers {
		k := conanAttr{i, attr}
		if c.assigned[k] {
			return c.refs[k]
		}
		if len(c.headers[i].bases) != 1 {
			return nil
		}
		base := -1
		for j := range i {
			if c.headers[j].name == c.headers[i].bases[0] {
				base = j
			}
		}
		if base < 0 {
			return nil
		}
		i = base
	}
	return nil
}

// attrStatement is a statement in a class body that assigns an attribute
// of a requirement, requires = ... or requires: list = ....
var attrStatement = regexp.MustCompile(`^[ \t]+(requires|tool_requires|test_requires|build_requires)[ \t]*(:[^=]*)?=`)

// add notes the reference text, the string at off of a statement p
// reads, when the statement assigns a requirement attribute of a class.
func (c *conanAttrs) add(p *pyStatements, off int, text string) {
	m := attrStatement.FindSubmatch(p.stmt)
	class := classAt(c.headers, off)
	name, _, ok := conanParts(strings.TrimSpace(text))
	if m == nil || class < 0 || !ok {
		return
	}
	k := conanAttr{class, string(m[1])}
	if c.stmt[k] != p.n {
		c.stmt[k], c.refs[k] = p.n, nil
	}
	c.refs[k] = append(c.refs[k], conanRef{name, p.at.At(off)})
}

// conanContexts are the attributes whose references Conan adds to one
// context of the graph: the host's and the build's.
var conanContexts = [][]string{{"requires", "test_requires"}, {"tool_requires", "build_requires"}}

// duplicate is why Conan refuses the file: a class whose attributes name
// one package twice in one context, as requires = "x/1" with test_requires
// = "x/2", which Conan 2.36 refuses as it loads the recipe, a duplicated
// requirement. A package named in both contexts is no duplicate. An
// attribute a class takes from its base in the file counts as its own, as
// Conan reads it.
func (c *conanAttrs) duplicate() error {
	for i := range c.headers {
		for _, ctx := range conanContexts {
			seen := map[string]bool{}
			for _, attr := range ctx {
				for _, r := range c.inherited(i, attr) {
					if seen[r.name] {
						return core.LineError(r.line, "the class %s requires %s twice in one context (%s), which Conan refuses: a duplicated requirement", c.headers[i].name, r.name, strings.Join(ctx, " and "))
					}
					seen[r.name] = true
				}
			}
		}
	}
	return nil
}

// conanString reads the string s of a conanfile.py, at line line, in a
// statement that requires: its reference is literal when the literal
// reader read it in a class attribute, a plain string in one quote with no
// escape.
func conanString(rd *reading, data []byte, s core.Span, line int, literal map[conanLiteral]bool) error {
	body := string(data[s.BodyStart:s.BodyEnd])
	computed := s.BodyStart-s.Start != 1 || isBytes(data, s.Start) || strings.Contains(body, `\`) || !literal[conanLiteral{line, body}]
	return conanReference(rd, body, "", line, computed)
}

// isBytes reports whether the string whose quote is at start is a bytes
// literal, b"..." or rb"...", which Conan takes for no reference: its
// prefix, the letters before the quote, holds a b.
func isBytes(data []byte, start int) bool {
	i := start
	for i > 0 && i > start-2 && unicode.IsLetter(rune(data[i-1])) {
		i--
	}
	return bytes.ContainsAny(data[i:start], "bB")
}

// conanLiteral is a string the literal reader read in a class attribute of
// conanAttributes: its line and its text.
type conanLiteral struct {
	line int
	text string
}

// conanLiterals are the literal strings the class named class in root,
// the literal reader's tree of a conanfile.py, assigns to an attribute of
// conanAttributes, alone or in a list or a tuple; none when class is "".
func conanLiterals(root *core.Node, class string) map[conanLiteral]bool {
	out := map[conanLiteral]bool{}
	if c := root.Member(class); class != "" && c != nil && c.Shape == core.Mapping {
		for _, attr := range conanAttributes {
			addConanLiterals(out, c.Member(attr))
		}
	}
	return out
}

// addConanLiterals adds to out each literal string n is or holds as a list
// or a tuple; none when n is nil.
func addConanLiterals(out map[conanLiteral]bool, n *core.Node) {
	if n == nil {
		return
	}
	items := []*core.Node{n}
	if n.Shape == core.Sequence {
		items = n.Items
	}
	for _, it := range items {
		if it.Shape == core.Scalar && it.Type == core.TypeString && !it.NotLiteral {
			out[conanLiteral{it.Line, it.Text}] = true
		}
	}
}

// conanClasses are the headers of the classes at the top of a
// conanfile.py, each with its name and the bases it names.
var conanClasses = regexp.MustCompile(`(?m)^class[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*\(([^)]*)\)[ \t]*:`)

// anyClass is the header of a class at any depth, the top's among them.
var anyClass = regexp.MustCompile(`(?m)^[ \t]*class\b`)

// conanOne is Conan 1's module, which Conan 2 cannot import.
var conanOne = regexp.MustCompile(`(?m)^[ \t]*(from[ \t]+conans\b|import[ \t]+conans\b)`)

// conanRewrites are the code that may set a class's attributes after its
// body, or that body's names behind the literal reader's back: a method
// init or __init__, which Conan runs on the recipe; exec and eval; vars,
// locals, globals, setattr and __dict__; a metaclass and
// __init_subclass__; and python_requires_extend, through which Conan adds
// bases to the class.
var conanRewrites = regexp.MustCompile(`\b(def[ \t]+(init|__init__)[ \t]*\(|exec|eval|vars|locals|globals|setattr|__dict__|metaclass|__init_subclass__|python_requires_extend)\b`)

// conanProperty is a requirement attribute written as a property, which
// Conan's ConanFile cannot set as it loads the recipe: property 'requires'
// of 'P' object has no setter.
var conanProperty = regexp.MustCompile(`(?m)^[ \t]+((requires|tool_requires|test_requires|build_requires)[ \t]*=[ \t]*property\b|@property[ \t]*\n[ \t]*def[ \t]+(requires|tool_requires|test_requires|build_requires)\b)`)

// conanHeader is a class at the top of a conanfile.py: its name, the
// bases it names and the offset of its header.
type conanHeader struct {
	name  string
	bases []string
	at    int
}

// conanRecipe is the name of the class whose attributes Conan reads as the
// recipe's, as Conan's loader chooses it (_parse_module): of the classes
// at the top of the file, the one whose name does not start with _ and
// that derives from ConanFile, itself or through classes of the file. ""
// is a file errata cannot say that of for sure: a class with a base
// errata does not know, two bases, whose order errata does not follow, a
// decorator on the recipe, the recipe's name in
// any code but its header, such as setattr(P, ...) or a class that derives
// from it, or code of conanRewrites. A file Conan refuses is refused: one
// that imports conans, Conan 1's module; two recipe classes; and ConanFile
// classes whose names all start with _, with no other class anywhere and
// no alias (conanAliased); the same when each recipe class's name is bound
// to a constant or deleted after its body (conanUnbound); and a
// requirement attribute that is a property. root is the literal reader's
// tree of the file.
func conanRecipe(root *core.Node, data, code []byte) (string, error) {
	if err := conanModuleRefused(data, code); err != nil {
		return "", err
	}
	headers := conanHeaders(code)
	derives, unknown := conanDerives(headers)
	known := len(derives) > 0 && !unknown
	recipes := conanRecipes(headers, derives)
	recipes, err := conanUnbound(root, data, code, headers, recipes, known)
	if err != nil {
		return "", err
	}
	if err := conanCountRefused(data, code, headers, recipes, known); err != nil {
		return "", err
	}
	if len(recipes) != 1 || unknown || conanUnsure(code, recipes[0]) {
		return "", nil
	}
	return recipes[0].name, nil
}

// conanRecipes are the classes of headers Conan may take for the recipe:
// those that derive from ConanFile and whose names do not start with _.
func conanRecipes(headers []conanHeader, derives map[string]bool) []conanHeader {
	var out []conanHeader
	for _, h := range headers {
		if derives[h.name] && !strings.HasPrefix(h.name, "_") {
			out = append(out, h)
		}
	}
	return out
}

// conanModuleRefused is why Conan refuses the module data, whose code is
// code, before it looks for the recipe: an import of conans, and a
// requirement attribute that is a property.
func conanModuleRefused(data, code []byte) error {
	if m := conanOne.FindIndex(code); m != nil {
		return core.LineError(core.NewLineCursor(data).At(m[0]), "the recipe imports conans, Conan 1's module, which Conan 2 cannot load")
	}
	if m := conanProperty.FindIndex(code); m != nil {
		return core.LineError(core.NewLineCursor(data).At(m[0]), "a requirement attribute is a property, which Conan cannot set as it loads the recipe, and it refuses the file")
	}
	return nil
}

// conanCountRefused is why Conan refuses a module of the classes headers
// for the recipes among them: two of them, or none when every ConanFile
// class is known (known) and errata sees no other class and no alias.
func conanCountRefused(data, code []byte, headers, recipes []conanHeader, known bool) error {
	if len(recipes) > 1 && recipes[0].name != recipes[1].name {
		return core.LineError(core.NewLineCursor(data).At(recipes[1].at), "a second class that derives from ConanFile, %s after %s, which Conan refuses: more than 1 conanfile in the file", recipes[1].name, recipes[0].name)
	}
	if len(recipes) == 0 && conanNoneLeft(code, headers, known) {
		return core.LineError(core.NewLineCursor(data).At(headers[0].at), "no class whose name does not start with _ derives from ConanFile, and Conan refuses the file: no subclass of ConanFile")
	}
	return nil
}

// conanUnbound are the classes of recipes whose names the module still
// binds to them (conanRebound), refusing the module, as Conan does, when
// none is left and Conan finds no other recipe (conanNoneLeft): the
// error is at the statement that unbinds the first.
func conanUnbound(root *core.Node, data, code []byte, headers, recipes []conanHeader, known bool) ([]conanHeader, error) {
	var kept []conanHeader
	at := -1
	for _, h := range recipes {
		off, gone := conanRebound(root, code, h)
		switch {
		case !gone:
			kept = append(kept, h)
		case at < 0:
			at = off
		}
	}
	if len(kept) == 0 && at >= 0 && conanNoneLeft(code, headers, known) {
		return nil, core.LineError(core.NewLineCursor(data).At(at), "the recipe class %s is bound to a constant or deleted after its body, so the module holds no subclass of ConanFile, which Conan refuses", recipes[0].name)
	}
	return kept, nil
}

// conanNoneLeft reports whether Conan finds no recipe in code once no
// class of headers is one: every ConanFile class is known (known), and
// errata sees no other class and no alias.
func conanNoneLeft(code []byte, headers []conanHeader, known bool) bool {
	return known && len(anyClass.FindAll(code, -1)) == len(headers) && !conanAliased(code, headers)
}

// conanRebound reports whether the module, after the class h, last binds
// its name to a constant, as P = None, or deletes it, as del P, and where
// that statement starts in code: Conan looks for the recipe among the
// module's names and finds none under that one. root is the literal
// reader's tree, which holds each name's last top level assignment, any
// binding it does not follow, such as a loop's or an import's, making it
// not literal, and a binding before the class is not its last; it does
// not follow del, so a del counts only when the code names h nowhere
// after it, its header among them.
func conanRebound(root *core.Node, code []byte, h conanHeader) (int, bool) {
	binds := regexp.MustCompile(`(?m)^(`+regexp.QuoteMeta(h.name)+`[ \t]*(:[^=\n]*)?=[^=]|del[ \t]+`+regexp.QuoteMeta(h.name)+`[ \t]*$)`).FindAllIndex(code, -1)
	if len(binds) == 0 {
		return 0, false
	}
	last := binds[len(binds)-1]
	if !bytes.HasPrefix(code[last[0]:], []byte(h.name)) { // del P, the one other form binds matches
		return last[0], conanUses(code[last[1]:], h.name) == 0
	}
	n := root.Member(h.name)
	return last[0], n != nil && n.Shape == core.Scalar && !n.NotLiteral
}

// conanUnsure reports whether code may change what the recipe r assigns
// after its body: code of conanRewrites, two bases, a decorator, or the
// recipe's name in code other than its header.
func conanUnsure(code []byte, r conanHeader) bool {
	return conanRewrites.Match(code) || len(r.bases) > 1 || conanDecorated(code, r) || conanUses(code, r.name) > 1
}

// pyCode is data with every string and comment blanked, its line ends
// kept, so a search of the code finds no word a string or a comment
// holds.
func pyCode(data []byte) []byte {
	code := bytes.Clone(data)
	for s := range python.Spans(data) {
		for i := s.Start; i < s.End && i < len(code); i++ {
			if code[i] != '\n' && code[i] != '\r' {
				code[i] = ' '
			}
		}
	}
	return code
}

// conanHeaders are the classes at the top of code.
func conanHeaders(code []byte) []conanHeader {
	var out []conanHeader
	for _, m := range conanClasses.FindAllSubmatchIndex(code, -1) {
		h := conanHeader{name: string(code[m[2]:m[3]]), at: m[0]}
		for b := range strings.SplitSeq(string(code[m[4]:m[5]]), ",") {
			if b = strings.TrimSpace(b); b != "" {
				h.bases = append(h.bases, b)
			}
		}
		out = append(out, h)
	}
	return out
}

// conanDerives are the classes of headers that derive from ConanFile,
// themselves or through a class of the file before them, and whether a
// class names a base errata does not know, which may be ConanFile under
// another name or a class that sets attributes of its own.
func conanDerives(headers []conanHeader) (map[string]bool, bool) {
	derives, local, unknown := map[string]bool{}, map[string]bool{}, false
	for _, h := range headers {
		for _, b := range h.bases {
			switch {
			case b == "ConanFile" || b == "conan.ConanFile" || derives[b]:
				derives[h.name] = true
			case b != "object" && !local[b]:
				unknown = true
			}
		}
		local[h.name] = true
	}
	return derives, unknown
}

// conanDecorated reports whether a decorator stands on the class h of
// code: an @ at the top of the file whose next definition is h.
func conanDecorated(code []byte, h conanHeader) bool {
	for _, m := range topDecorator.FindAllIndex(code, -1) {
		next := topDefinition.FindIndex(code[m[0]:])
		if next != nil && m[0]+next[0] == h.at {
			return true
		}
	}
	return false
}

// topDecorator and topDefinition are a decorator and a class or a
// function at the top of a file.
var (
	topDecorator  = regexp.MustCompile(`(?m)^@`)
	topDefinition = regexp.MustCompile(`(?m)^(class|def|async)\b`)
)

// conanUses counts the times the code names name as a word: once is its
// header alone.
func conanUses(code []byte, name string) int {
	return len(regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`).FindAllIndex(code, -1))
}

// conanAliases are code that may give a class a module name without _:
// an assignment at the top whose value names it, as P = _P, and code that
// writes the module's names.
var conanAliases = regexp.MustCompile(`\b(globals|exec|eval|vars|__dict__|modules)\b`)

// conanAliased reports whether code may name a class of headers under
// another name at the top of the module, which gives Conan a recipe class
// whose name does not start with _.
func conanAliased(code []byte, headers []conanHeader) bool {
	if conanAliases.Match(code) {
		return true
	}
	for _, h := range headers {
		if regexp.MustCompile(`(?m)^[A-Za-z_][A-Za-z0-9_.]*[ \t]*=.*\b` + regexp.QuoteMeta(h.name) + `\b`).Match(code) {
			return true
		}
	}
	return false
}

// pyStatements follows the logical lines of a Python file through the code
// between its strings and comments: stmt is the code of the statement so
// far, depth how deep in brackets it is, where a line end does not end
// the statement, and n counts the statements begun.
type pyStatements struct {
	data  []byte
	at    *core.LineCursor
	stmt  []byte
	depth int
	n     int
}

// code reads code, the text between two spans, into the statement: a line
// end outside brackets and not after a backslash, or a ;, starts a new one.
func (p *pyStatements) code(code []byte) {
	for i, c := range code {
		p.depth += bracket(c, p.depth)
		if p.depth == 0 && ends(code, i) {
			p.stmt, p.n = p.stmt[:0], p.n+1
			continue
		}
		p.stmt = append(p.stmt, c)
	}
}

// bracket is what c adds to depth, the depth of brackets before it: one
// for an opening bracket, minus one for a closing one inside brackets.
func bracket(c byte, depth int) int {
	switch c {
	case '(', '[', '{':
		return 1
	case ')', ']', '}':
		if depth > 0 {
			return -1
		}
	}
	return 0
}

// ends reports whether the byte at i of code ends a statement outside
// brackets: a ;, or a line end not after a backslash.
func ends(code []byte, i int) bool {
	c := code[i]
	return c == ';' || (c == '\n' || c == '\r') && !continued(code[:i])
}

// continued reports whether code, the code of a line so far, ends in a
// backslash, which joins the next line to it.
func continued(code []byte) bool {
	return bytes.HasSuffix(bytes.TrimRight(code, "\r"), []byte(`\`))
}

// requires reports whether the statement so far names an attribute or a
// method of conanAttributes, such as requires = or self.tool_requires(.
func (p *pyStatements) requires() bool { return bytes.Contains(p.stmt, []byte("requires")) }
