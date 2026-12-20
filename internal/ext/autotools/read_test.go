package autotools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

const (
	initVersion = `{"macro": "AC_INIT", "argument": "version"}`
	initPackage = `{"macro": "AC_INIT", "argument": "package"}`
	configFiles = `{"macro": "AC_CONFIG_FILES"}`
	pkgModules  = `{"macro": "PKG_CHECK_MODULES", "argument": "modules"}`
)

// read gives the argument of each call in the file's order, each at the
// line its text starts on, keyed by the argument's name; a list gives each
// word at its own line. Planted breaks: argStart taking the call's offset,
// which put a version written on the next line at the call's line; words
// splitting at spaces alone, which read a word with the next line's.
func TestReadGivesEachCallsArgumentAtItsLine(t *testing.T) {
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("configure.ac", "AC_INIT([foo],\n  [1.2.3])\n")),
		"configure.ac:2=1.2.3 [version]")
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c.ac", "AC_CONFIG_FILES([1.0\n\t2.0 3.0])\nAC_CONFIG_FILES([4])\n")),
		"c.ac:1=1.0 [files]", "c.ac:2=2.0 [files]", "c.ac:2=3.0 [files]", "c.ac:3=4 [files]")
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("a", "AC_INIT([a], [1])\n"), accepttest.File("b", "AC_INIT([b], [2])\n")),
		"a:1=1 [version]", "b:1=2 [version]")
}

// An empty argument is the empty text, and an argument the call does not
// have, or a call with no parentheses, gives no value. Planted break:
// values reading the argument past the call's last, which panicked.
func TestAMissingArgumentGivesNoValue(t *testing.T) {
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([foo], [])\n")), "c:1= [version]")
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([foo])\nAC_INIT\n")),
		"no value: no call of AC_INIT in c gives a value of its version argument")
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("a", ""), accepttest.File("b", "")),
		"no value: no call of AC_INIT in the 2 files gives a value of its version argument")
}

// A comment, the rest of a line after dnl and a call's name inside a
// longer name hold no call; a # inside quotes starts no comment. Planted
// breaks: text skipping no comment; builtin passing dnl; name taking the
// read macro's name as a prefix of a longer one.
func TestCommentsHoldNoCall(t *testing.T) {
	data := "# AC_INIT([a], [1])\ndnl AC_INIT([b], [2])\nMY_AC_INIT([c], [3])\nAC_INIT_X([d], [4])\nAC_INIT([e], [5 # 6]) dnl AC_INIT([f], [6])\n"
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", data)), "c:5=[5 # 6] [version] not literal")
}

// A call inside quotes or inside another call's argument may be expanded
// once, more than once or never, so its value is not literal, with what
// it stands inside as its condition and its argument as written.
// Planted breaks: quoted leaving within empty; call naming no enclosing
// macro.
func TestACallInsideAnotherIsNotLiteral(t *testing.T) {
	data := "AC_CONFIG_FILES([1.0])\nAS_IF([test x = y],\n  [AC_CONFIG_FILES([extra/Makefile])])\n[AC_CONFIG_FILES([q])]\n"
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", data)),
		"c:1=1.0 [files]", "c:3=[extra/Makefile] [files] (inside AS_IF) not literal", "c:4=[q] [files] (inside quotes) not literal")
}

