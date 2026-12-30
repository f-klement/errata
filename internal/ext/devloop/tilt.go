package devloop

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/bazel-contrib/buildtools/v10/build"

	"github.com/f-klement/errata/internal/ext/bazel"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// signatures are the parameters of the Tilt functions the plugin knows,
// in order, as Tilt 0.38.0's starlark.UnpackArgs calls list them, so an
// argument passed by position is read as the parameter it fills.
var signatures = map[string][]string{
	"docker_build": {"ref", "context", "build_args", "dockerfile", "dockerfile_contents", "cache", "live_update",
		"match_in_env_vars", "ignore", "only", "entrypoint", "container_args", "target", "ssh", "secret", "network",
		"extra_tag", "cache_from", "pull", "platform", "extra_hosts"},
	"custom_build": {"ref", "command", "deps", "tag", "disable_push", "skips_local_docker", "live_update",
		"match_in_env_vars", "ignore", "entrypoint", "container_args", "command_bat_val", "outputs_image_ref_to",
		"command_bat", "image_deps", "env", "dir"},
	"k8s_yaml": {"yaml", "allow_duplicates"},
	"helm":     {"paths", "name", "namespace", "values", "set", "kube_version", "skip_crds"},
	"k8s_resource": {"workload", "new_name", "port_forwards", "extra_pod_selectors", "trigger_mode", "resource_deps",
		"objects", "auto_init", "pod_readiness", "links", "labels", "discovery_strategy"},
}

// helperSignatures are the parameters of Tilt 0.38.0's helper calls whose
// values the functions of signatures take, in order: the live update
// steps of a live_update, a port_forward of port_forwards and a link of
// links. Their literal arguments are held to Tilt as those of signatures
// are, but no spec reads them.
var helperSignatures = map[string][]string{
	"sync": {"local_path", "remote_path"}, "run": {"cmd", "trigger", "echo_off"}, "fall_back_on": {"paths"},
	"initial_sync": {}, "restart_container": {},
	"port_forward": {"local_port", "container_port", "name", "link_path", "host"}, "link": {"url", "name"},
}

// tiltParams is the parameters of name, one of signatures or of
// helperSignatures, and whether it is one.
func tiltParams(name string) ([]string, bool) {
	if params, ok := signatures[name]; ok {
		return params, true
	}
	params, ok := helperSignatures[name]
	return params, ok
}

// required is how many of the first parameters of each of signatures and
// helperSignatures a call must pass, as Tilt's unpackArgs calls mark the
// rest optional.
var required = map[string]int{"docker_build": 2, "custom_build": 3, "k8s_yaml": 1, "helm": 1, "k8s_resource": 0,
	"sync": 2, "run": 1, "fall_back_on": 1, "port_forward": 1, "link": 1}

// noneRefused are the parameters of each of signatures and
// helperSignatures that Tilt 0.38.0
// refuses a None for, as its unpackArgs reads it: one whose variable
// cannot hold None, or one Tilt then refuses as it reads it. Tilt takes a
// None for any other parameter as the parameter left out. The corpus
// testdata/oracle/tilt-args.json holds them to Tilt's answers.
var noneRefused = map[string][]string{
	"docker_build": {"ref", "context", "dockerfile_contents", "match_in_env_vars", "entrypoint", "container_args",
		"target", "network", "pull", "platform"},
	"custom_build": {"ref", "command", "tag", "disable_push", "skips_local_docker", "match_in_env_vars", "entrypoint",
		"container_args", "outputs_image_ref_to"},
	"k8s_yaml": {"yaml", "allow_duplicates"},
	"helm":     {"paths", "name", "namespace", "kube_version", "skip_crds"},
	"k8s_resource": {"workload", "new_name", "extra_pod_selectors", "trigger_mode", "resource_deps", "objects",
		"pod_readiness", "discovery_strategy"},
	"sync":         {"local_path", "remote_path"},
	"run":          {"cmd", "echo_off"},
	"port_forward": {"local_port", "container_port", "name", "link_path", "host"},
	"link":         {"url", "name"},
}

// imageCalls are the calls whose ref is an image a Tiltfile builds.
var imageCalls = []string{"docker_build", "custom_build"}

// constants are the names Starlark holds a constant under, which a file may
// still bind to something else.
var constants = []string{"True", "False", "None"}

// tiltRead is one Tiltfile's read: the file, the spec's call and arg, the
// names the file binds, and the first error, after which it adds nothing.
type tiltRead struct {
	s     spec
	f     wire.File
	line  func(int) int
	bound map[string]bool
	out   *output
	err   error
	// failing holds when the file may stop where it runs, at a fail() or a
	// second call of one image ref that may not run, so no value of it is
	// literal; images are the calls of each image ref.
	failing bool
	images  map[string][]imageCall
}

