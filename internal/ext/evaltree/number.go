package evaltree

import (
	"strconv"
	"strings"
)

// maxExponent is the most digits of an exponent decimal reads as a
// number. No evaluator prints a number past it: a double's exponent is
// three digits.
const maxExponent = 15

// decimal is a number as 0.digits times 10 to the power exp, with digits
// holding no leading or trailing zero. Zero has no digits, no sign and
// exponent 0, so one number has one decimal, and two numbers are equal
// when their decimals are.
type decimal struct {
	neg    bool
	digits string
	exp    int64
}

// sameNumber reports whether the number a tool printed as printed and the
// filter's literal lit are one number, exactly and whatever their
// exponents: 8080 equals 8.08e3, and 0.30000000000000004 does not equal
// 0.3. A text that is no number, or whose exponent is longer than
// maxExponent digits and whose value is not zero, equals nothing.
func sameNumber(printed, lit string) bool {
	a, ok1 := parseDecimal(printed)
	b, ok2 := parseDecimal(lit)
	return ok1 && ok2 && a == b
}

// parseDecimal reads a number with an optional sign, an integer part, a
// fraction or both, and an optional exponent, and reports false for
// anything else.
func parseDecimal(s string) (decimal, bool) {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mant, exp, hasExp := strings.Cut(strings.ToLower(s), "e")
	whole, frac, _ := strings.Cut(mant, ".")
	if whole+frac == "" || !allDigits(whole) || !allDigits(frac) {
		return decimal{}, false
	}
	all := strings.TrimLeft(whole+frac, "0")
	point := int64(len(whole)) - int64(len(whole)+len(frac)-len(all))
	if all = strings.TrimRight(all, "0"); all == "" {
		return decimal{}, !hasExp || validExponent(exp)
	}
	e := int64(0)
	if hasExp {
		var ok bool
		if e, ok = exponent(exp); !ok {
			return decimal{}, false
		}
	}
	return decimal{neg: neg, digits: all, exp: e + point}, true
}

// exponent reads an exponent's sign and digits, up to maxExponent of them
// after any leading zeros.
func exponent(s string) (int64, bool) {
	if !validExponent(s) {
		return 0, false
	}
	neg := strings.HasPrefix(s, "-")
	digits := strings.TrimLeft(unsigned(s), "0")
	if len(digits) > maxExponent {
		return 0, false
	}
	v, _ := strconv.ParseInt("0"+digits, 10, 64)
	if neg {
		v = -v
	}
	return v, true
}

// validExponent reports whether s is an exponent's optional sign and one
// or more digits.
func validExponent(s string) bool {
	s = unsigned(s)
	return s != "" && allDigits(s)
}

// unsigned is s without its one leading + or -.
func unsigned(s string) string {
	if s != "" && (s[0] == '+' || s[0] == '-') {
		return s[1:]
	}
	return s
}

// allDigits reports whether s holds ASCII digits alone, none too.
func allDigits(s string) bool {
	for i := range len(s) {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