// A name in an argument makes it not literal, quoted or not, since
// aclocal.m4, acinclude.m4 and m4/, which the plugin does not see, may
// define any name, and AC_INIT reads its arguments again; text with no
// name is literal. A name outside quotes makes every argument of the call
// not literal, since what it expands to can move them. Planted breaks:
// textLiteral passing the bytes of a name; unquoted ignoring a name.
func TestAnArgumentWithANameIsNotLiteral(t *testing.T) {
	for data, want := range map[string]string{
		"AC_INIT([hello], [1])\n":           "c:1=[hello] [package] not literal",
		"AC_INIT([Hello], [1])\n":           "c:1=[Hello] [package] not literal",
		"AC_INIT([1.0-2+3/4], [1])\n":       "c:1=1.0-2+3/4 [package]",
		"AC_INIT(1, [1])\n":                 "c:1=1 [package]",
		"AC_INIT([1], PV)\n":                "c:1=[1] [package] not literal",
		"AC_INIT([1], [2], [x])\n":          "c:1=1 [package]",
		"AC_INIT([1]], [1])\n":              "c:1=[1]] [package] not literal",
		"AC_INIT([1] # a comment\n, [1])\n": "c:1=[1] # a comment [package] not literal",
	} {
		sameCells(t, ext.Extract(t, initPackage, accepttest.File("c", data)), want)
	}
}

// The file is refused when m4 would read it otherwise than errata does,
// or when what a call of the read macro does depends on text errata cannot
// see. Planted breaks, each its row's: changesSyntax missing
// m4_changequote; builtin refusing readsUnseen inside the read call too;
// builtin passing dnl(; quoteEnd passing an unclosed [; argEnd passing an
// unclosed (; definedName passing a computed name; define passing the read
// macro; text passing any depth.
func TestTheFileIsRefusedWhenM4ReadsItOtherwise(t *testing.T) {
	for data, want := range map[string]string{
		"m4_changequote(<,>)AC_INIT(<a>, <1>)\n":            "c:1: m4_changequote changes how m4 reads the file",
		"changecom(;)\nAC_INIT([a], [1])\n":                 "c:1: changecom changes how m4 reads the file",
		"AC_PREREQ([2.69])\nm4_include([v.m4])\n":           "c:2: m4_include hands m4 text errata cannot see",
		"m4_esyscmd([cat defs.m4])AC_INIT([a], [1])\n":      "c:1: m4_esyscmd hands m4 text errata cannot see",
		"m4_builtin([define], [a], [b])\n":                  "c:1: m4_builtin is a macro that can define, copy or call a macro by a name m4 computes",
		"dnl(x)\nAC_INIT([a], [1])\n":                       "c:1: dnl with ( after it",
		"AC_INIT([a], [1)\n":                                "c:1: no ] closes this [",
		"AC_INIT([a], [1]\n":                                "c:1: no ) closes the call of AC_INIT",
		"\nm4_define(m4_join([], [a], [b]), [1])\n":         "c:2: m4_define defines a macro whose name m4 computes",
		"m4_define([AC_INIT], [x])\n":                       "c:1: m4_define defines AC_INIT, a name autoconf",
		"m4_undefine([dnl])\n":                              "c:1: m4_undefine defines dnl, a name autoconf",
		strings.Repeat("[", 120) + strings.Repeat("]", 120): "c:1: quotes and calls nest deeper than 100",
	} {
		refusedWith(t, initVersion, data, want)
	}
}