// imageCall is a call of docker_build or custom_build, and whether it runs
// once each time Tilt reads the file.
type imageCall struct {
	call *build.CallExpr
	sure bool
}

// readTilt adds what s selects in the Tiltfile f to out: the arg of each
// call of the spec's name, or with list: images the ref of each
// docker_build and custom_build. A file that does not parse, holds what
// Starlark refuses, or loads or includes a file of the repository the
// request does not hold (all) is an error.
func (s spec) readTilt(f wire.File, all []wire.File, out *output) error {
	parsed, line, err := bazel.Parse(f, out.limit)
	if err != nil {
		return err
	}
	r := &tiltRead{s: s, f: f, line: line, bound: map[string]bool{}, out: out,
		images: map[string][]imageCall{}}
	build.Walk(parsed, r.check)
	if r.err == nil {
		build.Walk(parsed, r.runs)
		r.collisions()
	}
	if r.err != nil {
		return r.err
	}
	build.Walk(parsed, func(x build.Expr, stk []build.Expr) { r.node(x, stk, all) })
	return r.err
}

// check notes the names the file binds, and refuses what Starlark refuses
// of what buildtools reads: set literals, type syntax, the operators is
// and is not, comparisons chained without parentheses, and a keyword
// argument passed twice.
func (r *tiltRead) check(x build.Expr, stk []build.Expr) {
	if r.err != nil {
		return
	}
	switch x := x.(type) {
	case *build.Ident:
		if binds(x, stk) {
			r.bound[x.Name] = true
		}
	case *build.DefStmt:
		r.bound[x.Name] = true
	case *build.SetExpr, *build.TypedIdent, *build.TypeAppExpr, *build.EllipsisExpr, *build.TypeAliasStmt:
		r.fail(x, "Starlark refuses a set literal and type syntax")
	case *build.BinaryExpr:
		r.comparison(x)
	case *build.CallExpr:
		r.keywords(x)
	default:
		r.checkLiteral(x)
	}
}

// checkLiteral refuses a literal Starlark refuses: a string with an
// escape it does not read, and a number its grammar does not take.
func (r *tiltRead) checkLiteral(x build.Expr) {
	switch x := x.(type) {
	case *build.StringExpr:
		if why := escapeError(x.Token); why != "" {
			r.fail(x, "Starlark refuses the string %s: %s", x.Token, why)
		}
	case *build.LiteralExpr:
		if why := r.numberError(x); why != "" {
			r.fail(x, "Starlark refuses the number %s, %s", x.Token, why)
		}
	}
}

// numberError is why Starlark refuses the number x, or "". buildtools
// joins a float of the tokens 1, . and 5 wherever they stand, so 1 .5 is
// one number to it and two to Starlark, which the file's text tells apart.
func (r *tiltRead) numberError(x *build.LiteralExpr) string {
	start, end := x.Span()
	if string(r.f.Data[start.Byte:end.Byte]) != x.Token {
		return "written as two tokens"
	}
	return numberError(x.Token)
}

// numberError is why go.starlark.net's scanner refuses the number token,
// or "". buildtools takes any run of letters, digits and _ that starts
// with a digit as a number, so a token the scanner ends early, such as
// 1_0, 1j or 0b2, is refused here. Starlark reads the rest as a second
// token or refuses it. It refuses the file for most such tokens, but reads
// a number glued to the keyword after it, as `1in [1]` and `1not in [2]`;
// refusing those too is the safe direction, since the plugin then gives
// no value where Tilt reads one, rather than a value Tilt never reads.
func numberError(token string) string {
	n, float := scanNumber(token)
	switch {
	case n < len(token):
		return "which its grammar of numbers ends before " + token[n:]
	case !float:
		return intError(token)
	}
	if _, err := strconv.ParseFloat(token, 64); err != nil {
		return "a float with no digits in its exponent, or past the largest float64"
	}
	return ""
}

// scanNumber is the length of the number at the start of token as
// go.starlark.net's scanner reads it, and whether it is a float: a 0x, 0o
// or 0b int takes the digits of its base and nothing after them, and any
// other number takes decimal digits, a fraction and an exponent.
func scanNumber(token string) (int, bool) {
	if basePrefix(token) {
		return digitsEnd(token, 2, baseDigits[token[1]|0x20]), false
	}
	i, float := digitsEnd(token, 0, decimalDigits), false
	if i < len(token) && token[i] == '.' {
		i, float = digitsEnd(token, i+1, decimalDigits), true
	}
	if i < len(token) && (token[i] == 'e' || token[i] == 'E') {
		i, float = exponentEnd(token, i+1), true
	}
	return i, float
}

