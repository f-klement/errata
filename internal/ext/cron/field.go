package cron

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// field is one of the five time fields of a job, as Vixie cron 4.1 and
// cronie read it (entry.c, get_list and get_range): values from lo to hi,
// and in the month and day of week fields a name of three letters in any
// case. starLo and starHi are what busybox crond's * selects
// (crond.c, ParseField): 0 to 31 in the day of month, so its */2 is the
// even days where Vixie's is the odd ones, and 0 to 6 in the day of week.
type field struct {
	name           string
	lo, hi         int
	starLo, starHi int
	names          []string // names[i] is the value lo+i
	example        string
}

var (
	minuteField = field{name: "minute", lo: 0, hi: 59, starLo: 0, starHi: 59}
	hourField   = field{name: "hour", lo: 0, hi: 23, starLo: 0, starHi: 23}
	domField    = field{name: "day of month", lo: 1, hi: 31, starLo: 0, starHi: 31}
	monthField  = field{name: "month", lo: 1, hi: 12, starLo: 1, starHi: 12, example: "jan",
		names: []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}}
	dowField = field{name: "day of week", lo: 0, hi: 7, starLo: 0, starHi: 6, example: "mon",
		names: []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}}
	timeFields = []field{minuteField, hourField, domField, monthField, dowField}
)

// values is what one field selects: as Vixie cron and cronie read it, and
// as busybox crond does. Both are indexed by the value, 0 to 59.
type values struct {
	vixie, busybox [60]bool
	// star is whether the field starts with *, which Vixie cron reads as
	// DOM_STAR or DOW_STAR: such a day field joins the other with and,
	// where busybox asks whether the field selects every value.
	star bool
	// seven is whether an item other than * selects day of week 7, which
	// Vixie cron reads as Sunday and busybox does not.
	seven bool
}

// item is one comma separated part of a field: its first and last value,
// its step, and whether it is *.
type item struct {
	lo, hi, step int
	star         bool
}

// parse reads a field's text. It reads the grammar every cron of the three
// reads alike, and refuses the rest: N/step, which busybox crond reads as
// N and cronie, Vixie cron 4.1 and Debian's cron refuse; cronie's ~; a
// range that ends before it starts, which busybox wraps around and Vixie
// refuses; a value out of the field's range.
func (f field) parse(text string) (values, error) {
	v := values{star: strings.HasPrefix(text, "*")}
	for part := range strings.SplitSeq(text, ",") {
		it, err := f.item(part)
		if err != nil {
			return values{}, fmt.Errorf("the %s field %s: %w", f.name, strconv.Quote(text), err)
		}
		f.mark(&v, it)
	}
	return v, nil
}

// mark sets the values it selects in v, as each cron reads it.
func (f field) mark(v *values, it item) {
	for n := it.lo; n <= it.hi; n += it.step {
		v.vixie[n] = true
		v.seven = v.seven || n == 7 && !it.star
	}
	lo, hi := it.lo, it.hi
	if it.star {
		lo, hi = f.starLo, f.starHi
	}
	for n := lo; n <= hi; n += it.step {
		v.busybox[n] = true
	}
}

// item reads one part of a field: *, a value or a range, each with a step
// after a /, but for a lone value.
func (f field) item(part string) (item, error) {
	base, stepText, stepped := strings.Cut(part, "/")
	it := item{step: 1}
	if stepped {
		n, err := step(stepText)
		if err != nil {
			return item{}, err
		}
		it.step = n
	}
	if base == "*" {
		it.lo, it.hi, it.star = f.lo, f.hi, true
		return it, nil
	}
	return f.rangeItem(it, base, stepText, stepped)
}

// rangeItem reads base, a value or a range, into it.
func (f field) rangeItem(it item, base, stepText string, stepped bool) (item, error) {
	first, last, ranged := strings.Cut(base, "-")
	var err error
	if it.lo, err = f.value(first); err != nil {
		return item{}, err
	}
	if !ranged {
		if stepped {
			return item{}, fmt.Errorf("%s has a step and no range: busybox crond reads it as %s alone, and cronie, Vixie cron 4.1 and Debian's cron refuse it; write the range, such as %s-%d/%s", strconv.Quote(base+"/"+stepText), base, base, f.hi, stepText)
		}
		it.hi = it.lo
		return it, nil
	}
	if it.hi, err = f.value(last); err != nil {
		return item{}, err
	}
	if it.hi < it.lo {
		return item{}, fmt.Errorf("the range %s ends before it starts: busybox crond wraps it around and Vixie cron refuses it", strconv.Quote(base))
	}
	return it, nil
}

// value reads one value of the field: a number of one or two digits in
// its range, or a name.
func (f field) value(text string) (int, error) {
	if i := slices.Index(f.names, strings.ToLower(text)); i >= 0 {
		return f.lo + i, nil
	}
	n, ok := number(text)
	if !ok || n < f.lo || n > f.hi {
		if f.names != nil {
			return 0, fmt.Errorf("%s is no number from %d to %d nor a name such as %s", strconv.Quote(text), f.lo, f.hi, f.example)
		}
		return 0, fmt.Errorf("%s is no number from %d to %d", strconv.Quote(text), f.lo, f.hi)
	}
	return n, nil
}

// step reads a step: a number of one or two digits, above 0.
func step(text string) (int, error) {
	n, ok := number(text)
	if !ok || n < 1 {
		return 0, fmt.Errorf("the step %s is no number from 1 to 99", strconv.Quote(text))
	}
	return n, nil
}

// number reads text when it is one or two ASCII digits, and nothing else:
// no sign, which strconv.Atoi would take and cron does not.
func number(text string) (int, bool) {
	if len(text) == 0 || len(text) > 2 || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	n, _ := strconv.Atoi(text)
	return n, true
}

// daysAgree reports whether Vixie cron and busybox crond run a job of the
// day of month dom and day of week dow on the same days. Vixie runs it on
// a day either field selects, unless one of them starts with *, when both
// must (cron.c, find_jobs). busybox runs it on a day either selects, after
// it empties a field that selects every value when the other does not
// (crond.c, FixDayDow).
func daysAgree(dom, dow values) bool {
	usedDom := slices.Contains(dom.busybox[:32], false)
	usedDow := slices.Contains(dow.busybox[:7], false)
	for d := 1; d <= 31; d++ {
		for w := range 7 {
			if vixieDay(dom, dow, d, w) != busyboxDay(dom, dow, usedDom, usedDow, d, w) {
				return false
			}
		}
	}
	return true
}

// vixieDay reports whether Vixie cron runs a job on day of month d and day
// of week w. Vixie also runs it on Sunday for day of week 7, but 7 only
// comes here through *, which selects 0 too, since daysInBusybox refuses
// it written out first.
func vixieDay(dom, dow values, d, w int) bool {
	vd, vw := dom.vixie[d], dow.vixie[w]
	if dom.star || dow.star {
		return vd && vw
	}
	return vd || vw
}

// busyboxDay reports whether busybox crond runs a job on day of month d
// and day of week w, given which of the two fields it counts as used.
func busyboxDay(dom, dow values, usedDom, usedDow bool, d, w int) bool {
	switch {
	case usedDom && !usedDow:
		return dom.busybox[d]
	case usedDow && !usedDom:
		return dow.busybox[w]
	}
	return dom.busybox[d] || dow.busybox[w]
}
