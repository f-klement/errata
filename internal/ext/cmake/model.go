package cmake

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The model is the calls whose effect the walk follows. A value is
// literal only when every call a plain configure runs before it, and the
// call that gives it, is a call of a command in modelled, in a form its
// check accepts. A call of any other command, or a form a check does not
// accept, ends the reading: every value after it is not literal, and
// the walk judges no call from there on, so a value before the end stays
// literal though a later call fails the configure. A call before the end
// that may fail the configure on CMake 3.31.6 or 4.5.1 makes every value
// of the file not literal: a form a check refuses, a command CMake does
// not have (refusedCommands, or none of cmakeCommands), and
// message(FATAL_ERROR) or message(SEND_ERROR). What the build machine
// has, a compiler, a package, a module file an include() names, is
// outside the model, as a -D definition is.

// The verdicts a check gives a call.
const (
	// inModel is a call the walk follows.
	inModel = iota
	// endsModel is a call whose effect the walk does not follow: every
	// value after it is not literal.
	endsModel
	// failsModel is a call either CMake may refuse: every value of the
	// file is not literal.
	failsModel
)

// model is a command of the model: the check of a call's form, which
// gives the call's verdict and why, and why the command is in the model.
type model struct {
	check  func(st *state, args []earg, certain bool) (int, string)
	reason string
}

// modelled are the commands of the model, lowered.
var modelled = map[string]model{
	"cmake_minimum_required": {minimumForm, "it sets the policies every value after it is read under"},
	"cmake_policy":           {policyForm, "it sets or reads policies, which decide how later calls read"},
	"project":                {projectForm, "the kind reads it, and it writes the variables presetVariable and the walk name"},
	"enable_language":        {languageForm, "it writes the variables presetVariable names, measured for each language"},
	"set":                    {setForm, "the kind reads it, and the walk follows the variable it writes"},
	"unset":                  {unsetForm, "the walk follows the variable it removes"},
	"option":                 {optionForm, "the kind reads it, and the walk follows the variable it writes"},
	"message":                {messageForm, "it writes nothing; its modes that fail the configure are refused"},
	"return":                 {returnForm, "the walk ends the reading at it; policy CMP0140 decides which arguments it takes"},
	"find_package":           {findPackageForm, "the kind reads it; the walk ends the reading after it, since it runs a find module"},
	"include":                {includeForm, "include(FetchContent) defines the functions the walk knows; any other ends the reading"},
	"fetchcontent_declare":   {declareForm, "the kind reads it, and it only records the declaration"},
	"if":                     {conditionForm, "a block, whose calls are not literal; its condition must be one both CMakes parse"},
	"elseif":                 {elseForm, "a branch of an if(), whose condition must be one both CMakes parse"},
	"else":                   {elseForm, "a branch of an if()"},
	"while":                  {whileForm, "a block, whose calls are not literal; its condition must be one errata shows false, since a loop errata cannot bound may never end"},
	"foreach":                {foreachForm, "a block, whose calls are not literal, and that writes its loop variable"},
	"block":                  {blockForm, "a block, whose calls are not literal"},
	"function":               {definitionForm, "a definition, whose body runs only when a call of it does"},
	"macro":                  {definitionForm, "a definition, whose body runs only when a call of it does"},
	"break":                  {loopForm, "it leaves a loop, whose calls are not literal"},
	"continue":               {loopForm, "it goes on with a loop, whose calls are not literal"},
	"endif":                  {anyForm, "it closes a block"},
	"endforeach":             {anyForm, "it closes a block"},
	"endwhile":               {anyForm, "it closes a block"},
	"endblock":               {anyForm, "it closes a block"},
	"endfunction":            {anyForm, "it closes a definition"},
	"endmacro":               {anyForm, "it closes a definition"},
}

// judge is the verdict of a call of the command name, lowered, whose
// arguments are args, and why.
func (st *state) judge(name string, args []earg, certain bool) (int, string) {
	if st.defined[name] || st.defining > 0 && st.defines[name] {
		return endsModel, "a command the file defines, whose body the walk does not follow"
	}
	if why, refused := refusedCommands[name]; refused {
		return failsModel, why
	}
	if !st.known(name) {
		return failsModel, "a command CMake does not have"
	}
	if _, ok := modelled[name]; ok {
		return st.modelForm(name, args, certain)
	}
	if n, ok := policyCommands[name]; ok {
		if verdict, why := st.needs(n, false, "a command the policy removes"); verdict == failsModel {
			return verdict, why
		}
	}
	return endsModel, "a command the kind does not model"
}

// modelForm is the verdict of the model on a call of the command name, a
// command of the model, with args: a failure when it writes a variable
// CMake reads (writesWhy), which one that raises nowhere does not, else
// its form's.
func (st *state) modelForm(name string, args []earg, certain bool) (int, string) {
	if why := writesWhy(name, args, certain); why != "" && !st.raisesNowhere(name, args) {
		return fails(why)
	}
	return modelled[name].check(st, args, certain)
}

// known reports whether CMake has the command name, lowered, at a call of
// it, past what refusedCommands names: one of its own, a FetchContent
// function after include(FetchContent), or _ and a command of its own the
// file defines, which CMake keeps under that name.
func (st *state) known(name string) bool {
	original, wrapped := strings.CutPrefix(name, "_")
	return cmakeCommands[name] || fetchContentFunctions[name] && st.fetchContent ||
		wrapped && cmakeCommands[original] && st.defines[original]
}

// admit records the verdict of the call inv, outside a definition and
// before the end of the reading: a failure for the whole file, or the end
// of the reading. A call after the end is not judged, nor one inside a
// function or macro body, which runs only when a call of it does, and
// such a call ends the reading.
func (st *state) admit(inv invocation, args []earg, certain bool) {
	if st.stopped != "" || st.defining > 0 {
		return
	}
	verdict, why := st.judge(strings.ToLower(inv.name), args, certain)
	where := inv.name + "() at line " + strconv.Itoa(st.line(inv.at))
	switch {
	case verdict == failsModel && st.failed == "":
		st.failed = "the " + where + " may fail the configure: " + why
	case verdict == endsModel:
		st.stop(inv.at, "after the "+where+", "+why)
	}
}

