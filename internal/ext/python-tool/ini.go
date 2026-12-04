package pythontool

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// dialect is how a tool's configparser reads an INI file: the constructor
// arguments the tool passes, which tools.go cites.
type dialect struct {
	// interpolation is configparser.ConfigParser's BasicInterpolation, which
	// reads %(name)s and %% when the tool gets a value, so a value holding
	// a % is not literal.
	interpolation bool
	// inline is inline_comment_prefixes=("#", ";"): a # or ; at the start
	// of a line or after white space starts a comment.
	inline bool
	// lenient is strict=False: a section written twice is one, and an
	// option written twice keeps its last value.
	lenient bool
	// ascii is a file the tool opens in the locale's encoding, which the
	// plugin does not see, so it takes only ASCII.
	ascii bool
}

// iniDefault is configparser's default_section, whose options every other
// section inherits.
const iniDefault = "DEFAULT"

// iniReader reads one INI file as Python 3.13's configparser.RawConfigParser
// reads it in the dialect: _read_inner, _handle_continuation_line,
// _handle_rest, _handle_header and _handle_option, with comment_prefixes
// ("#", ";"), delimiters ("=", ":"), empty_lines_in_values=True, and
// optionxform lowering each option's name. The file is a tree of sections,
// each a table of options, each option a scalar at the line of its name,
// and a section holds only its own options: DEFAULT's are found by the
// lookup, as configparser finds them on get.
type iniReader struct {
	d       dialect
	root    *node
	sect    *node    // the current section, nil before the first header
	sectAt  string   // its name
	opt     string   // the current option, "" when none
	value   []string // its lines so far
	optNode *node
	indent  int // the indent of the line that started the option, -1 for none
	seen    map[string]bool
}

// parseINI reads data as d reads it. It refuses what configparser refuses,
// a line that is neither a header, an option nor a continuation, a line
// before the first header, an option with no name, and in a strict dialect a
// section or option written twice; and what the plugin cannot read as
// Python does (checkPythonText).
func parseINI(data []byte, d dialect) (*node, error) {
	if err := checkPythonText(data, d.ascii); err != nil {
		return nil, err
	}
	r := &iniReader{d: d, root: newTable(1), indent: -1, seen: map[string]bool{}}
	starts := lineend.Starts(data)
	for i, start := range starts {
		end := len(data)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if err := r.line(strings.TrimRight(string(data[start:end]), "\r\n"), i+1); err != nil {
			return nil, err
		}
	}
	r.endOption()
	return r.root, nil
}

// line reads one line, at number n.
func (r *iniReader) line(raw string, n int) error {
	clean := r.clean(raw)
	if clean == "" {
		if strings.Trim(raw, " \t") == "" {
			r.blank()
		}
		return nil
	}
	indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
	if r.sect != nil && r.opt != "" && indent > r.indent {
		r.value = append(r.value, clean)
		return nil
	}
	r.endOption()
	r.indent = indent
	if name, ok := sectionName(clean); ok {
		return r.header(name, n)
	}
	if r.sect == nil {
		return fmt.Errorf("line %d: no section header comes before it", n)
	}
	return r.option(clean, n)
}

// blank adds an empty line to the value being read, as configparser does
// for a line that is blank and holds no comment; a trailing one is cut when
// the value ends.
func (r *iniReader) blank() {
	if r.sect != nil && r.opt != "" {
		r.value = append(r.value, "")
	}
}

// clean is a line without its comment and the blanks at both ends: "" for
// a line whose first character past its blanks is # or ;, and in a dialect
// with inline comments, the line up to the first # or ; at its start or
// after a blank.
func (r *iniReader) clean(raw string) string {
	s := strings.Trim(raw, " \t")
	if strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
		return ""
	}
	if r.d.inline {
		if m := inlineComment.FindStringIndex(s); m != nil {
			s = strings.Trim(s[:m[0]], " \t")
		}
	}
	return s
}

// inlineComment is configparser's _strip_inline pattern for the prefixes
// # and ;.
var inlineComment = regexp.MustCompile(`(^|[ \t])[#;]`)

