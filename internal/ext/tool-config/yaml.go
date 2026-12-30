package toolconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// yamlBreaks are the characters YAML 1.1 ends a line at that errata does
// not: NEL, LS and PS. yaml.v3 counts its lines by them, so a file that
// holds one would put a value on a line errata numbers otherwise.
const yamlBreaks = "\u0085  "

// parseYAML reads a YAML file into a tree, with yaml.v3. RuboCop reads
// YAML with Ruby's Psych and golangci-lint with yaml.v3; the plugin reads
// what the two read alike and refuses the rest: a second document, a tag,
// a merge key, a key twice in one mapping, a key that is not a plain
// string, and an anchor whose aliases would build more nodes than budget
// allows. A scalar whose text either parser reads as another value, such
// as 0x10 or yes, is marked computed (plainLiteral).
func parseYAML(data []byte, budget int) (*node, error) {
	if i := bytes.IndexAny(data, yamlBreaks); i >= 0 {
		return nil, fmt.Errorf("line %d: the file holds a NEL, LS or PS, which YAML reads as a line end and errata does not", lines(lineStarts(data)).of(i))
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return newTable(1), nil
		}
		return nil, yamlError(err)
	}
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("line %d: a second document, and the tools read the first alone", max(next.Line, 1))
	}
	c := &yamlConverter{left: budget}
	if len(doc.Content) == 0 {
		return newTable(1), nil
	}
	return c.convert(doc.Content[0])
}

// yamlError is yaml.v3's error, whose message starts "yaml: line N:", as
// "line N: ...".
func yamlError(err error) error {
	return errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
}

type yamlConverter struct {
	left int // the nodes the file may still build, aliases expanded
}

var errYAMLBudget = errors.New("the file's aliases build more nodes than its max_bytes allows")

func (c *yamlConverter) convert(n *yaml.Node) (*node, error) {
	if c.left--; c.left < 0 {
		return nil, errYAMLBudget
	}
	if n.Style&yaml.TaggedStyle != 0 {
		return nil, fmt.Errorf("line %d: the tag %s, which errata does not read", n.Line, n.Tag)
	}
	switch n.Kind {
	case yaml.AliasNode:
		return c.convert(n.Alias)
	case yaml.SequenceNode:
		out := &node{shape: list, line: n.Line}
		for _, item := range n.Content {
			v, err := c.convert(item)
			if err != nil {
				return nil, err
			}
			out.items = append(out.items, v)
		}
		return out, nil
	case yaml.MappingNode:
		return c.mapping(n)
	default:
		return scalarNode(n)
	}
}

// scalarNode is yamlScalar's node for a scalar Psych reads, and refuses
// one it fails to read (psychRaises).
func scalarNode(n *yaml.Node) (*node, error) {
	if err := psychRaises(n); err != nil {
		return nil, err
	}
	return yamlScalar(n), nil
}

// psychRaises refuses a plain scalar that RuboCop fails to load, where
// yaml.v3 reads a string or a timestamp. Psych's ScalarScanner takes .e+5
// for a float with no digit: it drops the point and Ruby's Float() raises
// on e+5. It takes a scalar its date or TIME pattern matches for a Date or
// a Time, and asks for the class before it parses the text, so even
// 2024-02-30 fails: RuboCop's safe load permits Regexp and Symbol alone.
// A quoted scalar is a string to both, and so is a plain one that holds a
// line break, from a blank line inside it: ScalarScanner returns it as a
// String before it tries a pattern.
func psychRaises(n *yaml.Node) error {
	switch {
	case n.Style != 0:
		return nil
	case psychNoDigitFloat.MatchString(n.Value):
		return fmt.Errorf("line %d: %s, which Psych takes for a float and fails to read", n.Line, strconv.Quote(n.Value))
	case psychTimestamp.MatchString(n.Value) && !strings.ContainsRune(n.Value, '\n'):
		return fmt.Errorf("line %d: %s, which Psych reads as a Date or a Time, a class RuboCop does not load", n.Line, strconv.Quote(n.Value))
	}
	return nil
}

