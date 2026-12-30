package taskrunner

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// taskfileOf is a Taskfile of version 3 with the body after it.
func taskfileOf(body string) string { return "version: '3'\n" + body }

// A global var is its string, at its line; a task's own var wins over it,
// and a template, a dynamic var, a ref, a map, a list and a number go-task
// prints otherwise than the file wrote are not literal. Planted breaks:
// vars taking the global over the task's own; scalarLiteral passing 1.50;
// scalarLiteral passing a template.
func TestTaskReadsAVarAsGoTaskResolvesIt(t *testing.T) {
	src := taskfileOf("vars:\n  V: '1.2.3'\n  P: 8080\n  F: 1.50\n  H: 0x10\n  B: true\n  Y: yes\n  N: ~\n  T: '{{.V}}'\n  S: {sh: echo hi}\n  L: [a, b]\n  D: '2024-01-01'\ntasks:\n  build:\n    vars:\n      V: own\n")
	for name, want := range map[string]string{
		"V": "Taskfile.yml:3=1.2.3",
		"P": "Taskfile.yml:4=8080",
		"F": "Taskfile.yml:5=1.50 (not literal)",
		"H": "Taskfile.yml:6=0x10 (not literal)",
		"B": "Taskfile.yml:7=true",
		"Y": "Taskfile.yml:8=yes",
		"N": "Taskfile.yml:9=~ (not literal)",
		"T": "Taskfile.yml:10={{.V}} (not literal)",
		"S": "Taskfile.yml:11=sh: echo hi (not literal)",
		"L": "Taskfile.yml:12=a list of 2 (not literal)",
		"D": "Taskfile.yml:13=2024-01-01",
		"Z": "no value: nothing in Taskfile.yml sets the variable Z",
	} {
		expectCells(t, `{"format":"task","var":"`+name+`"}`, want, accepttest.File("Taskfile.yml", src))
	}
	expectCells(t, `{"format":"task","var":"V","in":"build"}`, "Taskfile.yml:17=own", accepttest.File("Taskfile.yml", src))
	expectCells(t, `{"format":"task","var":"P","in":"build"}`, "Taskfile.yml:4=8080", accepttest.File("Taskfile.yml", src))
	expectCells(t, `{"format":"task","var":"V","in":"test"}`, "error: no task of the Taskfiles is named test", accepttest.File("Taskfile.yml", src))
}

// go-task 3.45.5 names a var and a task by the key's text, whatever type
// YAML gives the plain key: in a pod it ran the tasks True, ~, 0x10 and
// 1e3 by those names and no other, and a task saw the vars True, ~, 0x10,
// 1e3 and yes under theirs, but none under true or 16
// (internal/extract/yaml/testdata/keys/go-task.txt, from the Taskfile of
// its oracle). The plugin reads them as written too. Planted break:
// mappingOf naming a key in lower case.
func TestTaskNamesAKeyByItsText(t *testing.T) {
	src := accepttest.File("Taskfile.yml", taskfileOf("vars:\n  True: vt\n  ~: vn\n  0x10: vh\n  1e3: ve\n  yes: vy\ntasks:\n  True: {}\n  ~: {}\n  0x10: {}\n  1e3: {}\n"))
	for name, want := range map[string]string{
		"True": "Taskfile.yml:3=vt",
		"~":    "Taskfile.yml:4=vn",
		"0x10": "Taskfile.yml:5=vh",
		"1e3":  "Taskfile.yml:6=ve",
		"yes":  "Taskfile.yml:7=vy",
		"true": "no value: nothing in Taskfile.yml sets the variable true",
		"16":   "no value: nothing in Taskfile.yml sets the variable 16",
	} {
		expectCells(t, `{"format":"task","var":"`+name+`"}`, want, src)
	}
	for task, want := range map[string]string{
		"True": "Taskfile.yml:3=vt",
		"~":    "Taskfile.yml:3=vt",
		"0x10": "Taskfile.yml:3=vt",
		"1e3":  "Taskfile.yml:3=vt",
		"true": "error: no task of the Taskfiles is named true",
		"1000": "error: no task of the Taskfiles is named 1000",
	} {
		expectCells(t, `{"format":"task","var":"True","in":"`+task+`"}`, want, src)
	}
}

