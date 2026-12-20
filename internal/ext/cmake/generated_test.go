package cmake

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// testdata/generated.txtar holds files a seeded generator composed from
// the shapes that have read wrong before: references to variables set before a
// project() or enable_language(), lists with ; inside [] and brackets that
// do not balance, a \; a reference brings in, $NAME{} references, cache
// and PARENT_SCOPE sets, cmake_policy(GET), message(FATAL_ERROR), blocks,
// redefined builtins, a definition whose name is not literal, options of
// variables CMake sets itself, and policy versions old, new and missing,
// the reviewers' probes among them; the second verify pass's languages,
// policies and messages; forms the model takes, refuses and ends at; and
// the fifth round's writes of variables CMake reads, by every command
// that writes one, definitions and calls of a command of the model,
// policy versions before 3.10, while() and option() after a write; and
// the sixth round's shapes (generatedPrelude): from each seed of
// generatedSeeds. Each
// case has what CMake 3.31.6 and 4.5.1 made of it under a plain
// cmake -S . -B b, as TestRegenerateOracle records it, and no verdict:
// TestGenerated asks the kind and counts. A literal reading that is not
// what both CMakes made of the argument is wrong, and none may be.

const (
	generatedPath  = "testdata/generated.txtar"
	generatedCases = 240 // for each seed
)

// generatedSeeds are the seeds of the corpus, 1729 and 6113 the
// verifiers', 3571 the fifth round's and 7477 the sixth's.
var generatedSeeds = []uint64{61, 1729, 4099, 6113, 8191, 2357, 3571, 7477}

// generatedValues are the argument texts the generator chooses among.
var generatedValues = []string{
	"1.0", "a;b", "a;;b", "a[b;c]d", "[x;y]", `"q r"`, `"a;b"`, "[[br;x]]", "${V}", "${W}",
	"x${V}y", `"${V}"`, "${UNIX}", "$ENV{ERRATA_UNSET}", "$FOO{x}", "$CACHE{V}", "@V@", "$<1:x>",
	"(p)", `\;`, "a#b", "v1.2", "${V}${W}", "[=[a]]b]=]", `[[a\;b]]`, "x]y;z[w", "a]", "[b",
	"[=[a]]b]=]", "${_x}", "${CMAKE_CURRENT_SOURCE_DIR}/n", `"${U}"`,
}

