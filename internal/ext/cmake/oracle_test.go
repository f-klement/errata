package cmake

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus testdata/oracle.txtar holds CMakeLists.txt files, each with a
// spec, the verdict the kind gives (literal, not literal, refused or no
// value) and what CMake 3.31.6 (Debian 13's) and 4.5.1 (PyPI's) made of
// the argument the spec names. Neither is in the CI image, so the oracle's
// answers are committed. TestRegenerateOracle writes them again:
//
//	ERRATA_CMAKE_ORACLE=<cmake>,<cmake> go test ./internal/ext/cmake -run TestRegenerateOracle
//
// with the path of each cmake to ask. It configures each case as the top
// level CMakeLists.txt of a plain cmake -S . -B b, with a hook included
// before its first line (see hook), and reads what CMake itself made of
// the call, never the text of its arguments: for project() the PROJECT_
// variables after each call; for set() each value
// variable_watch saw the case's file give the variable, or the cache
// entry's at the end when none; for option() the cache entry's value and
// help string; for find_package() the name, version and components a Find
// module of the package is handed; for FetchContent_Declare() the details
// FetchContent saved for the content, split at its keywords; and for
// cmake_minimum_required() the argument after VERSION in the trace.

const corpusPath = "testdata/oracle.txtar"

// oracleCase is one case of the corpus.
type oracleCase struct {
	name, spec, cmake, want string
	oracle                  map[string][]string // by CMake's version
	failed                  map[string]string   // CMake's error, by its version
	// failedAt is the line of the case's file a failed configure stopped
	// at, by CMake's version, 0 when CMake named none; before is what the
	// hooks recorded of the argument up to the failure.
	failedAt map[string]int
	before   map[string][]string
	// designed says why a literal reading a CMake fails is the model's
	// design (designedFailure), or "".
	designed string
}

// readCorpus reads the cases of the corpus at path, in order.
func readCorpus(t *testing.T, path string) (*txtar.Archive, []oracleCase) {
	t.Helper()
	a, err := txtar.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*oracleCase{}
	var order []string
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, ".")
		c, ok := byName[name]
		if !ok {
			c = &oracleCase{name: name}
			byName[name] = c
			order = append(order, name)
		}
		c.set(t, part, string(f.Data))
	}
	out := make([]oracleCase, len(order))
	for i, n := range order {
		out[i] = *byName[n]
		out[i].writeOut()
	}
	return a, out
}

// writeOut writes each value CMake made of a project()'s VERSION out as
// the kind writes it (writtenOut): CMake keeps the text as written, and
// compares 1.2 as 1.2.0, which TestAShortProjectVersionIsWrittenOut cites.
func (c *oracleCase) writeOut() {
	if c.spec != `{"command": "project", "arg": "VERSION"}` {
		return
	}
	for _, m := range []map[string][]string{c.oracle, c.before} {
		for version, vals := range m {
			w := make([]string, len(vals))
			for i, v := range vals {
				w[i] = writtenOut(v)
			}
			m[version] = w
		}
	}
}

func (c *oracleCase) set(t *testing.T, part, data string) {
	t.Helper()
	switch part {
	case "spec":
		c.spec = strings.TrimSpace(data)
	case "cmake":
		c.cmake = data
	case "want":
		c.want = strings.TrimSpace(data)
	case "designed":
		c.designed = strings.TrimSpace(data)
	case "oracle":
		c.oracle, c.failed, c.failedAt, c.before = map[string][]string{}, map[string]string{}, map[string]int{}, map[string][]string{}
		for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
			version, answer, _ := strings.Cut(line, " ")
			c.answered(version, answer)
		}
	default:
		t.Fatalf("%s: a part %q the corpus does not have", c.name, part)
	}
}

// failure is a CMake's answer for a case it failed to configure: the
// first error, the line of the case's file it stopped at, the call that
// failed or the case's call it stood under (0 when CMake named none), and
// what the hooks recorded of the argument before it.
type failure struct {
	Error  string   `json:"error"`
	Line   int      `json:"line"`
	Before []string `json:"before"`
}

// answered records the answer of the CMake of version: a JSON list of the
// values it made of the argument, or a failure.
func (c *oracleCase) answered(version, answer string) {
	var vals []string
	if json.Unmarshal([]byte(answer), &vals) == nil {
		c.oracle[version] = vals
		return
	}
	var f failure
	if json.Unmarshal([]byte(answer), &f) != nil {
		f.Error = answer
	}
	c.oracle[version] = nil
	c.failed[version], c.failedAt[version], c.before[version] = f.Error, f.Line, f.Before
}