// go-task merges the globals of every Taskfile it includes, so a var one
// included Taskfile sets is every task's; two Taskfiles that set one are
// refused. A task of an included Taskfile takes its own vars, then its
// Taskfile's globals, then its include's vars. Planted breaks: global
// passing a second Taskfile's binding; vars taking the include's vars
// over the included Taskfile's globals.
func TestTaskResolvesIncludedVarsAsGoTaskDoes(t *testing.T) {
	root := accepttest.File("Taskfile.yml", taskfileOf("vars:\n  R: root\nincludes:\n  inc:\n    taskfile: ./inc.yml\n    vars:\n      I: fromincludevars\n      W: fromincludevars\ntasks:\n  build: {}\n"))
	inc := accepttest.File("inc.yml", taskfileOf("vars:\n  W: incglobal\n  G: incglobal\ntasks:\n  it: {}\n"))
	for spec, want := range map[string]string{
		`{"format":"task","var":"G","in":"build"`:  "inc.yml:4=incglobal",
		`{"format":"task","var":"R","in":"inc:it"`: "Taskfile.yml:3=root",
		`{"format":"task","var":"W","in":"inc:it"`: "inc.yml:3=incglobal",
		`{"format":"task","var":"I","in":"inc:it"`: "Taskfile.yml:8=fromincludevars",
		`{"format":"task","var":"I","in":"build"`:  "no value: ",
	} {
		expectCells(t, spec+`,"context":["inc.yml"]}`, want, root, inc)
	}
	dup := accepttest.File("inc.yml", taskfileOf("vars:\n  R: inc\n"))
	expectCells(t, `{"format":"task","var":"R","context":["inc.yml"]}`, "error: R is set in", root, dup)
	expectCells(t, `{"format":"task","var":"R"}`, "error: Taskfile.yml:6: it reads inc.yml, which the entry does not send", root)
	dir := accepttest.File("Taskfile.yml", taskfileOf("includes:\n  inc: ./sub\n"))
	expectCells(t, `{"format":"task","var":"S","context":["sub/Taskfile.yml"]}`, "sub/Taskfile.yml:3=s", dir, accepttest.File("sub/Taskfile.yml", taskfileOf("vars:\n  S: s\n")))
	expectCells(t, `{"format":"task","var":"S","context":["sub/taskfile.yml"]}`, "error: it reads sub/Taskfile.yml, which the entry does not send", dir, accepttest.File("sub/taskfile.yml", taskfileOf("vars:\n  S: s\n")))
	tmpl := accepttest.File("Taskfile.yml", taskfileOf("includes:\n  inc: '{{.D}}/x.yml'\n"))
	expectCells(t, `{"format":"task","var":"S"}`, "error: is a template or a URL", tmpl)
}