// generatedPrelude are the statements the generator puts before the one a
// spec reads.
var generatedPrelude = []string{
	"set(V %[1]s)", "set(W %[1]s)", "set(V %[1]s PARENT_SCOPE)", "set(V %[1]s CACHE STRING \"\")",
	"project(p NONE)", "project(p C)", "enable_language(C)", "if(FALSE)\n  set(V %[1]s)\nendif()",
	"list(APPEND V %[1]s)", "unset(V)", "set(UNIX nope)", "mark_as_advanced(V)", "include(FetchContent)",
	"function(add_executable)\n  _add_executable(${ARGV})\nendfunction()", "set(O ON)",
	"cmake_policy(GET CMP0048 V)", "mark_as_advanced(O)", "set(O %[1]s CACHE STRING \"\")",
	"enable_language(CXX)", "project(p CXX)", "message(FATAL_ERROR stop)",
	"string(TOLOWER SET N)\nfunction(${N})\nendfunction()", "set(_x %[1]s)", "option(O \"h\" OFF)",
	// The second verify pass's shapes, %[2]s the variable the case reads.
	"project(p C ASM)", "project(p Fortran)", "project(p NONE)\nenable_language(ASM)",
	"project(p NONE)\nenable_language(OBJC)", "project(p NONE)\nenable_language(ASM_NASM)",
	"project(p NONE)\nenable_language(OBJCXX)", "project(p CXX Fortran)", "cmake_policy(VERSION 2.8)",
	"cmake_policy(VERSION 3.10)", "cmake_policy(SET CMP0077 OLD)", "cmake_policy(SET CMP0048 OLD)",
	"cmake_policy(PUSH)\ncmake_policy(SET CMP0126 OLD)\ncmake_policy(POP)", "set(%[2]s x)",
	"set(%[2]s y CACHE STRING \"\")", "set(%[2]s z CACHE INTERNAL \"\")", "unset(%[2]s CACHE)",
	"message(SEND_ERROR stop)", "message(CHECK_START hi)",
	"block(SCOPE_FOR POLICIES)\ncmake_minimum_required(VERSION 2.8)\nendblock()", "include_guard()",
	"set(ENV{%[2]s} e)",
	// The forms the model takes, refuses or ends at, each as both CMakes
	// were seen to read it.
	"cmake_policy(SET CMP0180 NEW)", "cmake_policy(SET CMP0181 NEW)", "cmake_policy(VERSION 3.31.6)",
	"cmake_policy(VERSION 3.5...4.0)", "if(NOT DEFINED V AND W STREQUAL \"x\" OR IS_DIRECTORY /)\nendif()",
	"if(a STREQUAL)\nendif()", "if(a MATCHES \"(\")\nendif()", "foreach(i RANGE 2)\n  set(V %[1]s)\nendforeach()",
	"foreach(i RANGE x)\nendforeach()", "break()", "while(FALSE)\n  break()\nendwhile()", "message()",
	"message(CHECK_PASS done)", "set(V %[1]s CACHE STRING doc FORCE extra)", "set(V %[1]s CACHE BOGUS doc)",
	"set(V %[1]s CACHE STRING)", "unset(V W)", "option(%[2]s h ON extra)", "frob()", "build_name(n)",
	"ctest_sleep(0)", "function(f)\n  message(FATAL_ERROR stop)\nendfunction()", "function(f)\nendfunction()\nf()",
	"project(p VERSION 1 VERSION 2 LANGUAGES NONE)", "project(p C VERSION 1)", "enable_language(C OPTIONAL)",
	"block()\n  cmake_minimum_required(VERSION 3.20)\nendblock()", "else()",
	// The third verify pass's shapes: forms a policy decides, the
	// structure of if() and foreach(), arguments of break(), continue() and
	// return(), warnings a variable turns into errors, set() of arguments
	// errata cannot read, and FetchContent_Declare() and block() forms.
	"if(a PATH_EQUAL b)\nendif()", "return(x)", "return(PROPAGATE V)", "foreach(i a)\n  break(x)\nendforeach()",
	"foreach(i a)\n  continue(x)\nendforeach()", "if(1)\nelse()\nelse()\nendif()", "if(1)\nelse()\nelseif(1)\nendif()",
	"foreach(i IN BOGUS)\nendforeach()", "foreach(a b IN LISTS l)\nendforeach()", "foreach(a b IN ZIP_LISTS l m)\nendforeach()",
	"foreach(a b c IN ZIP_LISTS l m)\nendforeach()", "foreach(a IN ZIP_LISTS l ITEMS x)\nendforeach()", "foreach(i IN RANGE 3)\nendforeach()",
	"set(CMAKE_ERROR_DEPRECATED ON)", "set(CMAKE_ERROR_DEPRECATED OFF)", "message(DEPRECATION d)",
	"set(CMAKE_SUPPRESS_DEVELOPER_ERRORS OFF)", "message(AUTHOR_WARNING w)", "option(CMAKE_ERROR_DEPRECATED \"\" ON)",
	"foreach(v CACHE)\n  set(X ${v})\nendforeach()", "set(V ${U})", "set(V ${U} a b)", "set(V a ${U} STRING doc FORCE)",
	"include(FetchContent)\nFetchContent_Declare(d URL u OVERRIDE_FIND_PACKAGE FIND_PACKAGE_ARGS)",
	"include(FetchContent)\nFetchContent_Declare(\"\" URL u)", "include(FetchContent)\nFetchContent_Declare(d URL)",
	"include(FetchContent)\nFetchContent_Declare(d URL \"a]==]b\" DOWNLOAD_EXTRACT_TIMESTAMP ON)",
	"include(FetchContent)\nFetchContent_Declare(\"a;b\" URL u DOWNLOAD_EXTRACT_TIMESTAMP ON)",
	"block(SCOPE_FOR POLICIES PROPAGATE V)\nendblock()", "block(PROPAGATE V)\nendblock()",
	"cmake_policy(SET CMP0139 OLD)", "cmake_policy(SET CMP0139 NEW)", "cmake_policy(SET CMP0140 NEW)",
	"cmake_policy(VERSION 3.20)", "cmake_policy(SET CMP0066 OLD)", "cmake_policy(SET CMP0065 OLD)",
	"block(SCOPE_FOR POLICIES)\n  cmake_policy(SET CMP0139 OLD)\nendblock()",
	"block(SCOPE_FOR VARIABLES)\n  cmake_policy(SET CMP0139 OLD)\nendblock()",
	"foreach(i a b)\n  if(a PATH_EQUAL b)\n  endif()\n  cmake_policy(SET CMP0139 OLD)\nendforeach()",
	"if(1)\n  cmake_policy(SET CMP0139 OLD)\nendif()", "function(f)\n  if(a PATH_EQUAL b)\n  endif()\nendfunction()",
	"exec_program(true)", "add_executable()", "else(x)",
	// The fourth verify pass's shapes and the fifth round's: writes of
	// variables CMake reads (policy defaults, project() hooks, a compiler,
	// a disabled package, a warning switch through a name errata cannot
	// read), a redefined cmake_policy(), a called function that sets
	// policies, forms CMake warns at, and the names the model allows.
	"set(CMAKE_PROJECT_INCLUDE nope.cmake)", "set(CMAKE_POLICY_DEFAULT_CMP0140 NEW)",
	"set(CMAKE_DISABLE_FIND_PACKAGE_Zed TRUE)", "set(CMAKE_C_COMPILER /nonexistent/cc)", "set(CMAKE_CXX_STANDARD 17)",
	"set(CMAKE_EXPORT_COMPILE_COMMANDS ON)", "list(APPEND CMAKE_MODULE_PATH /nonexistent)", "string(APPEND CMAKE_C_FLAGS \" -bogus\")",
	"macro(cmake_policy)\nendmacro()", "function(f)\n  cmake_policy(SET CMP0140 NEW)\nendfunction()\nf()",
	"foreach(v IN ITEMS CMAKE_ERROR_DEPRECATED)\n  option(\"${v}\" \"h\" ON)\nendforeach()", "cmake_policy(VERSION 3.5)",
	"find_package(Zed REQUIRED)", "include(CTest)", "set(${N} x)", "foreach(CMAKE_X a)\nendforeach()",
	"unset(CMAKE_MODULE_PATH)", "set(ENV{CC} /nonexistent/cc)", "option(CMAKE_X \"h\" ON)",
	"cmake_parse_arguments(CMAKE \"\" \"PROJECT_INCLUDE\" \"\" PROJECT_INCLUDE nope.cmake)", "while(FALSE)\nendwhile()",
	"set(CMAKE_POLICY_VERSION_MINIMUM 3.25)", "set(CMAKE_WARN_DEPRECATED OFF)", "set(O2 x)\noption(O2 \"h\" ON)",
	// The sixth round's shapes: writes of names CMake's compiler modules
	// read before a project() that enables a language, the if(POLICY)
	// idiom, a call of a command an include() may define, set() of a
	// path variable and of one errata cannot read, quoted if() operands,
	// and calls of the model and refusals after the end of the reading.
	"set(__COMPILER_GNU 1)", "set(ordered_compilers 1)", "set(src_in 1)", "set(lang C)", "set(%[2]s 1)\nproject(p C)",
	"if(POLICY CMP0091)\n  cmake_policy(SET CMP0091 NEW)\nendif()", "if(POLICY CMP0139)\n  cmake_policy(SET CMP0139 OLD)\nendif()",
	"if(POLICY CMP0200)\n  cmake_policy(SET CMP0200 NEW)\nendif()", "if(POLICY CMP0077)\n  cmake_policy(SET CMP0091 NEW)\nendif()",
	"if(NOT POLICY CMP0091)\nelse()\n  cmake_policy(SET CMP0091 NEW)\nendif()", "include(nope.cmake OPTIONAL)\nfrob()",
	"set(V ${CMAKE_CURRENT_SOURCE_DIR}/name)", "set(V ${U}/name)", "set(V ${PROJECT_SOURCE_DIR}/x)", "set(V ${CMAKE_CURRENT_SOURCE_DIR})",
	"if(\"${U}\" STREQUAL \"\")\nendif()", "if(NOT \"$ENV{ERRATA_UNSET}x\" STREQUAL \"x\")\nendif()", "if(\"${V}\" MATCHES \"(\")\nendif()",
	"if(\"${V}\" EQUAL \"a\" AND NOT \"${U}\")\nendif()", "add_custom_target(t)\nmessage(FATAL_ERROR x)",
	"add_custom_target(t)\nproject(p C)\nset(__COMPILER_GNU 1)\nenable_language(CXX)", "find_package(Zed)\nset(__COMPILER_GNU 1)\nproject(p C)",
	"add_custom_target(t)\nendif()", "add_custom_target(t)\nif(1)",
}