// A scalar holds no blank, ~, < or >, and one that does is not literal.
// Some macros write it into the configure script with no quotes:
// PKG_PROG_PKG_CONFIG's _pkg_min_version=~ is the home directory, =1 2
// sets 1 and runs 2, and =<1 reads the file 1; AC_CONFIG_LIBOBJ_DIR's
// ac_config_libobj_dir is set the same way; and autoconf 2.69 writes
// AC_CONFIG_AUX_DIR's directory into a for list, which splits [1 2] and
// fails on [>1]. Autoconf 2.72 drops the blanks an argument starts or ends
// with and squeezes a run of them, which 2.69 keeps. A version made of
// digits and dots stays literal. Planted breaks: scalarBytes holding each
// of a blank, ~, < and >.
func TestAScalarWithABlankTildeOrRedirectIsNotLiteral(t *testing.T) {
	for call, spec := range map[string]string{
		"AC_INIT([a], [%s])":         initVersion,
		"AC_PREREQ([%s])":            `{"macro": "AC_PREREQ"}`,
		"PKG_PROG_PKG_CONFIG([%s])":  `{"macro": "PKG_PROG_PKG_CONFIG"}`,
		"AC_CONFIG_LIBOBJ_DIR([%s])": `{"macro": "AC_CONFIG_LIBOBJ_DIR"}`,
		"AC_CONFIG_AUX_DIR([%s])":    `{"macro": "AC_CONFIG_AUX_DIR"}`,
	} {
		key := "version"
		if strings.HasPrefix(call, "AC_CONFIG_") {
			key = "dir"
		}
		for _, text := range []string{"~", "1 2", "<1", ">1", "1.0 ", " 1.0", "1  0", "1\t0", "1\n0"} {
			sameCells(t, ext.Extract(t, spec, accepttest.File("c", fmt.Sprintf(call, text)+"\n")), "c:1=["+text+"] ["+key+"] not literal")
		}
		for _, text := range []string{"2.69", "0.29", "1.2.3"} {
			sameCells(t, ext.Extract(t, spec, accepttest.File("c", fmt.Sprintf(call, text)+"\n")), "c:1="+text+" ["+key+"]")
		}
	}
}

// AC_PREREQ and PKG_PREREQ hand their version to m4_version_compare, which
// reads - and , as a dot and hands each field between dots to m4's eval:
// eval computes 1+2 and 1/2, and stops autoconf on :, =, and an empty
// field. eval is 32-bit signed, so a field past 2147483647 wraps. So a
// version is literal only as fields of at most 9 digits between single
// dots. PKG_CHECK_MODULES' prefix starts shell variable names, and aclocal
// refuses one that starts with a digit, so it is never literal. Planted
// breaks: m4VersionLiteral passing an empty field; it passing each of -,
// ,, +, /, : and =; it passing a field of any length; textLiteral reading
// a prefix by scalarBytes.
func TestAnM4VersionIsDigitsBetweenDotsAndAPrefixIsNeverLiteral(t *testing.T) {
	for _, macro := range []string{"AC_PREREQ", "PKG_PREREQ"} {
		spec := `{"macro": "` + macro + `"}`
		for _, text := range []string{"1-2", "1,2", "1+2", "1/2", "1:2", "1=2", ".2", "2.", "2..69", "2.4294967365", "2.2147483648"} {
			sameCells(t, ext.Extract(t, spec, accepttest.File("c", macro+"(["+text+"])\n")), "c:1=["+text+"] [version] not literal")
		}
		for _, text := range []string{"2.69", "0.29", "0.29.2", "2.08", "7", "2.999999999"} {
			sameCells(t, ext.Extract(t, spec, accepttest.File("c", macro+"(["+text+"])\n")), "c:1="+text+" [version]")
		}
	}
	for _, macro := range []string{"PKG_CHECK_MODULES", "PKG_CHECK_MODULES_STATIC"} {
		spec := `{"macro": "` + macro + `", "argument": "prefix"}`
		for _, text := range []string{"1", "1.2", "1-2"} {
			sameCells(t, ext.Extract(t, spec, accepttest.File("c", macro+"(["+text+"], [zlib])\n")), "c:1=["+text+"] [prefix] not literal")
		}
	}
}

// A word of a list with a control character other than a tab or a line
// end, which split words, is not literal. Planted break: literalBytes
// holding \v.
func TestAWordWithAControlCharacterIsNotLiteral(t *testing.T) {
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", "AC_CONFIG_FILES([1\v2 3\f4])\n")), "c:1=[1\v2 3\f4] [files] not literal")
}