// An env entry holds unless the environment go-task runs in sets it, the
// task's own first, and a var no vars set is the global env entry, never
// the task's own, as go-task reads it; one no env sets in a Taskfile that reads dotenv files is
// refused, as they may set it, and so is a global one for a task that reads
// dotenv files, which go-task puts over the global env. Planted breaks: env
// dropping the condition; env passing the dotenv files over; env passing
// the task's dotenv files over.
func TestTaskReadsAnEnvEntry(t *testing.T) {
	src := accepttest.File("Taskfile.yml", taskfileOf("env:\n  E: file\ntasks:\n  build:\n    env:\n      E: task\n"))
	expectCells(t, `{"format":"task","env":"E"}`, "Taskfile.yml:3=file [unless the environment go-task runs in sets E]", src)
	expectCells(t, `{"format":"task","env":"E","in":"build"}`, "Taskfile.yml:7=task [unless the environment go-task runs in sets E]", src)
	dotenv := accepttest.File("Taskfile.yml", taskfileOf("dotenv: ['.env']\nenv:\n  E: file\n"))
	expectCells(t, `{"format":"task","env":"E"}`, "Taskfile.yml:4=file [unless the environment go-task runs in sets E]", dotenv)
	expectCells(t, `{"format":"task","env":"F"}`, "error: nothing in the Taskfiles sets F, and the Taskfile reads dotenv files", dotenv)
	expectCells(t, `{"format":"task","var":"E","in":"build"}`, "Taskfile.yml:3=file [unless the environment go-task runs in sets E]", src)
	// go-task 3.45.5 merges a task's dotenv files over the global env and
	// under the task's own: E=fromdot in t.env gave fromdot, not global.
	taskDot := accepttest.File("Taskfile.yml", taskfileOf("env:\n  E: global\ntasks:\n  t:\n    dotenv: ['t.env']\n    env:\n      O: own\n"))
	expectCells(t, `{"format":"task","env":"E","in":"t"}`, "error: E is set in the global env of Taskfile.yml, and the task reads dotenv files", taskDot)
	expectCells(t, `{"format":"task","env":"O","in":"t"}`, "Taskfile.yml:8=own [unless the environment go-task runs in sets O]", taskDot)
	expectCells(t, `{"format":"task","env":"E"}`, "Taskfile.yml:3=global [unless the environment go-task runs in sets E]", taskDot)
}

// A Taskfile go-task refuses makes the rule unknown. Planted break:
// checkVersion passing a missing version.
func TestTaskRefusesWhatGoTaskRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"vars:\n  A: 1\n":                        "has no version",
		"version: '2'\n":                         "version is not 3",
		"version: '3'\nvars: [a]\n":              "vars is not a mapping",
		"version: '3'\nvars:\n  A: {bogus: 1}\n": "takes one of sh, ref and map",
		"version: '3'\n---\nversion: '3'\n":      "one YAML mapping",
		"version: '3'\nvars: {A: 1, A: 2}\n":     "go-task cannot parse the file",
	} {
		expectCells(t, `{"format":"task","var":"A"}`, "error: "+want, accepttest.File("Taskfile.yml", text))
	}
}

// go-task stops on a YAML timestamp only in a var or env entry the run
// takes: a global one no included Taskfile sets again, or the task's own;
// another task's, or a global one an included Taskfile replaces, it never
// reads. Planted break: setLater reporting no Taskfile after.
func TestTaskStopsOnATimestampOnlyInTheRun(t *testing.T) {
	src := "version: '3'\nvars:\n  A: ok\ntasks:\n  build:\n    vars:\n      D: 2024-01-01\n  test: {}\n"
	expectCells(t, `{"format":"task","var":"A","in":"test"}`, "Taskfile.yml:3=ok", accepttest.File("Taskfile.yml", src))
	expectCells(t, `{"format":"task","var":"A","in":"build"}`, "error: Taskfile.yml:7: the value 2024-01-01 is a YAML timestamp", accepttest.File("Taskfile.yml", src))
	root := accepttest.File("Taskfile.yml", "version: '3'\nenv:\n  D: 2024-01-01\nincludes:\n  inc: ./inc.yml\n")
	inc := accepttest.File("inc.yml", "version: '3'\nenv:\n  D: later\n")
	expectCells(t, `{"format":"task","env":"A","context":["inc.yml"]}`, "no value: ", root, inc)
	expectCells(t, `{"format":"task","env":"A"}`, "error: a YAML timestamp", accepttest.File("Taskfile.yml", "version: '3'\nenv:\n  D: 2024-01-01\n"))
}

