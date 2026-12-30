package devloop

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bazel-contrib/buildtools/v10/build"
)

// kinds is a set of the kinds of literal a Tiltfile writes: a string, an
// int, a float, True or False, a list or a list comprehension, a tuple,
// a dict or a dict comprehension, and None.
type kinds uint8

const (
	kStr kinds = 1 << iota
	kInt
	kFloat
	kBool
	kList
	kTuple
	kDict
	kNone

	kSeq = kList | kTuple
	kAny = kStr | kInt | kFloat | kBool | kSeq | kDict | kNone
)

// kindNames name each kind, in the order of their bits.
var kindNames = []string{"a string", "an int", "a float", "a bool", "a list", "a tuple", "a dict", "None"}

// String is the kinds of k, joined with "or".
func (k kinds) String() string {
	var names []string
	for i, n := range kindNames {
		if k&(1<<i) != 0 {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return "no literal"
	}
	return strings.Join(names, " or ")
}

// accepts is the kinds of literal Tilt takes for one parameter: the
// argument itself, each item of it when it is a list or a tuple, and each
// key and value of a dict, the argument or one of its items. With keys,
// Tilt takes any starlark.Sequence there, and a dict is one, of its keys,
// so each key is held to items instead. With filled, Tilt refuses an
// empty string, list, tuple or dict there.
type accepts struct {
	top, items, dict kinds
	keys, filled     bool
}

// The kinds Tilt 0.38.0's unpacker takes for a parameter of each sort: a
// string (*string, value.Stringable, value.Name, a path), a bool, a
// string or a sequence of strings (value.StringOrStringList, a path list,
// a command, ignore and only), a sequence of strings (*starlark.Sequence,
// value.ImageList), a dict of strings (value.StringStringMap), live
// update steps, which no literal is, and a starlark.Value Tilt never
// looks at.
var (
	aStr     = accepts{top: kStr}
	aInt     = accepts{top: kInt}
	aBool    = accepts{top: kBool}
	aStrs    = accepts{top: kStr | kSeq, items: kStr}
	aSeq     = accepts{top: kSeq, items: kStr}
	aDict    = accepts{top: kDict, dict: kStr}
	aSteps   = accepts{top: kSeq | kDict, keys: true}
	aAnyKind = accepts{top: kAny, items: kAny, dict: kAny}
	// A starlark.Sequence of strings, or a string where Tilt takes one too
	// (value.ValueOrSequenceToSlice, a command): a dict is one, of its
	// keys.
	aKeys    = accepts{top: kSeq | kDict, items: kStr, keys: true}
	aStrKeys = accepts{top: kStr | kSeq | kDict, items: kStr, keys: true}
	aCommand = accepts{top: kStr | kSeq | kDict, items: kStr, keys: true, filled: true}
)

// tiltKinds are the kinds of literal Tilt 0.38.0 takes for each parameter
// of signatures and helperSignatures, as its unpackArgs and the checks
// after it read them.
// Tilt refuses a literal of any other kind. The corpus
// testdata/oracle/tilt-args.json holds each to Tilt's answers, a case for
// each kind of each parameter.
var tiltKinds = map[string]map[string]accepts{
	"docker_build": {
		"ref": aStr, "context": aStr, "build_args": aDict, "dockerfile": aStr, "dockerfile_contents": aStr,
		"cache": aAnyKind, "live_update": aSteps, "match_in_env_vars": aBool, "ignore": aStrKeys, "only": aStrKeys,
		"entrypoint": aStrKeys, "container_args": aKeys, "target": aStr, "ssh": aStrs, "secret": aStrs,
		"network": aStr, "extra_tag": aStrs, "cache_from": aStrs, "pull": aBool, "platform": aStr,
		"extra_hosts": aStrs,
	},
	"custom_build": {
		"ref": aStr, "command": aCommand, "deps": aStrs, "tag": aStr, "disable_push": aBool,
		"skips_local_docker": aBool, "live_update": aSteps, "match_in_env_vars": aBool, "ignore": aStrKeys,
		"entrypoint": aStrKeys, "container_args": aKeys, "command_bat_val": aAnyKind, "outputs_image_ref_to": aStr,
		"command_bat": aAnyKind, "image_deps": aSeq, "env": aDict, "dir": aStr,
	},
	"k8s_yaml": {"yaml": {top: kStr | kSeq | kDict, items: kStr, keys: true, filled: true}, "allow_duplicates": aBool},
	"helm": {
		"paths": aStr, "name": aStr, "namespace": aStr, "values": aStrs, "set": aStrs, "kube_version": aStr,
		"skip_crds": aBool,
	},
	"k8s_resource": {
		"workload": aStr, "new_name": aStr, "port_forwards": {top: kStr | kInt | kSeq | kDict, items: kStr | kInt, keys: true},
		"extra_pod_selectors": {top: kDict | kList, items: kDict, dict: kStr}, "trigger_mode": {},
		"resource_deps": aKeys, "objects": aKeys, "auto_init": aBool, "pod_readiness": aStr, "links": aStrKeys,
		"labels": aStrs, "discovery_strategy": aStr,
	},
	"sync":         {"local_path": aStr, "remote_path": aStr},
	"run":          {"cmd": aStrKeys, "trigger": aStrKeys, "echo_off": aBool},
	"fall_back_on": {"paths": aStrs},
	"port_forward": {"local_port": aInt, "container_port": aInt, "name": aStr, "link_path": aStr, "host": aStr},
	"link":         {"url": aStr, "name": aStr},
}

// tiltTexts are the parameters whose string Tilt 0.38.0 holds to a rule
// of its own once it has its kind, each with the rule: why Tilt refuses
// the text, or "".
var tiltTexts = map[string]map[string]func(string) string{
	"docker_build": {"ref": refRefusal, "extra_tag": refRefusal},
	"custom_build": {"ref": refRefusal, "image_deps": refRefusal},
	"k8s_resource": {
		"workload": nameRefusal, "new_name": nameRefusal, "labels": labelRefusal, "port_forwards": portRefusal,
		"pod_readiness":      oneOf("", "wait", "ignore", "succeeded"),
		"discovery_strategy": oneOf("", "default", "selectors-only"),
	},
	"sync":         {"remote_path": remotePathRefusal},
	"port_forward": {"link_path": urlRefusal},
	"link":         {"url": linkRefusal},
}

// refRefusal is why Tilt refuses s as an image reference, or "".
func refRefusal(s string) string {
	_, why := normalizedRef(s)
	return why
}

// nameRefusal is why Tilt's value.Name refuses s, as apimachinery's
// IsPathSegmentName does, or "".
func nameRefusal(s string) string {
	if s == "." || s == ".." || strings.ContainsAny(s, "/%") {
		return "a resource name may not be . or .., or hold / or %"
	}
	return ""
}

// labelPattern is a label apimachinery's IsQualifiedName and
// IsValidLabelValue both take, of no prefix, which Tilt refuses.
var labelPattern = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)