// AM_INIT_AUTOMAKE's options are refused from its old form, a call with a
// second argument that is not empty, whose first automake reads as the
// package. Planted break: checkForm passing any second argument.
func TestAutomakesOldFormHasNoOptions(t *testing.T) {
	spec := `{"macro": "AM_INIT_AUTOMAKE"}`
	sameCells(t, ext.Extract(t, spec, accepttest.File("c", "AM_INIT_AUTOMAKE([1.16], [])\n")), "c:1=1.16 [options]")
	refusedWith(t, spec, "AM_INIT_AUTOMAKE([foo], [1.0])\n",
		"c:1: AM_INIT_AUTOMAKE has a second argument, so automake reads the old form")
}

// A module list gives each module's name with its comparison and version
// as the condition; a spec that names a module gives the version each of
// its comparisons names, keyed by the module. Planted breaks: modules
// leaving the condition out; modules giving a module named with no
// version.
func TestAModuleListGivesEachModule(t *testing.T) {
	data := "PKG_CHECK_MODULES([DEPS], [1.0 >= 2.56, 2.0\n  3.0 < 3 1.0 = 2.60])\n"
	sameCells(t, ext.Extract(t, pkgModules, accepttest.File("c", data)),
		"c:1=1.0 [modules] (>= 2.56)", "c:1=2.0 [modules]", "c:2=3.0 [modules] (< 3)", "c:2=1.0 [modules] (= 2.60)")
	sameCells(t, ext.Extract(t, `{"macro": "PKG_CHECK_MODULES", "argument": "modules", "module": "1.0"}`, accepttest.File("c", data)),
		"c:1=2.56 [1.0] (>=)", "c:2=2.60 [1.0] (=)")
	sameCells(t, ext.Extract(t, `{"macro": "PKG_CHECK_EXISTS", "module": "2.0"}`, accepttest.File("c", "PKG_CHECK_EXISTS([2.0])\n")),
		"no value: no call of PKG_CHECK_EXISTS in c names the module 2.0 with a version")
}

// A module list errata cannot split as pkg-config does is refused, and one
// with a byte textLiteral does not let through is not literal, such as
// the shell's $ inside pkg.m4's double quotes, or the ! of pkg-config's
// !=. Planted breaks: parseModules passing a comparison against the
// name; comparable passing a comma before the comparison; literalBytes
// holding $.
func TestAModuleListErrataCannotSplitIsRefused(t *testing.T) {
	for list, want := range map[string]string{
		"1.0>=2.56":   "error: c:1: the modules argument of PKG_CHECK_MODULES holds 1.0>=2.56 where errata reads a module",
		"1.0 >=2.56":  "error: c:1: the modules argument of PKG_CHECK_MODULES holds >=2.56",
		"1.0, >= 2":   "error: c:1: the modules argument of PKG_CHECK_MODULES holds >=",
		"1.0 >=, 2":   "error: c:1: the modules argument of PKG_CHECK_MODULES holds >=",
		"1.0 >=":      "error: c:1: the modules argument of PKG_CHECK_MODULES holds >=",
		">= 2":        "error: c:1: the modules argument of PKG_CHECK_MODULES holds >=",
		"1 >= 1 >= 2": "error: c:1: the modules argument of PKG_CHECK_MODULES holds >=",
		"1 => 1":      "error: c:1: the modules argument of PKG_CHECK_MODULES holds =>",
		"1 >= $":      "c:1=[1 >= $] [modules] not literal",
		"1 >= `2`":    "c:1=[1 >= `2`] [modules] not literal",
		"1 >= \"2\"":  "c:1=[1 >= \"2\"] [modules] not literal",
		"1 != 2":      "c:1=[1 != 2] [modules] not literal",
	} {
		data := "PKG_CHECK_MODULES([X], [" + list + "])\n"
		if e, ok := strings.CutPrefix(want, "error: "); ok {
			refusedWith(t, pkgModules, data, e)
		} else {
			sameCells(t, ext.Extract(t, pkgModules, accepttest.File("c", data)), want)
		}
	}
}