// A task of a nested include, or of an include written as a string, sees
// a var in an order go-task 3.45.5 does not hold to: the outer include's
// vars beat the inner's, a Taskfile's vars are those its own includes
// merged into, a string include gives no order of its own, and sibling
// includes merge in an order that varies between runs. One binding the
// task can see is read; two are refused. The shapes are the review's
// probes t1, t2, t4 and t5 and the replay's cases 282 and 616, each
// answered by go-task. Planted breaks: direct taking every included
// Taskfile; includedVar taking the first of two bindings; a timestamp
// that a sibling sets again passed over.
func TestTaskRefusesAVarWhoseOrderGoTaskDoesNotHold(t *testing.T) {
	spec := func(name, in string, context ...string) string {
		raw, _ := json.Marshal(map[string]any{"format": "task", "var": name, "in": in, "context": context})
		return string(raw)
	}
	const refused = "error: which one go-task takes depends on the order it merges the Taskfiles in"
	// t2: root, then a with the include vars Y, then b with its own.
	expectCells(t, spec("Y", "a:b:bit", "a.yml", "b.yml"), refused,
		accepttest.File("Taskfile.yml", "version: '3'\nincludes:\n  a:\n    taskfile: ./a.yml\n    vars:\n      Y: from-root-include\n"),
		accepttest.File("a.yml", "version: '3'\nincludes:\n  b:\n    taskfile: ./b.yml\n    vars:\n      Y: from-a-include\ntasks:\n  ait: {}\n"),
		accepttest.File("b.yml", "version: '3'\ntasks:\n  bit: {}\n"))
	// t4: a's global X and b's, which go-task merges into a's.
	t4 := []wire.File{
		accepttest.File("Taskfile.yml", "version: '3'\nincludes:\n  a:\n    taskfile: ./a.yml\n"),
		accepttest.File("a.yml", "version: '3'\nvars:\n  X: a\nincludes:\n  b:\n    taskfile: ./b.yml\ntasks:\n  ait: {}\n"),
		accepttest.File("b.yml", "version: '3'\nvars:\n  X: b\ntasks:\n  bit: {}\n"),
	}
	expectCells(t, spec("X", "a:ait", "a.yml", "b.yml"), refused, t4...)
	// t5: the outer include's vars reach the inner Taskfile's tasks.
	expectCells(t, spec("Y", "a:b:bit", "a.yml", "b.yml"), "Taskfile.yml:6=root-inc",
		accepttest.File("Taskfile.yml", "version: '3'\nincludes:\n  a:\n    taskfile: ./a.yml\n    vars:\n      Y: root-inc\n"),
		accepttest.File("a.yml", "version: '3'\nincludes:\n  b: ./b.yml\ntasks:\n  ait: {}\n"),
		accepttest.File("b.yml", "version: '3'\ntasks:\n  bit: {}\n"))
	// t1: four string includes that each set X.
	root := "version: '3'\nincludes:\n  one: ./one.yml\n  two: ./two.yml\n  three: ./three.yml\n  four: ./four.yml\n"
	files := []wire.File{accepttest.File("Taskfile.yml", root)}
	for _, n := range []string{"one", "two", "three", "four"} {
		files = append(files, accepttest.File(n+".yml", "version: '3'\nvars:\n  X: "+n+"\ntasks:\n  it: {}\n"))
	}
	expectCells(t, spec("X", "three:it", "one.yml", "two.yml", "three.yml", "four.yml"), refused, files...)
	// Case 282 of the replay: the root's global beats a direct include's
	// vars, so the two are refused.
	expectCells(t, spec("V", "inc:it", "inc.yml"), refused,
		accepttest.File("Taskfile.yml", "version: '3'\nvars:\n  V: yes\nincludes:\n  inc:\n    taskfile: ./inc.yml\n    vars:\n      V: '1.2.3'\n"),
		accepttest.File("inc.yml", "version: '3'\ntasks:\n  it: {}\n"))
	// Case 616: a timestamp one sibling sets and another sets again
	// panics go-task in the runs that merge it last.
	expectCells(t, spec("B", "build", "one.yml", "two.yml"), "error: is a YAML timestamp",
		accepttest.File("Taskfile.yml", "version: '3'\nincludes:\n  one: ./one.yml\n  two: ./two.yml\ntasks:\n  build: {}\n"),
		accepttest.File("one.yml", "version: '3'\nvars:\n  A: 2024-01-01\n"), accepttest.File("two.yml", "version: '3'\nvars:\n  A: later\n"))
	// One string include that alone sets X gives its value.
	expectCells(t, spec("X", "one:it", "one.yml"), "one.yml:3=one",
		accepttest.File("Taskfile.yml", "version: '3'\nincludes:\n  one: ./one.yml\n"), files[1])
}
