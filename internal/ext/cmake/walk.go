package cmake

import (
	"slices"
	"strconv"
	"strings"
)

// apply records what the call inv, whose arguments are args, does to the
// reading of the calls after it, in a file whose blocks nesting has
// found well nested. It returns an error, at the call, for a definition
// close refuses. Once the reading has ended, it records no call's effect
// (stop).
func (st *state) apply(inv invocation, args []earg, certain bool) error {
	name := strings.ToLower(inv.name)
	st.track(inv, name, args)
	if top := len(st.elsed) - 1; (name == "else" || name == "elseif") && top >= 0 {
		st.elsed[top] = true
	}
	if _, ok := blockOpeners[name]; ok {
		st.open(inv, name, args)
		return nil
	}
	if blockClosers[name] {
		return st.close(inv)
	}
	if st.defining == 0 && !st.defined[name] && st.stopped == "" {
		st.command(inv, name, args, certain)
	}
	return nil
}

// track records what a call of the command name, lowered, does to the
// state of any call after it, wherever it stands before the end: the
// policies a policy call sets and the loop variables a foreach() writes.
func (st *state) track(inv invocation, name string, args []earg) {
	switch {
	case st.stopped != "":
	case name == "cmake_policy", name == "cmake_minimum_required":
		st.setPolicies(name, args, st.line(inv.at))
	case name == "foreach" && st.defining == 0:
		for _, w := range loopVariables(args) {
			st.writes([]earg{w.name})
		}
	}
}

// command records what a call of a command of the model does, outside a
// definition; admit has ended the reading at a call of any other.
func (st *state) command(inv invocation, name string, args []earg, certain bool) {
	if effect, ok := effects[name]; ok {
		effect(st, inv, args, certain)
	}
}

// effects are what a call of each command of the model that changes the
// reading of the calls after it does to the walk.
var effects = map[string]func(st *state, inv invocation, args []earg, certain bool){
	"set": func(st *state, _ invocation, args []earg, certain bool) { st.set(args, certain) },
	"unset": func(st *state, _ invocation, args []earg, _ bool) {
		if !st.raisesNowhere("unset", args) {
			st.writes(args)
		}
	},
	"option":                 func(st *state, _ invocation, args []earg, _ bool) { st.writes(args) },
	"project":                func(st *state, _ invocation, args []earg, _ bool) { st.project(args) },
	"enable_language":        func(st *state, _ invocation, _ []earg, _ bool) { st.languages() },
	"fetchcontent_declare":   func(st *state, _ invocation, args []earg, _ bool) { st.declare(args) },
	"include":                func(st *state, inv invocation, args []earg, certain bool) { st.include(inv, args, certain) },
	"cmake_minimum_required": func(st *state, _ invocation, args []earg, _ bool) { st.minimum(args) },
	"cmake_policy":           func(st *state, _ invocation, args []earg, _ bool) { st.policy(args) },
	"return": func(st *state, inv invocation, _ []earg, _ bool) {
		st.stop(inv.at, "after the return() at line "+strconv.Itoa(st.line(inv.at)))
	},
	"find_package": func(st *state, inv invocation, _ []earg, _ bool) {
		st.stop(inv.at, "after the find_package() at line "+strconv.Itoa(st.line(inv.at))+", which runs a find module errata does not read")
	},
}

// policy records a cmake_policy(GET), which writes the variable its third
// argument names.
func (st *state) policy(args []earg) {
	if len(args) > 2 && args[0].text == "GET" {
		st.writes(args[2:])
	}
}

// minimum records a cmake_minimum_required() at the top level, which
// minimumForm has admitted: its VERSION sets the policies every CMake in
// scope reads the file under. CMake 4 refuses a top level file with none.
func (st *state) minimum(args []earg) {
	if len(st.blocks) > 0 || st.stopped != "" {
		return
	}
	for i := 0; i+1 < len(args); i++ {
		if args[i].text == "VERSION" {
			st.policies = policyVersionWhy(args[i+1].text) == ""
			return
		}
	}
}

// include follows an include() of FetchContent, CMake's module, whose
// functions the walk knows. includeForm has ended the reading at any
// other.
func (st *state) include(inv invocation, args []earg, certain bool) {
	if !isFetchContent(args, certain) {
		return
	}
	st.fetchContent = true
	if !st.includesFetchContent() {
		st.stop(inv.at, "after the include() at line "+strconv.Itoa(st.line(inv.at))+", which may load a FetchContent.cmake of the project's own")
	}
}

