package bazel

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// keywords are the words Bazel's lexer reads as keywords, so no name may
// be one (net.starlark.java.syntax.Lexer's keywordMap). buildtools reads
// several of them as names: reserved holds those.
var keywords = map[string]bool{
	"and": true, "as": true, "assert": true, "break": true, "class": true, "continue": true,
	"def": true, "del": true, "elif": true, "else": true, "except": true, "finally": true,
	"for": true, "from": true, "global": true, "if": true, "import": true, "in": true,
	"is": true, "lambda": true, "load": true, "nonlocal": true, "not": true, "or": true,
	"pass": true, "raise": true, "return": true, "try": true, "while": true, "with": true,
	"yield": true,
}

// stringValue is the value Bazel gives the string literal token, as the
// file writes it with its quotes and an r before them for a raw string,
// and whether it is literal; or an error when Bazel refuses the token.
//
// Bazel's lexer reads the escapes \a \b \f \n \r \t \v \\ \' \", a line
// end after a backslash, which it drops, and one to three octal digits up
// to \377; it refuses any other, \x, \u and \U among them, which
// buildtools would read. An octal escape past \177 gives a character
// Bazel holds as one Latin-1 byte, which is not the text the file shows,
// and a CR in a string Bazel and buildtools read apart, so either makes
// the string not literal: its text is then the token as written.
func stringValue(token string) (string, bool, error) {
	raw := strings.HasPrefix(token, "r")
	body := strings.TrimPrefix(token, "r")
	n := 1
	if len(body) >= 6 && strings.HasPrefix(body[1:], body[:1]+body[:1]) {
		n = 3
	}
	body = body[n : len(body)-n]
	if strings.Contains(body, "\r") {
		return token, false, nil
	}
	if raw || !strings.Contains(body, `\`) {
		return body, true, nil
	}
	return unescape(token, body)
}

// unescape reads the escapes of body, the inside of the string token
// token, as Bazel's lexer reads them. buildtools hands over only a token
// it closed, so a backslash in body always has a byte after it.
func unescape(token, body string) (string, bool, error) {
	var b strings.Builder
	literal := true
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		i++ // buildtools closes no string on an odd run of backslashes, so one follows
		if c, ok := escapes[body[i]]; ok {
			b.WriteString(c)
			continue
		}
		code, next, err := octal(body, i)
		if err != nil {
			return token, false, err
		}
		literal = literal && code < 0x80
		b.WriteByte(code)
		i = next - 1
	}
	if !literal {
		return token, false, nil
	}
	return b.String(), true, nil
}

// escapes are the escapes of one character Bazel reads, each with what it
// stands for; a backslash before a line end drops both.
var escapes = map[byte]string{
	'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v",
	'\\': `\`, '\'': "'", '"': `"`, '\n': "",
}

// octal reads the octal escape whose first digit is at byte i of body,
// one to three digits, and returns its code and the byte after it. Bazel
// refuses an escape that is no octal digit, and buildtools, as Bazel,
// refuses a code past \377 when it parses.
func octal(body string, i int) (byte, int, error) {
	end := i
	for end < len(body) && end < i+3 && body[end] >= '0' && body[end] <= '7' {
		end++
	}
	if end == i {
		return 0, i, fmt.Errorf(`the escape \%c, which Bazel refuses: it reads \a \b \f \n \r \t \v \\ \' \" and octal escapes up to \377`, body[i])
	}
	code, _ := strconv.ParseUint(body[i:end], 8, 8) // buildtools refuses past \377 at parse
	return byte(code), end, nil
}

// Bazel's numbers. Its lexer reads an int in decimal with no leading 0,
// in hex after 0x and in octal after 0o, and refuses an obsolete octal
// such as 0755 and a binary 0b1 (IntLiteral.scan); a float has a fraction
// or an exponent, or both. buildtools reads anything that starts with a
// digit as a number, such as 1abc.
var (
	decimalInt = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
	hexInt     = regexp.MustCompile(`^0[xX][0-9a-fA-F]+$`)
	octalInt   = regexp.MustCompile(`^0[oO][0-7]+$`)
	// hexSum is a hex int that ends in e or E and a sign, and whatever
	// buildtools glued after it, which it takes for one number and Bazel
	// for a sum or a difference: 0xe+5 is 19, and 0xE+0x1 is 15.
	hexSum = regexp.MustCompile(`^0[xX][0-9a-fA-F]*[eE][+-]`)
	float  = regexp.MustCompile(`^([0-9]+\.[0-9]*|\.[0-9]+|[0-9]+(\.[0-9]*)?[eE][+-]?[0-9]+|\.[0-9]+[eE][+-]?[0-9]+)$`)
)

// maxNumber is the most bytes a number may take. Converting one to
// decimal takes time that grows faster than its length, and no real file
// writes a number of more than a few dozen digits.
const maxNumber = 1000

// numberValue is the value of the number token, in decimal as Bazel
// prints an int, and whether it is literal: an int is, a float is not,
// since how Bazel prints one is its own; or an error when Bazel refuses
// the token.
func numberValue(token string) (string, bool, error) {
	switch {
	case len(token) > maxNumber:
		return token, false, fmt.Errorf("a number longer than %d bytes, the limit", maxNumber)
	case hexSum.MatchString(token):
		return token, false, nil
	case decimalInt.MatchString(token):
		return token, true, nil
	case hexInt.MatchString(token):
		return radixValue(token, 16)
	case octalInt.MatchString(token):
		return radixValue(token, 8)
	case float.MatchString(token):
		return floatValue(token)
	}
	return token, false, fmt.Errorf("%s, which Bazel reads as no number: an int is decimal with no leading 0, hex after 0x or octal after 0o", strconv.Quote(token))
}

// radixValue is the decimal text of the hex or octal int token in base.
// One past 64 bits is returned as written, not literal: Bazel reads it,
// but errata writes no decimal for it.
func radixValue(token string, base int) (string, bool, error) {
	if n, err := strconv.ParseUint(token[2:], base, 64); err == nil {
		return strconv.FormatUint(n, 10), true, nil
	}
	return token, false, nil
}

// floatValue is the float token as written, not literal, or an error when
// Bazel refuses it as too large.
func floatValue(token string) (string, bool, error) {
	if _, err := strconv.ParseFloat(token, 64); err != nil {
		return token, false, fmt.Errorf("the float %s, which Bazel refuses as too large", token)
	}
	return token, false, nil
}