// fails is the verdict of a form that may fail the configure.
func fails(why string) (int, string) { return failsModel, why }

// anyForm accepts every form.
func anyForm(*state, []earg, bool) (int, string) { return inModel, "" }

// readable is why args, the arguments of a call that reads keywords, are
// not a form a check can judge, or "": an argument errata cannot read, or
// a count it cannot be sure of, may be a keyword or none.
func readable(args []earg, certain bool) string {
	if !certain {
		return "an argument errata cannot read, which may stand for any number of arguments"
	}
	for _, a := range args {
		if !a.literal() {
			return "an argument errata cannot read, which may be a keyword"
		}
	}
	return ""
}

// minimumForm accepts VERSION and a policy version, with FATAL_ERROR
// before or after them, as both CMakes do, and nothing else.
func minimumForm(st *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" {
		return fails(why)
	}
	rest := args
	if len(rest) > 0 && rest[0].text == "FATAL_ERROR" {
		rest = rest[1:]
	}
	if len(rest) == 3 && rest[2].text == "FATAL_ERROR" {
		rest = rest[:2]
	}
	if len(rest) != 2 || rest[0].text != "VERSION" {
		return fails("a form other than VERSION and one version, which the model does not take")
	}
	return policyVersionForm(st, rest[1].text)
}

// policyVersionForm is the verdict of a call that sets the policy version
// v: a failure for a version CMake refuses, and for one that reads
// variables a call before may have written, such as a policy default or
// CMAKE_POLICY_VERSION_MINIMUM, or that CMake deprecates (deprecatedForm);
// in a block, the end of the reading (policyPlace).
func policyVersionForm(st *state, v string) (int, string) {
	if why := policyVersionWhy(v); why != "" {
		return fails(why)
	}
	if verdict, why := st.readsVariables("a policy version, which a policy default or CMAKE_POLICY_VERSION_MINIMUM changes"); verdict != inModel {
		return verdict, why
	}
	if compareVersions(policyVersionOf(v), deprecatedBefore) < 0 {
		if verdict, why := st.deprecatedForm("a policy version before 3.10"); verdict != inModel {
			return verdict, why
		}
	}
	return policyPlace(st)
}

// deprecatedBefore is the policy version before which both CMakes give a
// deprecation warning at cmake_minimum_required() and
// cmake_policy(VERSION).
var deprecatedBefore = [4]int{3, 10}

// policyPlace is the verdict of a call that sets policies, by where it
// stands: in a block, the walk does not follow which policies hold after,
// unless a block around it has a policy scope of its own, which restores
// them at its end (savePolicies).
func policyPlace(st *state) (int, string) {
	if len(st.blocks) > 0 && !slices.ContainsFunc(st.saved, func(p *policyState) bool { return p != nil }) {
		return endsModel, "inside a block without a policy scope, where the walk does not follow the policies it sets"
	}
	return inModel, ""
}

// policyForm accepts cmake_policy(VERSION) of a policy version,
// SET of a policy both CMakes know to NEW, or to OLD from oldestOld on,
// and GET of one into a variable other than a warningSwitches. OLD of an
// earlier policy, which CMake 4 refuses, PUSH and POP, which must
// balance, and the rest are refused.
func policyForm(st *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" {
		return fails(why)
	}
	switch {
	case len(args) == 2 && args[0].text == "VERSION":
		return policyVersionForm(st, args[1].text)
	case st.guardedSet(args) > 0:
		return guardedSetForm(st, args[1].text, args[2].text)
	case policySet(args):
		return policySetForm(st, args[2].text)
	case len(args) == 3 && args[0].text == "GET" && knownPolicy(args[1].text):
		return inModel, ""
	}
	return fails("a form other than VERSION, SET to NEW or OLD, or GET of a policy CMake 3.31.6 knows, which the model does not take")
}

// policySetForm is the verdict on a cmake_policy(SET) to value, NEW or
// OLD: OLD gives a deprecation warning a switch may make an error
// (deprecatedForm), and either sets a policy the walk must follow
// (policyPlace).
func policySetForm(st *state, value string) (int, string) {
	if value == "OLD" {
		if verdict, why := st.deprecatedForm("SET to OLD"); verdict != inModel {
			return verdict, why
		}
	}
	return policyPlace(st)
}

// guardedSetForm is the verdict on a cmake_policy(SET) of policy p to
// value inside if(POLICY p) (guardedSet): OLD of a policy before
// oldestOld, which CMake 4 refuses, fails, and OLD warns as
// policySetForm says. A policy CMake 3.31.6 does not know runs only on a
// CMake that does, and decides no form of the model.
func guardedSetForm(st *state, p, value string) (int, string) {
	if value == "OLD" && policyNumber(p) < oldestOld {
		return fails("SET to OLD of a policy before CMP0066, which CMake 4 refuses")
	}
	if value == "OLD" {
		return st.deprecatedForm("SET to OLD")
	}
	return inModel, ""
}

// policySet reports whether args are SET, a policy both CMakes know and
// NEW, or OLD of a policy from oldestOld on.
func policySet(args []earg) bool {
	if len(args) != 3 || args[0].text != "SET" || !knownPolicy(args[1].text) {
		return false
	}
	return args[2].text == "NEW" || args[2].text == "OLD" && policyNumber(args[1].text) >= oldestOld
}

// oldestOld is the first policy CMake 4.5.1 lets a file set to OLD; it
// refuses OLD of every one before, and 3.31.6 of none (measured on all 181
// policies of both).
const oldestOld = 66

// policyNumber is the number of p, a policy knownPolicy takes.
func policyNumber(p string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(p, "CMP"))
	return n
}

// newestPolicy is the last policy CMake 3.31.6 knows, the older release
// checked; it refuses a later one.
const newestPolicy = 180

