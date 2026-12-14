package rsyslog

import (
	"fmt"
	"strings"
)

// functions are the functions of rainerscript.c's table, which rsyslogd
// looks up by their name as written (strcmp), with the fewest and the
// most arguments each takes. The functions whose arguments rsyslogd checks
// when it loads the config, against a template, a lookup table, a
// statistics bucket or a regular expression's syntax, are left out, so
// errata refuses them: re_match and its kind, exec_template, lookup,
// dyn_inc and percentile_observe. prifilt's selector errata checks as
// rsyslogd does.
var functions = map[string][2]int{
	"strlen": {1, 1}, "getenv": {1, 1}, "num2ipv4": {1, 1}, "int2hex": {1, 1}, "substring": {3, 3},
	"ltrim": {1, 1}, "rtrim": {1, 1}, "tolower": {1, 1}, "cstr": {1, 1}, "cnum": {1, 1},
	"ip42num": {1, 1}, "ipv42num": {1, 1}, "field": {3, 3}, "replace": {3, 3}, "wrap": {2, 3},
	"random": {1, 1}, "format_time": {2, 2}, "parse_time": {1, 1}, "is_time": {1, 2},
	"parse_json": {2, 2}, "get_property": {2, 2}, "script_error": {0, 0},
	"previous_action_suspended": {0, 0}, "prifilt": {1, 1},
}

// checkedFunctions are the functions errata leaves out of functions, for
// the message that refuses them.
var checkedFunctions = map[string]bool{"re_match": true, "re_match_i": true, "re_extract": true, "re_extract_i": true, "exec_template": true, "lookup": true, "dyn_inc": true, "percentile_observe": true}

// The precedence of the binary operators, grammar.y's %left lines: and and
// or bind loosest, then the comparisons, then + - &, then * / %.
var punctPrecedence = map[string]int{"+": 3, "-": 3, "&": 3, "*": 4, "/": 4, "%": 4}

func precedence(t *token) int {
	switch t.kind {
	case tAnd, tOr:
		return 1
	case tCmp:
		return 2
	case tPunct:
		return punctPrecedence[t.text]
	default:
		return 0
	}
}

// expr reads an expression, as grammar.y's expr rule does, and checks
// each variable and function call as rsyslogd does when it builds it.
func (p *parser) expr() error {
	_, err := p.operand(1)
	return err
}

// operand reads an expression as expr does, and returns its token when it
// is a variable, a string or a number alone.
func (p *parser) operand(min int) (*token, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		t, err := p.peek()
		if err != nil {
			return nil, err
		}
		prec := precedence(t)
		if prec == 0 || prec < min {
			return left, nil
		}
		p.take()
		right, err := p.operand(prec + 1)
		if err != nil {
			return nil, err
		}
		if t.kind == tCmp {
			if err := checkPriCompare(left, t, right); err != nil {
				return nil, err
			}
		}
		left = nil
	}
}

// priCompares are the variables whose comparison with a constant
// rsyslogd's optimizer turns into a selector (cnfexprOptimize_CMP_var and
// cnfexprOptimize_CMP_severity_facility), by the name as written, with the
// names its string compares with, nil for a number's.
var priCompares = map[string]map[string]bool{
	"syslogfacility-text": facNames, "syslogseverity-text": priNames,
	"syslogfacility": nil, "syslogseverity": nil,
}

// checkPriCompare refuses what the optimizer reports in a comparison of
// left and right by op: a facility or a severity no name or number names,
// a comparison rsyslogd says always evaluates to false.
func checkPriCompare(left, op, right *token) error {
	if left == nil || right == nil || left.kind != tVar {
		return nil
	}
	names, ok := priCompares[left.text[1:]]
	switch {
	case !ok:
		return nil
	case names != nil:
		return checkPriName(left, op, right, names)
	}
	return checkPriNumber(left, op, right)
}

// checkPriName refuses an equality of a -text variable with a constant
// string that names no facility or severity.
func checkPriName(left, op, right *token, names map[string]bool) error {
	eq := op.text == "==" || op.text == "!=" || op.text == "<>"
	if !eq || right.kind != tString || right.computed || knownName(right.val, names) {
		return nil
	}
	return fmt.Errorf("line %d: compares %s with %q, which names none, and rsyslogd reports the comparison always false", op.line, left.text, right.val)
}

// priTops are the largest facility and severity numbers.
var priTops = map[string]int64{"syslogfacility": 24, "syslogseverity": 7}

// checkPriNumber refuses a comparison of a facility or severity number with
// a number out of its range.
func checkPriNumber(left, op, right *token) error {
	if right.kind != tNumber || !strings.ContainsAny(op.text, "=<>!") {
		return nil
	}
	n, ok := str2num(right.text)
	top := priTops[left.text[1:]]
	if !ok || n < 0 || n > top {
		return fmt.Errorf("line %d: compares %s with %s, out of 0 to %d, and rsyslogd reports the comparison always false", op.line, left.text, right.text, top)
	}
	return nil
}