// generatedMinimums are the cmake_minimum_required() a case starts with,
// the first most often, and none.
var generatedMinimums = []string{
	"cmake_minimum_required(VERSION 3.20)\n", "cmake_minimum_required(VERSION 3.20)\n",
	"cmake_minimum_required(VERSION 3.20)\n", "cmake_minimum_required(VERSION 3.20)\n",
	"cmake_minimum_required(VERSION 3.10)\n", "cmake_minimum_required(VERSION 3.5...3.31)\n",
	"cmake_minimum_required(VERSION 2.8)\n", "",
	"cmake_minimum_required(VERSION 3.13)\n", "cmake_minimum_required(VERSION 3.21)\n",
	"cmake_minimum_required(VERSION 3.20 VERSION 2.8)\n", "cmake_minimum_required(VERSION 3.20...3.5)\n",
	"cmake_minimum_required(VERSION 3.20 FATAL_ERROR)\n", "cmake_minimum_required(FATAL_ERROR VERSION 3.20)\n",
	"cmake_minimum_required(VERSION 3.31.6)\n", "cmake_minimum_required(VERSION 3.31.7)\n",
	"cmake_minimum_required(VERSION 4.0)\n", "cmake_minimum_required(VERSION 3.5...4.0)\n",
	"cmake_minimum_required(VERSION 3.20...)\n", "cmake_minimum_required(VERSION 3.20 3.21)\n",
	"cmake_minimum_required(VERSION 3.24)\n", "cmake_minimum_required(VERSION 3.25)\n",
	"cmake_minimum_required(VERSION 3.28)\n", "cmake_minimum_required(VERSION 3.20...3.24)\n",
	"cmake_minimum_required(VERSION 3.15..4.3)\n", "cmake_minimum_required(VERSION 3.24..3.10)\n",
	"cmake_minimum_required(VERSION 3.4..3.20)\n",
}

