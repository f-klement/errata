package cmake

import (
	"strconv"
	"strings"
)

// policyState is the policies the walk stands under, as far as they
// decide whether CMake accepts a form of the model: the policy version
// the last cmake_minimum_required() or cmake_policy(VERSION) set, the
// policies a cmake_policy(SET) set since, NEW true and OLD false, and
// why the walk no longer knows them, or "".
type policyState struct {
	version [4]int
	set     map[int]bool
	lost    string
}

// policyIntroduced are the policies that decide whether CMake accepts a
// form of the model, each with the version that introduced it: a policy
// version from it on sets the policy NEW, and an earlier one leaves its
// OLD behaviour. CMP0139 makes PATH_EQUAL an operator of if() and
// while(), CMP0140 makes return() check its arguments, and CMP0153
// removes exec_program(); under the OLD behaviour of CMP0077, option()
// may give a developer warning.
var policyIntroduced = map[int][4]int{77: {3, 13}, 139: {3, 24}, 140: {3, 25}, 153: {3, 28}}

// policyCommands are the commands a policy of policyIntroduced removes:
// CMake refuses a call of one under the policy's NEW behaviour.
var policyCommands = map[string]int{"exec_program": 153}

// behaviour is whether policy n has its NEW behaviour, or why the walk
// cannot tell.
func (p policyState) behaviour(n int) (bool, string) {
	if p.lost != "" {
		return false, p.lost
	}
	if v, ok := p.set[n]; ok {
		return v, ""
	}
	return compareVersions(p.version, policyIntroduced[n]) >= 0, ""
}

// needs is the verdict of a form that CMake accepts only under the NEW
// behaviour of policy n when isNew, or only under its OLD behaviour: a
// failure under the other, or when the walk cannot tell which holds.
func (st *state) needs(n int, isNew bool, form string) (int, string) {
	got, why := st.pol.behaviour(n)
	name := "CMP" + strconv.Itoa(10000 + n)[1:]
	switch {
	case why != "":
		return fails(form + ", which CMake refuses under one behaviour of policy " + name + ", and " + why)
	case got != isNew:
		return fails(form + " under the behaviour policy " + name + " has here, which CMake refuses")
	}
	return inModel, ""
}

// policyVersionOf is the policy version a version v, which
// policyVersionWhy takes, sets: its maximum for a range, which both
// CMakes reach, and else v.
func policyVersionOf(v string) [4]int {
	lo, hi, isRange := strings.Cut(readVersion(v), "...")
	if isRange {
		lo = hi
	}
	out, _ := policyVersion(lo)
	if compareVersions(out, newestVersion) > 0 {
		return newestVersion
	}
	return out
}

// setPolicies records a call that sets policies, cmake_minimum_required()
// or cmake_policy(), whose form the model took. At the top level a
// VERSION sets every policy by it and SET one policy, and so does a SET
// inside the if(POLICY) of its policy (guardedSet); inside any other
// block the walk does not follow which ran, and no longer knows the
// policies.
func (st *state) setPolicies(name string, args []earg, line int) {
	version, isVersion := versionArg(args)
	isSet := name == "cmake_policy" && policySet(args)
	switch {
	case !isVersion && !isSet:
	case isSet && (len(st.blocks) == 0 || st.guardedSet(args) > 0):
		st.pol.set = withPolicy(st.pol.set, policyNumber(args[1].text), args[2].text == "NEW")
	case len(st.blocks) > 0:
		st.pol.lost = "a policy call inside a block at line " + strconv.Itoa(line) + ", which the walk does not follow"
	default:
		st.pol = policyState{version: policyVersionOf(version)}
	}
}

// versionArg is the version a VERSION of args, a call of
// cmake_minimum_required() or cmake_policy(), names after an optional
// FATAL_ERROR, and whether args hold one.
func versionArg(args []earg) (string, bool) {
	switch {
	case len(args) > 1 && args[0].text == "VERSION":
		return args[1].text, true
	case len(args) > 2 && args[0].text == "FATAL_ERROR" && args[1].text == "VERSION":
		return args[2].text, true
	}
	return "", false
}

