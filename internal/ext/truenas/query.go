package truenas

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The params of a query method are data in the entry, the object's
// filters and options, and the read sends them as the method's two params
// as the object writes them. They are never part of the method's name:
// the method the read calls is the object's method, one of the list, and
// nothing else.
//
// The load applies the checks the middleware's own validators apply
// before a query runs, so a filter the host would refuse does not load
// rather than leave the rule unknown. They are validate_filters and
// validate_options in src/middlewared/middlewared/api/base/validators/
// filters.py and options.py of github.com/truenas/middleware at tag
// TS-27.0.1, with the operators of filter_ops.py beside them, and the
// types the QueryOptions model of api/v27_0_0/common.py declares, which
// pydantic holds strictly and to 1024 characters a string (BaseModel's
// model_config, api/base/model.py:216-221); each check below names its
// file and line there. A differential test compares the load with those
// validators over generated filters and options (differential_test.go).
//
// The middleware reads the request first with ejson, whose tagged
// objects, such as {"$date": 1700000000000}, a filter's value may hold;
// the load decides them as ejson.go says.
//
// The load is never looser than the middleware over what the differential
// test draws, and stricter in these places, each refused with words the
// differential test knows:
//   - a field is a string that is not empty, where the middleware takes
//     any field ("names no field");
//   - a filter is a list, where the middleware also takes a string of
//     three characters whose middle one is an operator, such as "a=b",
//     and an OR's operand is a list, where it also takes an object whose
//     keys are such strings ("but a string", "its operand is an object");
//   - a .$date's timestamp is ASCII without a NUL ("past ASCII");
//   - the options are those a read takes, of the middleware's eight, and
//     extra and force_sql_filters are not among them ("is none of");
//   - a selected or ordered name is not empty ("names an empty field"),
//     and holds no U+FFFD, which is what Go's JSON decoding makes of a
//     lone surrogate such as \ud800 that pydantic refuses ("holds
//     U+FFFD");
//   - a tagged object is of a form ejson.go names, of the forms the hook
//     takes ("a tagged object the load does not take");
//   - offset and limit are 0 or more, and offset at most 2^53
//     ("which the load does not take").

// operators are the comparisons a filter takes, the keys of opmap
// (filter_ops.py:59-75); each also takes the prefix C, which compares
// without case (filters.py:44-45), except ~ (filters.py:46-47).
var operators = []string{"=", "!=", ">", ">=", "<", "<=", "~", "in", "nin", "rin", "rnin", "^", "!^", "$", "!$"}

// maxFilterDepth bounds how deep OR filters nest: validate_filters checks
// each OR's branches one level deeper (filters.py:32-36) and refuses a
// level past MAX_FILTERS_DEPTH, 3 (filters.py:6 and 20), so a fourth OR
// inside three is refused.
const maxFilterDepth = 3

// timestampOps are the operators a comparison of a .$date takes
// (filters.py:57-58).
var timestampOps = []string{"=", "!=", ">", ">=", "<", "<="}

// maxLimit is the largest limit an option takes, MAX_LIMIT (options.py:3
// and 65-66).
const maxLimit = 10000

// maxOffset is the largest offset the load takes, the largest integer a
// JSON number holds exactly everywhere.
const maxOffset = 1 << 53

// maxName is the most characters a selected or ordered name has: pydantic
// holds every string of the QueryOptions model to str_max_length, 1024
// (model.py:219). A pair of select's names is a list the model does not
// type further, so its names are not bounded.
const maxName = 1024

// options are the query options a read takes, each with its check. The
// middleware's other options are left out: extend and extend_context name
// a method the middleware calls on each row, which would put a method off
// the list in the entry; prefix, extra and force_sql_filters change no
// fact a rule reads.
var options = map[string]func(any) error{
	"select":   checkSelect,
	"order_by": checkOrderBy,
	"count":    checkBool,
	"get":      checkBool,
	"offset":   func(v any) error { return checkWhole(v, maxOffset, "the load does not take") },
	"limit":    func(v any) error { return checkWhole(v, maxLimit, "the middleware refuses (MAX_LIMIT)") },
}

