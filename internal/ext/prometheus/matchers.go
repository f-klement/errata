package prometheus

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// matcher is one of a route's conditions on a label: its name, its
// operator, =, !=, =~ or !~, and its value, compiled for a regular
// expression.
type matcher struct {
	name  string
	op    string
	value string
	re    *regexp.Regexp
}

// newMatcher is the matcher of name, op and value, compiling the value of
// a regular expression anchored at both ends, as Alertmanager compiles it.
func newMatcher(name, op, value string) (matcher, error) {
	m := matcher{name: name, op: op, value: value}
	if op == "=~" || op == "!~" {
		re, err := regexp.Compile("^(?:" + value + ")$")
		if err != nil {
			return matcher{}, err
		}
		m.re = re
	}
	return m, nil
}

// matches reports whether labels meet m. A label the set lacks has the
// empty value, so a=~".*" and b!="x" both hold of a set without it.
func (m matcher) matches(labels map[string]string) bool {
	v := labels[m.name]
	switch m.op {
	case "=":
		return v == m.value
	case "!=":
		return v != m.value
	case "=~":
		return m.re.MatchString(v)
	}
	return !m.re.MatchString(v)
}

// operators are a matcher's operators, the two that a longer one starts
// with after it.
var operators = []string{"=~", "!~", "!=", "="}

// parseMatchers reads one item of a route's matchers: matchers separated
// by commas, in braces or not, each a label name, an operator and a value
// in double quotes or written plain. It reads only what Alertmanager's two
// parsers, the classic one and the UTF-8 one of 0.27, read alike, and
// refuses the rest, such as a quoted name, a plain value with white space,
// a quote or a brace, or an escape other than \\, \" and \n.
func parseMatchers(text string) ([]matcher, error) {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "{") {
		if !strings.HasSuffix(s, "}") {
			return nil, errors.New("the { is not closed")
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	var out []matcher
	for s != "" {
		m, rest, err := oneMatcher(s)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
		if s = strings.TrimSpace(rest); s != "" {
			if s[0] != ',' {
				return nil, errors.New("matchers are separated by commas")
			}
			if s = strings.TrimSpace(s[1:]); s == "" {
				return nil, errors.New("a comma ends the matchers, which the parsers read apart")
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("it holds no matcher")
	}
	return out, nil
}

// oneMatcher reads the matcher at the start of s, and returns it with what
// follows it.
func oneMatcher(s string) (matcher, string, error) {
	n := strings.IndexFunc(s, func(r rune) bool { return !labelRune(r) })
	if n == -1 {
		n = len(s)
	}
	if n == 0 || unicode.IsDigit(rune(s[0])) {
		return matcher{}, "", errors.New("a matcher starts with a label name of letters, digits and _, not starting with a digit")
	}
	name, rest := s[:n], strings.TrimLeft(s[n:], " ")
	for _, op := range operators {
		if strings.HasPrefix(rest, op) {
			value, after, err := matcherValue(strings.TrimLeft(rest[len(op):], " "))
			if err != nil {
				return matcher{}, "", err
			}
			m, err := newMatcher(name, op, value)
			return m, after, err
		}
	}
	return matcher{}, "", errors.New("the label name " + q(name) + " is followed by none of =, !=, =~ and !~")
}

// labelRune reports whether r may stand in a label name written plain.
func labelRune(r rune) bool {
	return r < utf8.RuneSelf && (r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r))
}

// matcherValue reads the value at the start of s, quoted or plain, and
// returns it with what follows it.
func matcherValue(s string) (string, string, error) {
	if strings.HasPrefix(s, `"`) {
		return quotedValue(s)
	}
	n := strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("{},=!~\"'`\\", r) })
	if n == -1 {
		n = len(s)
	}
	if n == 0 {
		return "", "", errors.New("a value written plain is empty or starts with a character the parsers read apart; quote it")
	}
	return s[:n], s[n:], nil
}

// quotedValue reads the value in double quotes at the start of s.
func quotedValue(s string) (string, string, error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return b.String(), s[i+1:], nil
		case c != '\\':
			b.WriteByte(c)
		case i+1 < len(s) && strings.IndexByte(`\"n`, s[i+1]) >= 0:
			i++
			b.WriteByte(map[byte]byte{'\\': '\\', '"': '"', 'n': '\n'}[s[i]])
		default:
			return "", "", errors.New(`in a quoted value a backslash is written \\, a quote \" and a newline \n`)
		}
	}
	return "", "", errors.New("the quoted value is not closed")
}