// decimalDigits and baseDigits are the digits of each base a number token
// is written in; baseDigits is keyed by the lower case letter of the prefix.
const decimalDigits = "0123456789"

var baseDigits = map[byte]string{'x': "0123456789abcdefABCDEF", 'o': "01234567", 'b': "01"}

// basePrefix reports whether token starts 0x, 0o or 0b, in either case.
func basePrefix(token string) bool {
	return len(token) > 1 && token[0] == '0' && baseDigits[token[1]|0x20] != ""
}

// digitsEnd is the index of the first byte of token from i on that is not
// one of digits.
func digitsEnd(token string, i int, digits string) int {
	for i < len(token) && strings.IndexByte(digits, token[i]) >= 0 {
		i++
	}
	return i
}

// exponentEnd is the index after the exponent whose sign or first digit
// is at byte i of token.
func exponentEnd(token string, i int) int {
	if i < len(token) && (token[i] == '+' || token[i] == '-') {
		i++
	}
	return digitsEnd(token, i, decimalDigits)
}

// intError is why Starlark refuses the int token, all digits of its base,
// or "": a 0x, 0o or 0b with no digit after it, an octal or binary int
// past 2^63-1, which the scanner reads into an int64 where it reads a hex
// or decimal one of any size, and a decimal int of two digits or more
// that starts with 0 and is not all zeros.
func intError(token string) string {
	switch {
	case basePrefix(token) && len(token) == 2:
		return "a base prefix with no digit after it"
	case basePrefix(token) && token[1]|0x20 != 'x':
		return bigOctalError(token)
	case basePrefix(token), len(token) < 2 || token[0] != '0', strings.Trim(token, "0") == "":
		return ""
	case strings.Trim(token, "01234567") == "":
		return "an obsolete form of octal; write 0o"
	}
	return "a decimal int that starts with 0"
}

// bigOctalError is intError's answer for token, a 0o or 0b int with
// digits.
func bigOctalError(token string) string {
	base := 8
	if token[1]|0x20 == 'b' {
		base = 2
	}
	if _, err := strconv.ParseInt(token[2:], base, 64); err != nil {
		return "an int past 2^63-1, which Starlark takes only in hex or decimal"
	}
	return ""
}

// escapeError is why Starlark refuses the escapes of the string literal
// token, or "" when it reads them: an escape it does not know, and an
// octal or \x escape past 127, which a string cannot hold as one byte.
// buildtools has refused a \x escape of fewer than two digits and a \u or
// \U escape of a surrogate or past U+10FFFF already, as Starlark does. A
// raw string has no escapes.
func escapeError(token string) string {
	if strings.HasPrefix(token, "r") {
		return ""
	}
	for i := 0; i < len(token)-1; i++ {
		if token[i] != '\\' {
			continue
		}
		why, next := escapeAt(token, i+1)
		if why != "" {
			return why
		}
		i = next - 1
	}
	return ""
}

// escapeAt is why Starlark refuses the escape whose letter is at byte i
// of token, or "", and the byte after the escape.
func escapeAt(token string, i int) (string, int) {
	c := token[i]
	switch {
	case strings.IndexByte("abfnrtvuU\\'\"\n", c) >= 0:
		return "", i + 1
	case c == 'x' && token[i+1] < '8':
		return "", i + 1
	case c == 'x':
		return "a \\x escape past 127, which a string cannot hold as one byte", i + 1
	case isOctal(c):
		return octalEscape(token, i)
	}
	return fmt.Sprintf("the escape \\%c, which it does not know", c), i + 1
}

// octalEscape is why Starlark refuses the octal escape whose first digit
// is at byte i of token, or "", and the byte after it: the escape takes up
// to three digits, and a code past 127 is no byte a string holds as one
// character.
func octalEscape(token string, i int) (string, int) {
	end := i + 1
	for end < len(token) && end < i+3 && isOctal(token[end]) {
		end++
	}
	if code, _ := strconv.ParseUint(token[i:end], 8, 16); code > 0x7f {
		return "an octal escape past 127, which a string cannot hold as one byte", end
	}
	return "", end
}

// isOctal reports whether c is an octal digit.
func isOctal(c byte) bool { return c >= '0' && c <= '7' }