// optionNames are the options' names in order, for a refusal to list.
var optionNames = []string{"count", "get", "limit", "offset", "order_by", "select"}

// checkQuery refuses filters or options on a method that is no query, a
// filters that is no filter list, and options that are no query options
// a read takes.
func checkQuery(s *Spec) error {
	if !isQuery(s.Method) {
		if s.Filters != nil || s.Options != nil {
			return fmt.Errorf("method %s takes no filters or options; only the *.query methods of the list do", s.Method)
		}
		return nil
	}
	if s.Filters != nil {
		v, err := decodeAny(s.Filters)
		if err == nil {
			err = checkFilters(v, "filters", 0)
		}
		if err != nil {
			return fmt.Errorf("the filters of %s are no query filters: %w", s.Method, err)
		}
	}
	if s.Options != nil {
		if err := checkOptions(s.Options); err != nil {
			return fmt.Errorf("the options of %s are no query options a read takes: %w", s.Method, err)
		}
	}
	return nil
}

// decodeAny reads raw, which the object's strict decode has read as JSON
// already, keeping its numbers as they are written.
func decodeAny(raw json.RawMessage) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

// checkFilters refuses v, the filter list at where, unless it is a list
// whose every member is a filter.
func checkFilters(v any, where string, depth int) error {
	list, ok := v.([]any)
	if !ok {
		return fmt.Errorf("%s is no list of filters, such as [[var, =, vm.swappiness]]", where)
	}
	for i, f := range list {
		if err := checkFilter(f, where+"["+strconv.Itoa(i)+"]", depth); err != nil {
			return err
		}
	}
	return nil
}

// checkFilter refuses f, the filter at where, unless it is a comparison
// [field, operator, value] or a disjunction [OR, [branch, ...]].
func checkFilter(f any, where string, depth int) error {
	parts, ok := f.([]any)
	switch {
	case !ok && isString(f):
		return fmt.Errorf("%s is no filter but a string: write [field, operator, value], or [OR, [filter, ...]]", where)
	case ok && len(parts) == 3:
		return checkComparison(parts, where)
	case ok && len(parts) == 2 && parts[0] == "OR":
		return checkOr(parts[1], where, depth+1)
	}
	return fmt.Errorf("%s is no filter: write [field, operator, value], or [OR, [filter, ...]]", where)
}

// checkComparison refuses parts, the comparison at where, unless its field
// is a string that is not empty, its operator one the middleware takes
// (filters.py:43-50), and a .$date compared as checkTimestamp says.
func checkComparison(parts []any, where string) error {
	field, ok := parts[0].(string)
	if !ok || field == "" {
		return fmt.Errorf("%s names no field: its first member must be a field's name, such as var", where)
	}
	op, ok := parts[1].(string)
	if ok && op == "C~" {
		return fmt.Errorf("%s compares with C~, which the middleware refuses: ~ takes no C", where)
	}
	bare := strings.TrimPrefix(op, "C")
	if !ok || !slices.Contains(operators, bare) {
		return fmt.Errorf("%s compares with %v, which is none of %s, or one of them after C", where, parts[1], strings.Join(operators, " "))
	}
	if err := checkTimestamp(parts, field, bare, where); err != nil {
		return err
	}
	return checkTagged(parts[2], where)
}

// isString reports whether v is a string.
func isString(v any) bool {
	_, ok := v.(string)
	return ok
}

// checkTimestamp refuses parts, the comparison at where with op its
// operator without its C, where an operand is a string that ends in
// .$date (filters.py:52-65), unless op is one of timestampOps and the
// other operand may be a timestamp. The other operand is the one
// filters.py:60 picks: the value when the operand is the field, else the
// field.
func checkTimestamp(parts []any, field, op, where string) error {
	for _, operand := range []any{field, parts[2]} {
		s, ok := operand.(string)
		if !ok || !strings.HasSuffix(s, ".$date") {
			continue
		}
		if !slices.Contains(timestampOps, op) {
			return fmt.Errorf("%s compares %s with %s, and a .$date takes only %s", where, s, op, strings.Join(timestampOps, " "))
		}
		other := parts[2]
		if s != field {
			other = field
		}
		if err := checkTimestampValue(other, s, where); err != nil {
			return err
		}
	}
	return nil
}

