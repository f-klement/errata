package pyframework

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// python is the lexer table's row errata reads Python with.
var python = func() core.Language {
	l, ok := core.LanguageNamed("python")
	if !ok {
		panic("the lexer table has no python row")
	}
	return l
}()

// module is one Python file a request sends, with what the reader finds
// in its code: its text with each line end a LF, that text with every
// comment and string blanked, the star imports it resolves, the classes at
// its top, and what may set a name the reader does not see.
type module struct {
	path string
	data string // the file, each line end a LF, as errata numbers its lines
	code string // data with each comment and string a run of blanks
	// stars are the statements at the top that import every name of a
	// module, each alone on its line; loose is whether the file imports
	// every name of a module anywhere else, as inside a try, which may run
	// or not.
	stars []star
	loose bool
	// dynamic names what in the file may set any name, as globals() or
	// exec, "" for nothing.
	dynamic string
	// globals are the names a global statement in a function names, which
	// a call of the function may set at any time.
	globals map[string]bool
	classes map[string]class
	// environs are the names the top of the file binds to a django-environ
	// Env. A default its scheme gives a read without one is not read: such a
	// read is not literal.
	environs map[string]bool
	// fromOS are the names the file imports from os, such as environ or
	// getenv, which it may then call without os.
	fromOS map[string]bool
	// cont is, for each line of code from 0, whether it goes on a
	// statement a line before it started.
	cont []bool
}

// star is a statement from m import * at the top of a file, alone on its
// line: the line, the dots before the module's name, which make it
// relative, and the name.
type star struct {
	line  int
	level int
	name  string
}

// class is a class statement at the top of a file: its line and the names
// of its bases as the file writes them, each a dotted name or, for one the
// reader cannot read, "".
type class struct {
	line  int
	bases []string
}