// generatedOptions are the variables an option() shape names.
var generatedOptions = []string{"O", "O", "O", "UNIX", "LINUX", "_x", "type", "lang",
	"MSVC_ASM_ARCHITECTURE_ID", "MSVC_Fortran_ARCHITECTURE_ID", "MSVC_OBJC_ARCHITECTURE_ID", "ASM_DIALECT",
	"COMPILER_BASENAME", "extension", "var", "d", "m", "CMAKE_X", "BUILD_SHARED_LIBS", "ASM", "Fortran", "dir"}

// generatedShapes are the statements a spec reads, each with its spec;
// %[3]s is an option's variable.
var generatedShapes = []struct{ spec, text string }{
	{`{"command": "set", "name": "X"}`, "set(X %[1]s %[2]s)"},
	{`{"command": "set", "name": "X"}`, "set(X %[1]s)"},
	{`{"command": "set", "name": "X"}`, "set(X %[1]s CACHE STRING \"\")"},
	{`{"command": "project", "arg": "VERSION"}`, "project(q VERSION %[1]s LANGUAGES NONE)"},
	{`{"command": "find_package", "arg": "COMPONENTS", "name": "Zed"}`, "find_package(Zed COMPONENTS %[1]s %[2]s)"},
	{`{"command": "option", "arg": "VALUE", "name": "%[3]s"}`, "option(%[3]s \"help\" %[1]s)"},
	{`{"command": "FetchContent_Declare", "arg": "GIT_TAG", "name": "dep"}`, "FetchContent_Declare(dep GIT_REPOSITORY https://example.org/dep.git GIT_TAG %[1]s)"},
	{`{"command": "set", "name": "%[3]s"}`, "set(%[3]s v CACHE STRING \"\")"},
	{`{"command": "set", "name": "X"}`, "set(X ${%[3]s})"},
	{`{"command": "set", "name": "X"}`, "set(X lit)"},
	{`{"command": "project", "arg": "VERSION"}`, "project(q VERSION 1.2 LANGUAGES NONE)"},
}

