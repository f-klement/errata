package truenas

import "testing"

// Each case is what CPython 3.13.5's datetime.fromisoformat decides for a
// string, as filters.py:62-65 runs it, with the C function of
// Modules/_datetimemodule.c whose branch decides it. The differential test
// holds isoFormat to the interpreter itself over generated strings; these
// pin the branches by name. Planted breaks: the date's range left
// unchecked; week 53 taken in every year; the time's fields required to
// have colons; the fraction after a third colon refused; a Z with more
// after it taken; the offset bounded at 23:59 instead of a whole day.
func TestISOFormatDecidesAsCPython(t *testing.T) {
	for s, want := range map[string]bool{
		"2024-01-01":                       true,  // parse_isoformat_date
		"20240101T1200":                    true,  // no dashes, no colons
		"2024W01":                          true,  // _find_isoformat_datetime_separator: YYYYWww is 7
		"2020-W53":                         true,  // iso_to_ymd: 2020 starts on a Wednesday and is leap
		"2024-W53-1":                       false, // iso_to_ymd: 2024 has 52 weeks
		"9999-W52-6":                       false, // check_date_args: that day is in year 10000
		"2024-W01-":                        false, // the separator at -1
		"2024-W01-1":                       true,
		"2024-02-29":                       true,
		"2023-02-29":                       false, // check_date_args: days_in_month
		"2024-13-01":                       false,
		"0000-01-01":                       false, // MINYEAR
		"2024-0101":                        false, // a dash after the year, none after the month
		"2024-01-01T":                      false, // a separator with no time after it
		"2024-01-01 12":                    true,  // any character separates
		"2024-01-01T24:00":                 false, // check_time_args
		"2024-01-01T12:60":                 false,
		"2024-01-01T12345678":              true,  // parse_hh_mm_ss_ff: the fields run together, then a fraction
		"2024-01-01T1234567":               false, // an odd digit left over
		"2024-01-01T12:34:56:7":            true,  // a fraction after a third colon
		"2024-01-01T12:34x":                false, // a colon, then another separator
		"2024-01-01T12:00:00,5":            true,
		"2024-01-01T12:00:00.1234567":      true, // digits past the sixth are skipped
		"2024-01-01T12:00Z":                true,
		"2024-01-01T12:00Zx":               false,
		"2024-01-01T12:00+05:99":           true, // an offset's minutes are not bounded
		"2024-01-01T12:00+23:59:59.999999": true,
		"2024-01-01T12:00+24:00":           false, // new_timezone: a whole day
		"2024-01-01T12:00-24:00":           false,
		"2024-01-01T12:00-00:00:00.5":      true, // a zero offset is UTC, whatever its fraction
		"2024-01-01T12+1":                  false,
		"2024-01-01T12+":                   false,
		"2024-W01-1T12":                    true, // dashWeekSeparator: no digit at 10
		"2024-W01-1230":                    true, // a digit at 10: the time starts at 9
		"2024W0112":                        false,
		"2024W0112345":                     true, // weekSeparator: an even count of digits
		"2024W01T12":                       true,
		"2024W017":                         true,
		"2024-Wxx":                         false,
		"2024-W01-x":                       false,
		"2024W0x":                          false,
		"2024-W0110":                       false,
		"2024-01-01T12:":                   false,
		"2024-01-01T12:3":                  false,
		"2024-01-01T1:00":                  false,
		"2024-01-01T12:00:00.":             false,
		"2024-01-01T12:00:00.x":            false,
		"2024-01-01T12:00:00.5x":           false,
		"2024-01-01T12:00+01x":             false,
		"2024-01-01T12:00:00.5Z":           true,
		"2024-01-01T12:00+01:00.5x":        false,
		"0001-W01-1":                       true,
		"9999-W52-5":                       true,
		"2024-W52":                         true,
		"0000-W01":                         false,
		"1900-02-29":                       false, // is_leap: a century
		"2000-02-29":                       true,
		"0001-01-01":                       true,
		"9999-12-31":                       true,
		"2024-00-10":                       false,
		"2024-12-31":                       true,
		"2024-01-00":                       false,
		"2024-04-31":                       false,
		"2024-01-01T00:00+23:59:60":        false, // a whole day of seconds
		"2024-01-01T00:00+23:60":           false,
		"2024-01-01T00:00-23:59:59":        true,
		"2024-01-01T00:00+00:00:01":        true,
	} {
		if got := isoFormat(s); got != want {
			t.Errorf("isoFormat(%q) = %v, want %v", s, got, want)
		}
	}
}

// weekToDate gives the day date.fromisocalendar gives for each week date,
// in years whose first day falls on each side of Thursday, and at both
// ends of the calendar. Planted breaks: week 1 started a week late where
// the year starts on a Thursday; the day counted from 0.
func TestWeekToDateIsCPythonsDay(t *testing.T) {
	for _, c := range [][6]int{
		{2024, 1, 1, 2024, 1, 1},
		{2020, 53, 7, 2021, 1, 3},
		{2026, 1, 1, 2025, 12, 29},
		{2015, 1, 4, 2015, 1, 1},
		{2021, 1, 1, 2021, 1, 4},
		{1, 1, 1, 1, 1, 1},
		{9999, 52, 5, 9999, 12, 31},
		{2009, 53, 7, 2010, 1, 3},
	} {
		y, m, d := weekToDate(c[0], c[1], c[2])
		if y != c[3] || m != c[4] || d != c[5] {
			t.Errorf("weekToDate(%d, %d, %d) = %d-%d-%d, want %d-%d-%d", c[0], c[1], c[2], y, m, d, c[3], c[4], c[5])
		}
	}
}

// Whatever a string holds, isoFormat decides it without a panic, and a
// timestamp it takes opens with a year of four digits and is seven
// characters long at least.
func FuzzISOFormat(f *testing.F) {
	for _, s := range []string{"2024-01-01T12:00:00.5+01:00", "2024W017T12", "2024-W01-1 12:34:56:7", "2024-01-01T12345678Z"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !isPlainASCII(s) {
			t.Skip()
		}
		if isoFormat(s) && (len(s) < 7 || !isDigit(s[0]) || !isDigit(s[1]) || !isDigit(s[2]) || !isDigit(s[3])) {
			t.Errorf("isoFormat(%q) took a timestamp with no year", s)
		}
	})
}
