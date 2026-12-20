package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// A build writes a spec one way, so two entries that read one place are
// one place: its key written with names after dots and other names
// quoted, and its parameter files cleaned and sorted with the environment
// they are read in. It describes flat values any of which may be marked
// not literal. Planted breaks: written writing the key as given; written
// leaving the files unsorted; withParameters taking no default
// environment; built describing NotLiteral false.
func TestBuildWritesTheSpecOneWay(t *testing.T) {
	for spec, want := range map[string]string{
		`{"resource": "Api", "key": "Properties.Runtime"}`:             `{"resource":"Api","key":"Properties.Runtime"}`,
		`{"resource": "Api", "key": "Properties['Runtime']"}`:          `{"resource":"Api","key":"Properties.Runtime"}`,
		`{"resource": "*", "key": "[\"Fn::Sub\"][0]"}`:                 `{"resource":"*","key":"[\"Fn::Sub\"][0]"}`,
		`{"mapping": "M", "key": "eu-west-1.Ami"}`:                     `{"mapping":"M","key":"eu-west-1.Ami"}`,
		`{"parameter": "P", "key": "AllowedValues[*]"}`:                `{"parameter":"P","key":"AllowedValues[*]"}`,
		`{"output": "O", "key": "Value"}`:                              `{"output":"O","key":"Value"}`,
		`{"condition": "C"}`:                                           `{"condition":"C"}`,
		`{"buildspec": "runtime-versions", "key": "nodejs"}`:           `{"buildspec":"runtime-versions","key":"nodejs"}`,
		`{"key": "a[\"b \\\"c\\\" \\\\\"]"}`:                           `{"key":"a[\"b \\\"c\\\" \\\\\"]"}`,
		`{"key": "2fa[123456789]"}`:                                    `{"key":"2fa[123456789]"}`,
		`{"names": "refs"}`:                                            `{"names":"refs"}`,
		`{"key": "a", "parameters": ["./b.json", "a/../a.toml"]}`:      `{"key":"a","parameters":["a.toml","b.json"],"config_env":"default"}`,
		`{"key": "a", "parameters": ["s.toml"], "config_env": "prod"}`: `{"key":"a","parameters":["s.toml"],"config_env":"prod"}`,
	} {
		got := ext.Build(t, spec)
		if got.Error != nil || string(got.Spec) != want {
			t.Errorf("%s: got %s, %v, want %s", spec, got.Spec, got.Error, want)
			continue
		}
		d := got.Description
		if d.Label != "cfn" || !d.NotLiteral || d.Shape != wire.ShapeFlat || len(d.Fields) != 0 || len(d.Reads) != 0 {
			t.Errorf("%s: the description %+v", spec, d)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error; a key that does not parse names the column it
// stops at. Planted breaks, each its row's: parseSpec decoding with
// json.Unmarshal; selectorOf taking two selectors; checkName passing an
// empty name, a control character, a part no buildspec has; withNames
// taking a key; withKey taking no key without a selector; withParameters
// taking config_env alone, a buildspec, an empty file; the path's
// refusals as hcl's.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"Key": "a"}`:                       `the member "Key" must be written "key"`,
		`{"key": "a", "key": "b"}`:           `the member "key" is written twice`,
		`{"key": "a", "path": "x"}`:          `unknown field "path"`,
		`[1]`:                                "an object is required",
		`{"resource": "A", "output": "B"}`:   "resource and output are set; an entry reads one of",
		`{"resource": ""}`:                   `resource is ""; name a logical id`,
		`{"output": "a\nb"}`:                 `output "a\nb" holds a control character`,
		`{"buildspec": "deploy"}`:            `buildspec is "deploy"; name one of build, exported-variables, install,`,
		`{"names": "refs", "key": "a"}`:      "names takes no resource",
		`{"names": "refs", "resource": "A"}`: "names takes no resource",
		`{"names": "everything"}`:            `names is "everything"; name one of refs, targets, conditions, defined_conditions`,
		`{}`:                                 "key is required without a resource",
		`{"key": "a", "config_env": "prod"}`: "config_env takes parameters",
		`{"buildspec": "build", "parameters": ["p.json"]}`:    "a buildspec takes no parameters",
		`{"key": "a", "parameters": [""]}`:                    `parameters holds ""`,
		`{"key": "a", "parameters": ["p"], "config_env": ""}`: `config_env is ""`,
		`{"key": ""}`:              `key is ""`,
		`{"key": "a\tb"}`:          `key "a\tb": column 2: a key holds no control character`,
		`{"key": "a[1"}`:           `key "a[1": column 4: ] is missing`,
		`{"key": "a..b"}`:          `key "a..b": column 3: a name is letters, digits, _ and -`,
		`{"key": ".a"}`:            `key ".a": column 1: a name is letters`,
		`{"key": "a b"}`:           `key "a b": column 2: a step starts with . or [`,
		`{"key": "a["}`:            `key "a[": column 3: [ is not closed`,
		`{"key": "a[x]"}`:          `key "a[x]": column 3: write [*], an index`,
		`{"key": "a[*"}`:           `key "a[*": column 4: ] is missing`,
		`{"key": "a[01]"}`:         `key "a[01]": column 3: an index is 0, or up to nine digits`,
		`{"key": "a[1234567890]"}`: `column 3: an index is 0`,
		`{"key": "a[\"b"}`:         `key "a[\"b": column 5: the quoted name is not closed`,
		`{"key": "a[\"b\\n\"]"}`:   `column 5: in a quoted name a backslash is written \\ and the quote \"`,
		`{"key": "é"}`:             `key "é": column 1: a name is letters`,
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A key holds the characters errata's own paths hold: a control
// character below U+0020 is refused, and U+007F and U+0080 to U+009F stand
// in a quoted name, as a template may write a key with one in an escape.
// Planted break: the key refusing every unicode.IsControl, as it did before.
func TestAKeyHoldsWhatErratasPathsHold(t *testing.T) {
	for r := rune(0); r < 0xA0; r++ {
		text := "[\"a" + string(r) + "\"]"
		steps, err := parsePath(text)
		switch {
		case r < 0x20 && (err == nil || !strings.HasSuffix(err.Error(), ": column 4: a key holds no control character")):
			t.Errorf("U+%04X: got %v, %v, want it refused", r, steps, err)
		case r >= 0x20 && r != '"' && r != '\\' && (err != nil || len(steps) != 1 || steps[0] != nameStep("a"+string(r))):
			t.Errorf("U+%04X: got %v, %v, want the one name", r, steps, err)
		}
	}
}