// generate composes the corpus's cases from each seed: each a
// cmake_minimum_required() or none, up to four statements of the prelude,
// one a spec reads, and in a third of them one statement of the prelude
// after it.
func generate() []oracleCase {
	var out []oracleCase
	for _, seed := range generatedSeeds {
		r := rand.New(rand.NewPCG(seed, 0))
		for i := range generatedCases {
			out = append(out, generateOne(r, fmt.Sprintf("s%d-g%03d", seed, i)))
		}
	}
	return out
}

// generateOne composes one case from r.
func generateOne(r *rand.Rand, name string) oracleCase {
	pick := func() string { return generatedValues[r.IntN(len(generatedValues))] }
	var b strings.Builder
	b.WriteString(generatedMinimums[r.IntN(len(generatedMinimums))])
	variable := generatedOptions[r.IntN(len(generatedOptions))]
	for range r.IntN(5) {
		p := generatedPrelude[r.IntN(len(generatedPrelude))]
		if strings.Contains(p, "%[") {
			p = fmt.Sprintf(p, pick(), variable)
		}
		b.WriteString(p + "\n")
	}
	shape := generatedShapes[r.IntN(len(generatedShapes))]
	first, second := pick(), pick()
	if strings.HasPrefix(shape.text, "option(") {
		first = []string{"ON", "OFF", "yes", "${V}"}[r.IntN(4)]
	}
	if strings.Contains(shape.text, "FetchContent") && !strings.Contains(b.String(), "include(FetchContent)") {
		b.WriteString("include(FetchContent)\n")
	}
	text := shape.text
	if strings.Contains(text, "%[") {
		text = fmt.Sprintf(text, first, second, variable)
	}
	b.WriteString(text + "\n")
	if r.IntN(3) == 0 {
		p := generatedPrelude[r.IntN(len(generatedPrelude))]
		if strings.Contains(p, "%[") {
			p = fmt.Sprintf(p, pick(), variable)
		}
		b.WriteString(p + "\n")
	}
	spec := shape.spec
	if strings.Contains(spec, "%[") {
		spec = fmt.Sprintf(spec, first, second, variable)
	}
	return oracleCase{name: name, spec: spec, cmake: b.String()}
}

// The committed corpus is the generator's, and the kind reads no value of
// it as literal that both CMakes did not make of the argument. The counts
// go to the test's log. Planted break: splitList splitting at a ; inside
// [], which the corpus's lists hold.
func TestGenerated(t *testing.T) {
	_, cases := readCorpus(t, generatedPath)
	want := generate()
	if len(cases) != len(want) {
		t.Fatalf("the corpus holds %d cases and the generator makes %d; run TestRegenerateOracle", len(cases), len(want))
	}
	counts := map[string]map[string]int{}
	literal := 0
	for i, c := range cases {
		if c.spec != want[i].spec || c.cmake != want[i].cmake {
			t.Fatalf("%s is not the generator's case; run TestRegenerateOracle", c.name)
		}
		reply := ext.Extract(t, c.spec, accepttest.File("CMakeLists.txt", c.cmake))
		got, texts := verdict(cells(reply), reply.Values)
		seed, _, _ := strings.Cut(c.name, "-")
		if counts[seed] == nil {
			counts[seed] = map[string]int{}
		}
		counts[seed][got]++
		if got == "literal" {
			literal++
			switch wrong := c.judge(texts); {
			case len(wrong) > 0 && c.designedFailure(texts):
				counts[seed]["designed"]++
			case len(wrong) > 0:
				counts[seed]["wrong"]++
				t.Errorf("%s: %s\n%s", c.name, strings.Join(wrong, "; "), c.cmake)
			}
		}
	}
	j, _ := json.Marshal(counts)
	t.Logf("%d generated cases: %s", len(cases), j)
	// Most cases leave the model on purpose, to show the kind reads none of
	// them as literal; a twentieth that stays in it is the floor below which
	// the corpus measures too little.
	if literal < len(cases)/20 {
		t.Errorf("only %d of %d cases read literal, too few to measure", literal, len(cases))
	}
}