// knownPolicy reports whether p names a policy both CMakes know: CMP and
// four digits, up to newestPolicy.
func knownPolicy(p string) bool {
	n, ok := strings.CutPrefix(p, "CMP")
	if !ok || len(n) != 4 || !isNumber(n) {
		return false
	}
	return policyNumber(p) <= newestPolicy
}

// oldestVersion and newestVersion bound the policy versions both CMakes
// accept: CMake 4.5.1 refuses one before 3.5, and 3.31.6 one after itself.
var (
	oldestVersion = [4]int{3, 5}
	newestVersion = [4]int{3, 31, 6}
)

// policyVersionWhy is why CMake 3.31.6 or 4.5.1 refuses v as the
// version of a cmake_minimum_required() or a cmake_policy(VERSION), or
// "": a version is two to four numbers between dots, from oldestVersion
// to newestVersion, and a range, min...max, adds a max not before min.
func policyVersionWhy(v string) string {
	lo, hi, isRange := strings.Cut(readVersion(v), "...")
	low, ok := policyVersion(lo)
	switch {
	case !ok:
		return "a version other than two to four numbers between dots, which the model does not take"
	case compareVersions(low, oldestVersion) < 0:
		return "a version before 3.5, which CMake 4 refuses"
	case compareVersions(low, newestVersion) > 0:
		return "a version after 3.31.6, which CMake 3.31.6 refuses"
	case !isRange:
		return ""
	}
	high, ok := policyVersion(hi)
	if !ok || compareVersions(high, low) < 0 {
		return "a range whose maximum is not a version from its minimum on, which CMake refuses"
	}
	return ""
}

// readVersion is the version both CMakes read in v: v itself, or the part
// before a .. that is no range's ..., since CMake reads a version's
// numbers up to the first character that ends them and ignores the rest.
// So 3.15..4.3 is 3.15 and 3.24..3.10 is 3.24 (measured on both CMakes:
// the policies each sets, and the refusals of 3.4..3.20 and 3.32..4.0).
func readVersion(v string) string {
	if strings.Contains(v, "...") {
		return v
	}
	lo, _, _ := strings.Cut(v, "..")
	return lo
}

// policyVersion is v's numbers, when it is two to four numbers between
// dots.
func policyVersion(v string) ([4]int, bool) {
	var out [4]int
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return out, false
	}
	for i, p := range parts {
		if !isNumber(p) {
			return out, false
		}
		out[i], _ = strconv.Atoi(p)
	}
	return out, true
}

// compareVersions is a's order against b: negative before, zero equal,
// positive after.
func compareVersions(a, b [4]int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

// projectForm accepts a name and languages, or a name and the keywords
// of projectKeywords, each at most once, with one value each but
// LANGUAGES, which takes any number. Each language is judged by
// languagesForm.
func projectForm(st *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" || len(args) == 0 {
		return fails(cmp.Or(why, "no name, which CMake refuses"))
	}
	langs, why := projectLanguages(args[1:])
	if why != "" {
		return fails(why)
	}
	if verdict, why := st.readsVariables("project(), which runs the hooks, the toolchain and the compilers variables name"); verdict != inModel {
		return verdict, why
	}
	if verdict, why := st.compilersForm("project()", langs); verdict != inModel {
		return verdict, why
	}
	return languagesForm(langs)
}

// projectLanguages are the languages of project()'s arguments after its
// name, or why the model does not take their form.
func projectLanguages(rest []earg) ([]earg, string) {
	if len(rest) == 0 || !hasProjectKeyword(rest) {
		return rest, ""
	}
	seen := map[string]bool{}
	var langs []earg
	for i := 0; i < len(rest); i++ {
		n, why := projectKeyword(rest, i, seen)
		if why != "" {
			return nil, why
		}
		switch {
		case rest[i].text == "LANGUAGES" && n == 0:
			// CMake reads LANGUAGES with no language as NONE.
			langs = append(langs, earg{text: "NONE", at: rest[i].at})
		case rest[i].text == "LANGUAGES":
			langs = append(langs, rest[i+1:i+1+n]...)
		}
		i += n
	}
	return langs, ""
}

// projectKeyword is how many values follow the keyword at rest[i], or why
// the model does not take it there: an argument that is no keyword, a
// keyword seen before, or a keyword without the values it takes.
func projectKeyword(rest []earg, i int, seen map[string]bool) (int, string) {
	kw := rest[i].text
	if !projectKeywords[kw] || seen[kw] {
		return 0, "an argument or a keyword given twice where project() takes a keyword, which CMake refuses"
	}
	seen[kw] = true
	n := valuesUntilKeyword(rest[i+1:])
	switch {
	case kw != "LANGUAGES" && n != 1,
		kw == "VERSION" && !projectVersion(rest[i+1].text):
		return 0, "a keyword without the one value it takes, or a version CMake refuses"
	}
	return n, ""
}

// projectVersion reports whether v is a version project() takes: one to
// four numbers between dots.
func projectVersion(v string) bool {
	return isVersion(v) && strings.Count(v, ".") < 4
}

// hasProjectKeyword reports whether a keyword of project() is among args.
func hasProjectKeyword(args []earg) bool {
	for _, a := range args {
		if _, ok := projectKeywords[a.text]; ok {
			return true
		}
	}
	return false
}

// valuesUntilKeyword counts the arguments before the next keyword of
// project().
func valuesUntilKeyword(args []earg) int {
	for i, a := range args {
		if _, ok := projectKeywords[a.text]; ok {
			return i
		}
	}
	return len(args)
}

// languageForm accepts enable_language() of measured languages, with
// OPTIONAL, which both CMakes ignore.
func languageForm(st *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" {
		return fails(why)
	}
	if verdict, why := st.readsVariables("enable_language(), which runs the compilers and the files variables name"); verdict != inModel {
		return verdict, why
	}
	var langs []earg
	for _, a := range args {
		if a.text != "OPTIONAL" {
			langs = append(langs, a)
		}
	}
	if len(langs) == 0 {
		return fails("no language, which the model does not take")
	}
	if !st.projected {
		return fails("enable_language() before any project(), which CMake refuses")
	}
	if verdict, why := st.compilersForm("enable_language()", langs); verdict != inModel {
		return verdict, why
	}
	return languagesForm(langs)
}

