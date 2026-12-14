package rsyslog

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// handler is how rsyslogd reads a $ directive's argument: the eCmdHdlr
// type its module registers the directive with, read by cslchCallHdlr
// (runtime/cfsysline.c). hCustom is a handler of the directive's own,
// whose argument errata does not judge, apart from those read.go reads.
type handler uint8

const (
	hCustom handler = iota
	hBinary         // doBinaryOptionLine: on or off
	hInt            // doGetInt: a number, at most 2^31
	hSize           // doGetSize: a number and a size suffix
	hMode           // doFileCreateMode: a 0 and three octal digits
	hName           // doGetUID and doGetGID: a user or group name
	hWord           // doGetWord: a word up to white space
	hChar           // doGetChar: one character
)

// maxInt is the most doGetInt takes, 2^31.
const maxInt = 1 << 31

// readArg reads raw, the text after a directive's name, as the handler h
// does, and returns the value rsyslogd takes, written as action() writes
// it: on or off, a number in decimal, a mode of four characters, a name
// or a word. raw starts with the white space after the name, of which
// cfsysline takes one character before the handler reads. Text after the
// value other than white space and a comment, which cfsysline reports, is
// refused, and so is what the handler refuses.
func readArg(h handler, raw string) (string, error) {
	if raw != "" {
		raw = raw[1:]
	}
	v, rest, err := handlers[h](raw)
	if err != nil {
		return "", err
	}
	if rest = strings.TrimLeftFunc(rest, spaceRune); rest != "" && rest[0] != '#' {
		return "", fmt.Errorf("holds %q after its value, which rsyslogd reports", clipText(rest))
	}
	return v, nil
}

// handlers are the readers of each handler errata judges.
var handlers = map[handler]func(string) (string, string, error){
	hBinary: readBinary, hInt: readInt, hSize: readSize, hMode: readMode,
	hName: readName, hWord: readWord, hChar: readChar,
}

// subString is getSubString (runtime/srUtils.c) with white space as its
// separator: the text of s up to white space, at most max bytes, and the
// rest of s after the one character that ends it.
func subString(s string, max int) (string, string, bool) {
	w, rest := upTo(s, spaces)
	if len(w) > max {
		return "", "", false
	}
	if rest != "" {
		rest = rest[1:]
	}
	return w, rest, true
}

// readBinary is doParseOnOffOption: after white space, on or off, in
// lower case, as strcmp compares it.
func readBinary(s string) (string, string, error) {
	w, rest, ok := subString(strings.TrimLeftFunc(s, spaceRune), 31)
	if !ok || w != "on" && w != "off" {
		return "", "", fmt.Errorf("takes on or off, in lower case, and rsyslogd refuses %q", clipText(w))
	}
	return w, rest, nil
}

// parseInt is parseIntVal: after white space, an optional - and a digit,
// then digits, the dots and commas among which it passes over. A number
// past 64 bits, which it wraps, is refused.
func parseInt(s string) (int64, string, error) {
	s = strings.TrimLeftFunc(s, spaceRune)
	p := strings.TrimPrefix(s, "-")
	neg := len(p) < len(s)
	if p == "" || p[0] < '0' || p[0] > '9' {
		return 0, "", fmt.Errorf("takes a number, and rsyslogd refuses %q", clipText(s))
	}
	n, i, ok := digits(p)
	if !ok {
		return 0, "", fmt.Errorf("takes a number, and %q runs past what rsyslogd reads whole", clipText(s))
	}
	if neg {
		n = -n
	}
	return n, p[i:], nil
}

// digits reads the digits at the start of p, passing over dots and
// commas, and returns their number and where they end. It reports false
// for a number past 64 bits.
func digits(p string) (int64, int, bool) {
	var n int64
	i := 0
	for ; i < len(p) && (isDigit(p[i]) || p[i] == '.' || p[i] == ','); i++ {
		if !isDigit(p[i]) {
			continue
		}
		if n > (math.MaxInt64-9)/10 {
			return 0, 0, false
		}
		n = n*10 + int64(p[i]-'0')
	}
	return n, i, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// sizeSuffixes are the suffixes doGetSize multiplies by.
var sizeSuffixes = map[byte]int64{
	'k': 1 << 10, 'm': 1 << 20, 'g': 1 << 30, 't': 1 << 40, 'p': 1 << 50, 'e': 1 << 60,
	'K': 1e3, 'M': 1e6, 'G': 1e9, 'T': 1e12, 'P': 1e15, 'E': 1e18,
}

// size is doGetSize: a number and an optional suffix it multiplies by.
func size(s string) (int64, string, error) {
	n, rest, err := parseInt(s)
	if err != nil || rest == "" {
		return n, rest, err
	}
	m, ok := sizeSuffixes[rest[0]]
	switch {
	case !ok:
		return n, rest, nil
	case n > math.MaxInt64/m || n < -math.MaxInt64/m:
		return 0, "", errors.New("takes a size, and this one runs past what rsyslogd reads whole")
	}
	return n * m, rest[1:], nil
}

// readSize reads a size, given in decimal.
func readSize(s string) (string, string, error) {
	n, rest, err := size(s)
	return strconv.FormatInt(n, 10), rest, err
}

// readInt reads a size, as doGetInt does, and refuses one past 2^31.
func readInt(s string) (string, string, error) {
	n, rest, err := size(s)
	if err == nil && n > maxInt {
		err = fmt.Errorf("takes a number of at most %d, and rsyslogd refuses %d", int64(maxInt), n)
	}
	return strconv.FormatInt(n, 10), rest, err
}

// readMode is doFileCreateMode: after white space, a 0 and three octal
// digits, of which it reads those four characters.
func readMode(s string) (string, string, error) {
	s = strings.TrimLeftFunc(s, spaceRune)
	if len(s) < 4 || s[0] != '0' || !isOctal(s[1]) || !isOctal(s[2]) || !isOctal(s[3]) {
		return "", "", fmt.Errorf("takes a 0 and three octal digits, such as 0640, and rsyslogd refuses %q", clipText(s))
	}
	return s[:4], s[4:], nil
}

// readName is doGetUID and doGetGID: the name up to white space, with no
// white space passed over before it, which the host resolves. An empty
// name, which no host resolves, and one longer than the 255 bytes they
// read are refused.
func readName(s string) (string, string, error) {
	w, rest, ok := subString(s, 255)
	if !ok || w == "" {
		return "", "", errors.New("takes a user or group name right after one space, and rsyslogd refuses this one")
	}
	return w, rest, nil
}

// readWord is getWord: after white space, the text up to white space.
func readWord(s string) (string, string, error) {
	w, rest := upTo(strings.TrimLeftFunc(s, spaceRune), spaces)
	return w, rest, nil
}

// readChar is doGetChar: after white space, one character.
func readChar(s string) (string, string, error) {
	s = strings.TrimLeftFunc(s, spaceRune)
	if s == "" {
		return "", "", errors.New("takes a character, and the line has none")
	}
	return s[:1], s[1:], nil
}

// setterChecks are the checks the setter of a directive makes of the value
// its handler read, which rsyslogd reports as an error.
var setterChecks = map[string]func(string) error{
	"actionqueuetype":   checkQueueType,
	"mainmsgqueuetype":  checkQueueType,
	"dynafilecachesize": func(v string) error { return intCheck(pPositive)(v) },
}