// judge is how the literal reading texts of the case is wrong, one line
// for each CMake that failed or made other values of the argument, and
// one when the case lacks an answer of each.
func (c oracleCase) judge(texts []string) []string {
	var out []string
	for version, vals := range c.oracle {
		if failed, ok := c.failed[version]; ok {
			out = append(out, fmt.Sprintf("the kind reads %q, and CMake %s fails: %s", texts, version, failed))
		} else if !slices.Equal(texts, vals) {
			out = append(out, fmt.Sprintf("the kind reads %q, and CMake %s %q", texts, version, vals))
		}
	}
	if len(c.oracle) < 2 {
		out = append(out, fmt.Sprintf("%d answers, not one for each CMake", len(c.oracle)))
	}
	return out
}

// designedFailure reports whether the literal reading texts of the case,
// which a CMake fails, is the model's design: each CMake either made texts
// of the argument, or failed at or after the call the reading ended at
// and recorded texts of it before the failure (docs/reference.md). A
// failure before the end of the reading, at a line CMake does not name,
// or after other values than texts, is never designed.
func (c oracleCase) designedFailure(texts []string) bool {
	end := endLine(c.cmake)
	if end == 0 || len(c.failed) == 0 {
		return false
	}
	for version, vals := range c.oracle {
		_, failed := c.failed[version]
		switch {
		case !failed && slices.Equal(texts, vals):
		case !failed, c.failedAt[version] < end, !slices.Equal(texts, c.before[version]):
			return false
		}
	}
	return true
}

// hookLines are the lines ask puts before a case's first: the include()
// of its hook, which moves every line CMake names down by one.
const hookLines = 1

// endLine is the line of the call of cmake at which the reading ends,
// whatever ends it: a call outside the model, an include() of another
// file, a return(), a find_package(), a definition of a command of the
// model. It is 0 when the reading does not end, and when the kind
// refuses the file.
func endLine(cmake string) int {
	data := []byte(cmake)
	invs, err := lex(data)
	if err != nil || nesting(invs) != nil {
		return 0
	}
	st := newState(data, invs)
	for _, inv := range invs {
		args, certain := st.args(inv)
		st.admit(inv, args, certain)
		err := st.apply(inv, args, certain)
		if st.stopped != "" {
			return st.line(inv.at)
		}
		if err != nil {
			return 0
		}
	}
	return 0
}