// sectionName is the header a clean line names, as SECTCRE matches it:
// [, then at least one character, then the last ] of the line, with any
// text after it passed over.
func sectionName(clean string) (string, bool) {
	end := strings.LastIndexByte(clean, ']')
	if !strings.HasPrefix(clean, "[") || end < 2 {
		return "", false
	}
	return clean[1:end], true
}

// header opens the section name at line n.
func (r *iniReader) header(name string, n int) error {
	r.opt = ""
	if sect := r.root.field[name]; sect != nil {
		if !r.d.lenient && name != iniDefault {
			return fmt.Errorf("line %d: the section %s is written twice, which configparser refuses", n, strconv.Quote(name))
		}
		r.sect, r.sectAt = sect, name
		return nil
	}
	r.sect, r.sectAt = newTable(n), name
	r.root.set(name, r.sect)
	return nil
}

// option starts the option clean sets at line n: its name up to the first
// = or :, lowered, and its value after it.
func (r *iniReader) option(clean string, n int) error {
	at := strings.IndexAny(clean, "=:")
	if at < 0 {
		return fmt.Errorf("line %d: %s is neither a section header nor an option, which needs an = or a colon", n, strconv.Quote(clean))
	}
	name := strings.TrimRight(clean[:at], " \t")
	if name == "" {
		return fmt.Errorf("line %d: an option with no name before its %c", n, clean[at])
	}
	if !isASCII(name) {
		return fmt.Errorf("line %d: the option name %s is not ASCII, which the plugin does not lower as Python does", n, strconv.Quote(name))
	}
	name = strings.ToLower(name)
	if r.seen[r.sectAt+"\x00"+name] && !r.d.lenient {
		return fmt.Errorf("line %d: the option %s is written twice in [%s], which configparser refuses", n, name, r.sectAt)
	}
	r.seen[r.sectAt+"\x00"+name] = true
	r.opt, r.value = name, []string{strings.Trim(clean[at+1:], " \t")}
	r.optNode = &node{shape: scalar, line: n}
	r.sect.set(name, r.optNode)
	return nil
}

// endOption joins the lines of the option being read, and cuts the blanks
// and blank lines at its end, as _join_multiline_values does.
func (r *iniReader) endOption() {
	if r.optNode != nil {
		r.optNode.text = strings.TrimRight(strings.Join(r.value, "\n"), " \t\n")
		r.optNode, r.value = nil, nil
	}
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// pythonSpaces are the characters other than a space, a tab and a line end
// that Python's str.strip, str.isspace and re's \s take for white space, or
// str.splitlines for a line end, and Go's strings.Trim of " \t" does not: a
// file that holds one is refused rather than read another way.
var pythonSpaces = []rune{'\v', '\f', 0x1c, 0x1d, 0x1e, 0x1f, 0x85, 0xa0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200a, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000}

// checkPythonText refuses a file Python would not read as the plugin does:
// one that is not UTF-8, which the tools read it as, one that is not ASCII
// when ascii, one with a byte order mark, which configparser keeps in the
// first line and iniconfig drops, and one that holds a character of
// pythonSpaces.
func checkPythonText(data []byte, ascii bool) error {
	switch {
	case !utf8.Valid(data):
		return errors.New("the file is not UTF-8, which the tool reads it as")
	case ascii && !isASCII(string(data)):
		return errors.New("the file is not ASCII, and the tool reads it in the encoding of the machine's locale, which the plugin does not see")
	case bytes.HasPrefix(data, []byte("\xef\xbb\xbf")):
		return errors.New("the file starts with a byte order mark; save it without one")
	}
	if i := bytes.IndexFunc(data, func(r rune) bool { return containsRune(pythonSpaces, r) }); i >= 0 {
		return fmt.Errorf("line %d: the character %s is white space or a line end to Python and not to the plugin; write a space or a line end instead", lineend.Line(data, i), strconv.QuoteRune([]rune(string(data[i:]))[0]))
	}
	return nil
}

func containsRune(rs []rune, r rune) bool {
	for _, x := range rs {
		if x == r {
			return true
		}
	}
	return false
}
