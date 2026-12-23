package cmake

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// A call of the model that writes a variable CMake itself reads may make
// a later call of the model fail or give another value: a policy default
// or the policy version minimum changes what cmake_minimum_required() and
// cmake_policy(VERSION) set, a project() hook, the toolchain file, a
// compiler or the rules override is run or read at project() and
// enable_language(), a package switch decides find_package(), and a
// warning switch turns a warning into an error. The walk follows none of
// them, so such a write fails the file, and a write of a name errata
// cannot read leaves every one of them unknown (unknownVariables).

// allowedWrites are the variables starting CMAKE_ a file may write
// whatever the value: for each, a set() to "", nope, 99, ON,
// /nonexistent, -bogus or a;b, before or after a project() of C and CXX,
// changed no value of a later project() and failed no call of the model
// on CMake 3.31.6 or 4.5.1 (the fifth round's probes). A bad standard
// fails add_executable(), a call outside the model, where the reading has
// ended. CMAKE_CXX_FLAGS, which failed project(), and the warning
// switches are not among them. CMAKE_MODULE_PATH is, since
// include(FetchContent) after a write of it ends the reading
// (includesFetchContent).
var allowedWrites = map[string]bool{
	"CMAKE_CXX_STANDARD": true, "CMAKE_CXX_STANDARD_REQUIRED": true, "CMAKE_CXX_EXTENSIONS": true,
	"CMAKE_C_STANDARD": true, "CMAKE_C_STANDARD_REQUIRED": true, "CMAKE_C_EXTENSIONS": true,
	"CMAKE_EXPORT_COMPILE_COMMANDS": true, "CMAKE_POSITION_INDEPENDENT_CODE": true, "CMAKE_MODULE_PATH": true,
	"CMAKE_BUILD_TYPE": true, "CMAKE_INSTALL_PREFIX": true, "CMAKE_INCLUDE_CURRENT_DIR": true,
	"CMAKE_VERBOSE_MAKEFILE": true, "CMAKE_RUNTIME_OUTPUT_DIRECTORY": true, "CMAKE_LIBRARY_OUTPUT_DIRECTORY": true,
	"CMAKE_ARCHIVE_OUTPUT_DIRECTORY": true, "CMAKE_CXX_VISIBILITY_PRESET": true, "CMAKE_VISIBILITY_INLINES_HIDDEN": true,
	"CMAKE_INTERPROCEDURAL_OPTIMIZATION": true, "CMAKE_DEBUG_POSTFIX": true, "CMAKE_COLOR_DIAGNOSTICS": true,
}

