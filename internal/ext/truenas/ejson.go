package truenas

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// The middleware does not read a request with plain JSON: parse_message
// (utils/limits.py:76) calls truenas_api_client's ejson.loads, whose
// object_hook (truenas_api_client/ejson.py at tag TS-27.0.1 of
// github.com/truenas/api_client) turns an object of the one key $date,
// $time, $set, $ipv4_interface or $ipv6_interface, and one of the two keys
// $type and $value whose $type is date, into a Python value, and refuses
// the whole request where it cannot. A filter's value is sent as the entry
// writes it, so the load decides each such tagged object in it, at any
// depth, as tagForms says. Each form it takes is one the hook takes; the
// hook takes more, and the load refuses the rest of them ("a tagged object
// the load does not take"), as the differential test records.

// tagForm is the check of a tagged object's value, and the words that
// name the form it takes.
type tagForm struct {
	takes func(any) bool
	form  string
}

// tagForms are the tags of one key, each with the form of value the load
// takes: what the hook reads with datetime.fromtimestamp after a floor
// division by 1000, with time.fromisoformat, with set, and with
// IPv4Interface and IPv6Interface.
var tagForms = map[string]tagForm{
	"$date":           {isMillis, "a whole number of milliseconds since 1970, for a time in the years 1 to 9999"},
	"$time":           {isTime, "a time of day such as 12:30 or 12:30:00"},
	"$set":            {isScalarList, "a list of strings, numbers, true, false or null"},
	"$ipv4_interface": {isIPv4Interface, "an address such as 192.0.2.1 or 192.0.2.0/24"},
	"$ipv6_interface": {isIPv6Interface, "an address of hex groups such as 2001:db8::1 or 2001:db8::/32"},
}

// dateForm is the form of the value of a {$type: date, $value} object,
// which the hook reads with date(*[int(i) for i in value.split("-")]).
var dateForm = tagForm{isDateValue, "a date such as 2024-01-31"}

// The times a $date may name, in milliseconds since 1970: the first and
// the last millisecond of the years 1 to 9999, which datetime holds.
const (
	minMillis = -62135596800000
	maxMillis = 253402300799999
)

// checkTagged refuses v, the value of the comparison at where, when it
// holds a tagged object, at any depth, of a form the load does not take.
func checkTagged(v any, where string) error {
	switch x := v.(type) {
	case []any:
		for _, m := range x {
			if err := checkTagged(m, where); err != nil {
				return err
			}
		}
	case map[string]any:
		if tag, f, ok := tagOf(x); ok {
			if !f.takes(x[tag]) {
				return fmt.Errorf("%s holds a %s object, a tagged object the load does not take: the middleware decodes it, so write %s", where, tag, f.form)
			}
			return nil
		}
		for _, k := range sortedKeys(x) {
			if err := checkTagged(x[k], where); err != nil {
				return err
			}
		}
	}
	return nil
}

// tagOf is the tag of m and its form, where object_hook decodes m: m's
// one key where it is a tag of tagForms, or $value where m's two keys are
// $type, which is date, and $value.
func tagOf(m map[string]any) (string, tagForm, bool) {
	switch len(m) {
	case 1:
		for k := range m {
			f, ok := tagForms[k]
			return k, f, ok
		}
	case 2:
		_, hasValue := m["$value"]
		if hasValue && m["$type"] == "date" {
			return "$value", dateForm, true
		}
	}
	return "", tagForm{}, false
}

// isMillis reports whether v is a whole number written without a
// fraction or an exponent, which ParseInt refuses, from minMillis to
// maxMillis.
func isMillis(v any) bool {
	n, _ := v.(json.Number)
	i, err := strconv.ParseInt(string(n), 10, 64)
	return err == nil && i >= minMillis && i <= maxMillis
}

// isTime reports whether v is a string time.fromisoformat takes: ASCII
// with no NUL, as for a .$date's timestamp, and a time after an optional
// T as datetime.fromisoformat reads one (time_fromisoformat).
func isTime(v any) bool {
	s, ok := v.(string)
	if !ok || !isPlainASCII(s) {
		return false
	}
	t := isoText(s)
	start := 0
	if t.at(0) == 'T' {
		start = 1
	}
	return t.time(start)
}

// isScalarList reports whether v is a list whose members are strings,
// numbers, booleans or null, each of which Python's set can hold.
func isScalarList(v any) bool {
	list, ok := v.([]any)
	if !ok {
		return false
	}
	for _, m := range list {
		switch m.(type) {
		case string, json.Number, bool, nil:
		default:
			return false
		}
	}
	return true
}

// isIPv4Interface reports whether v is an IPv4 address of four decimal
// octets without a leading zero, with an optional prefix length of up to
// 32 after a slash.
func isIPv4Interface(v any) bool {
	s, ok := v.(string)
	addr, prefix, hasPrefix := strings.Cut(s, "/")
	if !ok || (hasPrefix && !isPrefix(prefix, 32)) {
		return false
	}
	octets := strings.Split(addr, ".")
	if len(octets) != 4 {
		return false
	}
	for _, o := range octets {
		if !isOctet(o) {
			return false
		}
	}
	return true
}

// isOctet reports whether o is a decimal octet: one to three digits
// without a leading zero, at most 255.
func isOctet(o string) bool {
	n, _ := strconv.Atoi(o)
	return isDigits(o, 3) && (len(o) == 1 || o[0] != '0') && n <= 255
}

// isIPv6Interface reports whether v is an IPv6 address as isIPv6 says,
// with an optional prefix length of up to 128 after a slash.
func isIPv6Interface(v any) bool {
	s, ok := v.(string)
	addr, prefix, hasPrefix := strings.Cut(s, "/")
	return ok && (!hasPrefix || isPrefix(prefix, 128)) && isIPv6(addr)
}

// isIPv6 reports whether s is eight groups of one to four hex digits
// between single colons, or at most seven around one :: that stands for
// the rest. An address with a dotted IPv4 tail or a scope is not taken.
func isIPv6(s string) bool {
	head, tail, double := strings.Cut(s, "::")
	if !double {
		return hextets(s) == 8
	}
	h, t := hextets(head), hextets(tail)
	return h >= 0 && t >= 0 && h+t <= 7
}

// hextets is the count of the groups of one to four hex digits that s
// holds between single colons, 0 for an empty s, or -1 where s is not
// such groups.
func hextets(s string) int {
	if s == "" {
		return 0
	}
	groups := strings.Split(s, ":")
	for _, g := range groups {
		if g == "" || len(g) > 4 || strings.Trim(g, "0123456789abcdefABCDEF") != "" {
			return -1
		}
	}
	return len(groups)
}

// isPrefix reports whether s is a prefix length: one to three ASCII
// digits, at most most.
func isPrefix(s string, most int) bool {
	n, _ := strconv.Atoi(s)
	return isDigits(s, 3) && n <= most
}

// isDateValue reports whether v is a date of three fields between dashes,
// a year of one to four digits and a month and a day of one or two, that
// datetime.date takes.
func isDateValue(v any) bool {
	s, _ := v.(string)
	f := strings.Split(s, "-")
	if len(f) != 3 || !isDigits(f[0], 4) || !isDigits(f[1], 2) || !isDigits(f[2], 2) {
		return false
	}
	year, _ := strconv.Atoi(f[0])
	month, _ := strconv.Atoi(f[1])
	day, _ := strconv.Atoi(f[2])
	return validDate(year, month, day)
}

// isDigits reports whether s is one to most ASCII digits.
func isDigits(s string, most int) bool {
	return s != "" && len(s) <= most && strings.Trim(s, "0123456789") == ""
}
