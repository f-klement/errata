package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// value is the one value of the property P of the resource R in a
// template that writes yaml as P's value.
func value(t *testing.T, yaml string) string {
	t.Helper()
	data := "Resources:\n  R:\n    Type: AWS::S3::Bucket\n    Properties:\n      P: " + yaml + "\n"
	return strings.Join(shown(ext.Extract(t, `{"resource": "R", "key": "Properties.P"}`, accepttest.File("t.yaml", data))), "\n")
}

// A plain scalar is literal only when every loader of YAML 1.1 writes the
// value it reads as the file does: a string it types as no number, time,
// boolean or null, a decimal integer of at most 15 digits, true and false,
// and a short decimal fraction. A quoted or block scalar, and one tagged
// !!str, is its text. Planted breaks, each its row's: plainLiteral taking
// every decimal; yaml11Words missing yes; numberish missing a leading
// dot; numberChars taking /; significant counting no digit; scalarLiteral
// reading !!int as a string; scalarLiteral reading a typed scalar as a
// plain one, which wrote !!float 10 and !!null foo as literal;
// typedLiteral taking a !!float of no dot, or any boolean; numberChars
// taking x and o anywhere, which made 18.x not literal; numberish reading
// no base, or one after any digit; yamlBools read in one case; numberChars
// without the tab a timestamp may separate its date and time with.
func TestAPlainScalarIsLiteralOnlyAsEveryLoaderWritesIt(t *testing.T) {
	for yaml, literal := range map[string]bool{
		"abc": true, "t3.small": true, "10.0.0.0/16": true, "1h": true, "ami-1234": true, "x86_64": true,
		"22": true, "0": true, "-7": true, "123456789012345": true, "1234567890123456": false,
		"true": true, "false": true, "True": false, "yes": false, "No": false, "on": false, "OFF": false, "y": false, "~": false, "null": false, "=": false,
		"1.5": true, "0.25": true, "0.001": true, "0.0001": false, "1234567.5": true, "12345678.5": false, "3.10": false, "1.": false, "1.0": false,
		"3.141592653589793": false, "3.14159265358979": true,
		"010": false, "0x1F": false, "0o17": false, "1_000": false, "1e3": false, "+1": false, "-0": false, ".5": false, ".inf": false, "-.Inf": false, ".NaN": false,
		"1:30": false, "2001-12-14": false, "2001-12-14t21:59:43.10-05:00": false, "2001-12-14\t21:59:43": false, "1.2.3": false,
		`"3.10"`: true, `'yes'`: true, "!!str 3.10": true, "!!int 22": true, "!!int 010": false, "!!bool yes": false, "!!float 1.5": true, "!!null ~": false,
		`""`: true, "|\n        block\n": true,
		"!!int 123456789012345": true, "!!int 1_000": false, "!!int -0": false, "!!int 0x1F": false, "!!int 0b101": false,
		"!!float 10": false, "!!float 1.50": false, "!!float 1e3": false, "!!float -.INF": false, "!!float 0.25": true, "!!float 3.14159265358979": true, "!!float 3.141592653589793": false, "!!timestamp 0001-01-01": false,
		"!!bool true": true, "!!bool false": true, "!!bool True": false, "!!bool On": false,
		"!!null foo": false, "!!null true": false, `!!int "22"`: true,
		"18.x": true, "3.x": true, "1x5": true, "-0x1F": false, "+0o7": false, "0X1F": false,
		`'<<'`: true, "!!str <<": true,
	} {
		got := value(t, yaml)
		if strings.HasPrefix(got, "error") || strings.HasSuffix(got, "(not literal) key P") == literal {
			t.Errorf("%q: got %s, want literal %v", yaml, got, literal)
		}
	}
}