// binds reports whether id, whose ancestors are stk, is a name the file
// binds: an assignment's or a for's target, in a tuple, a list or
// parentheses too, a load's name, or a def's or a lambda's parameter.
func binds(id *build.Ident, stk []build.Expr) bool {
	var child build.Expr = id
	for i := len(stk) - 1; i >= 0; i-- {
		switch p := stk[i].(type) {
		case *build.TupleExpr, *build.ListExpr, *build.ParenExpr:
			child = p
			continue
		case *build.AssignExpr:
			return p.LHS == child
		case *build.ForStmt:
			return p.Vars == child
		case *build.ForClause:
			return p.Vars == child
		case *build.LoadStmt, *build.DefStmt, *build.LambdaExpr, *build.Function:
			return true
		}
		return false
	}
	return false
}

// comparisons are the operators Starlark does not chain.
var comparisons = []string{"==", "!=", "<", ">", "<=", ">=", "in", "not in"}

// comparison refuses is and is not, and a comparison whose operand is a
// comparison written without parentheses.
func (r *tiltRead) comparison(x *build.BinaryExpr) {
	if x.Op == "is" || x.Op == "is not" {
		r.fail(x, "Starlark has no operator %s", x.Op)
		return
	}
	if !slices.Contains(comparisons, x.Op) {
		return
	}
	for _, operand := range []build.Expr{x.X, x.Y} {
		if o, ok := operand.(*build.BinaryExpr); ok && slices.Contains(comparisons, o.Op) {
			r.fail(x, "Starlark refuses a comparison chained without parentheses")
		}
	}
}

// keywords refuses a call whose arguments Starlark refuses: a keyword
// argument passed twice, a positional one after a keyword or a *args, a
// keyword one after a *args, and anything after a **kwargs, or a second
// *args.
func (r *tiltRead) keywords(call *build.CallExpr) {
	var o argOrder
	for _, arg := range call.List {
		if why := o.next(arg); why != "" {
			r.fail(arg, "%s", why)
		}
	}
}

// argOrder is what the arguments of a call so far have passed: the
// keywords, and whether a keyword, a *args or a **kwargs came yet.
type argOrder struct {
	seen                  []string
	named, star, starStar bool
}

// next takes the next argument, arg, and says why Starlark refuses it
// there, or "".
func (o *argOrder) next(arg build.Expr) string {
	name, keyword := keywordName(arg)
	op := spreadOp(arg)
	why := o.refusal(name, keyword, op)
	o.seen = append(o.seen, name)
	o.named = o.named || keyword
	o.star = o.star || op == "*"
	o.starStar = o.starStar || op == "**"
	return why
}

// refusal is why Starlark refuses an argument passed by the keyword name,
// when keyword holds, or spread by op, after the arguments o has seen.
func (o *argOrder) refusal(name string, keyword bool, op string) string {
	switch {
	case keyword:
		return o.keywordRefusal(name)
	case o.starStar || op == "*" && o.star:
		return "Starlark refuses an argument after a **kwargs, and a second *args"
	case op == "" && o.pastPositional():
		return "Starlark refuses a positional argument after a keyword argument or a *args"
	}
	return ""
}

// keywordRefusal is why Starlark refuses the keyword argument name after
// the arguments o has seen, or "".
func (o *argOrder) keywordRefusal(name string) string {
	switch {
	case slices.Contains(o.seen, name):
		return "Starlark refuses a call that passes the keyword argument " + name + " twice"
	case o.starStar:
		return "Starlark refuses an argument after a **kwargs, and a second *args"
	case o.star:
		return "Starlark refuses a keyword argument after a *args"
	}
	return ""
}

// pastPositional reports whether a keyword or a *args came yet, after
// which no positional argument may.
func (o *argOrder) pastPositional() bool { return o.named || o.star }

// spreadOp is "*" for a *args, "**" for a **kwargs, and "" for any other
// argument, a negative number included.
func spreadOp(arg build.Expr) string {
	if u, ok := arg.(*build.UnaryExpr); ok && (u.Op == "*" || u.Op == "**") {
		return u.Op
	}
	return ""
}

