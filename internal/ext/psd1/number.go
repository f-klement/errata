package psd1

import (
	"strconv"
	"strings"
)

// multipliers are the suffixes that multiply a number, by their power of
// 1024, in any case.
var multipliers = map[string]uint{"kb": 10, "mb": 20, "gb": 30, "tb": 40, "pb": 50}

// numeral is a number as the file writes it: its sign, its base, its
// digits, whether it has a fraction or an exponent, and its suffixes.
type numeral struct {
	negative bool
	base     int // 10, 16 or 2
	digits   string
	real     bool
	long     bool // the type suffix l
	shift    uint // the multiplier's power of 2
}

// isNumberStart reports whether a number starts at pos: a digit, or a
// point, + or - before one.
func (s *scanner) isNumberStart() bool {
	i := s.pos
	if c := s.peek(); c == '+' || c == '-' {
		i++
	}
	if i < len(s.data) && s.data[i] == '.' {
		i++
	}
	return i < len(s.data) && isDigit(s.data[i])
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isHex reports whether c is a hexadecimal digit.
func isHex(c byte) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// isWordByte reports whether c continues a word: a letter, a digit or _.
func isWordByte(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// number reads the number at pos, and returns its text as PowerShell
// writes the value it reads, and whether errata vouches for that text. A
// number PowerShell refuses is refused, and so is one with a type suffix
// other than l.
func (s *scanner) number() (string, bool, error) {
	start := s.pos
	n, err := s.numeral()
	if err != nil {
		return "", false, err
	}
	written := string(s.data[start:s.pos])
	if n.real && n.long {
		return "", false, decline(start, "a real number with the suffix l is rounded to an integer by PowerShell, which errata does not repeat")
	}
	if n.real {
		text, ok := n.realText()
		return orWritten(text, ok, written), ok, nil
	}
	v, ok, err := n.integer(start)
	if err != nil {
		return "", false, err
	}
	return orWritten(strconv.FormatInt(v, 10), ok, written), ok, nil
}

// orWritten is text when errata vouches for it, else what the file wrote.
func orWritten(text string, ok bool, written string) string {
	if ok {
		return text
	}
	return written
}

// numeral reads the parts of the number at pos.
func (s *scanner) numeral() (numeral, error) {
	start := s.pos
	var n numeral
	if c := s.peek(); c == '+' || c == '-' {
		n.negative = c == '-'
		s.pos++
	}
	if err := s.mantissa(&n, start); err != nil {
		return n, err
	}
	if err := s.suffixes(&n, start); err != nil {
		return n, err
	}
	return n, nil
}

// mantissa reads a number's digits, in base 16 after 0x, base 2 after 0b,
// and else base 10 with an optional fraction and exponent.
func (s *scanner) mantissa(n *numeral, start int) error {
	switch {
	case s.prefixed("0x"):
		n.base = 16
		n.digits = s.run(isHex)
		return nil
	case s.prefixed("0b"):
		n.base = 2
		n.digits = s.run(func(c byte) bool { return c == '0' || c == '1' })
		if n.digits == "" {
			return decline(start, "0b with no binary digit is a command name to PowerShell; errata reads no command")
		}
		return nil
	}
	n.base = 10
	from := s.pos
	s.run(isDigit)
	if s.peek() == '.' {
		s.pos++
		s.run(isDigit)
		n.real = true
	}
	if err := s.exponent(n, start); err != nil {
		return err
	}
	n.digits = string(s.data[from:s.pos])
	return nil
}

// prefixed reads the prefix p, in any case, when it stands at pos.
func (s *scanner) prefixed(p string) bool {
	if s.pos+len(p) > len(s.data) || !strings.EqualFold(string(s.data[s.pos:s.pos+len(p)]), p) {
		return false
	}
	s.pos += len(p)
	return true
}

// run reads the bytes at pos that ok holds for.
func (s *scanner) run(ok func(byte) bool) string {
	from := s.pos
	for s.pos < len(s.data) && ok(s.data[s.pos]) {
		s.pos++
	}
	return string(s.data[from:s.pos])
}

// exponent reads a decimal number's exponent, e, a sign and digits, when
// one stands at pos. An e with no digit after it makes the word a command
// name.
func (s *scanner) exponent(n *numeral, start int) error {
	if c := s.peek(); c != 'e' && c != 'E' {
		return nil
	}
	i := s.pos + 1
	if i < len(s.data) && (s.data[i] == '+' || s.data[i] == '-') {
		i++
	}
	if i >= len(s.data) || !isDigit(s.data[i]) {
		return decline(start, "a number's e has no digit after it, which makes the word a command name to PowerShell; errata reads no command")
	}
	s.pos = i
	s.run(isDigit)
	n.real = true
	return nil
}

// suffixes reads a number's type suffix and its multiplier, and the end of
// the number: a word character after them makes the word a command name.
func (s *scanner) suffixes(n *numeral, start int) error {
	word := s.run(isWordByte)
	lower := strings.ToLower(word)
	if strings.HasPrefix(lower, "l") {
		n.long, lower = true, lower[1:]
	}
	if shift, ok := multipliers[lower]; ok {
		n.shift, lower = shift, ""
	}
	switch {
	case lower == "":
		return nil
	case typeSuffix(lower):
		return decline(start, "errata reads a number with the type suffix l alone; "+strconv.Quote(word)+" makes another type")
	}
	return decline(start, "a number followed by "+strconv.Quote(word)+" is a command name to PowerShell; errata reads no command")
}

// typeSuffix reports whether w starts with a type suffix PowerShell reads
// other than l: d, u, ul, y, uy, s, us or n, with or without a
// multiplier.
func typeSuffix(w string) bool {
	for _, t := range []string{"ul", "uy", "us", "d", "u", "y", "s", "n"} {
		if rest, ok := strings.CutPrefix(w, t); ok && (rest == "" || multipliers[rest] != 0) {
			return true
		}
	}
	return false
}

// integer is the value of an integer numeral as PowerShell reads it, and
// whether errata vouches for it. A hexadecimal or binary numeral of up to
// 32 bits of digits is an Int32, so its top bit is its sign, and one of up
// to 64 an Int64; with l it is an Int64. A decimal numeral is its value. The sign
// negates the value, and the multiplier multiplies it. A decimal value
// past 64 bits is a Decimal or a Double to PowerShell, which errata does
// not vouch for; PowerShell refuses one with l, and a hexadecimal or
// binary numeral, or its product, past 64 bits.
func (n numeral) integer(start int) (int64, bool, error) {
	if n.base != 10 {
		return n.bits(start)
	}
	v, err := strconv.ParseInt(sign(n.negative)+n.digits, 10, 64)
	if err != nil {
		if n.long {
			return 0, false, refuse(start, "the number is past the range of a 64 bit integer, which its suffix l asks for")
		}
		return 0, false, nil
	}
	return n.multiply(v, start)
}

// sign is the - of a negative number.
func sign(negative bool) string {
	if negative {
		return "-"
	}
	return ""
}

// bits is the value of a hexadecimal or binary numeral. PowerShell types
// it by its count of digits, leading zeros included: up to 8 hexadecimal
// or 32 binary digits is an Int32, whose top bit is its sign. A numeral of
// more digits than 64 bits hold whose value fits is declined, since errata
// has not seen what PowerShell makes of it.
func (n numeral) bits(start int) (int64, bool, error) {
	digits := strings.TrimLeft(n.digits, "0")
	u, err := strconv.ParseUint("0"+digits, n.base, 64)
	if err != nil {
		return 0, false, refuse(start, "the number is past 64 bits")
	}
	perDigit := 4
	if n.base == 2 {
		perDigit = 1
	}
	if len(n.digits)*perDigit > 64 {
		return 0, false, decline(start, "the number has more digits than 64 bits hold, with zeros before its value")
	}
	v := int64(u) //nolint:gosec // PowerShell reads 64 bits of digits as an Int64, its top bit the sign
	if !n.long && len(n.digits)*perDigit <= 32 {
		v = int64(int32(uint32(u))) //nolint:gosec // PowerShell reads 32 bits of digits as an Int32, its top bit the sign
	}
	if n.negative {
		if v == -1<<63 {
			return 0, false, refuse(start, "the number's negation is past the range of a 64 bit integer")
		}
		v = -v
	}
	return n.multiply(v, start)
}

// multiply is v times the numeral's multiplier. A product past 64 bits is
// refused with l or in base 16 or 2, as PowerShell refuses it, and else
// not vouched for.
func (n numeral) multiply(v int64, start int) (int64, bool, error) {
	if n.shift == 0 || v == 0 {
		return v, true, nil
	}
	limit := int64(1) << (63 - n.shift)
	if v >= limit || v < -limit {
		if n.long || n.base != 10 {
			return 0, false, refuse(start, "the number times its multiplier is past the range of a 64 bit integer")
		}
		return 0, false, nil
	}
	return v << n.shift, true, nil
}

// realText is the text PowerShell writes for a real numeral's value, a
// Double, and whether errata vouches for it: it does for a finite value
// whose shortest digits number 15 or fewer.
func (n numeral) realText() (string, bool) {
	f, err := strconv.ParseFloat(sign(n.negative)+n.digits, 64)
	if err != nil {
		return "", false
	}
	f *= float64(int64(1) << n.shift)
	if f-f != 0 {
		return "", false
	}
	return dotnetG15(f)
}

// dotnetG15 writes f as .NET writes a Double to 15 significant digits,
// when its shortest digits number 15 or fewer: its value rounded to 15
// digits, with no zero at their end, in positional notation for a
// decimal exponent from -4 to 14, and else as d.dddE+XX with at least two
// exponent digits. The digits are the rounded value's, not the shortest
// ones: a subnormal Double, below 2.2250738585072014E-308, holds fewer
// digits than 15, so 5E-324 is 4.94065645841247E-324 to .NET.
func dotnetG15(f float64) (string, bool) {
	if digits, _ := mantissaDigits(strconv.FormatFloat(f, 'e', -1, 64)); len(digits) > 15 {
		return "", false
	}
	digits, x := mantissaDigits(strconv.FormatFloat(f, 'e', 14, 64))
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		digits = "0"
	}
	var out string
	if x >= 15 || x < -4 {
		out = scientific(digits, x)
	} else {
		out = positional(digits, x)
	}
	return sign(strings.HasPrefix(strconv.FormatFloat(f, 'e', -1, 64), "-")) + out, true
}

// mantissaDigits is the digits of a number strconv wrote in the form 'e',
// without its sign and point, and its exponent.
func mantissaDigits(e string) (string, int) {
	mant, exp, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(exp)
	return strings.Replace(strings.TrimPrefix(mant, "-"), ".", "", 1), x
}

// scientific writes digits, the first before the point, with exponent x.
func scientific(digits string, x int) string {
	m := digits[:1]
	if len(digits) > 1 {
		m += "." + digits[1:]
	}
	es := "+"
	if x < 0 {
		es, x = "-", -x
	}
	xs := strconv.Itoa(x)
	if len(xs) < 2 {
		xs = "0" + xs
	}
	return m + "E" + es + xs
}

// positional writes digits with the point after the digit of exponent x,
// with no zero after the point that ends the text.
func positional(digits string, x int) string {
	if x < 0 {
		return "0." + strings.Repeat("0", -x-1) + digits
	}
	if len(digits) <= x+1 {
		return digits + strings.Repeat("0", x+1-len(digits))
	}
	return digits[:x+1] + "." + digits[x+1:]
}
