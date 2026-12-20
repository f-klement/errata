package autotools

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// How a macro reads an argument, which decides the values it gives.
const (
	// scalar is one string, such as AC_INIT's version: one value.
	scalar = iota
	// words is a list split at blanks, as m4_foreach_w and automake split
	// AC_CONFIG_FILES' files and AM_INIT_AUTOMAKE's options: a value for
	// each word.
	words
	// modules is a pkg-config module list, such as PKG_CHECK_MODULES'
	// second argument: a value for each module.
	modules
	// m4Version is a version m4 compares as autoconf runs, such as
	// AC_PREREQ's: one value, literal only as fields of digits between
	// dots (m4VersionLiteral).
	m4Version
	// varPrefix starts the names of shell variables, such as
	// PKG_CHECK_MODULES' prefix: one value, never literal. A valid name
	// starts with a letter or _, which m4 may read as a macro, and one
	// that does not stops aclocal and the configure script.
	varPrefix
)

// argument is one argument of a macro the kind reads: its name, as a spec
// writes it, its place among the call's arguments, from 0, and how the
// macro reads it.
type argument struct {
	name string
	pos  int
	kind int
}

// macros are the macros the kind reads and the arguments of each it reads,
// as autoconf 2.72's, automake 1.17's and pkg.m4's manuals name them. An
// argument that holds shell code configure runs, such as
// PKG_CHECK_MODULES' action-if-found, is not among them.
var macros = map[string][]argument{
	"AC_INIT": {
		{"package", 0, scalar}, {"version", 1, scalar}, {"bug-report", 2, scalar},
		{"tarname", 3, scalar}, {"url", 4, scalar},
	},
	"AC_PREREQ":                {{"version", 0, m4Version}},
	"AM_INIT_AUTOMAKE":         {{"options", 0, words}},
	"AC_CONFIG_SRCDIR":         {{"file", 0, scalar}},
	"AC_CONFIG_AUX_DIR":        {{"dir", 0, scalar}},
	"AC_CONFIG_MACRO_DIR":      {{"dir", 0, scalar}},
	"AC_CONFIG_MACRO_DIRS":     {{"dirs", 0, words}},
	"AC_CONFIG_LIBOBJ_DIR":     {{"dir", 0, scalar}},
	"AC_CONFIG_TESTDIR":        {{"dir", 0, scalar}},
	"AC_CONFIG_FILES":          {{"files", 0, words}},
	"AC_CONFIG_HEADERS":        {{"headers", 0, words}},
	"AC_CONFIG_LINKS":          {{"links", 0, words}},
	"AC_CONFIG_SUBDIRS":        {{"dirs", 0, words}},
	"PKG_PREREQ":               {{"version", 0, m4Version}},
	"PKG_PROG_PKG_CONFIG":      {{"version", 0, scalar}},
	"PKG_CHECK_EXISTS":         {{"modules", 0, modules}},
	"PKG_CHECK_MODULES":        {{"prefix", 0, varPrefix}, {"modules", 1, modules}},
	"PKG_CHECK_MODULES_STATIC": {{"prefix", 0, varPrefix}, {"modules", 1, modules}},
}

// spec is one entry of the autotools kind: the macro whose calls it reads,
// the argument of each call, and for a module list the module whose
// version is the value, or "" for every module's name.
type spec struct {
	macro  string
	arg    argument
	module string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Macro    *string `json:"macro"`
	Argument *string `json:"argument"`
	Module   *string `json:"module"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Macro == nil {
		return spec{}, errors.New("macro is required: the macro whose calls the entry reads, such as AC_INIT")
	}
	args, ok := macros[*r.Macro]
	if !ok {
		return spec{}, fmt.Errorf("macro is %s, which the kind does not read; write one of %s", strconv.Quote(*r.Macro), strings.Join(macroNames(), ", "))
	}
	s := spec{macro: *r.Macro}
	var err error
	if s.arg, err = argumentOf(s.macro, args, r.Argument); err != nil {
		return spec{}, err
	}
	if r.Module == nil {
		return s, nil
	}
	if s.arg.kind != modules {
		return spec{}, fmt.Errorf("module is for a pkg-config module list, and the %s argument of %s is none", s.arg.name, s.macro)
	}
	if err := checkModule(*r.Module); err != nil {
		return spec{}, err
	}
	s.module = *r.Module
	return s, nil
}

// checkModule refuses a module that is no one module's name: empty, or
// holding a blank, a comma, a comparison or a rune actedOn names.
func checkModule(m string) error {
	if m == "" || strings.ContainsAny(m, moduleBreaks) || strings.ContainsFunc(m, actedOn) {
		return fmt.Errorf("module is %s; write the name of one module, with no blank, comma or comparison, and no control character, direction control or line or paragraph separator", strconv.Quote(m))
	}
	return nil
}

// actedOn reports whether r is a rune errata refuses in a build reply's
// label (check.ActedOn there): a control character, a direction control,
// or a line or paragraph separator. The label names the module, so a spec whose
// module holds one is refused here; otherwise errata refuses the whole build
// reply, and every entry of the plugin's kind is unknown.
func actedOn(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// argumentOf is the argument of macro, whose arguments are args, that a
// spec names, or its one argument when the spec names none.
func argumentOf(macro string, args []argument, name *string) (argument, error) {
	names := make([]string, len(args))
	for i, a := range args {
		names[i] = a.name
	}
	if name == nil {
		if len(args) > 1 {
			return argument{}, fmt.Errorf("argument is required for %s: write one of %s", macro, strings.Join(names, ", "))
		}
		return args[0], nil
	}
	if i := slices.Index(names, *name); i >= 0 {
		return args[i], nil
	}
	return argument{}, fmt.Errorf("argument is %s, which %s does not have or the kind does not read; write one of %s", strconv.Quote(*name), macro, strings.Join(names, ", "))
}

// macroNames are the macros the kind reads, sorted.
func macroNames() []string {
	out := make([]string, 0, len(macros))
	for m := range macros {
		out = append(out, m)
	}
	slices.Sort(out)
	return out
}

// written is the spec as a build reply carries it: the argument always,
// and module only when it names one.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Macro    string `json:"macro"`
		Argument string `json:"argument"`
		Module   string `json:"module,omitempty"`
	}{s.macro, s.arg.name, s.module})
	return out
}

// label is the kind as a message names it, with the macro, the argument
// and the module.
func (s spec) label() string {
	l := "autotools, " + s.macro + " " + s.arg.name
	if s.module != "" {
		l += ", module " + s.module
	}
	return l
}

// noValue is why the spec found no value in files.
func (s spec) noValue(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	if s.module != "" {
		return "no call of " + s.macro + " in " + in + " names the module " + s.module + " with a version"
	}
	return "no call of " + s.macro + " in " + in + " gives a value of its " + s.arg.name + " argument"
}
