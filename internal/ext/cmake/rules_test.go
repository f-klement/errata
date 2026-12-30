package cmake

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// rule is a file, a spec and the cells the kind reads from it.
type rule struct {
	spec, text string
	want       []string
}

func checkRules(t *testing.T, rules map[string]rule) {
	t.Helper()
	for name, r := range rules {
		got := cellsOf(t, r.spec, r.text)
		if strings.Join(got, "\n") != strings.Join(r.want, "\n") {
			t.Errorf("%s: got\n  %s\nwant\n  %s", name, strings.Join(got, "\n  "), strings.Join(r.want, "\n  "))
		}
	}
}

const (
	version = `{"command": "project", "arg": "VERSION"}`
	setX    = `{"command": "set", "name": "X"}`
)

// The kind reads a literal value at its line, a reference resolved from a
// literal set() at the set()'s line, and gives each value it cannot read
// as CMake would as not literal, with the reason. Planted breaks, each
// failing its row: whereSet placing a lone reference at itself, not at
// its set(); lookup ignoring anyVar; within ignoring blocks; no stop()
// for return(); judge passing a call of a command the file defines;
// checkText missing a generator expression; projectVersion passing five
// numbers; option() passing yes; languages forgetting no binding;
// splitList splitting inside []; close refusing every builtin's
// definition; set binding a PARENT_SCOPE or CACHE value; reference
// passing $CACHE{}; listed passing a ; inside one argument.
func TestRules(t *testing.T) {
	head := "cmake_minimum_required(VERSION 3.20)\n"
	checkRules(t, map[string]rule{
		"literal":          {version, head + "project(p VERSION 1.2 LANGUAGES NONE)\n", []string{"c:2=1.2.0 [VERSION]"}},
		"resolved":         {version, head + "set(V 1.2)\nproject(p VERSION ${V})\n", []string{"c:2=1.2.0 [VERSION]"}},
		"resolved in text": {version, head + "set(V 2)\nproject(p VERSION \"1.${V}\")\n", []string{"c:3=1.2.0 [VERSION]"}},
		"after include": {version, head + "set(V 1.2)\ninclude(x.cmake)\nproject(p VERSION \"${V}\")\n",
			[]string{"c:4=\"${V}\" [VERSION] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"inside if": {version, head + "if(A)\n  project(p VERSION 1.2)\nendif()\n",
			[]string{"c:3=1.2 [VERSION] (inside if()) not literal"}},
		"after return": {version, head + "return()\nproject(p VERSION 1.2)\n",
			[]string{"c:3=1.2 [VERSION] (after the return() at line 2) not literal"}},
		"after a function": {version, head + "function(f)\n  return()\nendfunction()\nf()\nproject(p VERSION 1.2)\n",
			[]string{"c:6=1.2 [VERSION] (after the f() at line 5, a command the file defines, whose body the walk does not follow) not literal"}},
		"after a macro": {version, head + "macro(f)\n  return()\nendmacro()\nf()\nproject(p VERSION 1.2)\n",
			[]string{"c:6=1.2 [VERSION] (after the f() at line 5, a command the file defines, whose body the walk does not follow) not literal"}},
		"genex": {version, head + "project(p VERSION \"$<1:1.2>\")\n",
			[]string{"c:2=\"$<1:1.2>\" [VERSION] (a generator expression, which CMake evaluates when it generates the build) not literal"}},
		"five numbers": {version, head + "project(p VERSION 1.2.3.4.5)\n",
			[]string{"c:2=1.2.3.4.5 [VERSION] (the project() at line 2 may fail the configure: a keyword without the one value it takes, or a version CMake refuses) not literal"}},
		"escape": {version, head + "project(p VERSION 1\\.2)\n",
			[]string{"c:2=1\\.2 [VERSION] (an escape, which errata does not read) not literal"}},
		"set in if": {version, head + "set(V 1)\nif(A)\n  set(V 2)\nendif()\nproject(p VERSION ${V})\n",
			[]string{"c:6=${V} [VERSION] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"option yes": {`{"command": "option", "arg": "VALUE", "name": "O"}`, head + "option(O \"h\" yes)\n",
			[]string{"c:2=yes [VALUE] (a value other than ON or OFF, which CMake stores as ON or OFF) not literal"}},
		"option after set": {`{"command": "option", "arg": "VALUE", "name": "O"}`, head + "set(O ON)\noption(O \"h\" OFF)\n",
			[]string{"c:3=OFF [VALUE] (CMake or a call before may have set the variable, which option() then leaves as it is) not literal"}},
		"find stray": {`{"command": "find_package", "arg": "VERSION", "name": "Z"}`, head + "find_package(Z 1.2 stray)\n",
			[]string{"c:2=1.2 [VERSION] (the find_package() at line 2 may fail the configure: an argument find_package() does not take, which CMake refuses) not literal"}},
		"project forgets": {setX, head + "set(V 1.0)\nproject(p NONE)\nset(X ${V})\n",
			[]string{"c:4=${V} [VALUE] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"enable_language forgets": {version, head + "set(V 1.0)\nenable_language(C)\nproject(p VERSION ${V})\n",
			[]string{"c:4=${V} [VERSION] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"platform variable": {setX, head + "set(UNIX nope)\nproject(p C)\nset(X ${UNIX})\n",
			[]string{"c:4=${UNIX} [VALUE] (the variable \"UNIX\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"option after project": {`{"command": "option", "arg": "VALUE", "name": "UNIX"}`, head + "project(p C)\noption(UNIX \"h\" ON)\n",
			[]string{"c:3=ON [VALUE] (CMake or a call before may have set the variable, which option() then leaves as it is) not literal"}},
		"bracket in list": {`{"command": "find_package", "arg": "COMPONENTS", "name": "Z"}`, head + "find_package(Z 1.0 COMPONENTS a[b;c]d)\n",
			[]string{"c:2=a[b;c]d [COMPONENTS]"}},
		"wrapped builtin": {version, head + "project(p VERSION 1.2)\nfunction(add_executable)\n  _add_executable(${ARGV})\nendfunction()\nadd_executable(a b.c)\n",
			[]string{"c:2=1.2.0 [VERSION]"}},
		"builtin made a macro": {version, head + "macro(message)\n  return()\nendmacro()\nmessage(hi)\nproject(p VERSION 1.2)\n",
			[]string{"c:6=1.2 [VERSION] (after a definition at line 4 of message(), a command of the model, whose calls then run the file's body) not literal"}},
		"parent scope": {setX, head + "set(V 1 PARENT_SCOPE)\nset(X ${V})\n",
			[]string{"c:3=${V} [VALUE] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"cache": {setX, head + "set(V 1 CACHE STRING \"\")\nset(X ${V})\n",
			[]string{"c:3=${V} [VALUE] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"cache reference": {setX, head + "set(X $CACHE{V})\n",
			[]string{"c:2=$CACHE{V} [VALUE] (a reference to the environment or the cache, which errata does not read) not literal"}},
		"unbalanced list": {setX, head + "set(X x]y;z[w)\n",
			[]string{"c:2=x]y;z[w [VALUE] (a ; among brackets that do not balance, which CMake's list split counts as nesting) not literal"}},
		"unbalanced component": {`{"command": "find_package", "arg": "COMPONENTS", "name": "Zed"}`, head + "find_package(Zed COMPONENTS [=[a]]b]=] \"q r\")\n",
			[]string{"c:2=[=[a]]b]=] [COMPONENTS] (brackets that do not balance in an argument, which CMake's list of the call's arguments counts as nesting) not literal",
				"c:2=\"q r\" [COMPONENTS] (brackets that do not balance in an argument, which CMake's list of the call's arguments counts as nesting) not literal"}},
		"escape through a reference": {setX, head + "set(V [[a\\;b]])\nset(X ${V})\n",
			[]string{"c:3=${V} [VALUE] (a \\ a reference brings in, which CMake's list split reads as an escape) not literal"}},
		"option of UNIX": {`{"command": "option", "arg": "VALUE", "name": "UNIX"}`, head + "option(UNIX \"h\" ON)\n",
			[]string{"c:2=ON [VALUE] (CMake or a call before may have set the variable, which option() then leaves as it is) not literal"}},
		"option of _x": {`{"command": "option", "arg": "VALUE", "name": "_x"}`, head + "project(p C)\noption(_x \"h\" ON)\n",
			[]string{"c:3=ON [VALUE] (CMake or a call before may have set the variable, which option() then leaves as it is) not literal"}},
		"policy get": {setX, head + "set(V 1.0)\ncmake_policy(GET CMP0048 V)\nset(X ${V})\n",
			[]string{"c:4=${V} [VALUE] (the variable \"V\", which no literal set() earlier in the file gave a value a later call cannot change) not literal"}},
		"definition by reference": {setX, head + "string(TOLOWER SET N)\nfunction(${N})\nendfunction()\nset(X 1.0)\n",
			[]string{"c:5=1.0 [VALUE] (after the string() at line 2, a command the kind does not model) not literal"}},
		"no minimum": {version, "project(p VERSION 1.2 LANGUAGES NONE)\n",
			[]string{"c:1=1.2 [VERSION] (before a cmake_minimum_required() of 3.5 or later, without which CMake 4 refuses a top level file) not literal"}},
		"old minimum": {version, "cmake_minimum_required(VERSION 2.8)\nproject(p VERSION 1.2 LANGUAGES NONE)\n",
			[]string{"c:2=1.2 [VERSION] (the cmake_minimum_required() at line 1 may fail the configure: a version before 3.5, which CMake 4 refuses) not literal"}},
		"minimum before 3.5": {`{"command": "cmake_minimum_required", "arg": "VERSION"}`, "cmake_minimum_required(VERSION 3.4)\n",
			[]string{"c:1=3.4 [VERSION] (the cmake_minimum_required() at line 1 may fail the configure: a version before 3.5, which CMake 4 refuses) not literal"}},
		"fatal error": {setX, head + "set(X 1.0)\nmessage(FATAL_ERROR stop)\n",
			[]string{"c:2=1.0 [VALUE] (the message() at line 3 may fail the configure: FATAL_ERROR, which fails it) not literal"}},
		"fatal by reference": {setX, head + "message(${M} stop)\nset(X 1.0)\n",
			[]string{"c:3=1.0 [VALUE] (the message() at line 2 may fail the configure: a first argument errata cannot read, which may be FATAL_ERROR or SEND_ERROR) not literal"}},
		"list in one argument": {`{"command": "find_package", "arg": "COMPONENTS", "name": "Z"}`, head + "find_package(Z COMPONENTS \"a;b\")\n",
			[]string{"c:2=\"a;b\" [COMPONENTS] (a ; inside one argument, which CMake splits there as a list) not literal"}},
		"fetchcontent after list": {`{"command": "FetchContent_Declare", "arg": "GIT_TAG", "name": "dep"}`, head + "list(APPEND L a)\ninclude(FetchContent)\nFetchContent_Declare(dep GIT_TAG v1)\n",
			[]string{"c:4=v1 [GIT_TAG] (after the list() at line 2, a command the kind does not model) not literal"}},
		"no value": {version, head + "project(p)\n",
			[]string{"no value: no call of project in c gives a value of its VERSION argument"}},
	})
}

// A file CMake would not parse makes the kind refuse it, naming the line,
// or only the file for bytes that are not UTF-8. CMake checks the nesting
// of blocks over the whole file before it runs a call, so a misnested
// block after the end of the reading fails it too: the forms after
// add_custom_target() were seen to fail both CMakes with no call run.
// Planted breaks, each failing its row: lex passing two commands on a
// line; nesting passing a closer of no block, an else() after else(), an
// endif() of an else(), or a block left open; read passing bytes that are
// not UTF-8; add passing a $NAME{} reference, or naming the line before
// it; checkBytes passing a NUL as the first byte; branch naming the if()
// of an open else() or elseif() rather than the branch, the line CMake
// names.
func TestAFileCMakeRefusesIsAnError(t *testing.T) {
	end := "project(p VERSION 1.2 LANGUAGES NONE)\nadd_custom_target(t)\n"
	for text, want := range map[string]string{
		"set(A 1) set(B 2)\n":                          "c:1: ",
		"if(A)\nendforeach()\n":                        "c:2: ",
		"set(A \x00)\n":                                "c:1: ",
		"\x00set(A 1)\n":                               "c:1: a NUL byte",
		"set(A \"x\n$FOO{y}\")\n":                      "c:2: ",
		"set(A $FOO{x})\n":                             "c:1: ",
		"function(enable_language)\nendfunction()\n":   "c:2: ",
		"set(A \xff)\n":                                "c: ",
		"set(A 1)\rset(B 2)\n":                         "c:1: ",
		"set(A 1\n":                                    "c:1: ",
		"if(A)\nset(B 1)\n":                            "c:1: ",
		"set(A [[x]]y)\n":                              "c:1: ",
		"set(A \"x)\n":                                 "c:1: ",
		end + "endif()\n":                              "c:3: ",
		end + "if(1)\n":                                "c:3: ",
		end + "if(1)\nelse()\n":                        "c:4: ",
		end + "if(1)\nelseif(1)\nelse()\n":             "c:5: ",
		end + "foreach(i a)\nif(1)\nendforeach()\n":    "c:5: endforeach() closes other than the innermost open block",
		end + "if(1)\nelse()\nelse()\nendif()\n":       "c:5: ",
		end + "endfunction()\n":                        "c:3: ",
		end + "function(f)\n":                          "c:3: ",
		end + "endforeach()\n":                         "c:3: ",
		end + "block()\n":                              "c:3: ",
		end + "endblock()\n":                           "c:3: ",
		end + "while(0)\n":                             "c:3: ",
		end + "else()\n":                               "c:3: ",
		end + "if(1)\nendforeach()\nendif()\n":         "c:4: ",
		end + "if(1)\nelse()\nelseif(1)\nendif()\n":    "c:5: ",
		end + "macro(m)\nif(1)\nendmacro()\nendif()\n": "c:5: ",
	} {
		got := cellsOf(t, version, text)
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: "+want) {
			t.Errorf("%q: got %q, want an error at %s", text, got, want)
		}
	}
}

// A list splits at each ; outside [], and a ] counts the nesting down
// below zero, as cmExpandList does, so x]y;z[w is one element. Planted
// break: splitList holding the nesting at zero.
func TestSplitList(t *testing.T) {
	for text, want := range map[string]int{"a;b": 2, "a[b;c]d": 1, "x]y;z[w": 1, "a]];b": 1, "[a];b": 2} {
		if got := len(splitList(text)); got != want {
			t.Errorf("%q: %d elements, want %d", text, got, want)
		}
	}
}

// A file whose values pass the room the request's earlier files left is
// refused, and one whose values fill the room exactly is read. Planted
// breaks, each failing its case: read subtracting the call's values from
// the count; read refusing values that fill the room.
func TestReadHoldsValuesToTheRoomLeft(t *testing.T) {
	s, err := parseSpec([]byte(setX))
	if err != nil {
		t.Fatal(err)
	}
	f := accepttest.File("c", "set(X a)\nset(X b)\n")
	if vs, err := s.read(f, []wire.File{f}, 2); err != nil || len(vs) != 2 {
		t.Errorf("room 2: got %d values and %v, want 2 values", len(vs), err)
	}
	if _, err := s.read(f, []wire.File{f}, 1); err == nil || !strings.Contains(err.Error(), "c:2: the files hold more than") {
		t.Errorf("room 1: got %v, want the error at line 2", err)
	}
}

// definedName is the name, lowered, a function() or macro() defines when
// it is literal as written, and none for any other call, a call with no
// name, a parenthesis, an empty name or one CMake would expand. Planted
// breaks, each failing its row: definedName refusing function(),
// refusing a call with a name, taking a parenthesis, refusing a written
// name for an empty one.
func TestDefinedName(t *testing.T) {
	for text, want := range map[string]string{
		"function(Foo)\n":     "foo",
		"macro(bar x)\n":      "bar",
		"set(foo)\n":          "",
		"function()\n":        "",
		"function((x))\n":     "",
		"function(\"\")\n":    "",
		"function(${n})\n":    "",
		"macro(\"a;b\")\n":    "",
		"FUNCTION([[baz]])\n": "baz",
	} {
		invs, err := lex([]byte(text))
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		got, ok := definedName([]byte(text), invs[0])
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v, want %q", text, got, ok, want)
		}
	}
}

// A project()'s VERSION of one or two numbers is written out to three
// (writtenOut), since CMake compares 1.2 as 1.2.0 (CMake 4.3.4: 1.2
// VERSION_EQUAL 1.2.0); three or four numbers stay as written, and so does
// a find_package() version, which CMake reads as a minimum. Planted
// breaks: writtenOut adding one zero only; project writing out another
// keyword's value.
func TestAShortProjectVersionIsWrittenOut(t *testing.T) {
	head := "cmake_minimum_required(VERSION 3.20)\n"
	checkRules(t, map[string]rule{
		"one":         {version, head + "project(p VERSION 2)\n", []string{"c:2=2.0.0 [VERSION]"}},
		"two":         {version, head + "project(p VERSION 1.2)\n", []string{"c:2=1.2.0 [VERSION]"}},
		"three":       {version, head + "project(p VERSION 1.2.3)\n", []string{"c:2=1.2.3 [VERSION]"}},
		"four":        {version, head + "project(p VERSION 1.2.3.4)\n", []string{"c:2=1.2.3.4 [VERSION]"}},
		"leading 0":   {version, head + "project(p VERSION 01.2)\n", []string{"c:2=01.2 [VERSION] (a number with a leading zero, which CMake drops under policy CMP0096's OLD behaviour) not literal"}},
		"description": {`{"command": "project", "arg": "DESCRIPTION"}`, head + "project(p VERSION 1.2 DESCRIPTION 3.4)\n", []string{"c:2=3.4 [DESCRIPTION]"}},
		"find":        {`{"command": "find_package", "arg": "VERSION", "name": "Foo"}`, head + "find_package(Foo 1.2)\n", []string{"c:2=1.2 [VERSION]"}},
	})
}
