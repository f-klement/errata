package pythondeps

import (
	"regexp"
	"strings"
)

// cfgMaxDepth is the deepest nesting of a marker's parentheses the kind
// reads. packaging recurses for each level, and past some depth Python
// stops it with a RecursionError, which the kind does not model, so a
// marker past this bound is refused rather than judged. packaging 26.3 on
// Python 3.14 reads 400 levels, so the refusal is a safe one, which no
// marker written by hand reaches.
const cfgMaxDepth = 50

// cfgParser reads one requirement as packaging 26.3's parse_requirement
// does (packaging/_parser.py and _tokenizer.py), to tell whether
// packaging's Requirement takes it: a name, extras, a URL after an @ or a
// version specifier, and a marker after a ;, each token where the
// tokenizer's rule matches it. low is s with ASCII letters in lower case,
// which the specifier's rule is matched against, since packaging folds
// only ASCII letters there (1.0poſt1 and 1.0+K are refused).
type cfgParser struct {
	s, low string
	at     int
	// spec is the specifier's clauses and commas, without the blanks
	// between them, as the tokenizer hands them to SpecifierSet.
	spec  string
	depth int // of the marker's parentheses open at the reading point
}

// cfgParses is the name packaging's Requirement reads in text, and false
// when it refuses text.
func cfgParses(text string) (string, bool) {
	p := &cfgParser{s: text, low: asciiLower(text)}
	name, ok := p.requirement()
	return name, ok && cfgSpecifierSet(p.spec)
}

// requirement = WS? IDENTIFIER WS? extras WS? requirement_details END
func (p *cfgParser) requirement() (string, bool) {
	p.ws()
	name, ok := p.identifier()
	if !ok {
		return "", false
	}
	p.ws()
	if !p.extras() {
		return "", false
	}
	p.ws()
	return name, p.details() && p.at == len(p.s)
}

// extras = (LEFT_BRACKET WS? extras_list? WS? RIGHT_BRACKET)?, where
// extras_list = IDENTIFIER (WS? COMMA WS? IDENTIFIER)* and an identifier
// right after another is refused.
func (p *cfgParser) extras() bool {
	if !p.take("[") {
		return true
	}
	p.ws()
	if _, ok := p.identifier(); ok {
		for {
			p.ws()
			if p.peekIdentifier() {
				return false
			}
			if !p.take(",") {
				break
			}
			p.ws()
			if _, ok := p.identifier(); !ok {
				return false
			}
		}
	}
	p.ws()
	return p.take("]")
}

// details = AT WS? URL (WS requirement_marker?)? | specifier WS?
// requirement_marker?, where the URL is every byte up to a blank or a tab,
// a ; included.
func (p *cfgParser) details() bool {
	if p.take("@") {
		p.ws()
		start := p.at
		for p.at < len(p.s) && p.s[p.at] != ' ' && p.s[p.at] != '\t' {
			p.at++
		}
		if p.at == start {
			return false
		}
		// The URL ends at a blank or the end, so ws takes the WS the
		// rule asks for.
		p.ws()
		return p.at == len(p.s) || p.requirementMarker()
	}
	if !p.specifier() {
		return false
	}
	p.ws()
	return p.at == len(p.s) || p.requirementMarker()
}

// requirementMarker = SEMICOLON marker WS?
func (p *cfgParser) requirementMarker() bool {
	if !p.take(";") || !p.marker() {
		return false
	}
	p.ws()
	return true
}

// specifier = LEFT_PARENTHESIS WS? version_many WS? RIGHT_PARENTHESIS |
// WS? version_many WS?, where version_many = (SPECIFIER (WS? COMMA WS?
// SPECIFIER)*)?, which may end in a comma.
func (p *cfgParser) specifier() bool {
	paren := p.take("(")
	p.ws()
	for {
		m := cfgClauseAt.FindString(p.low[p.at:])
		if m == "" {
			break
		}
		p.spec += m
		p.at += len(m)
		p.ws()
		if !p.take(",") {
			break
		}
		p.spec += ","
		p.ws()
	}
	return !paren || p.take(")")
}

// marker = marker_atom (BOOLOP marker_atom)*
func (p *cfgParser) marker() bool {
	if !p.markerAtom() {
		return false
	}
	for p.keyword("or") || p.keyword("and") {
		if !p.markerAtom() {
			return false
		}
	}
	return true
}

// markerAtom = WS? LEFT_PARENTHESIS WS? marker WS? RIGHT_PARENTHESIS WS? |
// WS? marker_item WS?.
func (p *cfgParser) markerAtom() bool {
	p.ws()
	if p.take("(") {
		if p.depth++; p.depth > cfgMaxDepth {
			return false
		}
		p.ws()
		if !p.marker() || !p.take(")") {
			return false
		}
		p.depth--
	} else if !p.markerItem() {
		return false
	}
	p.ws()
	return true
}

// markerItem = marker_var WS? marker_op WS? marker_var
func (p *cfgParser) markerItem() bool {
	if !p.markerVar() {
		return false
	}
	p.ws()
	if !p.markerOp() {
		return false
	}
	p.ws()
	return p.markerVar()
}

