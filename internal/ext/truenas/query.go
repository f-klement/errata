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
// TS-27.0.1, with the operators of filter_ops.py beside them; each check
// below names its file and line there. The load is stricter in two
// places: a field or a selected name is not empty, and offset and limit
// are 0 or more. It is looser in one: of a .$date comparison's timestamp
// it checks only what every ISO 8601 date has (mayBeTimestamp).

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

// options are the query options a read takes, each with its check. The
// middleware's other options are left out: extend and extend_context name
// a method the middleware calls on each row, which would put a method off
// the list in the entry; prefix, extra and force_sql_filters change no
// fact a rule reads.
var options = map[string]func(any) bool{
	"select":   isSelect,
	"order_by": isStrings,
	"count":    isBool,
	"get":      isBool,
	"offset":   func(v any) bool { return isInt(v, 0, 1<<53) },
	"limit":    func(v any) bool { return isInt(v, 0, maxLimit) },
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
	return checkTimestamp(parts, field, bare, where)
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
		if !mayBeTimestamp(other) {
			return fmt.Errorf("%s compares %s with %v, which is no ISO 8601 timestamp", where, s, other)
		}
	}
	return nil
}

// mayBeTimestamp reports whether v may be a timestamp that
// datetime.fromisoformat reads (filters.py:62-65): a string of seven
// characters or more whose first four are digits, as every ISO 8601 date
// opens with its year. A value of another type reads here as "", which is
// refused, as fromisoformat raises TypeError on it. Whether the rest is
// ISO 8601 the host decides.
func mayBeTimestamp(v any) bool {
	s, _ := v.(string)
	if len([]rune(s)) < 7 {
		return false
	}
	for _, c := range s[:4] {
		if c < '0' || c > '9' {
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
		if !check(m[name]) {
			return fmt.Errorf("option %s is not of its form: %s", name, optionForm[name])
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

// wholeNumber is v, an option checkOptions has read as a whole number, or
// 0 where the options leave it out.
func wholeNumber(v any) int64 {
	n, _ := v.(json.Number)
	i, _ := strconv.ParseInt(string(n), 10, 64)
	return i
}

// optionForm says the form of each option, for its refusal.
var optionForm = map[string]string{
	"select":   "a list of fields, each a name or a [name, new name] pair",
	"order_by": "a list of fields' names",
	"count":    "true or false",
	"get":      "true or false",
	"offset":   "a whole number, 0 or more",
	"limit":    "a whole number from 0 to " + strconv.Itoa(maxLimit),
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

// isSelect reports whether v is a list of fields, each a name or a pair
// of a name and the name to give it.
// (validate_select, options.py:8-36).
func isSelect(v any) bool {
	list, ok := v.([]any)
	if !ok {
		return false
	}
	for _, f := range list {
		pair, isPair := f.([]any)
		if isPair && len(pair) == 2 && isStrings(pair) {
			continue
		}
		if s, ok := f.(string); !ok || s == "" {
			return false
		}
	}
	return true
}

// isStrings reports whether v is a list of strings, none empty. It is
// order_by's check (validate_order_by, options.py:39-47).
func isStrings(v any) bool {
	list, ok := v.([]any)
	if !ok {
		return false
	}
	for _, s := range list {
		if str, ok := s.(string); !ok || str == "" {
			return false
		}
	}
	return true
}

// isBool reports whether v is true or false.
func isBool(v any) bool {
	_, ok := v.(bool)
	return ok
}

// isInt reports whether v is a whole number from least to most.
func isInt(v any, least, most int64) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	i, err := strconv.ParseInt(string(n), 10, 64)
	return err == nil && i >= least && i <= most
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