// unary reads not, a unary minus, or a primary expression, and returns
// the primary's token when it is alone.
func (p *parser) unary() (*token, error) {
	t, err := p.peek()
	if err != nil {
		return nil, err
	}
	if t.kind == tNot || t.kind == tPunct && t.text == "-" {
		p.take()
		_, err := p.unary()
		return nil, err
	}
	return p.primary()
}

// primary reads a parenthesized expression, exists(), a function call, a
// number, a string, a variable or an array of strings, and returns its
// token when it is a number, a string or a variable.
func (p *parser) primary() (*token, error) {
	t, err := p.next()
	if err != nil {
		return nil, err
	}
	switch t.kind {
	case tExists:
		return nil, p.exists()
	case tFunc:
		return nil, p.call(t)
	case tNumber, tString:
		return t, nil
	case tVar:
		return t, checkVar(t)
	case tPunct:
		return nil, p.bracketed(t)
	default:
		return nil, p.unexpected(t)
	}
}

// bracketed reads a parenthesized expression or an array of strings after
// the ( or [ that opens it.
func (p *parser) bracketed(t *token) error {
	switch t.text {
	case "(":
		if err := p.expr(); err != nil {
			return err
		}
		return p.expect(tPunct, ")")
	case "[":
		err := p.list("]", func() error { return p.element(&nv{}) })
		return err
	}
	return p.unexpected(t)
}

// exists reads exists( VAR ), which rsyslogd takes for a variable of the
// message's JSON tree or a local or global variable.
func (p *parser) exists() error {
	if err := p.expect(tPunct, "("); err != nil {
		return err
	}
	t, err := p.next()
	if err != nil {
		return err
	}
	if t.kind != tVar {
		return p.unexpected(t)
	}
	if err := checkVar(t); err != nil {
		return err
	}
	return p.expect(tPunct, ")")
}

// checkVar refuses a variable whose property msgPropDescrFill does not
// know.
func checkVar(t *token) error {
	if !knownProperty(t.text[1:]) {
		return fmt.Errorf("line %d: %s names no property rsyslogd knows", t.line, t.text)
	}
	return nil
}

// call reads a function call's arguments and refuses a function rsyslogd
// does not know by the name as written, or errata does not read, and a
// count of arguments it refuses.
func (p *parser) call(f *token) error {
	args, err := p.args()
	if err != nil {
		return err
	}
	n := len(args)
	arity, ok := functions[f.text]
	switch {
	case strings.HasPrefix(f.text, "re_") && checkedFunctions[f.text]:
		return fmt.Errorf("line %d: rsyslogd compiles the regular expression of %s() with the host's regcomp and refuses one whose syntax it rejects, which errata does not check", f.line, f.text)
	case checkedFunctions[f.text]:
		return fmt.Errorf("line %d: rsyslogd checks the arguments of %s() against what the config defines, which errata does not read", f.line, f.text)
	case !ok:
		return fmt.Errorf("line %d: rsyslogd knows no function %q, as written", f.line, f.text)
	case n < arity[0] || n > arity[1]:
		return fmt.Errorf("line %d: %s() takes %d to %d arguments, not %d", f.line, f.text, arity[0], arity[1], n)
	case f.text == "prifilt":
		return checkPrifilt(f, args[0])
	}
	return nil
}

// checkPrifilt refuses what initFunc_prifilt (rainerscript.c) refuses: an
// argument that is not a constant string, and a selector DecodePRIFilter
// refuses.
func checkPrifilt(f, arg *token) error {
	if arg == nil || arg.kind != tString || arg.computed {
		return fmt.Errorf("line %d: prifilt() takes a constant string, which rsyslogd requires", f.line)
	}
	if err := checkPriFilter(arg.val); err != nil {
		return fmt.Errorf("line %d: prifilt(): %w", f.line, err)
	}
	return nil
}

// args reads ( and the arguments of a call, and returns the token of each
// that is a variable, a string or a number alone, nil for any other.
func (p *parser) args() ([]*token, error) {
	if err := p.expect(tPunct, "("); err != nil {
		return nil, err
	}
	t, err := p.peek()
	if err != nil {
		return nil, err
	}
	if t.punct(")") {
		p.take()
		return nil, nil
	}
	var out []*token
	err = p.list(")", func() error {
		t, err := p.operand(1)
		out = append(out, t)
		return err
	})
	return out, err
}

// list reads items, each by item, separated by commas up to the close
// that ends them.
func (p *parser) list(end string, item func() error) error {
	for {
		if err := item(); err != nil {
			return err
		}
		t, err := p.next()
		if err != nil {
			return err
		}
		if t.punct(end) {
			return nil
		}
		if !t.punct(",") {
			return p.unexpected(t)
		}
	}
}