func (c *yamlConverter) mapping(n *yaml.Node) (*node, error) {
	out := newTable(n.Line)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if err := yamlKey(k); err != nil {
			return nil, err
		}
		if _, ok := out.field[k.Value]; ok {
			return nil, fmt.Errorf("line %d: the key %s twice in one mapping", k.Line, strconv.Quote(k.Value))
		}
		val, err := c.convert(v)
		if err != nil {
			return nil, err
		}
		out.set(k.Value, val)
	}
	return out, nil
}

// yamlKey refuses a key both parsers do not read as the same string: one
// that is not a scalar or has a tag, a merge key, and a plain key either
// reads as another value. A key Psych fails to read (psychRaises) fails
// the file.
func yamlKey(k *yaml.Node) error {
	if err := psychRaises(k); err != nil {
		return err
	}
	switch {
	case k.Kind != yaml.ScalarNode || k.Style&yaml.TaggedStyle != 0:
		return fmt.Errorf("line %d: a key that is not a string", k.Line)
	case k.Value == "<<" && k.Style == 0:
		return fmt.Errorf("line %d: a merge key, <<, which errata does not read", k.Line)
	case k.Style == 0 && !plainString(k.Value):
		return fmt.Errorf("line %d: the key %s, which YAML reads as another value than a string", k.Line, strconv.Quote(k.Value))
	}
	return nil
}

// yamlScalar is a scalar node: a quoted or block scalar's text, which both
// parsers read alike, or a plain scalar's, marked computed unless both read
// it as the text it writes (plainLiteral). A plain null, ~ or nothing,
// keeps its text and is computed.
func yamlScalar(n *yaml.Node) *node {
	out := &node{shape: scalar, line: n.Line, text: n.Value}
	if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0 {
		out.computed = !plainLiteral(n.Value)
		out.null = n.Value == "" || n.Value == "~" || n.Value == "null" || n.Value == "Null" || n.Value == "NULL"
	}
	return out
}