// languagesForm is the verdict of enabling langs: in the model when each
// is NONE or measured; the end of the reading when one is a language
// both CMakes have that no pod could measure; a failure for any other.
func languagesForm(langs []earg) (int, string) {
	verdict, why := inModel, ""
	for _, l := range langs {
		switch {
		case l.text == "NONE" || measuredLanguages[l.text]:
		case cmakeLanguages[l.text]:
			verdict, why = endsModel, "the language "+l.text+", whose variables no pod could measure"
		default:
			return fails("the language " + strconv.Quote(l.text) + ", which CMake 3.31.6 or 4.5.1 does not have")
		}
	}
	return verdict, why
}

// cacheTypes are the types of a cache entry CMake takes without
// converting.
var cacheTypes = map[string]bool{"BOOL": true, "FILEPATH": true, "PATH": true, "STRING": true, "INTERNAL": true}

// setForm accepts a set() as cmSetCommand reads it: a name and values,
// then PARENT_SCOPE, or CACHE, a type and a docstring, and FORCE, at the
// end. CACHE last or second last, and FORCE without CACHE before its
// type, fail, and so does a value of warningSwitches that may turn
// warnings into errors. A set() whose arguments errata cannot read fails
// when one of them may be such a CACHE or FORCE (unknownSetForm). A
// CACHE the kind would take for the cache's but CMake does not, and an
// unknown type, which CMake converts to STRING, end the reading. A name
// starting CACHE{ fails (cacheEntryName), and one errata cannot read
// that may start so ends the reading (mayStartCacheEntry).
func setForm(st *state, args []earg, certain bool) (int, string) {
	n := len(args)
	if n == 0 {
		return fails("no name, which CMake refuses")
	}
	switch {
	case namesCacheEntry(args):
		return fails(cacheEntryWhy)
	case mayStartCacheEntry(args[0]):
		return endsModel, "a name errata cannot read that may start CACHE{, " + cacheEntryReading
	case args[n-1].literal() && args[n-1].text == "PARENT_SCOPE":
		return st.parentScopeForm()
	case !certain || readable(args, true) != "":
		return unknownSetForm(st, args)
	}
	return cacheForm(st, args)
}

// literalTail is the arguments that end args whose text decides where
// CMake finds CACHE and FORCE: literal ones, and a word (pathWord).
func literalTail(args []earg) []earg {
	tail := len(args)
	for tail > 0 && (args[tail-1].literal() || args[tail-1].word) {
		tail--
	}
	return args[tail:]
}

// cacheWordLast reports whether end, two or more literal arguments,
// holds FORCE last or CACHE in either of its last two places.
func cacheWordLast(end []earg) bool {
	k := len(end)
	return end[k-1].text == "FORCE" || end[k-1].text == "CACHE" || end[k-2].text == "CACHE"
}

// unknownSetForm is the verdict of a set() of args, one of which errata
// cannot read, by the arguments that end it whose text decides
// (literalTail): CMake looks for CACHE among the last three or four
// arguments and for FORCE in the last, so an argument errata cannot read
// there may be either. Every argument such, or three or more at the end,
// but FORCE last and no CACHE fourth last, settle where CACHE stands; two
// settle all but whether CACHE comes before them, which makes the first a
// cache type. Where they settle less, CMake may refuse the call or make a
// cache entry, so it ends the reading: the values before it stay
// literal.
func unknownSetForm(st *state, args []earg) (int, string) {
	end := literalTail(args)
	k := len(end)
	switch {
	case settled(args, end):
		return cacheForm(st, args)
	case k < 2 || cacheWordLast(end):
		return endsModel, "an argument errata cannot read where CMake looks for CACHE or FORCE, which CMake refuses in some places"
	case k == 2 && !cacheTypes[end[0].text] && st.mayHaveSet(developerSwitch):
		return endsModel, "an argument errata cannot read that may make a cache entry of an unknown type, whose warning a call before may have turned into an error"
	}
	return inModel, ""
}

// settled reports whether end, the literal arguments that end args,
// settle where a CACHE stands: every argument, or three or more but a
// last other than FORCE.
func settled(args, end []earg) bool {
	k := len(end)
	return k == len(args) || k >= 4 || k == 3 && end[2].text != "FORCE"
}

// cacheForm is the verdict of a set() of args, which errata counts, by
// where its CACHE stands and the type after it.
func cacheForm(st *state, args []earg) (int, string) {
	at, why := cacheAt(args)
	switch {
	case why != "":
		return fails(why)
	case at > 0 && !cacheTypes[args[at+1].text]:
		return unknownTypeForm(st)
	case hasCache(args[:max(at, 0)]) || at < 0 && hasCache(args):
		return endsModel, "a CACHE among the values, which the kind would take for the cache's"
	}
	return inModel, ""
}

// cacheAt is the place of the CACHE that makes a set() a cache set, as
// cmSetCommand finds it, or -1; or why cmSetCommand refuses the call.
func cacheAt(args []earg) (int, string) {
	n, force := len(args), 0
	if n > 4 && args[n-1].text == "FORCE" {
		force = 1
	}
	if n > 3 && args[n-3-force].text == "CACHE" {
		return n - 3 - force, ""
	}
	if args[n-1].text == "CACHE" || n > 1 && args[n-2].text == "CACHE" || force == 1 {
		return -1, "CACHE without a type and a docstring, or FORCE without CACHE, which CMake refuses"
	}
	return -1, ""
}

// unknownTypeForm is the verdict of a cache entry of a type CMake does
// not know, which it converts to STRING with a developer warning: a
// failure when a call before may have turned the warning into an error.
func unknownTypeForm(st *state) (int, string) {
	if st.mayHaveSet(developerSwitch) {
		return fails("a cache type CMake converts to STRING with a warning, which a call before may have turned into an error")
	}
	return endsModel, "a cache type CMake converts to STRING"
}

// hasCache reports whether a CACHE is among args past the name.
func hasCache(args []earg) bool {
	for i := 1; i < len(args); i++ {
		if args[i].text == "CACHE" {
			return true
		}
	}
	return false
}

