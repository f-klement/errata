package devloop

import (
	"strings"
	"testing"
)

// escapeError refuses the escapes Starlark refuses and passes the ones it
// reads, wherever they stand in the string: an octal escape ends after
// three digits or at the first that is not octal, and the scan goes on
// after it. Each case is what go.starlark.net's scanner does with the
// token. Planted breaks: the scan skipping the byte after an octal escape;
// an octal escape taking a fourth digit.
func TestEscapeError(t *testing.T) {
	for token, refused := range map[string]bool{
		`'a'`:         false,
		`'\x7f'`:      false,
		`'\x80'`:      true,
		`'\177'`:      false,
		`'\200'`:      true,
		`'\400'`:      true,
		`'\1'`:        false,
		`'a\7'`:       false,
		`'\18'`:       false,
		`'\1777'`:     false,
		`'\1234'`:     false,
		`'\101\q'`:    true,
		`'\1\x80'`:    true,
		`'\7\200'`:    true,
		`'\x41\x80'`:  true,
		`'\q'`:        true,
		`'\\q'`:       false,
		`'\N'`:        true,
		`r'\q'`:       false,
		`'é'`:         false,
		`"\"\'\n"`:    false,
		`'\\\200'`:    true,
		`'a\b\f\v\r'`: false,
	} {
		if got := escapeError(token); (got != "") != refused {
			t.Errorf("%s: got %q, want refused %v", token, got, refused)
		}
	}
}

// numberError refuses each number token go.starlark.net's scanner
// refuses and passes each it reads. Each case is what Tilt 0.38.0 made of
// x = <token> in tiltNumberCases (tilt-args.json): a token the scanner ends early,
// an exponent of no digits, a float past the largest float64, a prefix of
// no digits, an octal or binary int past 2^63-1 beside a hex and a decimal
// one of any size, and a decimal that starts with 0 and is not all zeros.
// Planted breaks: numberError passing a token the scanner ends early; the
// float check left out; intError taking 00 as octal; bigOctalError
// passing every int, or reading a binary int as octal; intError passing a
// bare prefix; exponentEnd taking no sign.
func TestNumberError(t *testing.T) {
	big8, big2 := "0o"+strings.Repeat("7", 22), "0b1"+strings.Repeat("0", 63)
	for token, refused := range map[string]bool{
		"1e400": true, "1e": true, "0x": true, "0b2": true, "1_0": true, "1j": true, "08": true, "0x1g": true,
		"0o8": true, "0o": true, "0b": true, "0_1": true, "1E+": true, big8: true, big2: true, "1.8e308": true,
		"1L": true, "0.5j": true, "1e5j": true, "1_000": true, "0e": true, "0x_1": true, "07": true, "0755": true,
		"0x1.5": true, "0o1.5": true, "0b" + strings.Repeat("1", 63): false,
		"0x1F": false, "0o17": false, "0b101": false, "1e10": false, "1.5e-3": false, "0": false, "00": false,
		"000": false, "00.5": false, "09.5": false, "0e5": false, "00e1": false, "1e-400": false, ".5": false,
		"1.": false, "1e+5": false, "1E-5": false, "0X1f": false, "0O17": false, "0B11": false, "0o777777777777777777777": false,
		"0x" + strings.Repeat("f", 34): false, "99999999999999999999999": false, "1.7976931348623157e308": false,
		"1e-500": false, "4.9e-324": false, "0.0": false, "0.": false, ".0e0": false,
	} {
		if got := numberError(token); (got != "") != refused {
			t.Errorf("%s: got %q, want refused %v", token, got, refused)
		}
	}
}

// What the reader reads of an int, a string's quotes and the names a file
// binds: a decimal int from 1 to 9 leads as it is, an octal int of two
// digits is refused while 0 is read, an empty triple quoted string is
// empty, a for binds its variables and not what it iterates, a
// comprehension's variable is bound and its body is not, None for the
// first optional parameter leaves it unset, a **kwargs fills no required
// parameter it might, and an unknown function's positional argument is
// unknown. Planted break: binds taking whatever a for holds as bound.
func TestTiltLiteralsAndBindings(t *testing.T) {
	for _, c := range []struct{ spec, text, want string }{
		{`{"call": "docker_build", "arg": "cache"}`, "docker_build('a', '.', cache=1)\n", "Tiltfile:1=1"},
		{`{"call": "docker_build", "arg": "cache"}`, "docker_build('a', '.', cache=9)\n", "Tiltfile:1=9"},
		{`{"call": "docker_build", "arg": "cache"}`, "docker_build('a', '.', cache=0)\n", "Tiltfile:1=0"},
		{`{"call": "docker_build", "arg": "cache"}`, "docker_build('a', '.', cache=07)\n", "obsolete form of octal"},
		{`{"call": "docker_build", "arg": "target"}`, "docker_build('a', '.', target='''''')\n", "Tiltfile:1="},
		{`{"call": "docker_build", "arg": "target"}`, "docker_build('a', '.', target=\"\")\n", "Tiltfile:1="},
		{`{"call": "docker_build", "arg": "ref"}`, "for docker_build in [1]:\n  pass\ndocker_build('a', '.')\n", "Tiltfile:3=a !"},
		{`{"call": "docker_build", "arg": "ref"}`, "for z in [docker_build]:\n  pass\ndocker_build('a', '.')\n", "Tiltfile:3=a"},
		{`{"call": "docker_build", "arg": "ref"}`, "y = [docker_build for z in [1]]\ndocker_build('a', '.')\n", "Tiltfile:2=a"},
		{`{"call": "docker_build", "arg": "ref"}`, "y = [1 for docker_build in [1]]\ndocker_build('a', '.')\n", "Tiltfile:2=a !"},
		{`{"call": "docker_build", "arg": "ref"}`, "docker_build('a', **kw)\n", "Tiltfile:1=a"},
		{`{"call": "docker_build", "arg": "build_args"}`, "docker_build('a', '.', build_args=None)\n", "no value: Tiltfile gives no value of the arg build_args of a call of docker_build"},
		{`{"call": "my_build", "arg": "image"}`, "my_build('a')\n", "Tiltfile:1=my_build('a') !"},
	} {
		got := readTiltfile(t, c.spec, c.text)
		if got != c.want && (!strings.HasPrefix(got, "error: ") || !strings.Contains(got, c.want)) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}