var (
	canonicalInt   = regexp.MustCompile(`^(0|-?[1-9][0-9]{0,17})$`)
	canonicalFloat = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,14})\.[0-9]{0,14}[1-9]$`)
)

var (
	// signedNumber starts a number after a sign or a point: -1, +.5, .5.
	signedNumber = regexp.MustCompile(`^[-+]?\.?[0-9]`)
	// yamlSpecial is YAML's infinity, with a sign or none, and
	// not-a-number, with none, in any case: Psych 5.2.2 read .iNf, -.iNF,
	// +.InF and .nAn as Infinity, -Infinity, Infinity and NaN, and +.NaN as
	// a string, as yaml.v3 does.
	yamlSpecial = regexp.MustCompile(`(?i)^([-+]?\.inf|\.nan)$`)
	// psychNoDigitFloat is a scalar Psych's FLOAT pattern takes that has no
	// digit before its exponent: .e+5, .E-3, -.e+1.
	psychNoDigitFloat = regexp.MustCompile(`^[-+]?\.[eE][-+][0-9]+$`)
	// psychTimestamp is a scalar ScalarScanner reads as a Date or a Time.
	psychTimestamp = regexp.MustCompile(`^(` + psychDate + `|` + psychTime + `)$`)
)

// psychDate and psychTime are ScalarScanner's date pattern and its TIME
// (psych 5.2.2), with \d written [0-9], as Ruby's \d matches ASCII digits
// alone. TIME takes a month and a day of any two digits, and a leading -.
const (
	psychDate = `[0-9]{4}-(1[012]|0[0-9]|[0-9])-([12][0-9]|3[01]|0[0-9]|[0-9])`
	psychTime = `-?[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}([Tt]|\s+)[0-9]{1,2}:[0-9][0-9]:[0-9][0-9](\.[0-9]*)?(\s*(Z|[-+][0-9]{1,2}:?([0-9][0-9])?))?`
)

// yamlWords are the plain scalars, in lower case, that YAML 1.1 or 1.2
// reads as a boolean or a null: Psych reads yes, no, on and off as
// booleans in any case, and yaml.v3 null in three cases.
var yamlWords = map[string]bool{"yes": true, "no": true, "on": true, "off": true, "true": true, "false": true, "null": true, "~": true, "": true}

// plainLiteral reports whether Psych and yaml.v3 both read a plain scalar
// as the text it writes: a decimal integer with no sign but -, no leading
// zero and no _, true or false in lower case, a decimal fraction that is
// its float's shortest decimal (literalFloat), or a string.
func plainLiteral(s string) bool {
	return canonicalInt.MatchString(s) || s == "true" || s == "false" || literalFloat(s) || plainString(s)
}

// literalFloat reports whether s is a decimal fraction both parsers read
// as the float its text writes: canonicalFloat's form, and the shortest
// decimal of the float it parses to. Psych and yaml.v3 both read
// 1000000000.00000001 as the float 1000000000, so it is not literal;
// 0.000001 is, though Ruby prints that float as 1.0e-06.
func literalFloat(s string) bool {
	if !canonicalFloat.MatchString(s) {
		return false
	}
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && strconv.FormatFloat(f, 'f', -1, 64) == s
}

// plainString reports whether a plain scalar is a string to both parsers:
// it starts with none of the characters a number, a date, a time, a
// symbol or a YAML 1.1 value starts with, and is no word yamlWords lists. A
// . or a sign starts a string unless a digit, a . or inf follows it, so
// ../base.yml and -foo are strings while .5, -1 and .inf are not. A digit
// starts a string when both parsers read it as one (digitString), as
// golangci-lint's timeout: 5m.
func plainString(s string) bool {
	if s == "" || yamlWords[strings.ToLower(s)] {
		return false
	}
	if strings.ContainsRune(".-+", rune(s[0])) {
		return len(s) > 1 && !signedNumber.MatchString(s) && !yamlSpecial.MatchString(s)
	}
	if s[0] >= '0' && s[0] <= '9' {
		return digitString(s)
	}
	return !strings.ContainsRune(":=~", rune(s[0]))
}

// digitString reports whether a plain scalar that starts with a digit is a
// string to both parsers: yaml.v3 resolves it to !!str, and none of the
// patterns of Psych's ScalarScanner (psych 5.2.2) that make a value other
// than a string takes it. Psych 5.2.2 read 5m, 1h30m, 08, 1__0, 1.2.3 and
// 8080:80 as strings, and 1:20, 1,000, 017, 1. and 2024-1-1 as numbers or a
// date; yaml.v3 reads 1e3 and 0o17 as numbers, which Psych reads as
// strings.
func digitString(s string) bool {
	return !strings.ContainsRune(s, '\n') && (&yaml.Node{Kind: yaml.ScalarNode, Value: s}).ShortTag() == "!!str" && !psychValue.MatchString(s)
}

// psychValue joins ScalarScanner's patterns for a plain scalar that starts
// with a digit: a date, TIME, a sexagesimal integer or float, FLOAT and
// INTEGER. INTEGER_LEGACY wants a digit after 0b, 0x or 0: Psych 5.2.2
// read 0b_, 0x_ and 0, as strings, and 0b_1 as 1.
var psychValue = regexp.MustCompile(`^(` + psychDate + `|` + psychTime +
	`|[0-9][0-9_]*(:[0-5]?[0-9]){1,2}(\.[0-9_]*)?` +
	`|([0-9][0-9_,]*)?\.[0-9]*([eE][-+][0-9]+)?` +
	`|0b[_,]*[0-1][0-1_,]*|0[_,]*[0-7][0-7_,]*|(0|[1-9]([0-9]|,[0-9]|_[0-9])*)|0x[_,]*[0-9a-fA-F][0-9a-fA-F_,]*` +
	`)$`)
