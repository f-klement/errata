package autotools

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A macro that can define, copy or call a macro by a name m4 computes is
// refused, and so is one the file may call that stands as text another
// macro could call it by, a call of a builtin autoconf keeps, and an
// internal macro. TestEachComputingMacroAndPrefixIsRefused holds each
// name of computesNames. Planted breaks, each its row's: nameRisk passing
// the m4_ namespace, a definer as text, and a builtin's call; hasPrefix
// finding no prefix.
func TestAMacroThatComputesNamesIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"m4_apply([m4_define], [[x], [y]])\n":    "c:1: m4_apply is a macro that can define, copy or call a macro by a name m4 computes",
		"m4_rename([X], [hello])\n":              "c:1: m4_rename is a macro that can define",
		"_AC_INIT_PACKAGE([a], [1])\n":           "c:1: _AC_INIT_PACKAGE is an internal macro",
		"m4_define([D],\n [m4_define])\n":        "c:2: m4_define stands without ( after it",
		"AC_REQUIRE([AC_DEFUN])\n":               "c:1: AC_DEFUN stands without ( after it",
		"define([x], [y])\n":                     "c:1: define is an m4 builtin autoconf can keep",
		"AC_INIT([a], [len(abc)])\n":             "c:1: len is an m4 builtin",
		"m4_if([a], [b], [m4_copy([x], [y])])\n": "c:1: m4_copy is a macro that can define",
		"m4_define([X], [m4_unquote([$1])])X\n":  "c:1: m4_unquote is a macro that can define",
		"m4_ifdef([X], [m4_map([f], [a])])dnl\n": "c:1: m4_map is a macro that can define",
		"m4_define([X], [_AS_ECHO([x])])\n":      "c:1: _AS_ECHO is an internal macro",
		"m4_define([X], [indir([m4_define])])\n": "c:1: indir is an m4 builtin",
		"AC_INIT([a], [1])\nm4_esyscmd_s([x])\n": "c:2: m4_esyscmd_s hands m4 text errata cannot see",
	} {
		refusedWith(t, initVersion, data, want)
	}
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "m4_ifdef([X], [m4_define([Y], [1])])\nAC_INIT([a], [1])\n")), "c:2=1 [version]")
}

// A definition of a name autoconf, automake, pkg.m4 or m4 defines is
// refused: AC_INIT keeps an AC_PACKAGE_VERSION the file defines first,
// and _AC_INIT_PACKAGE is what defines it. Planted break: reserved
// passing a reserved prefix.
func TestADefinitionOfANameAutoconfCallsIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"m4_define([AC_PACKAGE_VERSION], [9.9])\nAC_INIT([foo], [1.0])\n": "c:1: m4_define defines AC_PACKAGE_VERSION, a name autoconf",
		"AC_DEFUN([PKG_X], [1])\n":      "c:1: AC_DEFUN defines PKG_X, a name",
		"m4_pushdef([len], [1])\n":      "c:1: m4_pushdef defines len, a name",
		"m4_popdef([x], [AM_FOO])\n":    "c:1: m4_popdef defines AM_FOO, a name",
		"m4_define_default([AS_X], [])": "c:1: m4_define_default defines AS_X, a name",
	} {
		refusedWith(t, initVersion, data, want)
	}
}

// A name m4 can join from quoted pieces, or read next to them, is refused
// when a piece or the joined name is one the file defines, a reserved one
// or a builtin; so is a name with quotes between it and a (, and a name of
// more pieces than check can bound. Planted breaks: cut finding no cut;
// known ignoring defined; checkName passing quotes before a (; maxCuts
// unchecked; checkPieces trying only single pieces.
func TestANameM4JoinsFromQuotedPiecesIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"AS_IF([x], [m][4_define([a], [b])])\n":     "c:1: m4 can join m4_define from the quoted pieces of m4_define",
		"m4_define([X], [1])\nAS_IF([x], [X[]A])\n": "c:2: m4 can join X from the quoted pieces of XA",
		"AS_IF([x], [[AC_INIT]([a], [1])])\n":       "c:1: AC_INIT with quotes between it and (",
		"AS_IF([x], [[f][](a)])\n":                  "c:1: f with quotes between it and (",
		strings.Repeat("[a]", 17) + "\n":            "c:1: m4 can join a name from more than 16 quoted pieces",
		"AS_IF([x], [[AC_]INIT])\n":                 "c:1: m4 can join AC_ from the quoted pieces of AC_INIT",
		"AS_IF([x], [[d]e[f]ine([a], [b])])\n":      "c:1: m4 can join define from the quoted pieces of define",
		"AS_IF([x], [ma[]c[]ro[]m[]4_x])\n":         "c:1: m4 can join m4_x from the quoted pieces of macrom4_x",
	} {
		refusedWith(t, initVersion, data, want)
	}
	for _, data := range []string{
		strings.Repeat("[a]", 16) + "\nAC_INIT([a], [1])\n",
		"AS_IF([x], [sed 's/v[[0-9]]*//'])\nAC_INIT([a], [1])\n",
		"AS_IF([x], [ac_[]foo])\n# [m4_]define\nAC_INIT([a], [1])\n",
	} {
		sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", data)), "c:"+strconv.Itoa(strings.Count(data, "\n"))+"=1 [version]")
	}
}