// cfgVariables are the names packaging's VARIABLE rule takes.
var cfgVariables = []string{
	"python_version", "python_full_version", "os.name", "os_name", "sys.platform", "sys_platform",
	"platform_release", "platform_system", "platform.version", "platform_version", "platform.machine",
	"platform_machine", "platform.python_implementation", "platform_python_implementation",
	"python_implementation", "implementation_name", "implementation_version", "extras", "extra",
	"dependency_groups",
}

// markerVar = VARIABLE | QUOTED_STRING. A quoted string that holds a
// backslash, which Python's ast.literal_eval reads as an escape and may
// refuse, is refused.
func (p *cfgParser) markerVar() bool {
	for _, v := range cfgVariables {
		if p.keyword(v) {
			return true
		}
	}
	if p.at == len(p.s) || p.s[p.at] != '\'' && p.s[p.at] != '"' {
		return false
	}
	n := strings.IndexByte(p.s[p.at+1:], p.s[p.at])
	if n < 0 || strings.Contains(p.s[p.at+1:p.at+1+n], `\`) {
		return false
	}
	p.at += n + 2
	return true
}

// cfgOperators are packaging's OP rule, in its order.
var cfgOperators = []string{"===", "==", "~=", "!=", "<=", ">=", "<", ">"}

// markerOp = IN | NOT WS IN | OP
func (p *cfgParser) markerOp() bool {
	if p.keyword("in") {
		return true
	}
	if p.keyword("not") {
		// A word boundary ends not, so in follows only past the WS the
		// rule asks for.
		p.ws()
		return p.keyword("in")
	}
	for _, op := range cfgOperators {
		if p.take(op) {
			return true
		}
	}
	return false
}

// ws takes the blanks and tabs at the reading point, packaging's WS.
func (p *cfgParser) ws() {
	for p.at < len(p.s) && (p.s[p.at] == ' ' || p.s[p.at] == '\t') {
		p.at++
	}
}

// take takes t at the reading point, if it is there.
func (p *cfgParser) take(t string) bool {
	if !strings.HasPrefix(p.s[p.at:], t) {
		return false
	}
	p.at += len(t)
	return true
}

// keyword takes the word w at the reading point when a word boundary is
// before it, as \bw\b matches it. The \b after w never decides a
// verdict, so it is not checked: a word character after w starts no token
// of the marker grammar but a keyword, a variable or an identifier, each
// of which needs a word boundary before it, which it does not find there.
// So the or of ordering, taken, leaves dering, which nothing takes.
func (p *cfgParser) keyword(w string) bool {
	if !strings.HasPrefix(p.s[p.at:], w) || !p.boundary(p.at) {
		return false
	}
	p.at += len(w)
	return true
}

// identifier takes packaging's IDENTIFIER, \b[a-zA-Z0-9][a-zA-Z0-9._-]*\b:
// the longest run that ends at a word boundary.
func (p *cfgParser) identifier() (string, bool) {
	start := p.at
	if start == len(p.s) || !cfgAlnum(p.s[start]) || !p.boundary(start) {
		return "", false
	}
	end := start + 1
	for end < len(p.s) && (cfgAlnum(p.s[end]) || strings.IndexByte("._-", p.s[end]) >= 0) {
		end++
	}
	for !p.boundary(end) {
		end--
	}
	p.at = end
	return p.s[start:end], true
}

// peekIdentifier reports whether an identifier is at the reading point,
// leaving the point where it is.
func (p *cfgParser) peekIdentifier() bool {
	at := p.at
	_, ok := p.identifier()
	p.at = at
	return ok
}

// boundary reports a word boundary before the byte at i, as Python's \b
// finds one: a word character on one side and none on the other.
func (p *cfgParser) boundary(i int) bool {
	return p.word(i-1) != p.word(i)
}

// word reports whether the byte at i is an ASCII word character, a letter,
// a digit or _, false outside the text. Python's \b reads Unicode letters
// as word characters too, which never decides a verdict: no rule but a
// quoted string, a URL and an arbitrary version (===) takes a byte of 0x80
// or more, and none of those is matched with \b, so a token beside one is
// refused either way.
func (p *cfgParser) word(i int) bool {
	return i >= 0 && i < len(p.s) && (cfgAlnum(p.s[i]) || p.s[i] == '_')
}

func cfgAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// cfgSpecifierSet reports whether SpecifierSet takes spec, the clauses the
// tokenizer took: it splits spec at every comma and takes each part that
// is not blank as one clause. So ===a,>=1, which the tokenizer takes as one
// clause, is two, and <2, is taken.
func cfgSpecifierSet(spec string) bool {
	for _, part := range strings.Split(spec, ",") {
		if p := strings.Trim(part, " \t"); p != "" && !cfgClauseOnly.MatchString(p) {
			return false
		}
	}
	return true
}

// asciiLower is s with each ASCII letter in lower case and every other
// byte as it is, so its offsets are s's.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// pep440Version matches, in a text in lower case, a version packaging's
// VERSION_PATTERN takes, without the blanks it allows around it.
var pep440Version = regexp.MustCompile(`^` + cfgRelease + cfgSuffix + cfgLocal + `$`)