// checkTimestampValue refuses other, compared at where with date, a
// .$date, unless datetime.fromisoformat takes it (filters.py:62-65), and
// a string with a NUL or a character past ASCII, which isoFormat cannot
// read as the C does.
func checkTimestampValue(other any, date, where string) error {
	ts, ok := other.(string)
	if ok && !isPlainASCII(ts) {
		return fmt.Errorf("%s compares %s with %q, a timestamp with a NUL or a character past ASCII, which the load does not take", where, date, ts)
	}
	if !ok || !isoFormat(ts) {
		return fmt.Errorf("%s compares %s with %v, which is no ISO 8601 timestamp", where, date, other)
	}
	return nil
}

// isPlainASCII reports whether s holds only ASCII and no NUL, the
// timestamps isoFormat reads as the C does. datetime.fromisoformat
// (filters.py:62-65) raises TypeError on a value of another type than a
// string, so that is no timestamp either.
func isPlainASCII(s string) bool {
	for i := range len(s) {
		if s[i] == 0 || s[i] > 0x7f {
			return false
		}
	}
	return true
}

// checkOr refuses branches, the operand of the OR at where, unless it is
// a list that is not empty, each member a filter or a list of filters
// that all hold, nested no deeper than maxFilterDepth.
func checkOr(branches any, where string, depth int) error {
	if depth > maxFilterDepth {
		return fmt.Errorf("%s nests OR deeper than %d", where, maxFilterDepth)
	}
	list, ok := branches.([]any)
	if _, isObject := branches.(map[string]any); isObject {
		return fmt.Errorf("%s writes OR without a list of filters after it: its operand is an object", where)
	}
	if !ok || len(list) == 0 {
		return fmt.Errorf("%s writes OR without a list of filters after it", where)
	}
	for i, b := range list {
		at := where + "[1][" + strconv.Itoa(i) + "]"
		if isConjunction(b) {
			if err := checkFilters(b, at, depth); err != nil {
				return err
			}
			continue
		}
		if err := checkFilter(b, at, depth); err != nil {
			return err
		}
	}
	return nil
}

// isConjunction reports whether b, a branch of an OR, is a list of
// filters rather than one filter: a list that is not empty whose first
// member is itself a list.
func isConjunction(b any) bool {
	list, ok := b.([]any)
	if !ok || len(list) == 0 {
		return false
	}
	_, ok = list[0].([]any)
	return ok
}

// checkOptions refuses raw unless it is an object of the options a read
// takes, each of its form.
func checkOptions(raw json.RawMessage) error {
	v, err := decodeAny(raw)
	if err != nil {
		return err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("options are no mapping, such as {select: [var, value]}")
	}
	for _, name := range sortedKeys(m) {
		check, ok := options[name]
		if !ok {
			return fmt.Errorf("option %s is none of %s", strconv.Quote(name), strings.Join(optionNames, ", "))
		}
		if err := check(m[name]); err != nil {
			return fmt.Errorf("option %s %w", name, err)
		}
	}
	// get asks the middleware for a single row, and it refuses a limit
	// above 1 or an offset with it (options.py:55-58 and 60-63).
	if m["get"] == true {
		if wholeNumber(m["limit"]) > 1 {
			return errors.New("option get takes a limit of 0 or 1: get asks for a single row")
		}
		if wholeNumber(m["offset"]) > 0 {
			return errors.New("option get takes no offset above 0: get asks for a single row")
		}
	}
	return nil
}

// wholeNumber is v, an option checkOptions has taken as a whole number
// from 0 to maxOffset, or 0 where the options leave it out.
func wholeNumber(v any) int64 {
	n, _ := v.(json.Number)
	i, _ := strconv.ParseInt(string(n), 10, 64)
	return i
}