// A parameter of a macro's body is refused with a name byte before it, or
// a name byte, a ( or a parameter after it, which m4 joins into a name or
// a call once it puts the argument there. Planted breaks: checkParam
// ignoring the byte before; ignoring the byte after; isParam missing $@.
func TestAParameterM4JoinsWithTextIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"m4_define([X], [$1$2])\n":  `c:1: the parameter "$1" stands against text`,
		"m4_define([X], [x$1])\n":   `c:1: the parameter "$1" stands against text`,
		"m4_define([X], [$1(a)])\n": `c:1: the parameter "$1" stands against text`,
		"m4_define([X], [$10a])\n":  `c:1: the parameter "$10" stands against text`,
		"m4_define([X], [$@[]x])\n": `c:1: the parameter "$@" stands against text`,
		"m4_define([X], [ $*_y])\n": `c:1: the parameter "$*" stands against text`,
		"m4_define([X], [$[]1(a)])": `c:1: the parameter "$1" stands against text`,
	} {
		refusedWith(t, initVersion, data, want)
	}
	data := "m4_define([X], [$1 $2, \"$@\" ($*) $# $0])\nAC_INIT([a], [1])\n"
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", data)), "c:2=1 [version]")
}

// Text m4 reads with a call's expansion right after its ) is refused: a
// name, a digit, a ( or a parameter, with quotes between or not, and a dnl
// with text after it on its line, which the expansion can keep from
// dropping the line. A dnl alone on the rest of its line is let through,
// unless the file defines a name ending in dnl. Planted breaks: afterCall
// skipping no quote; passing a digit; passing a (; passing a parameter;
// dnlToLineEnd passing text after the dnl; checkDnlJoins passing.
func TestTextAfterACallIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"m4_define([X], [m])X()4_define([a], [b])\n":     `c:1: the call of X has "4" right after its )`,
		"AS_IF([x], [y])(z)\n":                           `c:1: the call of AS_IF has "(" right after its )`,
		"m4_define([X], [X()$1])\n":                      `c:1: the call of X has "$" right after its )`,
		"m4_define([X], [X()]ine)\n":                     `c:1: the call of X has "i" right after its )`,
		"AC_INIT([a], [1])dnl AC_INIT([b], [2])\n":       `c:1: the call of AC_INIT has "d" right after its )`,
		"m4_define([xdnl], [y])\nAC_INIT([a], [1])dnl\n": "c: the file defines xdnl and has a dnl right after a call's )",
	} {
		refusedWith(t, initVersion, data, want)
	}
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([a], [1])dnl  \nAS_IF([x], [y]),\n")), "c:1=1 [version]")
}

// Inside quotes, $# is a parameter of a macro's body, not a comment, so a
// definition after it is read and a call around it closes; outside quotes
// m4 reads # as a comment after $ too. Planted breaks: text reading $# as
// a comment inside quotes; text reading it as a parameter outside them;
// skip reading it as a comment inside quotes.
func TestDollarHashIsAParameterInsideQuotes(t *testing.T) {
	refusedWith(t, initVersion, "m4_define([X], [$# m4_define([AC_PACKAGE_VERSION], [9.9])])\n", "c:1: m4_define defines AC_PACKAGE_VERSION")
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "m4_define([X], [m4_if($#, 0, [yes])])\nAC_INIT([foo], [1.0])\n")), "c:2=1.0 [version]")
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "$# AC_INIT([a], [2])\nAC_INIT([a], [1])\n")), "c:2=1 [version]")
}