// keywordName is the name a keyword argument arg passes, and whether it is
// one.
func keywordName(arg build.Expr) (string, bool) {
	a, ok := arg.(*build.AssignExpr)
	if !ok || a.Op != "=" {
		return "", false
	}
	id, ok := a.LHS.(*build.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

// runs notes what x, whose ancestors are stk, makes of the whole file
// once it runs: a dict literal that writes one key twice and a call of
// Tilt's fail(), each of which Starlark stops the file at, so it refuses
// the file when it surely runs and leaves no value literal when it may;
// and a call of docker_build or custom_build with a literal ref, which
// images keeps for collisions.
func (r *tiltRead) runs(x build.Expr, stk []build.Expr) {
	if r.err != nil {
		return
	}
	switch x := x.(type) {
	case *build.DictExpr:
		r.duplicates(x, sure(stk, x))
	case *build.CallExpr:
		r.runsCall(x, stk)
	}
}

// runsCall is runs for the call call.
func (r *tiltRead) runsCall(call *build.CallExpr, stk []build.Expr) {
	id, ok := call.X.(*build.Ident)
	switch {
	case !ok || r.bound[id.Name]:
	case id.Name == "fail" && sure(stk, call):
		r.fail(call, "the file calls fail() where it always runs, so Tilt refuses it")
	case id.Name == "fail":
		r.failing = true
	case slices.Contains(imageCalls, id.Name):
		r.image(call, id.Name, sure(stk, call))
	}
}

// image keeps the call of name, which surely runs when sure holds, under
// its ref, when it writes the ref as a literal Tilt reads.
func (r *tiltRead) image(call *build.CallExpr, name string, sure bool) {
	e, written, _ := lookup(call, signatures[name], "ref")
	s, ok := e.(*build.StringExpr)
	if !written || !ok {
		return
	}
	text, literal := starString(s.Token)
	if ref, why := normalizedRef(text); literal && why == "" {
		r.images[ref] = append(r.images[ref], imageCall{call, sure})
	}
}

// collisions refuses a file of two calls of one image ref that both surely
// run, as Tilt refuses a ref defined twice, and marks the file failing for
// a ref that more than one call builds otherwise, since two of them may
// run and Tilt stops the file at the second.
func (r *tiltRead) collisions() {
	refs := make([]string, 0, len(r.images))
	for ref := range r.images {
		refs = append(refs, ref)
	}
	slices.Sort(refs)
	for _, ref := range refs {
		calls := r.images[ref]
		if len(calls) < 2 {
			continue
		}
		r.failing = true
		var surely []*build.CallExpr
		for _, c := range calls {
			if c.sure {
				surely = append(surely, c.call)
			}
		}
		if len(surely) > 1 {
			r.fail(surely[1], "a docker_build or custom_build of %s ran already, so Tilt refuses the file", ref)
			return
		}
	}
}

// node reads x, whose ancestors are stk: a load or an include of a file of
// the repository, which must be among all, and a call the spec reads.
func (r *tiltRead) node(x build.Expr, stk []build.Expr, all []wire.File) {
	if r.err != nil {
		return
	}
	switch x := x.(type) {
	case *build.LoadStmt:
		r.loads(x, x.Module, all)
	case *build.CallExpr:
		r.callNode(x, stk, all)
	}
}

// callNode reads the call x, whose ancestors are stk: a call of a Tilt
// function whose arguments Tilt refuses, an include, and a call the spec
// reads.
func (r *tiltRead) callNode(x *build.CallExpr, stk []build.Expr, all []wire.File) {
	id, ok := x.X.(*build.Ident)
	if !ok {
		return
	}
	if _, known := tiltParams(id.Name); known && !r.bound[id.Name] {
		r.unpack(x, id.Name)
	}
	if r.err != nil {
		return
	}
	if id.Name == "include" && !r.bound["include"] {
		r.include(x, all)
	}
	if r.reads(id.Name) {
		r.call(x, id.Name, sure(stk, x))
	}
}

// unpack refuses a call of name, one of signatures or helperSignatures,
// whose arguments Tilt's
// unpackArgs refuses: more positional ones than parameters, a keyword the
// function does not take or one a positional argument fills, and, with no
// *args or **kwargs, a required parameter left out. Tilt refuses the call
// when it runs it, and the plugin refuses it wherever it stands.
func (r *tiltRead) unpack(call *build.CallExpr, name string) {
	params, _ := tiltParams(name)
	u := unpacking{params: params, filled: map[string]build.Expr{}}
	for _, arg := range call.List {
		if why := u.take(arg); why != "" {
			r.fail(arg, "%s %s, so Tilt refuses the call", name, why)
		}
	}
	for _, p := range u.params {
		if e := u.filled[p]; e != nil {
			r.passed(name, p, e, u.filled)
		}
	}
	if u.spread {
		return
	}
	for _, p := range u.params[:required[name]] {
		if u.filled[p] == nil {
			r.fail(call, "%s needs its argument %s, so Tilt refuses the call", name, p)
		}
	}
}

// passed refuses e, passed to the parameter p of name, one of
// signatures, when Tilt refuses it as the file writes it, beside the
// arguments filled: a None where Tilt takes none (noneRefused), a
// dockerfile beside a dockerfile_contents, a literal of a kind Tilt does
// not take there (tiltKinds), and a string Tilt holds to a rule it breaks
// (tiltTexts).
func (r *tiltRead) passed(name, p string, e build.Expr, filled map[string]build.Expr) {
	switch {
	case r.isNone(e):
		if slices.Contains(noneRefused[name], p) {
			r.fail(e, "%s takes no None for %s, so Tilt refuses the call", name, p)
		}
	case name == "docker_build" && p == "dockerfile" && filled["dockerfile_contents"] != nil:
		r.fail(e, "docker_build takes one of dockerfile and dockerfile_contents, so Tilt refuses the call")
	default:
		r.heldToTilt(name, p, e)
	}
}

// heldToTilt refuses e, passed to the parameter p of name, when it is a
// literal of a kind Tilt does not take there, a string that breaks Tilt's
// rule for p, or a port Tilt refuses.
func (r *tiltRead) heldToTilt(name, p string, e build.Expr) {
	r.kinds(name, p, e)
	if r.err == nil {
		r.texts(name, p, e)
	}
	if r.err == nil && name == "k8s_resource" && p == "port_forwards" {
		r.ports(e)
	}
	if r.err == nil && p == "live_update" {
		r.steps(name, e)
	}
}

// isNone reports whether e is None, in parentheses or not, where the file
// does not bind it.
func (r *tiltRead) isNone(e build.Expr) bool {
	id, ok := unparen(e).(*build.Ident)
	return ok && id.Name == "None" && !r.bound["None"]
}

// unpacking is how the arguments of a call so far fill the parameters
// params: which they fill, how many positional ones came, and whether a
// *args or a **kwargs did.
type unpacking struct {
	params     []string
	positional int
	spread     bool
	filled     map[string]build.Expr
}

// take fills a parameter with arg, and says why Tilt refuses it, or "".
func (u *unpacking) take(arg build.Expr) string {
	kw, keyword := keywordName(arg)
	switch {
	case spreadOp(arg) != "":
		u.spread = true
	case keyword:
		return u.keyword(kw, arg.(*build.AssignExpr).RHS)
	case u.positional >= len(u.params):
		return fmt.Sprintf("takes at most %d arguments", len(u.params))
	default:
		u.filled[u.params[u.positional]] = arg
		u.positional++
	}
	return ""
}

// keyword fills the parameter kw with e, and says why Tilt refuses it,
// or "".
func (u *unpacking) keyword(kw string, e build.Expr) string {
	switch {
	case !slices.Contains(u.params, kw):
		return "takes no argument " + kw
	case u.filled[kw] != nil:
		return "gets two values for " + kw
	}
	u.filled[kw] = e
	return ""
}

// reads reports whether the spec reads a call of name.
func (r *tiltRead) reads(name string) bool {
	if r.s.list == listImages {
		return slices.Contains(imageCalls, name)
	}
	return name == r.s.call
}

// include notes the include of a Tiltfile, which must be among all.
func (r *tiltRead) include(call *build.CallExpr, all []wire.File) {
	if len(call.List) == 0 {
		return
	}
	arg := call.List[0]
	if kw, ok := arg.(*build.AssignExpr); ok {
		arg = kw.RHS
	}
	r.loads(call, arg, all)
}

// loads refuses a load or an include, at x, of the file module names when
// the file is of the repository and the request does not hold it, or when
// module is a value the file computes. A path is read from the directory
// of the Tiltfile, as Tilt reads it; an extension, ext://, is fetched by
// Tilt and none of the repository's.
func (r *tiltRead) loads(x build.Expr, module build.Expr, all []wire.File) {
	s, ok := module.(*build.StringExpr)
	text, literal := "", ok
	if ok {
		text, literal = starString(s.Token)
	}
	switch {
	case !literal:
		r.fail(x, "the file it loads or includes is a value the file computes, so what Tilt reads there is unknown")
	case strings.Contains(text, "://"):
	default:
		p := path.Join(path.Dir(r.f.Path), text)
		if path.IsAbs(text) || p == ".." || strings.HasPrefix(p, "../") {
			r.fail(x, "it loads or includes %s, outside the repository", text)
		} else if !slices.ContainsFunc(all, func(f wire.File) bool { return f.Path == p }) {
			r.fail(x, "it loads or includes %s, which the request does not hold, and calls there would go unread; add it to files", p)
		}
	}
}

// call reads a call of name, which runs once each time Tilt reads the file
// when certain holds: whether it passes each where key the value where
// asks, and then its arg. A call of a name the file binds calls what the
// file binds, not Tilt's function, so what it passes is not literal.
func (r *tiltRead) call(call *build.CallExpr, name string, certain bool) {
	arg, where := r.target()
	match, sure := r.matches(call, name, where)
	if !match {
		return
	}
	certain = certain && sure && !r.bound[name]
	e, written, unknown := lookup(call, signatures[name], arg)
	switch {
	case written:
		r.written(e, name, arg, certain)
	case unknown:
		r.add(call, arg, r.text(call), false)
	}
}

// target is the arg the spec reads and the where a call must match: a
// ref and none for list: images.
func (r *tiltRead) target() (string, []wire.KeyValue) {
	if r.s.list == listImages {
		return "ref", nil
	}
	return r.s.arg, r.s.where
}

// written adds the value e a call of name writes for arg, unless it is a
// None that leaves a parameter of Tilt's function unset.
func (r *tiltRead) written(e build.Expr, name, arg string, certain bool) {
	if r.bound[name] || !r.unset(e, name, arg) {
		r.value(e, arg, certain)
	}
}

// unset reports whether e, passed for the parameter arg of Tilt's function
// name, leaves the parameter unset: it is None for an optional parameter,
// which Tilt takes as the parameter left out where it takes a None at all
// (a None it refuses, noneRefused, unpack has refused already).
func (r *tiltRead) unset(e build.Expr, name, arg string) bool {
	params, known := signatures[name]
	if !known || slices.Index(params, arg) < required[name] {
		return false
	}
	text, literal := r.literal(e)
	_, ident := e.(*build.Ident)
	return literal && ident && text == "None"
}

// matches reports whether call may pass each of where, and whether it
// surely does: it writes each as a literal.
func (r *tiltRead) matches(call *build.CallExpr, name string, where []wire.KeyValue) (match, sure bool) {
	sure = true
	for _, kv := range where {
		e, written, unknown := lookup(call, signatures[name], kv.Key)
		switch {
		case written:
			text, literal := r.literal(e)
			if literal && text != kv.Value {
				return false, false
			}
			sure = sure && literal
		case !unknown:
			return false, false
		default:
			sure = false
		}
	}
	return true, sure
}

// lookup is how call passes the parameter name of a function whose
// parameters are params, nil when the plugin does not know them: written,
// as the expression it passes by keyword or by position; absent; or
// unknown, when a *args or a **kwargs may pass it, or a positional
// argument of a function whose parameters the plugin does not know.
func lookup(call *build.CallExpr, params []string, name string) (build.Expr, bool, bool) {
	at := slices.Index(params, name)
	unknown := false
	for i, arg := range call.List {
		kw, keyword := keywordName(arg)
		switch {
		case keyword && kw == name:
			return arg.(*build.AssignExpr).RHS, true, false
		case keyword, unknown:
		case spreadOp(arg) != "" || params == nil:
			unknown = true
		case i == at:
			return arg, true, false
		}
	}
	return nil, false, unknown
}

// value adds e, the arg a call passes, as values: each item of a list or
// a tuple, or e itself. A dict, or a list in a list, holds no value to
// compare and is an error.
func (r *tiltRead) value(e build.Expr, arg string, certain bool) {
	items := []build.Expr{e}
	switch l := e.(type) {
	case *build.ListExpr:
		items = l.List
	case *build.TupleExpr:
		items = l.List
	}
	for _, item := range items {
		switch item.(type) {
		case *build.DictExpr, *build.ListExpr, *build.TupleExpr:
			r.fail(item, "the arg %s holds a dict, or a list in a list, which is no value to compare", arg)
			return
		}
		text, literal := r.literal(item)
		if !literal {
			text = r.text(item)
		}
		r.add(item, arg, text, literal && certain)
	}
}

// literal is the text of e and whether it is literal, as Starlark reads
// it: a string whose escapes the plugin reads (starString); an int in
// decimal, a minus sign before it included; True, False and None where
// the file does not bind them. Anything else is not literal.
func (r *tiltRead) literal(e build.Expr) (string, bool) {
	switch e := e.(type) {
	case *build.StringExpr:
		return starString(e.Token)
	case *build.LiteralExpr:
		return e.Token, decimalInt(e.Token)
	case *build.UnaryExpr:
		return negative(e)
	case *build.Ident:
		if slices.Contains(constants, e.Name) && !r.bound[e.Name] {
			return e.Name, true
		}
	}
	return "", false
}

// negative is the text of e when it is a decimal int with a minus sign
// before it, -0 read as 0, and whether it is.
func negative(e *build.UnaryExpr) (string, bool) {
	n, ok := e.X.(*build.LiteralExpr)
	switch {
	case !ok || e.Op != "-" || !decimalInt(n.Token):
		return "", false
	case n.Token == "0":
		return "0", true
	}
	return "-" + n.Token, true
}

// decimalInt reports whether token is an int Starlark writes in decimal
// as the file does: 0, or digits with no leading 0. A hex, octal or
// binary int and a float are not literal, since the decimal Starlark
// holds is not the text the file writes.
func decimalInt(token string) bool {
	if token == "0" {
		return true
	}
	if token == "" || token[0] < '1' || token[0] > '9' {
		return false
	}
	return strings.Trim(token, "0123456789") == ""
}

// starEscapes are the escapes of one character Starlark reads, each with
// what it stands for; a backslash before a line end drops both.
var starEscapes = map[byte]string{
	'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v",
	'\\': `\`, '\'': "'", '"': `"`, '\n': "",
}

// starString is the value of the string literal token as Starlark reads
// it, and whether the plugin vouches for it: a raw string's body as
// written, and another's with the escapes of starEscapes read. A string
// with any other escape (octal, \x, \u, \U, or one Starlark refuses), a
// CR, or a prefix other than r, such as b for bytes, is not literal.
func starString(token string) (string, bool) {
	body, raw, ok := stringBody(token)
	if !ok || strings.Contains(body, "\r") {
		return "", false
	}
	if raw || !strings.Contains(body, `\`) {
		return body, true
	}
	return unescape(body)
}

// stringBody is the text between the quotes of the string literal token,
// whether it is raw, and whether it is a string the plugin reads at all:
// one with no prefix but r.
func stringBody(token string) (string, bool, bool) {
	raw := strings.HasPrefix(token, "r")
	body := strings.TrimPrefix(token, "r")
	if body == "" || body[0] != '"' && body[0] != '\'' {
		return "", raw, false
	}
	n := 1
	if len(body) >= 6 && strings.HasPrefix(body[1:], body[:1]+body[:1]) {
		n = 3
	}
	return body[n : len(body)-n], raw, true
}

// unescape is body with the escapes of starEscapes read, and false when it
// holds any other.
func unescape(body string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		i++ // buildtools closes no string on an odd run of backslashes, so one follows
		c, ok := starEscapes[body[i]]
		if !ok {
			return "", false
		}
		b.WriteString(c)
	}
	return b.String(), true
}

// sure reports whether x, whose ancestors are stk, runs once each time
// Tilt reads the file: it is a statement of the file, or the value of an
// assignment there, or inside one of those only as an argument of a call
// or an item of a list, a tuple, a dict or parentheses. Anything else,
// such as a def's body, an if or a for at the top, a comprehension, an if
// expression, a lambda or an operand, may run more than once or not at
// all, or is only part of a value the file computes.
func sure(stk []build.Expr, x build.Expr) bool {
	chain := append(slices.Clip(stk[1:]), x)
	for i, child := range chain[1:] {
		if !carries(chain[i], child) {
			return false
		}
	}
	return true
}

// carries reports whether parent runs child once each time it runs.
func carries(parent, child build.Expr) bool {
	switch p := parent.(type) {
	case *build.AssignExpr:
		return p.Op == "=" && p.RHS == child
	case *build.CallExpr, *build.ListExpr, *build.TupleExpr, *build.DictExpr, *build.KeyValueExpr, *build.ParenExpr:
		return true
	}
	return false
}

// text is e as the file wrote it, or as much of it as the bytes left of
// max_bytes take and one byte more, which add then refuses: a call's text
// holds the text of every call inside it, so a file of nested calls would
// copy bytes that grow with the square of its size.
func (r *tiltRead) text(e build.Expr) string {
	start, end := e.Span()
	if left := r.out.limit - r.out.bytes; int64(end.Byte-start.Byte) > left {
		end.Byte = start.Byte + int(max(left, 0)) + 1
	}
	return string(r.f.Data[start.Byte:end.Byte])
}

// add adds text, read from e as the value of arg, at the line e starts on.
func (r *tiltRead) add(e build.Expr, arg, text string, literal bool) {
	start, _ := e.Span()
	w := wire.Value{File: r.f.Path, Line: r.line(start.Byte), NotLiteral: !literal || r.failing, Key: &arg}
	condition := ""
	if len(r.s.where) > 0 && r.s.list == "" {
		condition = r.s.condition()
	}
	r.err = r.out.add(w, text, condition)
}

// fail stops the read with why at e.
func (r *tiltRead) fail(e build.Expr, format string, args ...any) {
	if r.err == nil {
		start, _ := e.Span()
		r.err = fmt.Errorf("%s:%d: %s", r.f.Path, r.line(start.Byte), fmt.Sprintf(format, args...))
	}
}