// open opens a block. A function or macro body runs only when a later
// call does, so the walk notes what its calls may do instead. What a
// block's own calls write, apply records as for any call, and a loop's
// variables at its foreach().
func (st *state) open(inv invocation, name string, args []earg) {
	st.blocks, st.elsed = append(st.blocks, name), append(st.elsed, false)
	st.guards = append(st.guards, policyGuard(name, args))
	st.savePolicies(inv, name, args)
	if name != "function" && name != "macro" {
		return
	}
	st.defining++
	defined := ""
	if len(args) > 0 && args[0].literal() {
		defined = strings.ToLower(args[0].text)
	}
	st.macros = append(st.macros, defined)
}

// savePolicies notes the policies at the open of a block inv, of name
// and args: a saved copy for a scope that restores them at its close, and
// else none; and from a loop whose body sets policies on, that the walk
// no longer knows them.
func (st *state) savePolicies(inv invocation, name string, args []earg) {
	var saved *policyState
	if name == "function" || name == "macro" || name == "block" && policyScope(args) {
		saved = &policyState{}
		*saved = st.pol
	}
	st.saved = append(st.saved, saved)
	if st.loops[inv.at] {
		st.pol.lost = "a loop at line " + strconv.Itoa(st.line(inv.at)) + " whose body sets policies, which may run again after them"
	}
}

// policyScope reports whether a block() of args has a policy scope of its
// own: SCOPE_FOR left out, or naming POLICIES.
func policyScope(args []earg) bool {
	scoped := slices.ContainsFunc(args, func(a earg) bool { return a.text == "SCOPE_FOR" })
	return !scoped || slices.ContainsFunc(args, func(a earg) bool { return a.text == "POLICIES" })
}

// tracked reports whether name, lowered, is a command the kind reads or
// whose effect the walk follows: one it reads, a block's opener or
// closer, one the walk records otherwise, or a FetchContent function. A
// file that redefines one is refused; a redefinition of any other command
// of the model ends the reading, and of any other command CMake has makes
// it one of the file's own.
func tracked(name string) bool {
	if _, ok := blockOpeners[name]; ok || blockClosers[name] || fetchContentFunctions[name] {
		return true
	}
	for c := range commands {
		if strings.EqualFold(c, name) {
			return true
		}
	}
	switch name {
	case "unset", "enable_language", "return", "include", "else", "elseif", "break", "continue", "cmake_language":
		return true
	}
	return false
}

// close closes the innermost block, the one closer ends in a file
// nesting has passed, and records a definition the block makes. CMake
// lets a file redefine any command, and its calls then run the file's
// body; a definition of a command the kind reads or follows is refused
// (tracked).
func (st *state) close(inv invocation) error {
	top := len(st.blocks) - 1
	opener := st.blocks[top]
	if st.saved[top] != nil && st.stopped == "" {
		st.pol = *st.saved[top]
	}
	st.blocks, st.elsed, st.saved, st.guards = st.blocks[:top], st.elsed[:top], st.saved[:top], st.guards[:top]
	if opener != "function" && opener != "macro" {
		return nil
	}
	st.defining--
	defined := st.macros[len(st.macros)-1]
	st.macros = st.macros[:len(st.macros)-1]
	return st.define(inv, defined)
}

// nesting is the error of the first call that CMake's check of the
// nesting of blocks refuses, or nil. CMake runs that check over the whole
// file before it runs any call (cmListFileParser::CheckNesting), so a
// misnested block anywhere, after the end of the reading too, fails the
// configure before any value is set: a closer of other than the
// innermost block, an else() or elseif() outside an if() or after its
// else(), or a block the file leaves open, the innermost of them.
func nesting(invs []invocation) error {
	var n nest
	for _, inv := range invs {
		if err := n.step(inv); err != nil {
			return err
		}
	}
	return n.unclosed()
}

// nest is the blocks open at a call as nesting walks the file, innermost
// last: the name of each, else for an if() after its else(), and the
// offset of the call that opened it, or for an if() of the last else()
// or elseif() in it, which CMake names when the file leaves it open.
type nest struct {
	names []string
	opens []int
}

