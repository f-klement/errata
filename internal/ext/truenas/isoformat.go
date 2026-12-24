package truenas

import "time"

// isoFormat reports whether datetime.fromisoformat takes s, as CPython
// 3.13's C implementation decides: datetime_fromisoformat and the
// functions it calls in Modules/_datetimemodule.c at tag v3.13.5, which
// filters.py:62-65 runs on the other operand of a .$date comparison. The
// port keeps the C's own quirks, which the differential test holds it to
// (differential_test.go): the time's fields may run together, a fraction
// may follow a third colon, and a time zone's minutes and seconds are not
// bounded, only the whole offset.
//
// s is ASCII with no NUL here; checkTimestamp refuses any other first. The
// C reads its string as UTF-8 that ends in a NUL, so a NUL or a character
// past ASCII moves what it reads, and a lone surrogate, which Go's JSON
// decoder turns into U+FFFD, would read as another string here than there.
func isoFormat(s string) bool {
	t := isoText(s)
	if len(t) < 7 {
		return false
	}
	sep := t.separator()
	year, month, day, ok := t.date(sep)
	if !ok || !validDate(year, month, day) {
		return false
	}
	return len(t) <= sep || t.time(sep+1)
}

// isoText is a timestamp as the C reads it: a byte past the end reads as
// the NUL that ends a C string.
type isoText string

// at is the byte at i, or 0 past the end.
func (t isoText) at(i int) byte {
	if i < len(t) {
		return t[i]
	}
	return 0
}