// A file with a CR, a NUL or text that is not UTF-8 is refused. Planted
// break: checkBytes passing a NUL.
func TestAFileWithBytesM4ReadsOtherwiseIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"AC_INIT([a], [1])\r\n":     "error: c:1: a CR",
		"\nAC_INIT([a], [1\x00])\n": "error: c:2: a NUL byte",
		"AC_INIT([a], [\xff])\n":    "error: c: the file is not UTF-8",
	} {
		refusedWith(t, initVersion, data, strings.TrimPrefix(want, "error: "))
	}
}

// refusedWith checks the spec refuses the file c holding data with an
// error that starts with want.
func refusedWith(t *testing.T, spec, data, want string) {
	t.Helper()
	got := cells(ext.Extract(t, spec, accepttest.File("c", data)))
	if len(got) != 1 || !strings.HasPrefix(got[0], "error: "+want) {
		t.Errorf("%q: got %q, want an error starting %q", data, got, want)
	}
}

// read stops past the room the request's earlier files left of
// wire.MaxValues. Planted break: read's room check comparing with >=,
// which refused a file of exactly room values.
func TestReadStopsPastTheRoomLeft(t *testing.T) {
	s, err := parseSpec([]byte(configFiles))
	if err != nil {
		t.Fatal(err)
	}
	f := wire.File{Path: "c", Data: []byte("AC_CONFIG_FILES([1 2])\nAC_CONFIG_FILES([3])\n")}
	if vs, err := s.read(f, 3); err != nil || len(vs) != 3 {
		t.Fatalf("room 3: %d values, %v", len(vs), err)
	}
	if _, err := s.read(f, 2); err == nil || !strings.Contains(err.Error(), "c:2: the files hold more than 100000 values") {
		t.Fatalf("room 2: %v", err)
	}
}

// Literal text holds only digits, blanks and the bytes of literalBytes,
// in a word list and in AC_INIT alike; any other byte makes the argument
// not literal. The configure script writes each word between double
// quotes and config.status reads the list through an unquoted for, so $1
// gives configure's first argument, $$ the shell's process id, a
// backquote runs a command, quotes go, * globs, and ) or ${#} stop
// configure on a syntax error. AC_INIT hands its arguments unquoted to a
// later macro, where ( opens an argument list nothing closes, and m4
// reads _ and a letter as a name. Planted breaks: literalBytes holding
// each of $, `, ", *, ), (, _ and #; textLiteral passing every byte;
// wordBytes holding each of <, > and ~.
func TestLiteralTextHoldsOnlyDigitsAndLiteralBytes(t *testing.T) {
	for _, text := range []string{"$1", "1$$", "1`:`2", `1"2"3`, "1'2", "*", "1)2", "1${#}2", "1(0", "1_0", "1a", "1#2", "1;2", "1&2", `1\0`, "1|2", "1?2", "1<2", "1>2", "1~2"} {
		data := accepttest.File("c", "AC_INIT([a], ["+text+"])\nAC_CONFIG_FILES(["+text+"])\n")
		sameCells(t, ext.Extract(t, initVersion, data), "c:1=["+text+"] [version] not literal")
		sameCells(t, ext.Extract(t, configFiles, data), "c:2=["+text+"] [files] not literal")
	}
	sameCells(t, ext.Extract(t, initVersion, accepttest.File("c", "AC_INIT([a], [1.-+/:=,2])\n")), "c:1=1.-+/:=,2 [version]")
	sameCells(t, ext.Extract(t, configFiles, accepttest.File("c", "AC_CONFIG_FILES([1.-+/:=,2 3\t4\n5])\n")),
		"c:1=1.-+/:=,2 [files]", "c:1=3 [files]", "c:1=4 [files]", "c:2=5 [files]")
	sameCells(t, ext.Extract(t, pkgModules, accepttest.File("c", "PKG_CHECK_MODULES([X], [1 >= 2, ~ 3 < 4])\n")),
		"c:1=1 [modules] (>= 2)", "c:1=~ [modules]", "c:1=3 [modules] (< 4)")
}