// step takes the call inv into the nesting, or is its error.
func (n *nest) step(inv invocation) error {
	name := strings.ToLower(inv.name)
	_, opener := blockOpeners[name]
	switch {
	case opener:
		n.names, n.opens = append(n.names, name), append(n.opens, inv.at)
	case name == "else" || name == "elseif":
		return n.branch(inv, name)
	case blockClosers[name]:
		return n.close(inv, name)
	}
	return nil
}

// branch takes an else() or elseif() inv, of name, lowered: it must stand
// in an if() before its else().
func (n *nest) branch(inv invocation, name string) error {
	if !n.innermost("if") {
		return errorAt(inv.at, "%s() outside an if() or after its else(), which CMake refuses", inv.name)
	}
	top := len(n.names) - 1
	if name == "else" {
		n.names[top] = "else"
	}
	n.opens[top] = inv.at
	return nil
}

// close takes the closer inv, of name, lowered: it must close the
// innermost block, and endif() closes an if() after its else() too.
func (n *nest) close(inv invocation, name string) error {
	if closed := n.innermost(closes[name]) || name == "endif" && n.innermost("else"); !closed {
		return errorAt(inv.at, "%s() closes other than the innermost open block, which CMake refuses", inv.name)
	}
	n.names, n.opens = n.names[:len(n.names)-1], n.opens[:len(n.opens)-1]
	return nil
}

// innermost reports whether the innermost open block is name.
func (n *nest) innermost(name string) bool {
	return len(n.names) > 0 && n.names[len(n.names)-1] == name
}

// unclosed is the error of the innermost block left open at the end of
// the file, at the call that opened it or the last else() or elseif() of
// an if(), as CMake names it, or nil.
func (n *nest) unclosed() error {
	top := len(n.names) - 1
	if top < 0 {
		return nil
	}
	opener := strings.Replace(n.names[top], "else", "if", 1)
	return errorAt(n.opens[top], "a %s() that no end%s() closes, which CMake refuses", opener, opener)
}

// closes is the opener of the block each closer ends.
var closes = func() map[string]string {
	out := map[string]string{}
	for opener, closer := range blockOpeners {
		out[closer] = opener
	}
	return out
}()

// define records the definition of the command defined, "" when errata
// cannot read its name, whose end is the call inv: a name errata cannot
// read or a command of the model ends the reading, and a command the kind
// reads or follows is refused.
func (st *state) define(inv invocation, defined string) error {
	if defined == "" {
		st.stop(inv.at, "after a definition at line "+strconv.Itoa(st.line(inv.at))+" whose name errata cannot read, which may replace a command the kind reads")
	}
	if tracked(defined) {
		return errorAt(inv.at, "a definition of %s(), a command the kind reads or follows, which the file's body then replaces", defined)
	}
	if _, ok := modelled[defined]; ok {
		st.stop(inv.at, "after a definition at line "+strconv.Itoa(st.line(inv.at))+" of "+defined+"(), a command of the model, whose calls then run the file's body")
	}
	if defined != "" {
		st.defined[defined] = true
	}
	return nil
}

// stop records why the calls from the call at the offset at on may not
// run, keeping the first reason. From the end of the reading on, the walk
// keeps no state: the call it ended at may have set any policy and
// written any variable, so no value after it is literal, and no call
// after it is judged (admit): a call after the end that a CMake refuses
// fails the configure after every value before the end was set.
func (st *state) stop(at int, why string) {
	if st.stopped != "" {
		return
	}
	st.stopped, st.stoppedAt = why, at
	st.anyVar, st.anyContent = true, true
	st.pol.lost = "the end of the reading, " + why
}

// set records a set(): inside no block, with a literal name and literal
// values and neither PARENT_SCOPE nor CACHE, the variable's value; else
// that the variable, or any when its name is not literal, changed. One
// that raises nowhere changes nothing.
func (st *state) set(args []earg, certain bool) {
	if st.raisesNowhere("set", args) {
		return
	}
	if len(args) == 0 || !args[0].literal() {
		st.anyVar = true
		return
	}
	name := args[0].text
	value, normal := setValue(args[1:], certain)
	st.forget(name)
	if normal && len(st.blocks) == 0 && len(args) > 1 && value.literal() {
		st.vars[name] = binding{value: value.text, at: value.at}
	}
}