// isDigit reports whether c is an ASCII digit (is_digit).
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// digits reads n digits from i (parse_digits): their value and the index
// after them, or false where one is no digit.
func (t isoText) digits(i, n int) (int, int, bool) {
	v := 0
	for k := range n {
		c := t.at(i + k)
		if !isDigit(c) {
			return 0, 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, i + n, true
}

// separator is where the date ends and the separator before the time
// stands (_find_isoformat_datetime_separator). Where the C gives -1,
// YYYY-Www- alone, this gives 10, as for YYYY-Www-D: the C reads that
// date's day as the NUL either way, and refuses it.
func (t isoText) separator() int {
	switch {
	case len(t) == 7:
		return 7
	case t[4] == '-' && t[5] == 'W':
		return t.dashWeekSeparator()
	case t[4] == '-':
		return 10
	case t[4] == 'W':
		return t.weekSeparator()
	}
	return 8
}

// dashWeekSeparator is the separator of YYYY-Www or YYYY-Www-D. A digit
// at 10 reads as the time's, after a dash at 8.
func (t isoText) dashWeekSeparator() int {
	n := len(t)
	switch {
	case n <= 8 || t[8] != '-':
		return 8
	case n > 10 && isDigit(t[10]):
		return 8
	}
	return 10
}

// weekSeparator is the separator of YYYYWww or YYYYWwwD: where the digits
// after the week end, below 9, or else by whether their count is odd, as
// the time's digits come in pairs.
func (t isoText) weekSeparator() int {
	idx := 7
	for idx < len(t) && isDigit(t[idx]) {
		idx++
	}
	switch {
	case idx < 9:
		return idx
	case idx%2 == 0:
		return 7
	}
	return 8
}

// date reads the date that ends at limit, a calendar date or an ISO week
// date (parse_isoformat_date), as a year, a month and a day not yet
// checked for range, except a week date's, which iso_to_ymd checks.
func (t isoText) date(limit int) (int, int, int, bool) {
	year, p, ok := t.digits(0, 4)
	if !ok {
		return 0, 0, 0, false
	}
	dash := t.at(p) == '-'
	if dash {
		p++
	}
	if t.at(p) == 'W' {
		return t.weekDate(year, p+1, limit, dash)
	}
	month, p, ok := t.digits(p, 2)
	if !ok {
		return 0, 0, 0, false
	}
	if dash {
		if t.at(p) != '-' {
			return 0, 0, 0, false
		}
		p++
	}
	day, _, ok := t.digits(p, 2)
	return year, month, day, ok
}

// weekDate reads the week and the day of an ISO week date from p, after
// its W, and converts it to a calendar date (iso_to_ymd).
func (t isoText) weekDate(year, p, limit int, dash bool) (int, int, int, bool) {
	week, p, ok := t.digits(p, 2)
	if !ok {
		return 0, 0, 0, false
	}
	day, ok := t.weekDay(p, limit, dash)
	if !ok || year == 0 || !hasWeek(year, week) {
		return 0, 0, 0, false
	}
	y, m, d := weekToDate(year, week, day)
	return y, m, d, true
}

// weekDay reads the day of a week date at p, 1 where the date ends
// before it, and reports whether it is a day from 1 to 7.
func (t isoText) weekDay(p, limit int, dash bool) (int, bool) {
	if p >= limit {
		return 1, true
	}
	if dash {
		if t.at(p) != '-' {
			return 0, false
		}
		p++
	}
	day, _, ok := t.digits(p, 1)
	return day, ok && day >= 1 && day <= 7
}

// weekToDate is the calendar date of day of week in year: week 1 starts
// on the Monday of the week that holds the year's first Thursday.
func weekToDate(year, week, day int) (int, int, int) {
	jan1 := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	first := (int(jan1.Weekday()) + 6) % 7 // Monday is 0
	monday := 1 - first
	if first > 3 {
		monday += 7
	}
	d := time.Date(year, time.January, monday+(week-1)*7+day-1, 0, 0, 0, 0, time.UTC)
	return d.Year(), int(d.Month()), d.Day()
}

// hasWeek reports whether year has an ISO week week: 1 to 52, and 53 in a
// year that starts on a Thursday, or on a Wednesday in a leap year.
func hasWeek(year, week int) bool {
	if week >= 1 && week <= 52 {
		return true
	}
	if week != 53 {
		return false
	}
	first := (int(time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC).Weekday()) + 6) % 7
	return first == 3 || (first == 2 && isLeap(year))
}

// isLeap reports whether year is a leap year of the Gregorian calendar.
func isLeap(year int) bool {
	return year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

// validDate reports whether year, month and day name a day from 1 to 9999
// (check_date_args).
func validDate(year, month, day int) bool {
	if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 {
		return false
	}
	days := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
	if month == 2 && isLeap(year) {
		days = 29
	}
	return day <= days
}

// time reports whether the text from p to the end is a time the C takes,
// with an optional time zone (parse_isoformat_time, then the range checks
// of check_time_args and new_timezone).
func (t isoText) time(p int) bool {
	end := len(t)
	tz := t.zoneStart(p)
	clock, how := t.clock(p, tz)
	switch {
	case how == unread || !validClock(clock):
		return false
	case tz == end:
		return how == atEnd
	case t.at(tz) == 'Z':
		return t.at(tz+1) == 0
	}
	return t.validOffset(tz)
}

// zoneStart is the index of the first Z, + or - from p, or the end where
// none follows; for an empty time, one past it, as the C's loop leaves it.
func (t isoText) zoneStart(p int) int {
	tz := p
	for {
		if c := t.at(tz); c == 'Z' || c == '+' || c == '-' {
			return tz
		}
		tz++
		if tz >= len(t) {
			return tz
		}
	}
}

// validClock reports whether hours, minutes and seconds are in range
// (check_time_args).
func validClock(v [3]int) bool {
	return v[0] <= 23 && v[1] <= 59 && v[2] <= 59
}

// validOffset reports whether the offset after its sign at tz reads whole
// and is less than a day (new_timezone). The bound is the same either
// way, so the sign does not count, nor does the fraction, which is below a
// second: an offset is within the bound when its whole seconds are. An
// offset of 0 is UTC.
func (t isoText) validOffset(tz int) bool {
	off, how := t.clock(tz+1, len(t))
	return how == atEnd && off[0]*3600+off[1]*60+off[2] < 86400
}

// clockEnd is how reading a time's fields ended, the C's status.
type clockEnd int

const (
	atEnd    clockEnd = iota // nothing follows the fields: the C's 0
	trailing                 // a byte other than the NUL follows: the C's 1
	unread                   // the fields cannot be read: below 0
)

// The ways a field of a time can end, for fieldEnd.
const (
	nextField    = iota // another field follows
	fraction            // a fraction follows
	badSeparator        // the separator differs from the first
)

// clock reads hours, minutes and seconds from p, the fields before end,
// and a fraction after them (parse_hh_mm_ss_ff). Fields it does not reach
// are 0. The fraction's value is not kept: no check reads it.
func (t isoText) clock(p, end int) ([3]int, clockEnd) {
	var v [3]int
	colon := true
	for i := range 3 {
		n, next, ok := t.digits(p, 2)
		if !ok {
			return v, unread
		}
		v[i] = n
		c := t.at(next)
		p = next + 1
		if i == 0 {
			colon = c == ':'
		}
		if p >= end {
			return v, followed(c)
		}
		after, how := fieldEnd(c, colon, p)
		if how == badSeparator {
			return v, unread
		}
		p = after
		if how == fraction {
			break
		}
	}
	return v, t.fraction(p, end)
}

// followed is how the fields end where c follows them: trailing unless c
// is the NUL.
func followed(c byte) clockEnd {
	if c != 0 {
		return trailing
	}
	return atEnd
}

// fieldEnd decides what c, the byte after a field, starts, with colon
// whether the first field was followed by a colon, and p the index after
// c: the next field (at p, or at c where fields run together), a fraction
// at p, or a refusal.
func fieldEnd(c byte, colon bool, p int) (int, int) {
	switch {
	case colon && c == ':':
		return p, nextField
	case c == '.' || c == ',':
		return p, fraction
	case !colon:
		return p - 1, nextField
	}
	return p, badSeparator
}

// fraction reads up to six digits of a fraction from p before end, all
// of them digits, skips any digits after them, and says what follows.
func (t isoText) fraction(p, end int) clockEnd {
	_, next, ok := t.digits(p, min(end-p, 6))
	if !ok {
		return unread
	}
	for isDigit(t.at(next)) {
		next++
	}
	return followed(t.at(next))
}