// labelRefusal is why Tilt's value.LabelValue refuses s, or "".
func labelRefusal(s string) string {
	if !labelPattern.MatchString(s) {
		return "a label is 1 to 63 letters, digits, -, _ and ., starting and ending with a letter or a digit"
	}
	return ""
}

// portHost is a host Tilt takes before a port forward's ports: an IPv4
// address or a host name, as its validHost reads one.
var portHost = regexp.MustCompile(`^(([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])$` +
	`|^(([a-zA-Z0-9]|[a-zA-Z0-9][a-zA-Z0-9\-]*[a-zA-Z0-9])\.)*([A-Za-z0-9]|[A-Za-z0-9][A-Za-z0-9\-]*[A-Za-z0-9])$`)

// portRefusal is why Tilt's stringToPortForward refuses s, a port
// forward written as local, local:container or host:local:container, or
// "".
func portRefusal(s string) string {
	parts := strings.SplitN(s, ":", 3)
	local := parts[0]
	if len(parts) == 3 {
		local = parts[1]
		if !portHost.MatchString(parts[0]) {
			return "its host is no host name or IPv4 address"
		}
	}
	if !isPort(local) || len(parts) > 1 && !isPort(parts[len(parts)-1]) {
		return "a port is an int from 0 to 65535"
	}
	return ""
}