// regenerateGenerated writes the generated corpus with the answers of the
// cmake executables in list.
func regenerateGenerated(t *testing.T, list string) {
	t.Helper()
	cases := generate()
	answers := make([]string, len(cases))
	t.Run("generated", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				var b strings.Builder
				for _, cmake := range strings.Split(list, ",") {
					b.WriteString(cmakeVersion(t, cmake) + " " + ask(t, cmake, c) + "\n")
				}
				answers[i] = b.String()
			})
		}
	})
	a := &txtar.Archive{Comment: []byte("Generated by generate() in generated_test.go from its seeds, with what CMake 3.31.6 and 4.5.1\nmade of each case's argument under a plain configure; TestRegenerateOracle writes it.\n")}
	for i, c := range cases {
		a.Files = append(a.Files, txtar.File{Name: c.name + ".spec", Data: []byte(c.spec + "\n")},
			txtar.File{Name: c.name + ".cmake", Data: []byte(c.cmake)},
			txtar.File{Name: c.name + ".oracle", Data: []byte(answers[i])})
	}
	if err := os.WriteFile(generatedPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A literal reading a CMake fails is designed only when that CMake fails
// at or after the line of the call the reading ended at, whatever ended
// it, recorded the values read before it, and every other CMake made
// them: the line CMake names counts from the case's first, one past the
// hook ask puts first. Planted breaks, each failing its row: endLine
// ending at the call before; designedFailure not comparing what was
// recorded before the failure; failedLine reading the innermost call of
// the stack.
func TestDesignedFailure(t *testing.T) {
	head := "cmake_minimum_required(VERSION 3.20)\nset(X a)\n"
	for name, c := range map[string]struct {
		cmake  string
		failed int
		before []string
		want   bool
	}{
		"refused at an unmodelled call":      {head + "add_custom_target(t)\n", 3, []string{"a"}, true},
		"refused a line before it":           {head + "add_custom_target(t)\n", 2, []string{"a"}, false},
		"refused a line after it":            {head + "add_custom_target(t)\nset(Y b)\n", 4, []string{"a"}, true},
		"refused after other values":         {head + "add_custom_target(t)\nset(Y b)\n", 4, []string{"b"}, false},
		"refused with no value recorded":     {head + "add_custom_target(t)\n", 3, nil, false},
		"refused after a return()":           {head + "return()\nmessage(FATAL_ERROR x)\n", 4, []string{"a"}, true},
		"refused at a language of the model": {head + "project(p NONE)\nenable_language(CUDA)\n", 4, []string{"a"}, true},
		"refused at find_package":            {head + "find_package(Zed)\nadd_custom_target(t)\n", 3, []string{"a"}, true},
		"refused at include of a file":       {head + "include(x.cmake)\n", 3, []string{"a"}, true},
		"refused before the end":             {head + "include(FetchContent)\nadd_custom_target(t)\n", 3, []string{"a"}, false},
		"refused at no line":                 {head + "add_custom_target(t)\n", 0, []string{"a"}, false},
		"reading never ends":                 {head, 2, []string{"a"}, false},
	} {
		oc := oracleCase{cmake: c.cmake,
			oracle:   map[string][]string{"3.31.6": {"a"}, "4.5.1": nil},
			failed:   map[string]string{"4.5.1": "error: x"},
			failedAt: map[string]int{"4.5.1": c.failed},
			before:   map[string][]string{"4.5.1": c.before}}
		if got := oc.designedFailure([]string{"a"}); got != c.want {
			t.Errorf("%s: designed %v, want %v", name, got, c.want)
		}
	}
}

// The line a failure stands at is the case's call it failed under: the
// outermost call of the case's file on CMake's call stack, one line up
// for the hook. Planted break in the row named: failedLine reading the
// innermost call of the stack.
func TestFailedLine(t *testing.T) {
	for name, c := range map[string]struct {
		out  string
		want int
	}{
		"in the case's file":  {"CMake Error at CMakeLists.txt:4 (message):\n  x\n\n", 3},
		"in a module":         {"CMake Error at /usr/share/cmake/Modules/Compiler/GNU-C.cmake:2 (__compiler_gnu):\n  x\nCall Stack (most recent call first):\n  /usr/share/cmake/Modules/CMakeCInformation.cmake:48 (include)\n  CMakeLists.txt:5 (project)\n\n", 4},
		"in a body it called": {"CMake Error at CMakeLists.txt:3 (message):\n  x\nCall Stack (most recent call first):\n  CMakeLists.txt:7 (f)\n\n", 6},
		"at no line":          {"CMake Error: The source directory does not exist.\n", 0},
		"after a warning":     {"CMake Warning at CMakeLists.txt:2 (message):\n  w\n\nCMake Error at CMakeLists.txt:9 (frob):\n  x\n", 8},
	} {
		if got := failedLine(c.out); got != c.want {
			t.Errorf("%s: line %d, want %d", name, got, c.want)
		}
	}
}
