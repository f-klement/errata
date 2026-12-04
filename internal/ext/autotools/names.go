package autotools

import (
	"slices"
	"strings"
)

// A definition errata cannot see in the file changes what a call does, so
// a file that could make one is refused. m4 defines, copies or calls a
// macro by a name it computes only through a builtin or an m4sugar macro
// that does so, or through a name it joins from pieces (join.go). The
// names here sort every builtin and m4sugar macro into the few a
// configure.ac may call, whose definitions the scanner reads or which hand
// back one of their arguments, and the rest, which are refused.

// m4Allowed are the m4sugar macros a configure.ac may call: those that
// define or undefine a macro whose name the scanner reads as written, and
// those that hand back one of their arguments, or nothing, and define
// nothing. Each must stand right before its (, since a macro that calls a
// macro by a name in its argument could call it by that name otherwise.
var m4Allowed = map[string]bool{
	"m4_define": true, "m4_define_default": true, "m4_pushdef": true, "m4_popdef": true, "m4_undefine": true,
	"m4_defun": true, "m4_defun_once": true, "m4_defun_init": true,
	"m4_if": true, "m4_ifdef": true, "m4_ifndef": true, "m4_ifval": true, "m4_ifset": true,
	"m4_ifblank": true, "m4_ifnblank": true, "m4_default": true,
	"m4_pattern_allow": true, "m4_pattern_forbid": true, "m4_warn": true, "m4_fatal": true,
	"m4_version_prereq": true,
	"m4_esyscmd":        true, "m4_esyscmd_s": true, "m4_syscmd": true, "m4_include": true, "m4_sinclude": true,
}

// computesNames are the macros outside m4sugar that define a macro, copy
// one or make a macro's name from their argument: AU_ALIAS defines a
// macro that calls the one its second argument names, AS_VAR_PUSHDEF and
// AS_FOR define one, and AS_TR_SH and AS_TR_CPP turn text into a name.
var computesNames = map[string]bool{
	"AU_ALIAS": true, "AS_VAR_PUSHDEF": true, "AS_VAR_POPDEF": true, "AS_FOR": true,
	"AS_TR_SH": true, "AS_TR_CPP": true, "AC_FOREACH": true,
}

// internalPrefixes start the names of autoconf's, automake's and pkg.m4's
// internal macros, which call macros by names they compute.
var internalPrefixes = []string{"_m4_", "_AC_", "_AS_", "_AM_", "_AT_", "_AU_", "_PKG_"}

// reservedPrefixes start the names autoconf, automake and pkg.m4 define:
// the macros a read macro calls, such as AC_PACKAGE_VERSION, which
// AC_INIT keeps when the file defines it first.
var reservedPrefixes = append([]string{"m4_", "AC_", "AS_", "AM_", "AT_", "AU_", "PKG_"}, internalPrefixes...)

// m4Builtins are GNU m4 1.4's builtins without _ in their names. autoconf
// keeps some of them, such as define, defn, len and translit.
var m4Builtins = []string{
	"builtin", "changecom", "changequote", "changeword", "debugfile", "debugmode", "decr",
	"define", "defn", "divert", "divnum", "dnl", "dumpdef", "errprint", "esyscmd", "eval",
	"format", "ifdef", "ifelse", "include", "incr", "index", "indir", "len", "m4exit",
	"m4wrap", "maketemp", "mkstemp", "patsubst", "popdef", "pushdef", "regexp", "shift",
	"sinclude", "substr", "syscmd", "sysval", "traceoff", "traceon", "translit",
	"undefine", "undivert", "unix", "windows", "os2",
}

// checkName refuses the name at i, with ( after it when call is true,
// when it is a macro that can define, copy or call a macro by a name m4
// computes, or a macro the file may only call that stands as text.
func checkName(name string, i int, call bool) error {
	if why := nameRisk(name, call); why != "" {
		return errorAt(i, "%s %s, so errata cannot tell which macros the file defines", name, why)
	}
	return nil
}

// nameRisk is why checkName refuses name, or "".
func nameRisk(name string, call bool) string {
	switch {
	case hasPrefix(name, internalPrefixes):
		return "is an internal macro, which calls macros by names it computes"
	case computes(name):
		return "is a macro that can define, copy or call a macro by a name m4 computes"
	case callOnly(name) && !call:
		return "stands without ( after it, as text another macro could call it by"
	case call && builtinCall(name):
		return "is an m4 builtin autoconf can keep, and builtins define, copy and call macros by computed names"
	}
	return ""
}

// computes reports whether name is a macro that can define, copy or call a
// macro by a name m4 computes: one of computesNames, or an m4sugar macro
// off the allow list.
func computes(name string) bool {
	return computesNames[name] || strings.HasPrefix(name, "m4_") && !m4Allowed[name]
}

// callOnly reports whether name is a macro the file may only call: an
// allowed m4sugar macro or a definer.
func callOnly(name string) bool { return m4Allowed[name] || definers[name] != nil }

// builtinCall reports whether a call of name is a call of an m4 builtin
// other than dnl, which the scanner reads.
func builtinCall(name string) bool { return name != "dnl" && slices.Contains(m4Builtins, name) }

// hasPrefix reports whether name starts with one of prefixes.
func hasPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// reserved reports whether name is one the file may not define: a name in
// the namespaces autoconf, automake and pkg.m4 define, an m4 builtin, or
// dnl, which every line the scanner drops depends on.
func reserved(name string) bool {
	return hasPrefix(name, reservedPrefixes) || slices.Contains(m4Builtins, name)
}