// isPort reports whether strconv.Atoi reads s as an int from 0 to 65535.
func isPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= 0 && n <= 65535
}

// ports refuses an int of e, the port_forwards of a k8s_resource, or an
// item of it, outside 0 to 65535, as Tilt's intToPortForward does.
func (r *tiltRead) ports(e build.Expr) {
	items := seqItems(e)
	if len(items) == 0 {
		items = []build.Expr{e}
	}
	for _, item := range items {
		if n, ok := intLiteral(unparen(item)); ok && (n < 0 || n > 65535) {
			r.fail(item, "k8s_resource takes no port %d, as a port is an int from 0 to 65535, so Tilt refuses the call", n)
			return
		}
	}
}

// intLiteral is the value of e, an int literal with or without a sign, in
// any base Starlark writes, and whether it is one. An int too large for an
// int64 is 65536, a port as far out of range as any.
func intLiteral(e build.Expr) (int64, bool) {
	sign := ""
	if u, ok := e.(*build.UnaryExpr); ok && (u.Op == "-" || u.Op == "+") {
		sign, e = u.Op, u.X
	}
	n, ok := e.(*build.LiteralExpr)
	if !ok || numberKind(n.Token) != kInt {
		return 0, false
	}
	v, err := strconv.ParseInt(sign+n.Token, 0, 64)
	if err != nil {
		return 65536, true
	}
	return v, true
}

// oneOf is a rule that takes only the texts allowed.
func oneOf(allowed ...string) func(string) string {
	return func(s string) string {
		if !slices.Contains(allowed, s) {
			return "it must be one of " + strings.Join(allowed[1:], ", ")
		}
		return ""
	}
}

// kindOf is the kind of literal e is, and whether it is a literal of a
// kind at all: a name and any other expression are not. buildtools reads
// no bytes literal, b'x', so the plugin refuses one already. None is a
// kind of its own, which no parameter takes as an item, a key or a value
// but those that take any value; a None passed for a parameter itself is
// passed's to judge, by noneRefused.
func (r *tiltRead) kindOf(e build.Expr) (kinds, bool) {
	switch e := e.(type) {
	case *build.StringExpr:
		return kStr, true
	case *build.LiteralExpr:
		return numberKind(e.Token), true
	case *build.UnaryExpr:
		return signedKind(e)
	case *build.Ident:
		return r.constantKind(e)
	case *build.ParenExpr:
		return r.kindOf(e.X)
	}
	return collectionKind(e)
}

// constantKind is the kind of the constant e names, True, False or None,
// and whether it names one the file does not bind.
func (r *tiltRead) constantKind(e *build.Ident) (kinds, bool) {
	switch {
	case r.bound[e.Name]:
		return 0, false
	case e.Name == "True" || e.Name == "False":
		return kBool, true
	case e.Name == "None":
		return kNone, true
	}
	return 0, false
}

// collectionKind is the kind of e, a list, a tuple, a dict or a
// comprehension the file writes out, and whether it is one.
func collectionKind(e build.Expr) (kinds, bool) {
	switch e := e.(type) {
	case *build.ListExpr:
		return kList, true
	case *build.TupleExpr:
		return kTuple, true
	case *build.DictExpr:
		return kDict, true
	case *build.Comprehension:
		return compKind(e), true
	}
	return 0, false
}

// signedKind is the kind of a number with a sign before it.
func signedKind(e *build.UnaryExpr) (kinds, bool) {
	n, ok := e.X.(*build.LiteralExpr)
	if !ok || e.Op != "-" && e.Op != "+" {
		return 0, false
	}
	return numberKind(n.Token), true
}

// compKind is a list for a list comprehension and a dict for a dict one.
func compKind(e *build.Comprehension) kinds {
	if e.Curly {
		return kDict
	}
	return kList
}

// numberKind is the kind of the number token: a float when it has a point
// or an exponent, and an int otherwise, a hex one included.
func numberKind(token string) kinds {
	t := strings.ToLower(token)
	if !strings.HasPrefix(t, "0x") && strings.ContainsAny(t, ".e") {
		return kFloat
	}
	return kInt
}

