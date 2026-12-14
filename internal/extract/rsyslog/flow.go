package rsyslog

import (
	"fmt"
	"slices"
	"strings"
)

// layer is one condition an action is under: the condition as written,
// and, for an if's two branches, the if they belong to, so a stop in one
// does not stand before the other.
type layer struct {
	id   int
	cond string
	ifID int
}

// stopMark is a stop the walk has passed, ~ or stop, under its frames, or
// a call of a ruleset that may stop the message.
type stopMark struct {
	frames []layer
	call   string
}

// walk is the walk over one ruleset's script.
type walk struct {
	x       *extractor
	conf    *config
	ruleset string
	ids     int
	stops   []stopMark
	out     []found
	// stopping caches which rulesets hold a stop, for calls.
	stopping map[string]bool
	// charge charges the work of each condition built, which grows with
	// the stops before an action: a config of many of each costs its
	// square.
	charge func(n int) error
	err    error
}

// actions are the actions of the spec's module the config loads, in each
// ruleset in the order rsyslogd defines them, each with the conditions it
// runs under as written: its ruleset when it is not the default, the if,
// selector, property filter and foreach around it, the run settings it
// carries, and each stop before it
// in its ruleset that it is not inside, as unless, or call of a ruleset
// that holds a stop, as after. An action a stop before it always ends the
// way to is left out: rsyslogd never runs it.
func (x *extractor) actions(conf *config, charge func(int) error) ([]found, error) {
	var out []found
	stopping := map[string]bool{}
	for _, name := range conf.order {
		w := &walk{x: x, conf: conf, ruleset: name, stopping: stopping, charge: charge}
		w.list(conf.rulesets[name].stmts, nil)
		if w.err != nil {
			return nil, w.err
		}
		out = append(out, w.out...)
	}
	return out, nil
}

// list walks the statements of one block under frames.
func (w *walk) list(stmts []*stmt, frames []layer) {
	for _, s := range stmts {
		w.stmt(s, frames)
	}
}

// stmt walks one statement under frames.
func (w *walk) stmt(s *stmt, frames []layer) {
	switch s.kind {
	case sAction:
		w.action(s.act, frames)
	case sStop:
		w.stops = append(w.stops, stopMark{frames: frames})
	case sCall:
		if s.call == "" || w.holdsStop(s.call, map[string]bool{}) {
			w.stops = append(w.stops, stopMark{frames: frames, call: callText(s.call)})
		}
	case sBranch:
		w.branch(s, frames)
	default:
	}
}

// callText is how a condition names a call: the ruleset, or call_indirect.
func callText(name string) string {
	if name == "" {
		return "call_indirect"
	}
	return "call " + name
}

// branch walks an if's, a filter's or an action list's statements.
func (w *walk) branch(s *stmt, frames []layer) {
	if s.cond == "" {
		w.list(s.then, frames)
		return
	}
	w.ids++
	ifID := w.ids
	w.ids++
	w.list(s.then, with(frames, layer{id: w.ids, cond: s.cond, ifID: ifID}))
	if s.els != nil {
		w.ids++
		w.list(s.els, with(frames, layer{id: w.ids, cond: "else of " + s.cond, ifID: ifID}))
	}
}

// with is frames and f, sharing nothing with frames.
func with(frames []layer, f layer) []layer {
	return append(append([]layer(nil), frames...), f)
}

// action adds a, under frames, when it is of the spec's module and no
// stop before it always ends the way to it.
func (w *walk) action(a *action, frames []layer) {
	if a.typ != w.x.module || w.err != nil {
		return
	}
	var conds []string
	if w.ruleset != defaultRuleset {
		conds = append(conds, fmt.Sprintf("ruleset %q", w.ruleset))
	}
	for _, f := range frames {
		conds = append(conds, f.cond)
	}
	if a.cond != "" {
		conds = append(conds, a.cond)
	}
	stops, ok := w.stopConds(frames)
	if !ok {
		return
	}
	cond := strings.Join(append(conds, stops...), "; ")
	if w.err = w.charge(1 + len(w.stops) + len(cond)); w.err != nil {
		return
	}
	w.out = append(w.out, found{params: a.params, defaults: w.conf.defaultsOf(a), file: a.file, line: a.line, condition: cond})
}

// stopConds are what the stops before an action under frames add to its
// conditions. It reports false when one of them always ends the way.
func (w *walk) stopConds(frames []layer) ([]string, bool) {
	var conds []string
	for _, s := range w.stops {
		c, ok := w.before(s, frames)
		if !ok {
			return nil, false
		}
		if c != "" {
			conds = append(conds, c)
		}
	}
	return conds, true
}

// defaultsOf are the parameters the module sets for a when a leaves them
// out: for a forward that is not udp and names no stream driver, the
// driver $DefaultNetstreamDriver or global() names last, which omfwd
// takes when it connects.
func (c *config) defaultsOf(a *action) []*nv {
	d := c.netDriver
	if a.typ != "omfwd" || d == nil || a.param("streamdriver") != nil || a.param("streamdriver.name") != nil {
		return a.defaults
	}
	proto := a.param("protocol")
	if proto == nil || !proto.computed && proto.vals[0] == "udp" {
		return a.defaults
	}
	v := *d
	v.computed = d.computed || proto.computed
	return append(slices.Clip(a.defaults), &v)
}

// before is what the stop s adds to the conditions of an action under
// frames: nothing when s is in the other branch of an if the action is
// in, unless and the conditions of s the action is not under, or after
// and the call. It reports false when s always ends the way: it is under
// no condition the action is not under.
func (w *walk) before(s stopMark, frames []layer) (string, bool) {
	k := shared(s.frames, frames)
	if k < len(s.frames) && k < len(frames) && s.frames[k].ifID == frames[k].ifID {
		return "", true
	}
	if s.call != "" {
		return "after " + s.call, true
	}
	if k == len(s.frames) {
		return "", false
	}
	var conds []string
	for _, f := range s.frames[k:] {
		conds = append(conds, f.cond)
	}
	return "unless " + strings.Join(conds, " and "), true
}

// shared is how many layers a and b share at their start.
func shared(a, b []layer) int {
	k := 0
	for k < len(a) && k < len(b) && a[k].id == b[k].id {
		k++
	}
	return k
}

// holdsStop reports whether the ruleset name, or one it calls, holds a
// stop, ~ or call_indirect.
func (w *walk) holdsStop(name string, seen map[string]bool) bool {
	if v, ok := w.stopping[name]; ok {
		return v
	}
	if seen[name] {
		return false
	}
	seen[name] = true
	r := w.conf.rulesets[name]
	v := r != nil && w.stmtsStop(r.stmts, seen)
	w.stopping[name] = v
	return v
}

// stmtsStop reports whether stmts hold a stop, ~, call_indirect or a call
// of a ruleset that does.
func (w *walk) stmtsStop(stmts []*stmt, seen map[string]bool) bool {
	return slices.ContainsFunc(stmts, func(s *stmt) bool { return w.stmtStops(s, seen) })
}

// stmtStops reports whether s is or holds a stop, ~, call_indirect or a
// call of a ruleset that does.
func (w *walk) stmtStops(s *stmt, seen map[string]bool) bool {
	switch s.kind {
	case sStop:
		return true
	case sCall:
		return s.call == "" || w.holdsStop(s.call, seen)
	case sBranch:
		return w.stmtsStop(s.then, seen) || w.stmtsStop(s.els, seen)
	default:
		return false
	}
}