// cmakeReads reports whether CMake or one of its modules reads the
// variable name: one starting CMAKE_, _CMAKE_ or __CMAKE_, FetchContent's
// FETCHCONTENT_, or an environment variable, ENV{} (a compiler's CC and
// CXX among them).
func cmakeReads(name string) bool {
	for _, p := range []string{"CMAKE_", "_CMAKE_", "__CMAKE_", "FETCHCONTENT_", "ENV{"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// writeWhy is why a write of value to the variable name fails the file,
// or "": name is one CMake reads (cmakeReads), not one of allowedWrites,
// nor a warning switch given a literal value that leaves warnings
// warnings.
func writeWhy(name string, value earg) string {
	if !cmakeReads(name) || allowedWrites[name] {
		return ""
	}
	if harmless, ok := warningSwitches[name]; ok && value.literal() && harmless(value.text) {
		return ""
	}
	return "a write of " + name + ", a variable CMake reads, which the model does not follow"
}

// written are the variables a call of the command name, lowered, with
// args writes, each with the value it gives when errata reads one: the
// name of set(), unset() and option(), the variable of
// cmake_policy(GET), the loop variables of foreach(), and the variables
// project() starts with its name and _.
func written(name string, args []earg, certain bool) []writtenVar {
	if len(args) == 0 {
		return nil
	}
	switch name {
	case "set":
		value, _ := setValue(args[1:], certain)
		return []writtenVar{{args[0], value}}
	case "unset":
		return []writtenVar{{args[0], earg{}}}
	case "option":
		return []writtenVar{{args[0], optionValue(args)}}
	case "cmake_policy":
		return policyWritten(args)
	case "foreach":
		return loopVariables(args)
	case "project":
		return []writtenVar{{earg{text: args[0].text + "_VERSION", why: args[0].why}, earg{}}}
	}
	return nil
}

// optionValue is the value an option() of args gives its variable when
// no cache entry holds one: its third argument, or OFF.
func optionValue(args []earg) earg {
	if len(args) > 2 {
		return args[2]
	}
	return earg{text: "OFF"}
}

// policyWritten is the variable a cmake_policy() of args writes: the
// third argument of GET, which receives a policy's setting.
func policyWritten(args []earg) []writtenVar {
	if len(args) == 3 && args[0].text == "GET" {
		return []writtenVar{{args[2], earg{why: "a policy setting"}}}
	}
	return nil
}

// writtenVar is a variable a call writes and the value it gives.
type writtenVar struct {
	name, value earg
}

// loopVariables are the variables a foreach() of args writes: those
// before IN, or the first; with ZIP_LISTS and one variable, it and _ and
// the place of each list.
func loopVariables(args []earg) []writtenVar {
	in := slices.IndexFunc(args, func(a earg) bool { return a.text == "IN" })
	vars := args[:max(in, 1)]
	unknown := earg{why: "a loop's item"}
	out := make([]writtenVar, 0, len(vars))
	for _, v := range vars {
		out = append(out, writtenVar{v, unknown})
	}
	if in < 0 || len(vars) != 1 {
		return out
	}
	if _, lists, _ := inMode(args[in+1:]); lists > 0 {
		for i := range lists {
			out = append(out, writtenVar{earg{text: vars[0].text + "_" + strconv.Itoa(i), why: vars[0].why}, unknown})
		}
	}
	return out
}

// writesWhy is why a call of the command name, lowered, with args fails
// the file by what it writes, or "".
func writesWhy(name string, args []earg, certain bool) string {
	for _, w := range written(name, args, certain) {
		if !w.name.literal() {
			continue
		}
		if why := writeWhy(w.name.text, w.value); why != "" {
			return why
		}
	}
	return ""
}

// unknownVariables is why a call before, or a call of the body the walk
// stands in, may have written a variable CMake reads that errata cannot
// name, or "": a write of a name errata cannot read, the end of the
// reading, or a function or macro body, which runs whenever a later call
// of it does.
func (st *state) unknownVariables() string {
	switch {
	case st.defining > 0:
		return "inside a function or macro body, which runs after calls errata does not follow may have written a variable CMake reads"
	case st.anyVar:
		return "after a call that may have written a variable CMake reads, which errata cannot name"
	}
	return ""
}

// readsVariables is the verdict of a form CMake judges by variables it
// reads, form, at a call: a failure when unknownVariables gives a reason.
func (st *state) readsVariables(form string) (int, string) {
	if why := st.unknownVariables(); why != "" {
		return fails(form + ", " + why)
	}
	return inModel, ""
}

// compilerSafe reports whether a write of name before a project() or
// enable_language() that enables a language leaves CMake's compiler and
// platform modules as they are: one of allowedWrites or
// compilerSafeNames, or a name no module can read (unreadByModules).
// Those modules read names of no prefix errata could fail by, such as the
// include guard __COMPILER_GNU and the macro locals ordered_compilers and
// src_in, so any other name may be one a module reads.
func compilerSafe(name string) bool {
	return allowedWrites[name] || compilerSafeNames[name] || unreadByModules(name)
}

// unreadByModules reports whether no module of CMake 3.31.6 or 4.5.1 can
// read the variable name: it is letters, digits and _, starts with a
// letter and with no prefix cmakeReads fails, names no language
// (languageNamed), and is no word of either release's Modules tree
// (moduleWords). A module reads a variable by a name in its text, or by
// one it builds from a language, such as ${lang}_COMPILER_ID,
// COMPILER_${lang}_PRODUCED_FILES and ASM${ASM_DIALECT}FLAGS;
// testdata/reads.txt records the names the modules read before any was
// set at project() and enable_language(), and TestModuleReads holds this
// to them.
func unreadByModules(name string) bool {
	if !identifier(name) || cmakeReads(name) || languageNamed(name) {
		return false
	}
	_, found := slices.BinarySearch(moduleWords(), name)
	return !found
}

// identifier matches a name of a letter, then letters, digits and _.
var identifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`).MatchString

// languageNamed reports whether name, in any case, starts with ASM, as
// the dialects' names do, or has a language of cmakeLanguages as one of
// the parts _ separates.
func languageNamed(name string) bool {
	upper := strings.ToUpper(name)
	if strings.HasPrefix(upper, "ASM") {
		return true
	}
	for _, part := range strings.Split(upper, "_") {
		if languages()[part] {
			return true
		}
	}
	return false
}

// languages are the names of cmakeLanguages, upper case.
var languages = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for lang := range cmakeLanguages {
		out[strings.ToUpper(lang)] = true
	}
	return out
})

// moduleWords are the lines of moduleWordList (modulewords.go), which
// TestRegenerateOracle writes (regenerateModuleWords).
var moduleWords = sync.OnceValue(func() []string { return strings.Fields(moduleWordList) })

// compilerSafeNames are names that unreadByModules refuses, by their
// form or as words of the Modules trees, and that a set() to 1, "", a;b
// and -bogus before project(p VERSION 1.2 LANGUAGES C CXX) with
// include(FetchContent) and FetchContent_Declare() after it, and before
// project(p VERSION 1.2 LANGUAGES NONE) with enable_language() of
// Fortran, OBJC, OBJCXX, ASM, ASM_NASM and ASM-ATT after it, left
// configuring on CMake 3.31.6 and 4.5.1 with the project's version 1.2
// (the sixth round's probes).
var compilerSafeNames = map[string]bool{
	"ASM": true, "BAR": true, "BUILD_SHARED_LIBS": true, "BUILD_TESTING": true, "C": true,
	"CMAKE_LEGACY_CYGWIN_WIN32": true, "COMPILER_BASENAME": true, "CXX": true, "FOO": true,
	"Fortran": true, "LINUX": true, "MSVC_ASM_ARCHITECTURE_ID": true,
	"MSVC_Fortran_ARCHITECTURE_ID": true, "MSVC_OBJC_ARCHITECTURE_ID": true, "N": true, "NAME": true,
	"O": true, "O2": true, "SOURCES": true, "SRC": true, "TESTS": true, "U": true, "UNIX": true,
	"V": true, "VERSION": true, "W": true, "X": true, "Y": true, "Z": true, "_cache_var": true,
	"_cache_var_type": true, "_cmake_args": true, "_curl_version_h_contents": true, "_x": true,
	"a": true, "arg": true, "b": true, "c": true, "d": true, "dir": true, "extension": true,
	"i": true, "lang": true, "m": true, "n": true, "p": true, "q": true, "result": true, "type": true,
	"v": true, "var": true, "x": true, "y": true,
}

// compilersForm is the verdict of the call form, project() or
// enable_language(), enabling langs: a failure when one is a language and
// a call before wrote a name outside compilerSafe.
func (st *state) compilersForm(form string, langs []earg) (int, string) {
	if st.foreign == "" || !slices.ContainsFunc(langs, func(l earg) bool { return l.text != "NONE" }) && len(langs) > 0 {
		return inModel, ""
	}
	return fails(form + " of a language after a write of " + st.foreign + ", a name CMake's compiler modules may read")
}