// Every case's verdict is the one the corpus wants, and a literal reading
// is what each CMake made of the argument: the same values in the same
// order, from a file each configured without an error. Planted break:
// include(FetchContent) passing after CMAKE_MODULE_PATH was written.
func TestOracle(t *testing.T) {
	_, cases := readCorpus(t, corpusPath)
	if len(cases) < 40 {
		t.Fatalf("the corpus holds %d cases", len(cases))
	}
	for _, c := range cases {
		reply := ext.Extract(t, c.spec, accepttest.File("CMakeLists.txt", c.cmake))
		got, texts := verdict(cells(reply), reply.Values)
		if got != c.want {
			t.Errorf("%s: the kind's verdict is %s, the corpus wants %s:\n%s\n%s", c.name, got, c.want, c.cmake, strings.Join(cells(reply), "\n"))
			continue
		}
		if got != "literal" {
			continue
		}
		if len(c.oracle) < 2 {
			t.Errorf("%s: the corpus holds %d answers, not one for each CMake", c.name, len(c.oracle))
		}
		if designed := c.designedFailure(texts); designed != (c.designed != "") {
			t.Errorf("%s: the corpus marks the case designed %t, and its answers make it %t", c.name, c.designed != "", designed)
			continue
		} else if designed {
			continue
		}
		for version, want := range c.oracle {
			if failed, ok := c.failed[version]; ok {
				t.Errorf("%s: the kind reads %q, and CMake %s fails: %s", c.name, texts, version, failed)
			} else if !slices.Equal(texts, want) {
				t.Errorf("%s: the kind reads %q, and CMake %s %q:\n%s", c.name, texts, version, want, c.cmake)
			}
		}
	}
}

// verdict is the kind's verdict on a case from its reply's cells, and the
// texts of its values.
func verdict(cs []string, values []wire.Value) (string, []string) {
	switch {
	case strings.HasPrefix(cs[0], "error: "):
		return "refused", nil
	case strings.HasPrefix(cs[0], "no value: "):
		return "no value", nil
	}
	texts := []string{}
	for _, v := range values {
		if v.NotLiteral {
			return "not literal", nil
		}
		texts = append(texts, *v.Text)
	}
	return "literal", texts
}

// The oracle's Find module reaches CMake's modules whole: a file that
// holds it already stays the same file, and any other is replaced by a new
// one, never rewritten where a cmake of another case may be reading it.
// Planted break: replaceFile writing in place with os.WriteFile.
func TestReplaceFileNeverRewritesInPlace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "FindZed.cmake")
	writeFile(t, path, "stale")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, findModule); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("replaceFile rewrote the module in place, where a reader may find it empty")
	}
	if err := replaceFile(path, findModule); err != nil {
		t.Fatal(err)
	}
	again, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(after, again) {
		t.Error("replaceFile replaced a module that held the text already")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != findModule || len(entries) != 1 {
		t.Errorf("the directory holds %d files and the module %q", len(entries), data)
	}
}