var (
	// starLine is a line that imports every name of a module and does
	// nothing else, once comments and strings are blank.
	starLine = regexp.MustCompile(`^from[ \t]+(\.*)[ \t]*([A-Za-z_][A-Za-z0-9_]*(?:[ \t]*\.[ \t]*[A-Za-z_][A-Za-z0-9_]*)*)?[ \t]+import[ \t]+\*[ \t]*$`)
	// anyStar is an import of every name anywhere.
	anyStar = regexp.MustCompile(`\bimport[ \t]+\*`)
	// classHead is a class statement at the top of a file, up to its name.
	classHead = regexp.MustCompile(`(?m)^class[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*`)
	// dynamicCode is code that may set any name of a module: globals(),
	// vars() or locals() changed, exec or execfile, setattr on the module,
	// or a loader of another file's names.
	// globalLine is a global statement and the names it lists.
	globalLine  = regexp.MustCompile(`(?m)^[ \t]+global[ \t]+([A-Za-z_][A-Za-z0-9_ \t,]*)`)
	dynamicCode = regexp.MustCompile(`\b(globals|vars|locals|exec|execfile|setattr|__import__|import_module|runpy|include|load_source|exec_module|split_settings)\b`)
	// fromOS is an import of names from os.
	fromOSLine = regexp.MustCompile(`(?m)^from[ \t]+os[ \t]+import[ \t]+([^\n]*)$`)
	// environBind is a name the top of a file binds to a django-environ
	// Env, and what follows its (.
	environBind = regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*(?:environ[ \t]*\.[ \t]*)?Env[ \t]*\(([^)]*)\)`)
	dotted      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	blanks      = strings.NewReplacer(" ", "", "\t", "")
)

// scan reads f, a Python file's bytes under path, into its module: it
// refuses a file the lexer loses its place in, as the literal reader does.
func scan(path string, f []byte) (*module, error) {
	data := core.LineFeeds(f)
	code, err := blankCode(path, data)
	if err != nil {
		return nil, err
	}
	m := &module{path: path, data: string(data), code: code, classes: map[string]class{}, environs: map[string]bool{}, fromOS: map[string]bool{},
		cont: continuations(code)}
	m.findStars()
	m.findClasses()
	m.findImports()
	m.globals = map[string]bool{}
	for _, g := range globalLine.FindAllStringSubmatch(code, -1) {
		for _, n := range strings.Split(g[1], ",") {
			m.globals[strings.TrimSpace(n)] = true
		}
	}
	if w := dynamicCode.FindString(code); w != "" {
		m.dynamic = w
	}
	return m, nil
}

// blankCode is data with each comment and string the lexer finds a run of
// blanks, each line feed kept, so what is left is code on its own lines.
func blankCode(path string, data []byte) (string, error) {
	out := []byte(string(data))
	for s := range python.Spans(data) {
		if err := core.CheckSpan(path, data, s); err != nil {
			return "", err
		}
		if s.Kind != core.SpanComment && s.Kind != core.SpanString {
			continue
		}
		for i := s.Start; i < s.End; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return string(out), nil
}

// lines are the lines of text, without their line feeds.
func lines(text string) []string { return strings.Split(text, "\n") }

// findStars notes each star import of the file: one alone on its line at
// the top is one the reader resolves, and any other makes the file loose.
func (m *module) findStars() {
	for i, l := range lines(m.code) {
		if g := starLine.FindStringSubmatch(strings.TrimRight(l, " \t")); g != nil && !m.cont[i] {
			m.stars = append(m.stars, star{line: i + 1, level: len(g[1]), name: blanks.Replace(g[2])})
			continue
		}
		if anyStar.MatchString(l) {
			m.loose = true
		}
	}
}

// continuations is, for each line of code from 0, whether it goes on a
// statement a line before it started: inside a bracket, or after a
// backslash that ends the line before.
func continuations(code string) []bool {
	ls := lines(code)
	out := make([]bool, len(ls))
	depth := 0
	for i, l := range ls {
		out[i] = depth > 0 || i > 0 && strings.HasSuffix(strings.TrimRight(ls[i-1], " \t"), `\`)
		depth += strings.Count(l, "(") + strings.Count(l, "[") + strings.Count(l, "{") -
			strings.Count(l, ")") - strings.Count(l, "]") - strings.Count(l, "}")
		depth = max(depth, 0)
	}
	return out
}

// findClasses reads each class statement at the top of the file: its name
// and the bases in its brackets.
func (m *module) findClasses() {
	for _, at := range classHead.FindAllStringSubmatchIndex(m.code, -1) {
		name := m.code[at[2]:at[3]]
		c := class{line: core.LineOf([]byte(m.code), at[0])}
		if rest := m.code[at[1]:]; strings.HasPrefix(rest, "(") {
			c.bases = basesOf(rest)
		}
		m.classes[name] = c
	}
}

// basesOf reads the bases in the brackets rest starts with: each a dotted
// name, or "" for anything else, as a keyword such as metaclass=M or a
// call.
func basesOf(rest string) []string {
	end, ok := closing(rest, 0)
	if !ok {
		return []string{""}
	}
	var out []string
	for _, b := range splitTop(rest[1:end]) {
		if b = strings.Join(strings.Fields(b), ""); b != "" {
			out = append(out, baseName(b))
		}
	}
	return out
}

// baseName is the base b names, "" for one that is no dotted name.
func baseName(b string) string {
	if dotted.MatchString(b) {
		return b
	}
	return ""
}

// splitTop splits s at each comma outside a bracket.
func splitTop(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := range len(s) {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[from:i])
				from = i + 1
			}
		}
	}
	return append(out, s[from:])
}

// findImports notes the names the file imports from os and the names its
// top binds to a django-environ Env.
func (m *module) findImports() {
	for _, g := range fromOSLine.FindAllStringSubmatch(m.code, -1) {
		for _, n := range strings.Split(strings.Trim(g[1], " \t()"), ",") {
			f := strings.Fields(n)
			switch {
			case len(f) == 1:
				m.fromOS[f[0]] = true
			case len(f) == 3 && f[1] == "as" && (f[0] == "environ" || f[0] == "getenv"):
				// an alias the reader does not follow: the name stays unknown
			}
		}
	}
	for _, g := range environBind.FindAllStringSubmatch(m.code, -1) {
		m.environs[g[1]] = true
	}
}

// word reports whether name stands as a name anywhere in the file's code.
func (m *module) word(name string) bool {
	for i := 0; ; {
		j := strings.Index(m.code[i:], name)
		if j < 0 {
			return false
		}
		at, end := i+j, i+j+len(name)
		if (at == 0 || !nameByte(m.code[at-1]) && m.code[at-1] != '.') && (end == len(m.code) || !nameByte(m.code[end])) {
			return true
		}
		i = at + 1
	}
}

// nameByte reports whether c may stand in a name.
func nameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// lineError is an error at a line of the module's file.
func (m *module) lineError(line int, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", m.path, line, fmt.Sprintf(format, args...))
}
