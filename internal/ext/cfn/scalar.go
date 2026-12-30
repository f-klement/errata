package cfn

import (
	"regexp"
	"strings"
	"time"
)

// CloudFormation reads YAML 1.1, which types a plain scalar by its text,
// and hands a resource the value it typed, written out its own way: 3.10
// is the float 3.1, 010 the octal 8, 1_000 the integer 1000, yes and On
// the boolean true, and ~ a null. Which loader writes it out, and how, is
// AWS's to change, so a plain scalar is literal only when every loader
// writes it as the file does: a string YAML 1.1 types as none of these, a
// decimal integer of at most 15 digits, which a double holds exactly, true
// and false, and a decimal fraction that a shortest round trip writes back
// the same (no trailing zero, no exponent, at most 15 significant digits,
// from 0.001 to below 10^7, where Java and JavaScript still write it
// without one). Every other plain scalar is not literal. A JSON number,
// true, false and null are plain the same way.

// decimalInt is a decimal integer that every loader writes back as the
// file does.
var decimalInt = regexp.MustCompile(`^(0|-?[1-9][0-9]{0,14})$`)

// shortFloat is a decimal fraction that a shortest round trip writes back
// as the file does, ending in a digit other than 0; significant holds it
// to 15 digits.
var shortFloat = regexp.MustCompile(`^-?(0\.(00?)?[1-9]([0-9]*[1-9])?|[1-9][0-9]{0,6}\.[0-9]*[1-9])$`)

// yaml11Words are the plain scalars YAML 1.1 reads as a boolean or a null,
// besides true and false, and the = of its value key.
var yaml11Words = map[string]bool{
	"": true, "~": true, "null": true, "Null": true, "NULL": true, "=": true,
	"y": true, "Y": true, "yes": true, "Yes": true, "YES": true, "n": true, "N": true, "no": true, "No": true, "NO": true,
	"True": true, "TRUE": true, "False": true, "FALSE": true,
	"on": true, "On": true, "ON": true, "off": true, "Off": true, "OFF": true,
}

// plainLiteral reports whether a plain scalar of text is literal: whether
// the value CloudFormation reads from it writes as text.
func plainLiteral(text string) bool {
	switch {
	case text == "true" || text == "false" || decimalInt.MatchString(text):
		return true
	case shortFloat.MatchString(text):
		return significant(text) <= 15
	case yaml11Words[text]:
		return false
	}
	return !numberish(text)
}

// typedKey reports whether YAML 1.1 may type the plain key text as no
// string: a word yaml11Words holds, true or false, or a text numberish
// takes. The loaders keep such a key typed, so cfn-lint and PyYAML read
// True: as the key True, a bool, 010: as the int 8 and 1.10: as the float
// 1.1, SnakeYAML 1e3: as the double 1000.0, and cfn-lint refuses ~: as a
// null key (internal/extract/yaml/testdata/keys). A value's rule cannot
// serve, since a key the loader types is no string even where its value
// writes back as the text, as true and 10 do. A word stringKeys holds is
// read as its text.
func typedKey(text string) bool {
	return !stringKeys[text] && (text == "true" || text == "false" || yaml11Words[text] || numberish(text))
}

// stringKeys are the words of yaml11Words that PyYAML, ruamel.yaml (safe
// and round trip), SnakeYAML and cfn-lint each read as a string key of the
// text as written: none of them types y, n or = (the key corpus). As a
// value each stays not literal, on the safe side; keyLiteral reads the key.
var stringKeys = map[string]bool{"y": true, "Y": true, "n": true, "N": true, "=": true}

// significant is how many significant digits the decimal fraction text
// holds.
func significant(text string) int {
	digits := strings.TrimLeft(strings.NewReplacer("-", "", ".", "").Replace(text), "0")
	return len(digits)
}

// numberChars are the bytes a number or a time YAML 1.1 types may be
// written with, in any of its loaders, past the prefix of a base: digits,
// hexadecimal digits (the b of 0b is one already), _, the dot, the colon
// of a base 60 number, signs, exponents and the T, Z, space and tab of a
// timestamp: cfn-lint 1.64.0 reads 2001-12-14<tab>21:59:43 as a datetime.
const numberChars = "0123456789abcdefABCDEF_.:+-tTzZ \t"

// numberish reports whether YAML 1.1, or a loader that reads it, may type
// text as a number or a time: after a sign, a digit or a dot before a
// digit, then only bytes a number or a time is written with; or .inf or
// .nan after a sign. The x of 0x and the o of 0o count only right after
// the leading 0, so CodeBuild's 18.x is a string, as every loader reads
// it. 10.0.0.0/16 and 1h are strings to every loader, and 1.2.3 is a float
// to some.
func numberish(text string) bool {
	rest := text
	if rest != "" && (rest[0] == '+' || rest[0] == '-') {
		rest = rest[1:]
	}
	if strings.EqualFold(rest, ".inf") || strings.EqualFold(rest, ".nan") {
		return true
	}
	return startsNumber(rest) && strings.Trim(afterBase(rest), numberChars) == ""
}