// sortedKeys are m's keys in order, so a refusal names the same option
// on every run.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// errForm is the refusal of an option that is not of form.
func errForm(form string) error { return errors.New("is not of its form: " + form) }

// checkSelect refuses v unless it is a list of fields, each a name or a
// pair of a name and the name to give it (validate_select,
// options.py:8-36), whose names are not empty and, outside a pair, at
// most maxName characters (model.py:219).
func checkSelect(v any) error {
	list, ok := v.([]any)
	if !ok {
		return errForm("a list of fields, each a name or a [name, new name] pair")
	}
	for _, f := range list {
		if err := checkSelected(f); err != nil {
			return err
		}
	}
	return nil
}

// checkSelected refuses f, a member of select, unless it is a name or a
// pair of names, none empty.
func checkSelected(f any) error {
	pair, isPair := f.([]any)
	if isPair && len(pair) == 2 && isString(pair[0]) && isString(pair[1]) {
		if pair[0] == "" || pair[1] == "" {
			return errEmptyName
		}
		return nil
	}
	return checkName(f, "a list of fields, each a name or a [name, new name] pair")
}

// checkOrderBy refuses v unless it is a list of names (validate_order_by,
// options.py:39-47) that are not empty and at most maxName characters.
func checkOrderBy(v any) error {
	list, ok := v.([]any)
	if !ok {
		return errForm("a list of fields' names")
	}
	for _, f := range list {
		if err := checkName(f, "a list of fields' names"); err != nil {
			return err
		}
	}
	return nil
}

// errReplacement refuses a selected or ordered name that holds U+FFFD.
// Go's JSON decoding writes it for a lone surrogate such as \ud800, which
// pydantic refuses in a str, and the load cannot tell the two apart.
var errReplacement = errors.New("names a field that holds U+FFFD, which the load does not take: a lone surrogate such as \\ud800 reads as it, and the middleware refuses that")

// errEmptyName refuses a selected or ordered name that is empty.
var errEmptyName = errors.New("names an empty field, which the load does not take")

// checkName refuses f, a name of select or order_by, unless it is a
// string that is not empty and of at most maxName characters, naming
// form, the option's, where it is no string.
func checkName(f any, form string) error {
	s, ok := f.(string)
	switch {
	case !ok:
		return errForm(form)
	case s == "":
		return errEmptyName
	case strings.ContainsRune(s, '\uFFFD'):
		return errReplacement
	case len([]rune(s)) > maxName:
		return fmt.Errorf("names a field of more than %d characters, which the middleware refuses", maxName)
	}
	return nil
}

// checkBool refuses v unless it is true or false.
func checkBool(v any) error {
	if _, ok := v.(bool); !ok {
		return errForm("true or false")
	}
	return nil
}

// checkWhole refuses v unless it is a whole number, written without a
// fraction or an exponent as pydantic's strict int takes it, from 0 to
// most; above most is a refusal for why.
func checkWhole(v any, most int64, why string) error {
	n, _ := v.(json.Number)
	digits := strings.TrimPrefix(string(n), "-")
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return errForm("a whole number, such as 0 or 10")
	}
	// ParseInt fails only on a number past int64, whose sign then says
	// on which side it lies.
	i, err := strconv.ParseInt(string(n), 10, 64)
	switch {
	case i < 0 || (err != nil && digits != string(n)):
		return fmt.Errorf("is %s, below 0, which the load does not take", n)
	case i > most || err != nil:
		return fmt.Errorf("is %s, above %d, which %s", n, most, why)
	}
	return nil
}

// params are the params the read sends s.Method: for a query, its filters
// and its options, [] and {} where the object writes none; for any other
// method, none.
func (s Spec) params() []any {
	if !isQuery(s.Method) {
		return []any{}
	}
	filters, opts := s.Filters, s.Options
	if filters == nil {
		filters = json.RawMessage(`[]`)
	}
	if opts == nil {
		opts = json.RawMessage(`{}`)
	}
	return []any{filters, opts}
}