// Text errata never sees, handed to m4 inside a call of the read macro,
// can define any macro, and autoconf expands at AC_OUTPUT what earlier
// calls stored, such as AC_CONFIG_FILES' case labels, so every call of the
// file is not literal, before it as well as after it. Planted breaks:
// callLiteral ignoring unseen; builtin not noting unseen text.
func TestTextErrataCannotSeeMakesEveryCallNotLiteral(t *testing.T) {
	data := "AC_CONFIG_FILES([1.0])\nAC_CONFIG_FILES([2.0], [m4_esyscmd([printf x])])\nAC_CONFIG_FILES([3.0], [m4_include([a])])\nAC_CONFIG_FILES([4.0])\n"
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", data)),
		"c:1=[1.0] [files] not literal", "c:2=[2.0] [files] not literal", "c:3=[3.0] [files] not literal", "c:4=[4.0] [files] not literal")
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([a], [1.0], [AC_INIT([b], [2], [m4_esyscmd([x])])])\n")),
		"c:1=[1.0] [version] not literal", "c:1=[2] [version] (inside AC_INIT) not literal")
}

// Each macro of computesNames, each internal prefix and each reserved
// prefix is refused by its own row, so dropping one from its list fails
// the test. Planted breaks: AS_FOR dropped from computesNames; _PKG_ from
// internalPrefixes; AT_ from reservedPrefixes.
func TestEachComputingMacroAndPrefixIsRefused(t *testing.T) {
	for _, name := range []string{"AU_ALIAS", "AS_VAR_PUSHDEF", "AS_VAR_POPDEF", "AS_FOR", "AS_TR_SH", "AS_TR_CPP", "AC_FOREACH"} {
		refusedWith(t, initVersion, name+"([x], [y])\n", "c:1: "+name+" is a macro that can define, copy or call a macro by a name m4 computes")
	}
	internal := []string{"_m4_", "_AC_", "_AS_", "_AM_", "_AT_", "_AU_", "_PKG_"}
	for _, prefix := range internal {
		refusedWith(t, initVersion, prefix+"X([y])\n", "c:1: "+prefix+"X is an internal macro")
	}
	for _, prefix := range append([]string{"m4_", "AC_", "AS_", "AM_", "AT_", "AU_", "PKG_"}, internal...) {
		refusedWith(t, initVersion, "\nm4_pushdef(["+prefix+"X], [y])\n", "c:2: m4_pushdef defines "+prefix+"X, a name autoconf")
	}
}

// autoconf keeps what the first AC_INIT defines, so a later one is not
// literal. Planted break: callLiteral ignoring first.
func TestAutoconfKeepsTheFirstACInit(t *testing.T) {
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([a], [1.0])\nAC_INIT([a], [2.0])\n")),
		"c:1=1.0 [version]", "c:2=[2.0] [version] not literal")
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", "AC_CONFIG_FILES([1])\nAC_CONFIG_FILES([2])\n")),
		"c:1=1 [files]", "c:2=2 [files]")
}

// An @ makes an argument not literal: autom4te turns quadrigraphs such as
// @<:@ and @%:@ into other text, and an @ next to the text autoconf writes
// around the value can make one. A \ in a list is not literal, since the
// configure script drops one at a line's end. Planted breaks: textLiteral
// passing @; passing \ in a list.
func TestQuadrigraphsAndLineEndsAreNotLiteral(t *testing.T) {
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([a], [1.0@%:@2])\n")), "c:1=[1.0@%:@2] [version] not literal")
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", "AC_CONFIG_FILES([1@<:@2])\n")), "c:1=[1@<:@2] [files] not literal")
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", "AC_CONFIG_FILES([1.0 \\\n  2.0])\n")), "c:1=[1.0 \\\n  2.0] [files] not literal")
}

// m4 drops a dnl and the rest of its line while it collects an argument,
// so a , or a ) there neither ends the argument nor stays in it. Planted
// breaks: skip keeping the line after dnl; unquoted keeping it in the
// argument's text.
func TestDnlInsideArgumentsDropsItsLine(t *testing.T) {
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([foo], dnl a, b)\n[1.0])\n")), "c:2=1.0 [version]")
}