// afterBase is text past the prefix 0x or 0o of a base, either case, or
// text when it has none.
func afterBase(text string) string {
	if len(text) > 1 && text[0] == '0' && strings.IndexByte("xXoO", text[1]) >= 0 {
		return text[2:]
	}
	return text
}

// startsNumber reports whether text starts as a number does: with a
// digit, or a dot before a digit.
func startsNumber(text string) bool {
	return text != "" && (isDigit(text[0]) || text[0] == '.' && len(text) > 1 && isDigit(text[1]))
}

// isDigit reports whether b is a decimal digit.
func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// standardTags are the tags of YAML's own types a scalar may carry that
// errata reads: !!str makes it a string, and the others type it, which
// typedLiteral judges. Any other tag is one errata does not know (owner,
// 2026-11-28), and makes the value not literal.
var standardTags = map[string]bool{"!!str": true, "!!int": true, "!!float": true, "!!bool": true, "!!null": true}

// scalarLiteral reports whether CloudFormation reads the scalar n as its
// text: a quoted or block scalar, one tagged !!str, a plain one
// plainLiteral takes and a typed one typedLiteral takes. A JSON string
// encoding/json read with a replacement character is not, nor a scalar
// under any other tag.
func scalarLiteral(n *node) bool {
	switch {
	case n.lossy:
		return false
	case n.tag == "!!str" || n.tag == "" && !n.plain:
		return true
	case n.tag == "":
		return plainLiteral(n.text)
	}
	return typedLiteral(n.tag, n.text)
}

// keyLiteral reports whether CloudFormation names a member by the text of
// its key n: a plain key, since checkKey refused each plain key typedKey
// takes, or a key scalarLiteral takes. A plain y is read as the key y,
// though as a value it is not literal.
func keyLiteral(n *node) bool { return n.plain || scalarLiteral(n) }

// typedLiteral reports whether a scalar of text under the tag tag is
// literal: whether the value of the tag's type that PyYAML and SnakeYAML
// read from it writes back as text. !!int 10, !!float 1.5 and !!bool true
// do; !!float 10 is 10.0 and !!bool on is true. A null writes as no text,
// so !!null is never literal, whatever it tags, and nor is a tag errata
// does not know.
func typedLiteral(tag, text string) bool {
	switch tag {
	case "!!int":
		return decimalInt.MatchString(text)
	case "!!float":
		return shortFloat.MatchString(text) && significant(text) <= 15
	case "!!bool":
		return text == "true" || text == "false"
	}
	return false
}

// coreTypes are the tags of YAML 1.1's scalar types, each with the texts
// errata reads under it, and refuses a file for any other, as the loaders
// refuse !!int 1.5 and !!bool 1. Each set is one that PyYAML (SAM and
// cfn-lint), ruamel.yaml (the AWS CLI v2) and SnakeYAML all read; errata refuses
// with them the rarer forms they read, such as !!int 1:30 or !!float
// 0x1p3, rather than vouch for how each reads those.
var coreTypes = map[string]func(string) bool{
	"!!str":       anyText,
	"!!null":      anyText,
	"!!int":       isInt,
	"!!float":     typedFloat.MatchString,
	"!!bool":      func(text string) bool { return yamlBools[strings.ToLower(text)] },
	"!!timestamp": isDate,
}

// anyText reports that a type reads every text: a string, or a null, which
// both loaders make of any text.
func anyText(string) bool { return true }

// isInt reports whether text is an integer both loaders read under !!int,
// at most 4300 bytes long: Python since 3.11 refuses a decimal integer of
// more digits.
func isInt(text string) bool { return len(text) <= 4300 && typedInt.MatchString(text) }

// typedInt is an integer both loaders read under !!int: a decimal one,
// whose _ they drop, or one in base 2, 16 or 8.
var typedInt = regexp.MustCompile(`^[-+]?(0|[1-9][0-9_]*|0b[01]+|0x[0-9a-fA-F]+|0[0-7]+)$`)

// typedFloat is a number both loaders read under !!float, Python's float
// and Java's Double.valueOf once each drops the _ and the sign: digits with
// a dot and an exponent or without, or .inf or .nan.
var typedFloat = regexp.MustCompile(`^[-+]?([0-9][0-9_]*(\.[0-9_]*)?|\.[0-9][0-9_]*)([eE][-+]?[0-9]+)?$|^[-+]?\.(?i:inf|nan)$`)

// yamlBools are the texts YAML 1.1's loaders read under !!bool, in any case.
var yamlBools = map[string]bool{"yes": true, "no": true, "true": true, "false": true, "on": true, "off": true}

// isDate reports whether text is a date both loaders read under
// !!timestamp: a day of a year from 1, written YYYY-MM-DD. Python's date
// refuses a month or a day out of range and the year 0, and errata refuses
// a time of day with it. It parses in UTC, as every date read of a plugin
// does, so no layout can reach the machine's zone (.golangci.yml).
func isDate(text string) bool {
	t, err := time.ParseInLocation("2006-01-02", text, time.UTC)
	return err == nil && t.Year() >= 1
}