// kinds refuses e, passed to the parameter p of name, when it is a
// literal of a kind tiltKinds says Tilt refuses there, or holds one as an
// item, a key or a value.
func (r *tiltRead) kinds(name, p string, e build.Expr) {
	a := tiltKinds[name][p]
	k, known := r.kindOf(e)
	switch {
	case !known:
	case a.top&k == 0:
		r.fail(e, "%s takes %s for %s, not %s, so Tilt refuses the call", name, a.top, p, k)
	case a.filled && emptyLiteral(e):
		r.fail(e, "%s takes no empty %s for %s, so Tilt refuses the call", name, strings.TrimPrefix(strings.TrimPrefix(k.String(), "an "), "a "), p)
	case k&kSeq != 0 || k == kDict && a.keys:
		r.itemKinds(name, p, a, e)
	case k == kDict:
		r.dictKinds(name, p, a.dict, e)
	}
}

// emptyLiteral reports whether e is an empty string, list, tuple or dict
// the file writes out.
func emptyLiteral(e build.Expr) bool {
	switch e := unparen(e).(type) {
	case *build.StringExpr:
		text, literal := starString(e.Token)
		return literal && text == ""
	case *build.DictExpr:
		return len(e.List) == 0
	case *build.ListExpr, *build.TupleExpr:
		return len(seqItems(e)) == 0
	}
	return false
}

// itemKinds refuses an item of the list or tuple e of a kind a does not
// take for an item.
func (r *tiltRead) itemKinds(name, p string, a accepts, e build.Expr) {
	for _, item := range seqItems(e) {
		k, known := r.kindOf(item)
		switch {
		case !known:
		case a.items&k == 0:
			r.fail(item, "%s takes %s as an item of %s, not %s, so Tilt refuses the call", name, a.items, p, k)
			return
		case k == kDict:
			r.dictKinds(name, p, a.dict, item)
		}
	}
}

// dictKinds refuses a key or a value of the dict e of a kind not in
// want.
func (r *tiltRead) dictKinds(name, p string, want kinds, e build.Expr) {
	d, ok := unparen(e).(*build.DictExpr)
	if !ok {
		return
	}
	for _, kv := range d.List {
		for _, x := range []build.Expr{kv.Key, kv.Value} {
			if k, known := r.kindOf(x); known && want&k == 0 {
				r.fail(x, "%s takes %s as a key or a value of %s, not %s, so Tilt refuses the call", name, want, p, k)
				return
			}
		}
	}
}

// seqItems is the items of e, a list or a tuple the file writes out, or
// the keys of a dict, which Tilt reads as a sequence of its keys where it
// takes a sequence; none for a comprehension.
func seqItems(e build.Expr) []build.Expr {
	switch e := unparen(e).(type) {
	case *build.ListExpr:
		return e.List
	case *build.TupleExpr:
		return e.List
	case *build.DictExpr:
		keys := make([]build.Expr, len(e.List))
		for i, kv := range e.List {
			keys[i] = kv.Key
		}
		return keys
	}
	return nil
}

// unparen is e with its parentheses taken off.
func unparen(e build.Expr) build.Expr {
	for {
		p, ok := e.(*build.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// texts refuses e, passed to the parameter p of name, when it is a
// string, or a list or a tuple of strings, whose text Tilt refuses by the
// rule tiltTexts holds for p. A string whose escapes the plugin does not
// read it cannot hold to the rule, so it refuses that too.
func (r *tiltRead) texts(name, p string, e build.Expr) {
	rule := tiltTexts[name][p]
	if rule == nil {
		return
	}
	items := seqItems(e)
	if len(items) == 0 {
		items = []build.Expr{unparen(e)}
	}
	for _, item := range items {
		s, ok := unparen(item).(*build.StringExpr)
		if !ok {
			continue
		}
		text, literal := starString(s.Token)
		switch {
		case !literal:
			r.fail(item, "%s %s writes escapes the plugin does not read, so it cannot say whether Tilt takes it", name, p)
		default:
			if why := rule(text); why != "" {
				r.fail(item, "%s takes no %s %q, as %s, so Tilt refuses the call", name, p, text, why)
			}
		}
		if r.err != nil {
			return
		}
	}
}