// cacheEntryName reports whether set() and unset() of the name take it
// as a cache entry's on CMake 4.5.1, by a signature CMake 3.31.6 lacks,
// which reads it as a normal variable's: a name starting CACHE{.
// CMake 4.5.1 refuses such a set() without VALUE ("set Required argument
// 'VALUE' is missing."), and with VALUE it sets the cache entry, such as
// CMAKE_C_COMPILER, whatever PARENT_SCOPE follows; unset() removes the
// entry, with PARENT_SCOPE too. The two releases read every such call
// apart, so it fails the file. CMake reads CACHE{} and a name missing its
// closing brace, such as CACHE{Zx, as normal names, and those fail too,
// which is the safe side.
func cacheEntryName(name string) bool { return strings.HasPrefix(name, cachePrefix) }

// namesCacheEntry reports whether args, those of a set() or unset(),
// start with a literal name starting CACHE{ (cacheEntryName).
func namesCacheEntry(args []earg) bool {
	return len(args) > 0 && args[0].literal() && cacheEntryName(args[0].text)
}

// cacheEntryReading is how the two releases read a name starting CACHE{.
const cacheEntryReading = "which CMake 4.5.1 reads as a cache entry's, refusing a set() of it without VALUE, and CMake 3.31.6 as a variable's"

// cacheEntryWhy is why a set() or unset() of a name starting CACHE{
// fails the file (cacheEntryName).
const cacheEntryWhy = "a name starting CACHE{, " + cacheEntryReading