// withPolicy is a copy of set with policy n set NEW when isNew, and OLD
// otherwise. The copy leaves a set a policy scope saved as it was.
func withPolicy(set map[int]bool, n int, isNew bool) map[int]bool {
	out := make(map[int]bool, len(set)+1)
	for k, v := range set {
		out[k] = v
	}
	out[n] = isNew
	return out
}

// policyLoops are the offsets of the foreach() and while() calls whose
// bodies set policies: a call of the body may run again after them, so
// the walk does not know the policies from the loop on.
func policyLoops(invs []invocation) map[int]bool {
	out := map[int]bool{}
	var open []int
	for _, inv := range invs {
		switch strings.ToLower(inv.name) {
		case "foreach", "while":
			open = append(open, inv.at)
		case "endforeach", "endwhile":
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		case "cmake_policy", "cmake_minimum_required":
			for _, at := range open {
				out[at] = true
			}
		}
	}
	return out
}

// warningSwitches are the variables that turn CMake's warnings into
// errors, each with whether a value of it leaves them warnings:
// CMAKE_ERROR_DEPRECATED a deprecation warning when on, and
// CMAKE_SUPPRESS_DEVELOPER_ERRORS a developer warning when set to other
// than on or empty. Both CMakes fail a message(DEPRECATION) under the first and
// 3.31.6 a message(AUTHOR_WARNING) under the second.
var warningSwitches = map[string]func(string) bool{
	"CMAKE_ERROR_DEPRECATED":          func(v string) bool { return !isOn(v) },
	"CMAKE_SUPPRESS_DEVELOPER_ERRORS": func(v string) bool { return v == "" || isOn(v) },
}

// developerSwitch and deprecationSwitch are the warningSwitches that
// turn CMake's developer and deprecation warnings into errors.
const (
	developerSwitch   = "CMAKE_SUPPRESS_DEVELOPER_ERRORS"
	deprecationSwitch = "CMAKE_ERROR_DEPRECATED"
)

// deprecatedForm is the verdict of form, at which CMake gives a
// deprecation warning: a failure after a call that may have set
// deprecationSwitch, which turns it into an error.
func (st *state) deprecatedForm(form string) (int, string) {
	if st.mayHaveSet(deprecationSwitch) {
		return fails(form + ", at which CMake gives a deprecation warning, after a call that may have set " + deprecationSwitch + ", which turns it into an error")
	}
	return inModel, ""
}

// mayHaveSet reports whether a call before may have written the variable
// name, which CMake itself does not set: one that wrote it, or one errata
// cannot name the variables of (unknownVariables).
func (st *state) mayHaveSet(name string) bool {
	return st.touched[name] || st.unknownVariables() != ""
}

// isOn reports whether CMake reads v as on: 1, ON, YES, TRUE or Y, in any
// case.
func isOn(v string) bool {
	switch strings.ToUpper(v) {
	case "1", "ON", "YES", "TRUE", "Y":
		return true
	}
	return false
}

// policyGuard is the policy an if() of args tests with POLICY alone, as
// in if(POLICY CMP0091), or 0: both CMakes read it as true when they
// know the policy and false when not.
func policyGuard(name string, args []earg) int {
	if name != "if" || len(args) != 2 || args[0].text != "POLICY" || !args[0].literal() {
		return 0
	}
	return policyOf(args[1])
}

// policyOf is the number of the policy a names, literal CMP and four
// digits, or 0 for any other argument and for CMP0000.
func policyOf(a earg) int {
	n, ok := strings.CutPrefix(a.text, "CMP")
	if !a.literal() || !ok || len(n) != 4 || !isNumber(n) {
		return 0
	}
	return policyNumber(a.text)
}

// guardedSet is the policy a cmake_policy(SET) of args sets to NEW or
// OLD directly inside the if(POLICY) of the same policy, at the top
// level and in its first branch, before any elseif() or else(), or 0. Such a call runs on a CMake that
// knows the policy and on no other, so it sets the policy wherever the
// policy exists, as a SET at the top level does.
func (st *state) guardedSet(args []earg) int {
	if len(st.blocks) != 1 || st.elsed[0] || st.guards[0] == 0 || len(args) != 3 || args[0].text != "SET" ||
		policyOf(args[1]) != st.guards[0] || args[2].text != "NEW" && args[2].text != "OLD" {
		return 0
	}
	return st.guards[0]
}