// A scalar under a tag errata does not know is not literal, whether YAML's
// own, such as !!binary and !!timestamp, which CloudFormation refuses, or
// one of an application, and nor is a list or a mapping under one (owner,
// 2026-11-28), nor a name a Ref gives under one. Planted breaks: scalarLiteral taking any tag; at reading a
// tagged list as its items.
func TestAnUnknownTagIsNotLiteral(t *testing.T) {
	for yaml, want := range map[string]string{
		"!Foo bar":               `t.yaml:5=!Foo "bar" (not literal) key P`,
		"!!binary aGk=":          `t.yaml:5=!!binary "aGk=" (not literal) key P`,
		"!!timestamp 2001-12-14": `t.yaml:5=!!timestamp "2001-12-14" (not literal) key P`,
		"!Foo [a]":               `t.yaml:5=!Foo ["a"] (not literal) key P`,
		"!Foo {a: b}":            `t.yaml:5=!Foo {"a": "b"} (not literal) key P`,
	} {
		if got := value(t, yaml); got != want {
			t.Errorf("%s: got %s, want %s", yaml, got, want)
		}
	}
	data := "Resources:\n  R:\n    Properties:\n      P: !Foo\n        - a\n"
	same(t, ext.Extract(t, `{"resource": "R", "key": "Properties.P[0]"}`, accepttest.File("t.yaml", data)), `t.yaml:4=!Foo ["a"] (not literal) key P`)
	if got := prop(t, "{Ref: !Foo Stage}"); got != `t.yaml:33={"Ref": !Foo "Stage"} (not literal) key P` {
		t.Errorf("a Ref of a tagged name: got %s", got)
	}
}

// A JSON number, true, false and null are plain as YAML's are, and a JSON
// string is its text, but for one that holds U+FFFD, which encoding/json
// also writes for an escape of a lone surrogate. Planted breaks: jsonText
// marking a number not plain; scalarLiteral ignoring lossy.
func TestJSONScalarsAreReadAsCloudFormationReadsThem(t *testing.T) {
	for jsn, want := range map[string]string{
		`22`:         "t.json:1=22 key P",
		`3.10`:       "t.json:1=3.10 (not literal) key P",
		`1e3`:        "t.json:1=1e3 (not literal) key P",
		`true`:       "t.json:1=true key P",
		`null`:       "t.json:1=null (not literal) key P",
		`"3.10"`:     "t.json:1=3.10 key P",
		`"\ud800"`:   "t.json:1=\ufffd (not literal) key P",
		`"a\u00e9b"`: "t.json:1=aéb key P",
	} {
		data := `{"Resources": {"R": {"Properties": {"P": ` + jsn + `}}}}`
		if got := strings.Join(shown(ext.Extract(t, `{"resource": "R", "key": "Properties.P"}`, accepttest.File("t.json", data))), "\n"); got != want {
			t.Errorf("%s: got %s, want %s", jsn, got, want)
		}
	}
}

// A scalar under a tag of YAML 1.1's types whose type CloudFormation's
// loaders refuse to read it as, and so refuse the file, is refused, and
// so are the rarer forms of a type that errata does not vouch for, a
// mapping or a list under the tag of a scalar type, and a plain << as a
// value, which YAML 1.1 types as a merge. Planted breaks: checkType
// passing every text, every mapping, or a plain <<; typedInt taking a
// digit 8 after a 0; isInt taking any length; typedFloat taking a colon;
// isDate taking the year 0; coreTypes missing !!timestamp.
func TestATypedScalarItsTypeRefusesIsRefused(t *testing.T) {
	text := "is no value of its type that CloudFormation's loaders both read"
	for _, yaml := range []string{
		"!!int 1.5", "!!int 08", "!!int 0x", "!!int 1:30", "!!int " + strings.Repeat("1", 4301),
		"!!float abc", "!!float 1:30", "!!float 0x1p3", "!!float .",
		"!!bool 1", "!!bool y",
		"!!timestamp 2026-13-01", "!!timestamp 0000-01-01", "!!timestamp 2001-12-14t21:59:43.10-05:00",
	} {
		if got := value(t, yaml); !strings.HasPrefix(got, "error: t.yaml:5: ") || !strings.Contains(got, text) {
			t.Errorf("%.40s: got %.200s, want it refused", yaml, got)
		}
	}
	for _, yaml := range []string{"!!str [a]", "!!int {a: 1}", "!!null [a]"} {
		if got := value(t, yaml); !strings.Contains(got, "types a scalar, and CloudFormation's loaders refuse it on a mapping or a list") {
			t.Errorf("%s: got %s, want it refused", yaml, got)
		}
	}
	for _, yaml := range []string{"<<", "[a, <<]"} {
		if got := value(t, yaml); !strings.Contains(got, "a plain << is YAML 1.1's merge") {
			t.Errorf("%s: got %s, want it refused", yaml, got)
		}
	}
	if got := value(t, "!!int "+strings.Repeat("1", 4300)); strings.HasPrefix(got, "error") {
		t.Errorf("an integer of 4300 digits: got %.200s", got)
	}
}
