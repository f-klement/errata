package devloop

import (
	"math"
	"math/big"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bazel-contrib/buildtools/v10/build"
)

// duplicates refuses the dict literal d when it writes one key twice,
// which Starlark refuses as it builds the dict ("duplicate key"), where
// sure holds, and marks the file failing where it may not run, as a
// fail() there does. Keys are compared by the value Starlark gives them
// (keyIdentity); a key whose value the plugin does not know is not
// compared.
func (r *tiltRead) duplicates(d *build.DictExpr, sure bool) {
	seen := map[string]bool{}
	for _, kv := range d.List {
		id, known := r.keyIdentity(kv.Key)
		switch {
		case !known:
		case seen[id] && sure:
			r.fail(kv.Key, "the dict writes the key %s twice, so Starlark refuses the file", id[2:])
			return
		case seen[id]:
			r.failing = true
		}
		seen[id] = true
	}
}

// keyIdentity is the value of e, a dict key, written so that two keys
// Starlark holds equal give one text, and whether the plugin knows it: a
// string by its value, a number by its value (1, 1.0 and 0x1 are one
// key), True, False and None where the file does not bind them, and a
// tuple of those. Each text starts with a letter for its sort and a
// colon, so a string never meets a number.
func (r *tiltRead) keyIdentity(e build.Expr) (string, bool) {
	switch e := unparen(e).(type) {
	case *build.StringExpr:
		s, _, err := build.Unquote(e.Token)
		return "s:" + strconv.Quote(s), err == nil
	case *build.TupleExpr:
		return r.tupleIdentity(e)
	case *build.Ident:
		_, known := r.constantKind(e)
		return "c:" + e.Name, known
	}
	return numberIdentity(e)
}

// tupleIdentity is keyIdentity for the tuple e: its items' in order.
func (r *tiltRead) tupleIdentity(e *build.TupleExpr) (string, bool) {
	items := make([]string, len(e.List))
	for i, item := range e.List {
		id, known := r.keyIdentity(item)
		if !known {
			return "", false
		}
		items[i] = id
	}
	return "t:(" + strings.Join(items, ", ") + ")", true
}

// numberIdentity is keyIdentity for e, a number with or without a sign:
// an int, or a float that holds an int, as that int in decimal, and any
// other float as Go writes its float64, since Starlark compares an int
// and a float by their values.
func numberIdentity(e build.Expr) (string, bool) {
	sign := ""
	if u, ok := e.(*build.UnaryExpr); ok && (u.Op == "-" || u.Op == "+") {
		sign, e = u.Op, u.X
	}
	n, ok := e.(*build.LiteralExpr)
	if !ok {
		return "", false
	}
	if numberKind(n.Token) == kInt {
		i, ok := new(big.Int).SetString(sign+n.Token, 0)
		return "n:" + i.String(), ok
	}
	// The check walk has refused a float ParseFloat refuses, before any
	// key is compared.
	f, _ := strconv.ParseFloat(sign+n.Token, 64)
	if f == math.Trunc(f) {
		i, _ := big.NewFloat(f).Int(nil)
		return "n:" + i.String(), true
	}
	return "n:" + strconv.FormatFloat(f, 'g', -1, 64), true
}

// stepRank is the place of each live update step in a live_update, as
// Tilt 0.38.0's liveUpdateFromSteps takes them: an initial_sync once, at
// the start, then fall_back_on steps, sync steps, run steps and
// restart_container steps, each kind after those before it.
var stepRank = map[string]int{"initial_sync": 0, "fall_back_on": 1, "sync": 2, "run": 3, "restart_container": 4}

// steps refuses e, the live_update of a call of name, when it is a list or
// a tuple of live update steps the file writes out, or one step, that
// Tilt refuses: steps out of stepRank's order, or no sync and no run. A
// live_update that holds anything but calls of the steps is not
// checked, since the plugin does not know what it holds.
func (r *tiltRead) steps(name string, e build.Expr) {
	items := seqItems(e)
	if _, isDict := unparen(e).(*build.DictExpr); isDict {
		return
	}
	if len(items) == 0 {
		items = []build.Expr{e}
	}
	kinds := make([]string, len(items))
	for i, item := range items {
		kind, ok := r.stepOf(item)
		if !ok {
			return
		}
		kinds[i] = kind
	}
	if why := stepsRefusal(kinds); why != "" {
		r.fail(e, "%s takes no live_update whose steps %s, so Tilt refuses the call", name, why)
	}
}

// stepOf is the kind of live update step e is, a call of one of stepRank
// the file does not bind, and whether it is one.
func (r *tiltRead) stepOf(e build.Expr) (string, bool) {
	call, ok := unparen(e).(*build.CallExpr)
	if !ok {
		return "", false
	}
	id, ok := call.X.(*build.Ident)
	if !ok || r.bound[id.Name] {
		return "", false
	}
	_, ok = stepRank[id.Name]
	return id.Name, ok
}

// stepsRefusal is why Tilt refuses a live_update of steps of the kinds
// kinds, in order, or "".
func stepsRefusal(kinds []string) string {
	top := -1
	for i, k := range kinds {
		rank := stepRank[k]
		if rank < top || rank == 0 && i > 0 {
			return "are not in the order initial_sync once, fall_back_on, sync, run, restart_container"
		}
		top = max(top, rank)
	}
	if !slices.Contains(kinds, "sync") && !slices.Contains(kinds, "run") {
		return "hold no sync and no run"
	}
	return ""
}

// linkHostPort is a URL Tilt reads as a host and a port, to which it adds
// a scheme before it parses it, as links.go's hostPortRe.
var linkHostPort = regexp.MustCompile(`^[^/?#:]+:[0-9]+([/?#]|$)`)

// linkRefusal is why Tilt's link refuses s as its url, as its
// parseAndMaybeAddScheme does, or "".
func linkRefusal(s string) string {
	if s == "" {
		return "a link is no empty URL"
	}
	if linkHostPort.MatchString(s) {
		s = "http://" + s
	}
	return urlRefusal(s)
}

// urlRefusal is why net/url does not parse s as a URL, as Tilt's
// port_forward reads a link_path, or "".
func urlRefusal(s string) string {
	if _, err := url.Parse(s); err != nil {
		return "net/url does not parse it: " + err.Error()
	}
	return ""
}

// remotePathRefusal is why Tilt refuses s as the remote_path of a sync,
// as its LiveUpdate's Validate does, or "".
func remotePathRefusal(s string) string {
	if !path.IsAbs(s) {
		return "a sync destination is an absolute path"
	}
	return ""
}