// testdata goes to the public mirror, so no file of it names a home
// directory, which CMake's errors would. Planted break: a corpus line
// naming /home/.
func TestTestdataNamesNoHomeDirectory(t *testing.T) {
	homes := []string{"/home/", "/Users/", "/root/"}
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		homes = append(homes, home)
	}
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		for _, home := range homes {
			if bytes.Contains(data, []byte(home)) {
				t.Errorf("%s names the home directory %s", path, home)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRegenerateOracle writes the corpus's oracle answers again, from the
// cmake executables ERRATA_CMAKE_ORACLE names (see the top of this file).
// It skips without it, as in CI.
func TestRegenerateOracle(t *testing.T) {
	list := os.Getenv("ERRATA_CMAKE_ORACLE")
	if list == "" {
		t.Skip("ERRATA_CMAKE_ORACLE names no cmake")
	}
	regenerateModuleWords(t, list)
	a, cases := readCorpus(t, corpusPath)
	answers := make([]string, len(cases))
	t.Run("cases", func(t *testing.T) {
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
	byName := map[string]string{}
	for i, c := range cases {
		byName[c.name] = answers[i]
	}
	var files []txtar.File
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, ".")
		if part == "oracle" {
			continue
		}
		files = append(files, f)
		if part == "want" {
			files = append(files, txtar.File{Name: name + ".oracle", Data: []byte(byName[name])})
		}
	}
	a.Files = files
	if err := os.WriteFile(corpusPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
	regenerateGenerated(t, list)
	regenerateVariables(t, list)
	regenerateReads(t, list)
}

// cmakeVersion is the version cmake prints, such as 3.31.6.
func cmakeVersion(t *testing.T, cmake string) string {
	t.Helper()
	out, err := exec.CommandContext(context.Background(), cmake, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimPrefix(first, "cmake version ")
}

// hook is the file the oracle includes before the case's first line,
// with %[1]s the oracle's output file, %[2]s the case's file, %[3]s the
// variable a set() or option() spec names, or errata_none, and %[4]s the
// contents the case declares. It sets no variable the case can read:
// variable_watch reports each value the case's file gives the variable,
// and each project() call as it reads CMAKE_PROJECT_INCLUDE, after it set
// its PROJECT_ variables; and a deferred call at the end of the file, which
// a return() does not skip, writes the cache entry of the variable and the
// details FetchContent saved for each content. Each value goes to the
// output in hex, so a line end or a ; in it survives.
const hook = `function(errata_put kind)
  set(line "${kind}")
  foreach(v IN LISTS ARGN)
    string(HEX "${v}" h)
    string(APPEND line " x${h}")
  endforeach()
  file(APPEND "%[1]s" "${line}\n")
endfunction()
function(errata_watch var access value current)
  if(access STREQUAL "MODIFIED_ACCESS" AND current STREQUAL "%[2]s")
    string(HEX "${value}" h)
    file(APPEND "%[1]s" "watch x${h}\n")
  endif()
endfunction()
function(errata_project var access value current)
  if(current STREQUAL "%[2]s")
    string(HEX "${PROJECT_NAME}" n)
    string(HEX "${PROJECT_VERSION}" v)
    string(HEX "${PROJECT_DESCRIPTION}" d)
    string(HEX "${PROJECT_HOMEPAGE_URL}" u)
    file(APPEND "%[1]s" "project x${n} x${v} x${d} x${u}\n")
  endif()
endfunction()
function(errata_find)
  set(p "${CMAKE_FIND_PACKAGE_NAME}")
  set(line "find")
  foreach(v IN ITEMS "${p}" "${${p}_FIND_VERSION_COMPLETE}")
    string(HEX "${v}" h)
    string(APPEND line " x${h}")
  endforeach()
  foreach(c IN LISTS ${p}_FIND_COMPONENTS)
    string(HEX "${c}" h)
    if(${p}_FIND_REQUIRED_${c})
      string(APPEND line " r${h}")
    else()
      string(APPEND line " o${h}")
    endif()
  endforeach()
  file(APPEND "%[1]s" "${line}\n")
endfunction()
function(errata_end)
  if(DEFINED CACHE{%[3]s})
    get_property(help CACHE %[3]s PROPERTY HELPSTRING)
    string(HEX "$CACHE{%[3]s}" v)
    string(HEX "${help}" h)
    file(APPEND "%[1]s" "cache x${v} x${h}\n")
  endif()
  foreach(name IN ITEMS %[4]s)
    string(TOLOWER "${name}" lower)
    get_property(details GLOBAL PROPERTY _FetchContent_${lower}_savedDetails)
    errata_put(content ${details})
  endforeach()
endfunction()
variable_watch(CMAKE_PROJECT_INCLUDE errata_project)
variable_watch(%[3]s errata_watch)
cmake_language(DEFER CALL errata_end)
`

// findModule is the Find module of every package a case looks for, which
// the oracle installs among CMake's own modules: it writes the name, the
// version and each component with whether it is required, and says the
// package is found.
const findModule = `errata_find()
set(${CMAKE_FIND_PACKAGE_NAME}_FOUND TRUE)
`

// packageNames match the packages and contents a case's text names, for
// the Find modules and the details the hook writes.
var (
	packageNames = regexp.MustCompile(`(?i)find_package\(\s*([A-Za-z0-9_]+)`)
	contentNames = regexp.MustCompile(`(?i)FetchContent_Declare\(\s*([A-Za-z0-9_]+)`)
)

// installPath drops the directories before a file of the oracle's own in
// an error line, which name where it ran.
var installPath = regexp.MustCompile(`/[^\s:]*/(CMakeLists\.txt|hook\.cmake|Find[A-Za-z0-9_]+\.cmake)\b`)

// modulesDirs are the Modules directories of the cmakes the oracle ran,
// by path, where it installs a Find module for each package a case names.
var modulesDirs sync.Map

// installing keeps two cases from writing a Find module at once.
var installing sync.Mutex

// modulesDir is the directory of CMake's own modules of the cmake at path.
func modulesDir(t *testing.T, cmake string) string {
	t.Helper()
	if d, ok := modulesDirs.Load(cmake); ok {
		return d.(string)
	}
	script := filepath.Join(t.TempDir(), "root.cmake")
	if err := os.WriteFile(script, []byte(`message("${CMAKE_ROOT}")`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(context.Background(), cmake, "-P", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s -P: %v: %s", cmake, err, out)
	}
	d := filepath.Join(strings.TrimSpace(string(out)), "Modules")
	modulesDirs.Store(cmake, d)
	return d
}

// ask is what the cmake at path made of the case's argument, as a JSON
// list of strings, or "error: " and the first line of its error. The case
// is the top level CMakeLists.txt of a plain cmake -S . -B b, with the
// hook included before its first line; the trace says what each
// cmake_minimum_required() was handed.
func ask(t *testing.T, cmake string, c oracleCase) string {
	t.Helper()
	s, err := parseSpec(json.RawMessage(c.spec))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	caseFile, out := filepath.Join(work, "CMakeLists.txt"), filepath.Join(work, "oracle.txt")
	var contents []string
	for _, m := range contentNames.FindAllStringSubmatch(c.cmake, -1) {
		contents = append(contents, m[1])
	}
	for _, m := range packageNames.FindAllStringSubmatch(c.cmake, -1) {
		installFind(t, modulesDir(t, cmake), m[1])
	}
	variable := "errata_none"
	if s.command == "set" || s.command == "option" {
		variable = s.name
	}
	writeFile(t, filepath.Join(work, "hook.cmake"), fmt.Sprintf(hook, out, caseFile, variable, strings.Join(contents, " ")))
	writeFile(t, caseFile, "include(\""+filepath.Join(work, "hook.cmake")+"\")\n"+c.cmake)
	cmd := exec.CommandContext(context.Background(), cmake, "-S", ".", "-B", "b",
		"--trace-expand", "--trace-format=json-v1", "--trace-redirect="+filepath.Join(work, "trace.json"))
	cmd.Dir = work
	output, err := cmd.CombinedOutput()
	records := readRecords(t, out)
	trace := filepath.Join(work, "trace.json")
	if err != nil {
		j, _ := json.Marshal(failure{Error: "error: " + firstError(string(output)), Line: failedLine(string(output)),
			Before: s.before(t, records, contents, trace, caseFile)})
		return string(j)
	}
	j, _ := json.Marshal(s.answer(t, records, contents, trace, caseFile))
	return string(j)
}

// firstErrorAt and stackAt find where CMake's first error stands: the file and
// line it names, and each call of the call stack under it, innermost
// first.
var (
	firstErrorAt = regexp.MustCompile(`^CMake Error at (\S+):(\d+) \(`)
	stackAt      = regexp.MustCompile(`^\s+(\S+):(\d+) \(`)
)

// failedLine is the line of the case's file at which CMake's first error,
// in its output out, stopped the configure: the outermost call of the
// case's file on the error's call stack, which is the failed call itself
// when the error names the case's file and no call above it. It is 0 when
// the first error names no line, and counts from the case's first line.
func failedLine(out string) int {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "CMake Error") {
			continue
		}
		m := firstErrorAt.FindStringSubmatch(l)
		if m == nil {
			return 0
		}
		line := caseLine(m[1], m[2])
		for j := i + 1; j < len(lines) && !strings.HasPrefix(lines[j], "CMake Error"); j++ {
			if !strings.HasPrefix(lines[j], "Call Stack") {
				continue
			}
			for k := j + 1; k < len(lines); k++ {
				sm := stackAt.FindStringSubmatch(lines[k])
				if sm == nil {
					break
				}
				line = cmp.Or(caseLine(sm[1], sm[2]), line)
			}
			break
		}
		return line
	}
	return 0
}

// caseLine is the line of the case's file that path and line name, or 0
// for another file: CMake names the top level file by its path from the
// source directory. The hook's include() comes first.
func caseLine(path, line string) int {
	if path != "CMakeLists.txt" {
		return 0
	}
	n, _ := strconv.Atoi(line)
	return n - hookLines
}

// before is what the hooks and the trace recorded of the spec's argument
// up to a failure: what answer reads for the commands whose records are
// written as each call runs, and for option(), FetchContent_Declare() and
// a cache set(), whose records the deferred call at the end writes, which
// a failure skips, the arguments the trace shows CMake handed each call.
func (s spec) before(t *testing.T, records []record, contents []string, trace, caseFile string) []string {
	t.Helper()
	switch {
	case s.command == "option", s.command == "FetchContent_Declare",
		s.command == "set" && len(of(records, "watch")) == 0:
		return s.traced(t, trace, caseFile)
	}
	return s.answer(t, records, contents, trace, caseFile)
}

// traced is what the trace shows CMake handed each call of the spec's
// command in the case's file, read as answer reads the hooks' records:
// for set() the values before CACHE, for option() the value or OFF and
// the help text, and for FetchContent_Declare() the name or the values of
// the keyword, of the first declaration of each name.
func (s spec) traced(t *testing.T, trace, caseFile string) []string {
	t.Helper()
	out := []string{}
	declared := map[string]bool{}
	for _, args := range tracedCalls(t, trace, caseFile, s.command) {
		if !s.tracedName(args) {
			continue
		}
		switch s.command {
		case "set":
			v := args[1:]
			if i := slices.Index(v, "CACHE"); i >= 0 {
				out = append(out, strings.Join(v[:i], ";"))
			}
		case "option":
			out = append(out, optionTraced(s.arg, args)...)
		case "FetchContent_Declare":
			if declared[strings.ToLower(args[0])] {
				continue
			}
			declared[strings.ToLower(args[0])] = true
			if s.arg == "NAME" {
				out = append(out, args[0])
				continue
			}
			out = append(out, contentAnswer(s, args[1:])...)
		}
	}
	return out
}

// tracedName reports whether a traced call of args is one of the spec's:
// set() and option() of its variable, and a FetchContent_Declare() of its
// content, in any case, or of any content when it names none.
func (s spec) tracedName(args []string) bool {
	switch {
	case len(args) == 0:
		return false
	case s.command == "FetchContent_Declare":
		return s.name == "" || strings.EqualFold(args[0], s.name)
	}
	return args[0] == s.name
}

// optionTraced is what an option() handed args gives arg: its help text,
// or its value, OFF when it gives none.
func optionTraced(arg string, args []string) []string {
	switch {
	case arg == "HELP" && len(args) > 1:
		return args[1:2]
	case arg == "HELP":
		return nil
	case len(args) > 2:
		return args[2:3]
	}
	return []string{"OFF"}
}

// tracedCalls are the arguments of each call of command, in any case, the
// trace shows the case's file made, in order.
func tracedCalls(t *testing.T, trace, caseFile, command string) [][]string {
	t.Helper()
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, line := range strings.Split(string(data), "\n") {
		var e struct {
			Args []string `json:"args"`
			Cmd  string   `json:"cmd"`
			File string   `json:"file"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.File != caseFile || !strings.EqualFold(e.Cmd, command) {
			continue
		}
		out = append(out, e.Args)
	}
	return out
}

// writeFile writes text to path.
func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// installFind installs the oracle's Find module of the package name in
// dir, CMake's own modules, unless CMake ships one of that name.
func installFind(t *testing.T, dir, name string) {
	t.Helper()
	installing.Lock()
	defer installing.Unlock()
	path := filepath.Join(dir, "Find"+name+".cmake")
	if data, err := os.ReadFile(path); err == nil && string(data) != findModule {
		t.Fatalf("CMake ships %s, which the oracle cannot stand in for", path)
	}
	if err := replaceFile(path, findModule); err != nil {
		t.Fatal(err)
	}
}

// replaceFile gives the file at path the content text. A file that holds
// it already is left alone, and any other is replaced whole, by a rename
// of a file written beside it: a cmake of another case may read the file
// at any moment, and a write in place would let it read it empty.
func replaceFile(path, text string) error {
	if data, err := os.ReadFile(path); err == nil && string(data) == text {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.WriteString(text)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

// firstError is the first line of CMake's output that says Error, with the
// line after it, the oracle's paths dropped.
func firstError(out string) string {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.Contains(l, "Error") {
			msg := strings.TrimSpace(l)
			if i+1 < len(lines) {
				msg += " " + strings.TrimSpace(lines[i+1])
			}
			return installPath.ReplaceAllString(msg, "$1")
		}
	}
	return "cmake failed"
}

// record is one line the oracle's hooks wrote: its kind and its fields,
// decoded, each with its mark: x, or r and o for a required and an
// optional component.
type record struct {
	kind   string
	fields []string
	marks  []byte
}

// readRecords reads oracle.txt, which may not exist when no hook wrote.
// A line without a kind is skipped: a case that redefines set(), which
// the hook's functions call, makes them write one, and the kind ends its
// reading at that definition, so the case's answer decides no literal.
func readRecords(t *testing.T, path string) []record {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []record
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) == 0 {
			continue
		}
		r := record{kind: parts[0]}
		for _, p := range parts[1:] {
			b, err := hex.DecodeString(p[1:])
			if err != nil {
				t.Fatal(err)
			}
			r.fields, r.marks = append(r.fields, string(b)), append(r.marks, p[0])
		}
		out = append(out, r)
	}
	return out
}

// answer is what CMake made of the spec's argument, from the hooks'
// records and the trace. FetchContent does not save a content's name
// among its details, so a NAME spec reads the name of each content the
// wrapper asked FetchContent about, which the case's text names.
func (s spec) answer(t *testing.T, records []record, contents []string, trace, caseFile string) []string {
	t.Helper()
	out := []string{}
	switch s.command {
	case "project":
		at := slices.Index([]string{"NAME", "VERSION", "DESCRIPTION", "HOMEPAGE_URL"}, s.arg)
		for _, r := range of(records, "project") {
			if r.fields[at] != "" || s.arg == "NAME" {
				out = append(out, r.fields[at]) // a call without the keyword leaves it empty
			}
		}
	case "set":
		for _, r := range of(records, "watch") {
			out = append(out, r.fields[0])
		}
		if c := of(records, "cache"); len(out) == 0 && len(c) == 1 {
			out = append(out, c[0].fields[0])
		}
	case "option":
		at := map[string]int{"VALUE": 0, "HELP": 1}[s.arg]
		for _, r := range of(records, "cache") {
			out = append(out, r.fields[at])
		}
	case "find_package":
		for _, r := range of(records, "find") {
			if s.name != "" && r.fields[0] != s.name {
				continue
			}
			out = append(out, findAnswer(s.arg, r)...)
		}
	case "FetchContent_Declare":
		for i, r := range of(records, "content") {
			if s.arg == "NAME" {
				out = append(out, contents[i])
				continue
			}
			out = append(out, contentAnswer(s, r.fields)...)
		}
	case "cmake_minimum_required":
		out = traceAnswer(t, trace, caseFile)
	}
	return out
}

// of are the records of kind.
func of(records []record, kind string) []record {
	var out []record
	for _, r := range records {
		if r.kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// findAnswer is what a Find module was handed for arg: the name, the
// version when there is one, or the required or the optional components.
func findAnswer(arg string, r record) []string {
	switch arg {
	case "NAME":
		return r.fields[:1]
	case "VERSION":
		if r.fields[1] == "" {
			return nil
		}
		return r.fields[1:2]
	}
	want := byte('r')
	if arg == "OPTIONAL_COMPONENTS" {
		want = 'o'
	}
	var out []string
	for i := 2; i < len(r.fields); i++ {
		if r.marks[i] == want {
			out = append(out, r.fields[i])
		}
	}
	return out
}

// contentAnswer is what FetchContent saved for arg of the content whose
// details are fields: its values, up to the next keyword.
func contentAnswer(s spec, fields []string) []string {
	var out []string
	for i := 0; i < len(fields); i++ {
		if fields[i] != s.arg {
			continue
		}
		for i+1 < len(fields) && !keyword.MatchString(fields[i+1]) {
			i++
			out = append(out, fields[i])
		}
	}
	return out
}

// keyword matches an element of the saved details that starts the next
// keyword's values. FetchContent saves the call's arguments as one list,
// and CMake 3.31 keeps ExternalProject's keywords in no list a file could
// read, so the corpus writes every value with a lower case letter or a
// mark a keyword never has, and an element of capitals, digits and _
// alone is a keyword.
var keyword = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// traceAnswer is the argument after VERSION of each
// cmake_minimum_required() the case's file ran, from the trace.
func traceAnswer(t *testing.T, trace, caseFile string) []string {
	t.Helper()
	out := []string{}
	for _, args := range tracedCalls(t, trace, caseFile, "cmake_minimum_required") {
		if i := slices.Index(args, "VERSION"); i >= 0 && i+1 < len(args) {
			out = append(out, args[i+1])
		}
	}
	return out
}
