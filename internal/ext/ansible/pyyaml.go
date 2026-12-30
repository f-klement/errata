package ansible

import (
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// Ansible loads YAML with PyYAML's resolver, which types a plain scalar by
// its text as YAML 1.1 does: yes and On are booleans, 010 the octal 8,
// 1_000 and 1:20 integers, 2001-12-14 a date, and 1e3 a string, since its
// exponent has no sign. errata's yaml reader keeps the text the file
// wrote, so a plain scalar is literal only when Ansible's value is that
// text: a string, true or false, null, a decimal integer, or a decimal
// fraction Python writes back as the file does.

// pyType is a type PyYAML's resolver gives a plain scalar.
type pyType int

const (
	pyStr pyType = iota
	pyBool
	pyInt
	pyFloat
	pyNull
	pyTime
)

// The implicit resolvers of PyYAML 6's resolver.py, each anchored at both
// ends. PyYAML tries them in this order (bool, float, int, null,
// timestamp), the first that matches typing the scalar.
var (
	pyBoolPattern  = regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF)$`)
	pyFloatPattern = regexp.MustCompile(`^(?:[-+]?(?:[0-9][0-9_]*)\.[0-9_]*(?:[eE][-+][0-9]+)?|\.[0-9_]+(?:[eE][-+][0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
	pyIntPattern   = regexp.MustCompile(`^(?:[-+]?0b[0-1_]+|[-+]?0[0-7_]+|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x[0-9a-fA-F_]+|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+)$`)
	pyNullPattern  = regexp.MustCompile(`^(?:~|null|Null|NULL|)$`)
	pyTimePattern  = regexp.MustCompile(`^(?:[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]|[0-9][0-9][0-9][0-9]-[0-9][0-9]?-[0-9][0-9]?(?:[Tt]|[ \t]+)[0-9][0-9]?:[0-9][0-9]:[0-9][0-9](?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9][0-9]?(?::[0-9][0-9])?))?)$`)
)

// decimal is an integer Python writes back as the file does, which -0,
// the int 0, is not; shortFloat a
// decimal fraction whose repr is its text: no exponent, a digit after the
// point, no trailing zero but in x.0, and at most 15 significant digits
// below 10^16, where repr still writes no exponent.
var (
	decimal    = regexp.MustCompile(`^(?:0|-?[1-9][0-9]*)$`)
	shortFloat = regexp.MustCompile(`^-?(?:0|[1-9][0-9]{0,14})\.(?:0|[0-9]*[1-9])$`)
)

// typeOf is the type PyYAML gives a plain scalar of text.
func typeOf(text string) pyType {
	for _, r := range []struct {
		re *regexp.Regexp
		t  pyType
	}{{pyBoolPattern, pyBool}, {pyFloatPattern, pyFloat}, {pyIntPattern, pyInt}, {pyNullPattern, pyNull}, {pyTimePattern, pyTime}} {
		if r.re.MatchString(text) {
			return r.t
		}
	}
	return pyStr
}

// plainLiteral reports whether Ansible's value of a plain scalar of text
// is that text, as errata writes a value of its type.
func plainLiteral(text string) bool {
	switch typeOf(text) {
	case pyStr:
		return !core.HasJinja([]byte(text))
	case pyBool:
		return text == "true" || text == "false"
	case pyInt:
		return decimal.MatchString(text)
	case pyFloat:
		return floatLiteral(text)
	case pyNull:
		return text == "null"
	case pyTime:
	}
	return false
}

// floatLiteral reports whether Python writes the float of text back as
// text: a short decimal fraction of at most 15 significant digits, not so
// small that Python writes it with an exponent.
func floatLiteral(text string) bool {
	return shortFloat.MatchString(text) && significant(text) <= 15 && !tiny(text)
}

// significant is how many significant digits the decimal fraction text
// holds.
func significant(text string) int {
	n, started := 0, false
	for i := range len(text) {
		c := text[i]
		switch {
		case c < '0' || c > '9':
		case c != '0' || started:
			started = true
			n++
		}
	}
	return n
}

// tiny reports whether text, a decimal fraction, lies below 0.0001 and
// above 0, which Python's repr writes with an exponent: four zeros or more
// after "0." and a digit after them.
func tiny(text string) bool {
	frac, ok := strings.CutPrefix(strings.TrimPrefix(text, "-"), "0.")
	return ok && strings.HasPrefix(frac, "0000") && strings.Trim(frac, "0") != ""
}

// note is what ParseNoted says of a node: the tag the file wrote on it,
// and whether it is a plain scalar; and whether its file is JSON, which
// Ansible reads with Python's json module.
type note struct {
	tag   string
	plain bool
	json  bool
}

// stringTags are the tags under which a scalar is a string: none, YAML's
// own !!str, and the non-specific !.
var stringTags = map[string]bool{"": true, "!!str": true, "!": true}

// scalarLiteral reports whether Ansible's value of the scalar n, noted as
// nt, is the text errata reads: not under a tag errata does not know, such
// as !vault or !unsafe, not a Jinja2 template, and not a plain scalar YAML
// 1.1 types otherwise than as its text.
func scalarLiteral(n *core.Node, nt note) bool {
	switch {
	case n.NotLiteral || !stringTags[nt.tag]:
		return false
	case nt.plain && nt.tag == "" && nt.json:
		return jsonLiteral(n.Text)
	case nt.plain && nt.tag == "":
		return plainLiteral(n.Text)
	}
	return !core.HasJinja([]byte(n.Text))
}

// jsonLiteral reports whether Python's json module reads text, a bare
// JSON value, as a value errata writes as that text: true, false, null,
// an int but -0, and a float whose repr is its text, which one with an
// exponent never is.
func jsonLiteral(text string) bool {
	switch text {
	case "true", "false", "null":
		return true
	}
	return decimal.MatchString(text) || !strings.ContainsAny(text, "eE") && floatLiteral(text)
}

// isString reports whether Ansible reads the scalar n, noted as nt, as a
// string.
func isString(n *core.Node, nt note) bool {
	if !stringTags[nt.tag] || n.NotLiteral {
		return false
	}
	return !nt.plain || nt.tag != "" || !nt.json && typeOf(n.Text) == pyStr
}