// raisesNowhere reports whether a call of the command name, lowered, with
// args sets the variable it names in its parent's scope, where the file
// has none: a set() or unset() of a literal name ending in PARENT_SCOPE,
// inside no block, of no name CMake reads before PARENT_SCOPE
// (scopelessName). Both CMakes then warn that the current scope has no
// parent and leave every variable as it was.
func (st *state) raisesNowhere(name string, args []earg) bool {
	n := len(args)
	return (name == "set" || name == "unset") && len(st.blocks) == 0 && n > 1 &&
		args[0].literal() && !scopelessName(args[0].text) &&
		args[n-1].literal() && args[n-1].text == "PARENT_SCOPE"
}

// scopelessName reports whether set() and unset() read the name as other
// than a normal variable's before they look for PARENT_SCOPE: ENV{, an
// environment variable, which both CMakes then write. CMake takes ENV{
// only with a name after it; every such name is taken here, which is the
// safe side. A name starting CACHE{ is read apart too, and setForm and
// unsetForm fail it before this matters (cacheEntryName).
func scopelessName(name string) bool {
	return strings.HasPrefix(name, "ENV{")
}

// setValue is the value a set() of the values args gives its variable,
// their texts joined by ;, and whether it sets the variable in the
// current scope as a normal variable: false for PARENT_SCOPE and CACHE.
// It is not literal when an argument is not, or their count is not
// certain.
func setValue(args []earg, certain bool) (earg, bool) {
	if n := len(args); n > 0 && args[n-1].literal() && args[n-1].text == "PARENT_SCOPE" {
		return joined(args[:n-1], certain), false
	}
	for i, a := range args {
		if a.literal() && a.text == "CACHE" {
			return joined(args[:i], certain), false
		}
	}
	return joined(args, certain), true
}

// joined is args as one value, their texts joined by ;, at the first's
// offset; not literal, written as the file writes them, when one is not
// or their count is not certain.
func joined(args []earg, certain bool) earg {
	if len(args) == 0 {
		return earg{}
	}
	out := earg{at: args[0].at}
	texts := make([]string, len(args))
	raws := make([]string, len(args))
	for i, a := range args {
		texts[i], raws[i] = a.text, a.raw
		if !a.literal() && out.why == "" {
			out.why = a.why
		}
	}
	if out.why == "" && !certain {
		out.why = "an argument errata cannot read, which may stand for any number of arguments"
	}
	out.text, out.raw = strings.Join(texts, ";"), strings.Join(raws, " ")
	return out
}

// writes records that a call wrote the variable its first argument names,
// or any variable when that is not literal.
func (st *state) writes(args []earg) {
	if len(args) == 0 || !args[0].literal() {
		st.anyVar = true
		return
	}
	st.forget(args[0].text)
}

// project records the variables a project() call writes: PROJECT_NAME and
// those starting PROJECT_ and with its name and _.
func (st *state) project(args []earg) {
	st.projected = true
	st.languages()
	if len(args) == 0 || !args[0].literal() {
		st.anyVar = true
		return
	}
	st.prefixes = append(st.prefixes, "PROJECT_", args[0].text+"_")
	st.projects = append(st.projects, "PROJECT", args[0].text)
}

// languages records what a project() or enable_language() call does
// beyond its own variables: it runs files a cache entry may name, such as
// CMAKE_PROJECT_INCLUDE, the toolchain file and the rules override, which
// may set any variable, and sets those presetVariable names. Every
// binding so far is forgotten, without anyVar, which would also stop the
// reading of FetchContent's declarations: a reference after the call
// resolves only from a set() after it.
func (st *state) languages() {
	for name := range st.vars {
		st.touched[name] = true
	}
	clear(st.vars)
}

// includesFetchContent reports whether an include(FetchContent) loads
// CMake's own module, and records what it writes when it does: variables
// whose names start FETCHCONTENT_, __FetchContent or _ep_, and commands it
// defines, which declare no content. It does so when the file has not
// written CMAKE_MODULE_PATH, which may hold a FetchContent.cmake of the
// project's own.
func (st *state) includesFetchContent() bool {
	if st.anyVar || st.touched["CMAKE_MODULE_PATH"] {
		return false
	}
	st.prefixes = append(st.prefixes, "FETCHCONTENT_", "__FetchContent", "_ep_")
	return true
}

// declare records the content a FetchContent_Declare() declared, or that
// it may have declared any when its name is not literal.
func (st *state) declare(args []earg) {
	if len(args) == 0 || !args[0].literal() {
		st.anyContent = true
		return
	}
	st.declared[strings.ToLower(args[0].text)] = true
}