// mayStartCacheEntry reports whether a, a name errata cannot read, may
// expand to one starting CACHE{ (cacheEntryName): a bracket argument's
// text starts so, which CMake hands on as written; any other's text as
// written, up to the first $, @ or \, where errata stops knowing it, is
// CACHE{ or the start of it, or begins with it.
func mayStartCacheEntry(a earg) bool {
	switch {
	case a.literal():
		return false
	case strings.HasPrefix(a.raw, "["):
		return cacheEntryName(a.text)
	}
	lead := strings.TrimPrefix(a.raw, `"`)
	if i := strings.IndexAny(lead, `$@\`); i >= 0 {
		lead = lead[:i]
	}
	n := min(len(lead), len(cachePrefix))
	return lead[:n] == cachePrefix[:n]
}

// cachePrefix starts a name set() and unset() of CMake 4.5.1 take as a
// cache entry's (cacheEntryName).
const cachePrefix = "CACHE{"

// unsetForm accepts unset() of a name, alone or with CACHE or
// PARENT_SCOPE (parentScopeForm), but a name starting CACHE{
// (cacheEntryName).
func unsetForm(st *state, args []earg, certain bool) (int, string) {
	switch {
	case !certain:
		return fails("an argument errata cannot read, which may stand for any number of arguments")
	case namesCacheEntry(args):
		return fails(cacheEntryWhy)
	case len(args) == 2 && args[1].literal() && args[1].text == "PARENT_SCOPE":
		return st.parentScopeForm()
	case len(args) == 1,
		len(args) == 2 && args[1].literal() && args[1].text == "CACHE":
		return inModel, ""
	}
	return fails("a form other than a name with CACHE or PARENT_SCOPE, which CMake refuses")
}

// parentScopeForm is the verdict of a set() or unset() to PARENT_SCOPE,
// at which CMake warns when the current scope has no parent: a failure
// after a call that may have set developerSwitch, which turns the warning
// into an error on CMake 3.31.6.
func (st *state) parentScopeForm() (int, string) {
	if st.mayHaveSet(developerSwitch) {
		return fails("PARENT_SCOPE, at which CMake warns when the current scope has no parent, after a call that may have set " + developerSwitch + ", which turns the warning into an error")
	}
	return inModel, ""
}

// optionForm accepts option() of a name, a help text and a value or none,
// which is OFF. Under the OLD behaviour of policy CMP0077 CMake gives a
// developer warning at it when a normal variable of the name is set, so
// it fails after a call that may have turned that warning into an error,
// unless the policy is NEW (measured on CMake 3.31.6 and 4.5.1 under
// policy versions 3.10 to 3.21).
func optionForm(st *state, args []earg, certain bool) (int, string) {
	if !certain || len(args) < 2 || len(args) > 3 {
		return fails("other than two or three arguments, which CMake refuses")
	}
	if !st.mayHaveSet(developerSwitch) {
		return inModel, ""
	}
	if isNew, why := st.pol.behaviour(77); !isNew || why != "" {
		return fails("an option() CMake may warn at under the OLD behaviour of policy CMP0077, after a call that may have set " + developerSwitch + ", which turns the warning into an error")
	}
	return inModel, ""
}

// messageForm accepts a message() whose first argument is literal and is
// not FATAL_ERROR or SEND_ERROR, which fail the configure, nor a warning
// that a call before may have turned into an error (warningModes).
func messageForm(st *state, args []earg, _ bool) (int, string) {
	switch {
	case len(args) == 0:
		return fails("no argument, which CMake refuses")
	case !args[0].literal():
		return fails("a first argument errata cannot read, which may be FATAL_ERROR or SEND_ERROR")
	case args[0].text == "FATAL_ERROR", args[0].text == "SEND_ERROR":
		return fails(args[0].text + ", which fails it")
	}
	if switched, ok := warningModes[args[0].text]; ok && st.mayHaveSet(switched) {
		return fails(args[0].text + " after a call that may have set " + switched + ", which turns it into an error")
	}
	return inModel, ""
}

// warningModes are the modes of message() a variable of warningSwitches
// turns into an error, each with the variable.
var warningModes = map[string]string{"DEPRECATION": deprecationSwitch, "AUTHOR_WARNING": developerSwitch}

// findPackageForm accepts a find_package() whose arguments are a form
// cmFindPackageCommand takes.
func findPackageForm(st *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" || len(args) == 0 {
		return fails(cmp.Or(why, "no name, which CMake refuses"))
	}
	if verdict, why := st.readsVariables("find_package(), which variables such as CMAKE_DISABLE_FIND_PACKAGE_<name> decide"); verdict != inModel {
		return verdict, why
	}
	_, why, i := spec{}.findPackageVersion(args)
	_, more := spec{}.components(args, i)
	if why := cmp.Or(why, more); why != "" {
		return fails(why)
	}
	return inModel, ""
}

// includeForm accepts include(FetchContent), which the walk knows; any
// other include() runs code the walk does not read.
func includeForm(_ *state, args []earg, certain bool) (int, string) {
	if isFetchContent(args, certain) {
		return inModel, ""
	}
	return endsModel, "which runs a file errata does not read"
}

// isFetchContent reports whether args, an include()'s, name CMake's
// FetchContent module alone.
func isFetchContent(args []earg, certain bool) bool {
	return certain && len(args) == 1 && args[0].literal() && args[0].text == "FetchContent"
}

// declareForm accepts a FetchContent_Declare() as FetchContent.cmake of
// both CMakes takes it (declareWhy): literal arguments, the first a name
// that is not empty.
func declareForm(st *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" || len(args) == 0 {
		return fails(cmp.Or(why, "no name, which CMake refuses"))
	}
	if args[0].text == "" {
		return fails("an empty name, which FetchContent refuses")
	}
	if verdict, why := st.readsVariables("FetchContent_Declare(), which FetchContent's variables decide"); verdict != inModel {
		return verdict, why
	}
	var words []string
	for _, a := range args[1:] {
		for _, p := range splitList(a.text) {
			words = append(words, p.text)
		}
	}
	if why := declareWhy(st, args[1:], words); why != "" {
		return fails(why)
	}
	return inModel, ""
}

// declareWhy is why FetchContent_Declare() refuses the arguments args
// after the name, whose list is words, or "": OVERRIDE_FIND_PACKAGE
// beside FIND_PACKAGE_ARGS; URL last; an argument that holds ]==], which
// ends the bracket FetchContent passes each argument on in; a ; in the
// value of SVN_REPOSITORY, which it hands a string() call unquoted; a
// relative GIT_REPOSITORY, which it resolves against the project's own
// git remote; and URL without DOWNLOAD_EXTRACT_TIMESTAMP after a call
// that may have turned the developer warning it then gives into an
// error.
func declareWhy(st *state, args []earg, words []string) string {
	if why := declareRefusedWhy(args, words); why != "" {
		return why
	}
	git := slices.Index(words, "GIT_REPOSITORY")
	switch {
	case git >= 0 && git+1 < len(words) && (strings.HasPrefix(words[git+1], "./") || strings.HasPrefix(words[git+1], "../")):
		return "a relative GIT_REPOSITORY, which FetchContent resolves against the project's own git remote"
	case slices.Contains(words, "URL") && !slices.Contains(words, "DOWNLOAD_EXTRACT_TIMESTAMP") && st.mayHaveSet(developerSwitch):
		return "URL without DOWNLOAD_EXTRACT_TIMESTAMP after a call that may have turned the warning FetchContent then gives into an error"
	}
	return ""
}

// declareRefusedWhy is why FetchContent's own code refuses a declaration
// of args, whose literal words are words, wherever it runs, or "".
func declareRefusedWhy(args []earg, words []string) string {
	switch {
	case slices.Contains(words, "OVERRIDE_FIND_PACKAGE") && slices.Contains(words, "FIND_PACKAGE_ARGS"):
		return "both OVERRIDE_FIND_PACKAGE and FIND_PACKAGE_ARGS, which FetchContent refuses"
	case len(words) > 0 && words[len(words)-1] == "URL":
		return "URL last, without the URL it needs, which FetchContent refuses"
	case slices.ContainsFunc(args, func(a earg) bool { return strings.Contains(a.text, "]==]") }):
		return "an argument that holds ]==], which ends the bracket FetchContent passes it on in"
	case svnListed(args):
		return "a ; in the value of SVN_REPOSITORY, which FetchContent passes on unquoted"
	}
	return ""
}

// svnListed reports whether the argument after an SVN_REPOSITORY of args
// holds a ;.
func svnListed(args []earg) bool {
	for i, a := range args[:max(len(args)-1, 0)] {
		if a.text == "SVN_REPOSITORY" && strings.Contains(args[i+1].text, ";") {
			return true
		}
	}
	return false
}

// returnForm accepts a return() without arguments, or with PROPAGATE
// and names, which both behaviours of policy CMP0140 take; any other
// argument only under its OLD behaviour, which ignores them.
func returnForm(st *state, args []earg, certain bool) (int, string) {
	if certain && (len(args) == 0 || readable(args, true) == "" && args[0].text == "PROPAGATE") {
		return inModel, ""
	}
	return st.needs(140, false, "return() with an argument other than PROPAGATE")
}

// conditionKeywords are the words of a condition of if() and while(), as
// cmConditionEvaluator reads them, each with how many operands it takes
// before and after it. MATCHES, whose regex may not compile, and
// parentheses are outside the model (conditionWords).
var conditionKeywords = map[string][2]int{
	"NOT": {0, 1}, "AND": {1, 1}, "OR": {1, 1},
	"EXISTS": {0, 1}, "COMMAND": {0, 1}, "DEFINED": {0, 1}, "TARGET": {0, 1}, "POLICY": {0, 1}, "TEST": {0, 1},
	"IS_DIRECTORY": {0, 1}, "IS_ABSOLUTE": {0, 1}, "IS_SYMLINK": {0, 1}, "IS_READABLE": {0, 1},
	"IS_WRITABLE": {0, 1}, "IS_EXECUTABLE": {0, 1},
	"STREQUAL": {1, 1}, "STRLESS": {1, 1}, "STRGREATER": {1, 1}, "STRLESS_EQUAL": {1, 1},
	"STRGREATER_EQUAL": {1, 1}, "EQUAL": {1, 1}, "LESS": {1, 1}, "GREATER": {1, 1}, "LESS_EQUAL": {1, 1},
	"GREATER_EQUAL": {1, 1}, "VERSION_EQUAL": {1, 1}, "VERSION_LESS": {1, 1}, "VERSION_GREATER": {1, 1},
	"VERSION_LESS_EQUAL": {1, 1}, "VERSION_GREATER_EQUAL": {1, 1}, "IN_LIST": {1, 1}, "PATH_EQUAL": {1, 1},
	"IS_NEWER_THAN": {1, 1},
}

// The places a condition stands at as conditionForm reads it: where an
// operand, NOT or a unary test may come; after a unary test; after an
// operand; after a binary test; after a whole term; and a word that does
// not fit.
const (
	condStart = iota
	condUnary
	condOperand
	condBinary
	condTerm
	condBad
)

// The kinds of a word of a condition.
const (
	wordOperand = iota
	wordNot
	wordUnary
	wordBinary
	wordJoiner
	wordOutside
)

// conditionSteps are where a condition stands after a word of each kind,
// by where it stood before.
var conditionSteps = [5][6]int{
	condStart:   {condOperand, condStart, condUnary, condBad, condBad, condBad},
	condUnary:   {condTerm, condBad, condBad, condBad, condBad, condBad},
	condOperand: {condBad, condBad, condBad, condBinary, condStart, condBad},
	condBinary:  {condTerm, condBad, condBad, condBad, condBad, condBad},
	condTerm:    {condBad, condBad, condBad, condBad, condStart, condBad},
}

// conditionForm accepts a condition of terms joined by AND and OR, each
// NOT any times, then an operand, a unary test and an operand, or two
// operands around a binary test. PATH_EQUAL is an operator only under
// the NEW behaviour of policy CMP0139, and CMake refuses it under the OLD.
func conditionForm(st *state, args []earg, certain bool) (int, string) {
	if why := conditionReadable(args, certain); why != "" || len(args) == 0 {
		return fails(cmp.Or(why, "an empty condition, which the model does not take"))
	}
	at := condStart
	for _, a := range args {
		if at = conditionSteps[at][conditionWord(a)]; at == condBad {
			return fails("a condition other than terms joined by AND and OR, or with MATCHES or parentheses, which the model does not take")
		}
	}
	if at != condOperand && at != condTerm {
		return fails("a condition that ends without its operand, which CMake refuses")
	}
	return pathEqualForm(st, args)
}

// conditionReadable is why args, a condition's, are not a form
// conditionForm can judge, or "": an unquoted argument errata cannot
// read, which may be a keyword or none, but a word (pathWord). A quoted
// or bracket argument is one operand whatever its text, and no test of
// the model fails on an operand's text (the sixth round's probes).
func conditionReadable(args []earg, certain bool) string {
	if !certain {
		return "an argument errata cannot read, which may stand for any number of arguments"
	}
	for _, a := range args {
		switch {
		case a.literal(), a.word:
		case !quotedArg(a):
			return "an argument errata cannot read, which may be a keyword"
		case !wellFormed(a.raw):
			return "a quoted argument with an escape or a reference that does not end, which CMake may refuse"
		}
	}
	return ""
}

// simpleReference matches a reference whose name holds no other: ${NAME},
// $ENV{NAME} or $CACHE{NAME}.
var simpleReference = regexp.MustCompile(`\$(ENV|CACHE)?\{[A-Za-z0-9_/.+-]+\}`)

// wellFormed reports whether raw, a quoted or bracket argument as
// written, is one CMake expands without an error whatever the variables
// hold: a bracket argument, which it does not expand, or a quoted one
// with no escape and every reference ended, nested ones too.
func wellFormed(raw string) bool {
	if strings.HasPrefix(raw, "[") {
		return true
	}
	if strings.Contains(raw, `\`) {
		return false
	}
	for {
		next := simpleReference.ReplaceAllString(raw, "x")
		if next == raw {
			break
		}
		raw = next
	}
	return !strings.Contains(raw, "${") && !strings.Contains(raw, "$ENV{") && !strings.Contains(raw, "$CACHE{")
}

// quotedArg reports whether a is written quoted or in brackets.
func quotedArg(a earg) bool {
	return strings.HasPrefix(a.raw, `"`) || strings.HasPrefix(a.raw, "[")
}

// pathEqualForm is the verdict of a condition of args that the model
// takes otherwise: PATH_EQUAL as a binary test needs policy CMP0139's
// NEW behaviour.
func pathEqualForm(st *state, args []earg) (int, string) {
	for _, a := range args {
		if conditionWord(a) == wordBinary && a.text == "PATH_EQUAL" {
			return st.needs(139, true, "PATH_EQUAL")
		}
	}
	return inModel, ""
}

// conditionWord is the kind of a in a condition: a quoted or bracket
// argument is an operand, whatever its text.
func conditionWord(a earg) int {
	if quotedArg(a) {
		return wordOperand
	}
	if kind, ok := conditionWords[a.text]; ok {
		return kind
	}
	arity, keyword := conditionKeywords[a.text]
	switch {
	case keyword && arity[0] == 0:
		return wordUnary
	case keyword:
		return wordBinary
	}
	return wordOperand
}

// conditionWords are the words of a condition whose kind is not their
// arity's.
var conditionWords = map[string]int{
	"NOT": wordNot, "AND": wordJoiner, "OR": wordJoiner, "MATCHES": wordOutside, "(": wordOutside, ")": wordOutside,
}

// whileForm accepts a while() whose condition is one constant CMake
// reads as false, so its body never runs. Any other loop may never end,
// and no configure then gives a value: the file is not literal.
func whileForm(_ *state, args []earg, certain bool) (int, string) {
	if certain && len(args) == 1 && args[0].literal() && falseConstant(args[0].text) {
		return inModel, ""
	}
	return fails("a while() whose condition errata cannot show false, which may never end")
}

// falseConstant reports whether CMake's if() and while() read v as a
// false constant: 0, OFF, NO, FALSE, N, IGNORE, NOTFOUND, empty, or
// ending -NOTFOUND, in any case.
func falseConstant(v string) bool {
	switch strings.ToUpper(v) {
	case "0", "OFF", "NO", "FALSE", "N", "IGNORE", "NOTFOUND", "":
		return true
	}
	return strings.HasSuffix(strings.ToUpper(v), "-NOTFOUND")
}

// elseForm accepts an else(), and an elseif() with a condition both
// CMakes parse. Where the branch stands, nesting has checked for the
// whole file before the walk.
func elseForm(st *state, args []earg, certain bool) (int, string) {
	if len(args) == 0 {
		return inModel, ""
	}
	return conditionForm(st, args, certain)
}

// foreachForm accepts a foreach() as cmForEachCommand reads it: with an
// IN anywhere, one variable before it, or several for ZIP_LISTS, then
// LISTS and ITEMS or ZIP_LISTS alone, each with names after it; without
// one, a variable and items, or RANGE and one to three numbers. Every
// argument must be literal, since any may be IN.
func foreachForm(_ *state, args []earg, certain bool) (int, string) {
	why := readable(args, certain)
	if why != "" || len(args) == 0 {
		return fails(cmp.Or(why, "no variable, which CMake refuses"))
	}
	in := slices.IndexFunc(args, func(a earg) bool { return a.text == "IN" })
	vars := args[:max(in, 1)]
	switch {
	case in == 0:
		return fails("IN without a variable before it, which CMake refuses")
	case in > 0:
		why = inModeWhy(len(vars), args[in+1:])
	case len(args) > 1 && args[1].text == "RANGE":
		why = rangeWhy(args[2:])
	}
	if why != "" {
		return fails(why)
	}
	return inModel, ""
}

// inModeWhy is why CMake refuses rest, the arguments after the IN of a
// foreach() of vars variables, or "": a word before LISTS, ITEMS or
// ZIP_LISTS, ZIP_LISTS beside either, more than one variable without
// ZIP_LISTS, or with it as many as the lists.
func inModeWhy(vars int, rest []earg) string {
	doing, lists, why := inMode(rest)
	switch {
	case why != "":
		return why
	case vars > 1 && doing != "ZIP_LISTS":
		return "more than one variable for LISTS or ITEMS, which CMake refuses"
	case vars > 1 && vars != lists:
		return "a count of variables other than the lists of ZIP_LISTS, which CMake refuses"
	}
	return ""
}

// inMode reads the words after IN of a foreach(): the mode they end in,
// LISTS, ITEMS or ZIP_LISTS, the count of lists ZIP_LISTS names, and why
// CMake refuses them, or "".
func inMode(rest []earg) (doing string, lists int, why string) {
	for _, a := range rest {
		switch {
		case a.text == "LISTS" || a.text == "ITEMS":
			if doing == "ZIP_LISTS" {
				return doing, lists, "ZIP_LISTS beside LISTS or ITEMS, which CMake refuses"
			}
			doing = a.text
		case a.text == "ZIP_LISTS":
			if doing != "" {
				return doing, lists, "ZIP_LISTS beside LISTS or ITEMS, which CMake refuses"
			}
			doing = a.text
		case doing == "":
			return doing, lists, "a word after IN that is not LISTS, ITEMS or ZIP_LISTS, which CMake refuses"
		case doing == "ZIP_LISTS":
			lists++
		}
	}
	return doing, lists, ""
}

// rangeWhy is why CMake refuses n as the numbers of a foreach(RANGE), or
// "": one to three literal numbers.
func rangeWhy(n []earg) string {
	if len(n) == 0 || len(n) > 3 {
		return "RANGE without one to three numbers, which CMake refuses"
	}
	for _, a := range n {
		if !a.literal() || !isNumber(a.text) {
			return "RANGE of other than numbers, which CMake refuses"
		}
	}
	return ""
}

// blockForm accepts block() with SCOPE_FOR of POLICIES or VARIABLES, and
// PROPAGATE of names, which needs a scope for variables: SCOPE_FOR left
// out, or naming VARIABLES.
func blockForm(_ *state, args []earg, certain bool) (int, string) {
	if why := readable(args, certain); why != "" {
		return fails(why)
	}
	for i := 0; i < len(args); i++ {
		if args[i].text == "PROPAGATE" {
			return propagateForm(args[:i])
		}
		if args[i].text != "SCOPE_FOR" {
			return fails("a form other than SCOPE_FOR and PROPAGATE, which CMake refuses")
		}
		scopes := 0
		for i+1 < len(args) && (args[i+1].text == "POLICIES" || args[i+1].text == "VARIABLES") {
			i, scopes = i+1, scopes+1
		}
		if scopes == 0 {
			return fails("SCOPE_FOR without POLICIES or VARIABLES, which CMake refuses")
		}
	}
	return inModel, ""
}

// propagateForm is the verdict of a block() with PROPAGATE after the
// arguments before: CMake refuses it when they give SCOPE_FOR without
// VARIABLES.
func propagateForm(before []earg) (int, string) {
	scoped := slices.ContainsFunc(before, func(a earg) bool { return a.text == "SCOPE_FOR" })
	if scoped && !slices.ContainsFunc(before, func(a earg) bool { return a.text == "VARIABLES" }) {
		return fails("PROPAGATE without a scope for variables, which CMake refuses")
	}
	return inModel, ""
}

// definitionForm accepts a function() or macro() with a name, which an
// argument errata cannot count may not give.
func definitionForm(_ *state, args []earg, certain bool) (int, string) {
	if len(args) == 0 || !certain {
		return fails("no name, or one errata cannot count, which CMake refuses when it is none")
	}
	return inModel, ""
}

// loopForm accepts a break() or continue() without arguments inside a
// foreach() or while(), past any definition.
func loopForm(st *state, args []earg, certain bool) (int, string) {
	if len(args) > 0 || !certain {
		return fails("an argument, which CMake refuses")
	}
	for i := len(st.blocks) - 1; i >= 0; i-- {
		switch st.blocks[i] {
		case "foreach", "while":
			return inModel, ""
		case "function", "macro":
			return fails("outside a loop, which CMake refuses")
		}
	}
	return fails("outside a loop, which CMake refuses")
}
