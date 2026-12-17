//go:build ignore

// Command gen writes the cases the task runner kind's oracle asks just,
// go-task and ninja about, and merges their answers into the files the
// tests replay. From internal/ext/taskrunner/testdata/oracle:
//
//	go run gen.go cases <dir>              # write <dir>/<format>/<n>/ with each case's files and queries.txt
//	sh oracle.sh <dir> >answers.txt        # in a pod with just 1.43.1, go-task 3.45.5, ninja 1.13.2 and jq
//	go run gen.go merge <dir> answers.txt  # write just.json, task.json and ninja.json here
//
// The cases are seeded, so a run writes the same files. Each case is a
// root file, the files it may import or include, and queries: what the
// kind's spec reads, and the target the oracle reads it through.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// query is one question about a case: what the spec reads (var, env,
// param or setting), its name, the recipe, task or output it reads in,
// and the answer, once merged: refused, a value, or none.
type query struct {
	What    string  `json:"what"`
	Name    string  `json:"name"`
	In      string  `json:"in,omitempty"`
	Refused bool    `json:"refused,omitempty"`
	Value   *string `json:"value,omitempty"`
	Expr    bool    `json:"expr,omitempty"`   // the tool keeps an expression, not a string
	Varies  bool    `json:"varies,omitempty"` // the tool's answer differs between runs
}

// tcase is one case: its files by path and its queries.
type tcase struct {
	Files   map[string]string `json:"files"`
	Queries []query           `json:"queries"`
}

var counts = map[string]int{"just": 1500, "task": 1200, "ninja": 1500}

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) == 4 && os.Args[1] == "merge":
		check(merge(os.Args[2], os.Args[3]))
	default:
		fmt.Fprintln(os.Stderr, "usage: go run gen.go cases <dir> | merge <dir> <answers>")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// all is every case of each format, in order.
func all() map[string][]tcase {
	out := map[string][]tcase{}
	gens := map[string]func(*rand.Rand) tcase{"just": genJust, "task": genTask, "ninja": genNinja}
	for _, f := range []string{"just", "task", "ninja"} {
		r := rand.New(rand.NewSource(int64(len(f)) * 7919))
		for range counts[f] {
			out[f] = append(out[f], gens[f](r))
		}
	}
	return out
}

func writeCases(dir string) error {
	for f, cases := range all() {
		for i, c := range cases {
			d := filepath.Join(dir, f, strconv.Itoa(i))
			for name, text := range c.Files {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(d, name)), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(filepath.Join(d, name), []byte(text), 0o644); err != nil {
					return err
				}
			}
			var b strings.Builder
			for qi, q := range c.Queries {
				fmt.Fprintf(&b, "%d %s %s %s\n", qi, q.What, q.Name, orDash(q.In))
			}
			if err := os.WriteFile(filepath.Join(d, "queries.txt"), []byte(b.String()), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// merge reads answers, lines of "<format> <case> <query> <status> [<base64>]",
// into the cases and writes them.
func merge(dir, answers string) error {
	cases := all()
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	seen := map[string]bool{}
	for sc.Scan() {
		w := strings.Fields(sc.Text())
		if len(w) < 4 {
			continue
		}
		ci, _ := strconv.Atoi(w[1])
		qi, _ := strconv.Atoi(w[2])
		q := &cases[w[0]][ci].Queries[qi]
		seen[w[0]+" "+w[1]+" "+w[2]] = true
		switch w[3] {
		case "refused":
			q.Refused = true
		case "expr":
			q.Expr = true
		case "unset":
		case "varies":
			q.Varies = true
		case "ok":
			v := ""
			if len(w) > 4 {
				b, err := base64.StdEncoding.DecodeString(w[4])
				if err != nil {
					return err
				}
				v = string(b)
			}
			q.Value = &v
		default:
			return fmt.Errorf("answer %q", sc.Text())
		}
	}
	for format, cs := range cases {
		for ci, c := range cs {
			for qi := range c.Queries {
				if !seen[format+" "+strconv.Itoa(ci)+" "+strconv.Itoa(qi)] {
					return fmt.Errorf("no answer for %s case %d query %d", format, ci, qi)
				}
			}
		}
		var out []byte
		for ci, c := range cs {
			for name, text := range c.Files {
				c.Files[name] = withoutCmds(text)
			}
			line, err := json.Marshal(c)
			if err != nil {
				return err
			}
			out = append(append(append(out, "[,"[min(ci, 1)]), line...), '\n')
		}
		if err := os.WriteFile(format+".json", append(out, "]\n"...), 0o644); err != nil {
			return err
		}
	}
	return sc.Err()
}

// pick is one of xs.
func pick(r *rand.Rand, xs ...string) string { return xs[r.Intn(len(xs))] }

// chance is true one time in n.
func chance(r *rand.Rand, n int) bool { return r.Intn(n) == 0 }

// ---- just ----

// justValues are expressions an assignment or a default may take, literal
// and not, each of which just reads in a file that defines a.
var justValues = []string{
	`'1.2.3'`, `"a\tb"`, `"q\"x"`, `"\u{48}i"`, `'''` + "\n  x\n    y\n  " + `'''`, `"""` + "\n\tz\n" + `"""`, `'a' + 'b'`, `a`,
	`env('HOME_NOPE', 'd')`, `env_var_or_default('NOPE', 'dflt')`, "`echo hi`", `x'~/y'`, `if a == 'x' { 'y' } else { 'z' }`,
	`('p')`, `'a' / 'b'`, `uppercase('v')`, `''`, `"  spaced  "`, "(\n  'multi'\n)", `"\n"`, `'$HOME'`, `HEX`, `x'plain'`,
	`"\\"`, `'\'`, `'''` + "\n" + `'''`, `"x\` + "\n" + `y"`, `"v2"`, `'v3'`, `"tab\there"`, `'''` + "\n\tq\n" + `'''`,
}

// justBadValues and justBadLines are what just refuses; a case holds one,
// one time in four, so most cases reach their queries.
var justBadValues = []string{
	`"bad\q"`, `"\u{110000}"`, `"\u{}"`, `nofunc('x')`, `uppercase('a', 'b')`, `which('sh')`, `'a' && 'b'`,
	`'it'` + `'s'`, `x "sp"`, `'unterminated`, `'a' +`, `undefined_var`,
}

var justBadLines = []string{
	"set foo", "set fallback := maybe", `set shell := ["sh",]`, "  # indented", "\t", "x = 'v'", "[bogus]\nz:",
	"z: nope", "z:\n  echo {{undefined}}", "z:\n  echo\n      extra", "z:\n  echo\n\techo tab", "mod sub", "import '../out.just'",
	"unexport a", "a := 'dup'", "[script('sh')]\nz:", "set quiet\nset quiet",
}

// justValue is a value, or once in a case that holds a bad one, a value
// just refuses.
func justValue(r *rand.Rand, bad *bool) string {
	if *bad && chance(r, 3) {
		*bad = false
		return pick(r, justBadValues...)
	}
	return pick(r, justValues...)
}

// justNames are the variables a case may define beside a, and justSets
// the settings it may set, each once.
var (
	justNames = []string{"b", "version", "c-d"}
	justSets  = []string{
		"set allow-duplicate-variables", "set dotenv-load", "set dotenv-load := false", `set shell := ["bash", "-c"]`,
		"set tempdir := 'tmp'", "set unstable", "set export", "set allow-duplicate-recipes", "set dotenv-path := x'~/e'",
		"set dotenv-filename := \".env.local\"", "set ignore-comments", "set quiet := true", "set windows-shell := ['pwsh']",
	}
)

func genJust(r *rand.Rand) tcase {
	files := map[string]string{}
	bad := chance(r, 4)
	var lines []string
	for _, i := range r.Perm(len(justSets))[:r.Intn(3)] {
		lines = append(lines, justSets[i])
	}
	if !chance(r, 5) {
		lines = append(lines, "a := "+pick(r, `'base'`, `"x"`, `'q'`, "`echo a`"))
	}
	if chance(r, 4) {
		lines = append(lines, pick(r, "import 'sub.just'", "import? 'sub.just'", "import? 'none.just'", "import 'dir/../sub.just'"))
		var s strings.Builder
		for _, i := range r.Perm(len(justNames))[:r.Intn(3)] {
			s.WriteString(justNames[i] + " := " + justValue(r, &bad) + "\n")
		}
		if chance(r, 2) {
			s.WriteString("test p='sub':\n  echo {{p}}\n")
		}
		files["sub.just"] = s.String()
	}
	recipes := map[string][]string{}
	names := r.Perm(len(justNames))
	recipeNames := r.Perm(3)
	for range 1 + r.Intn(6) {
		switch r.Intn(5) {
		case 0, 1:
			if len(names) == 0 {
				continue
			}
			prefix := ""
			if chance(r, 6) {
				prefix = pick(r, "export ", "[private]\n", "# doc\n")
			}
			lines = append(lines, prefix+justNames[names[0]]+" := "+justValue(r, &bad)+pick(r, "", "", " # c", "  "))
			names = names[1:]
		case 2:
			if len(recipeNames) == 0 {
				continue
			}
			name := []string{"build", "test", "b-x"}[recipeNames[0]]
			recipeNames = recipeNames[1:]
			text, params := justRecipe(r, name, &bad)
			lines = append(lines, text)
			recipes[name] = params
		case 3:
			lines = append(lines, pick(r, "", "# comment", "alias al := t", "unexport zz"))
		default:
			lines = append(lines, "")
		}
	}
	lines = append(lines, "t:")
	if bad {
		i := r.Intn(len(lines) + 1)
		lines = append(lines[:i], append([]string{pick(r, justBadLines...)}, lines[i:]...)...)
	}
	files["justfile"] = strings.Join(lines, "\n") + "\n"
	var qs []query
	for _, n := range append([]string{"a"}, justNames...) {
		qs = append(qs, query{What: "var", Name: n})
	}
	for _, name := range sortedNames(recipes) {
		for _, p := range dedupe(recipes[name]) {
			qs = append(qs, query{What: "param", Name: p, In: name})
		}
	}
	for _, s := range []string{"dotenv-load", "shell", "tempdir", "export"} {
		if chance(r, 2) {
			qs = append(qs, query{What: "setting", Name: s})
		}
	}
	return tcase{Files: files, Queries: qs}
}

// justRecipe is a recipe named name and its parameters' names.
func justRecipe(r *rand.Rand, name string, bad *bool) (string, []string) {
	var b strings.Builder
	if chance(r, 3) {
		b.WriteString(pick(r, "[linux]", "[macos]", "[private]", "[group('g')]", "[no-cd]", "[unix]", "[windows]", "[linux, macos]", "[openbsd]") + "\n")
	}
	var params []string
	line := name
	defaulted := false
	for _, i := range r.Perm(3)[:r.Intn(4)] {
		p := []string{"p", "q", "r"}[i]
		params = append(params, p)
		switch {
		case !defaulted && chance(r, 4):
			line += " " + p
		case chance(r, 4):
			line += " $" + p + "=" + justValue(r, bad)
			defaulted = true
		default:
			line += " " + p + "=" + justValue(r, bad)
			defaulted = true
		}
	}
	if chance(r, 4) {
		params = append(params, "rest")
		line += " " + pick(r, "*rest", "*rest='z'", "+rest='z'", "*rest=a")
	}
	line += ":" + pick(r, "", "", "", " t", " && t")
	b.WriteString(line)
	for range r.Intn(3) {
		b.WriteString("\n" + pick(r, "  echo hi", "  #!/bin/sh", "  echo {{{{x}}", "  echo {{ a }}", "  echo {{ HEX }}"))
	}
	return b.String(), params
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func sortedNames[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- task ----

var taskNames = []string{"A", "B", "VERSION", "CGO"}

var taskValues = []string{
	"v1", `"1.2.3"`, "8080", "08", "0x10", "1.50", "true", "yes", "~", `""`, `'{{.A}}'`, "{sh: echo hi}", "{ref: .A}",
	"{map: {k: v}}", "[a, b]", "2024-01-01", "!!str 5", "-0", "+5", "True", "|\n      text", "'it''s'", "1e3", "-12",
	".inf", "007", "\"{{.B}}\"", "plain words", "'0.10'", "false", "null", "-7", "v2", "'3'",
}

// taskValue is a value, or once in a case that holds a bad one, a value
// go-task refuses.
func taskValue(r *rand.Rand, bad *bool) string {
	if *bad && chance(r, 3) {
		*bad = false
		return pick(r, "{value: x}", "{bogus: x}", "{sh: a, ref: b}")
	}
	return pick(r, taskValues...)
}

// taskBlock writes a vars or env block at indent, each name once.
func taskBlock(r *rand.Rand, b *strings.Builder, key, indent string, bad *bool) {
	if !chance(r, 3) {
		return
	}
	b.WriteString(indent + key + ":\n")
	for _, i := range r.Perm(len(taskNames))[:1+r.Intn(3)] {
		b.WriteString(indent + "  " + taskNames[i] + ": " + taskValue(r, bad) + "\n")
	}
}

// oracleCmds are the commands each task runs, which print each name's var
// and env as go-task gives them.
func oracleCmds(b *strings.Builder, indent string) {
	b.WriteString(indent + "cmds:\n")
	for _, n := range taskNames {
		b.WriteString(indent + `  - echo 'V:` + n + `:{{index . "` + n + `" | toJson | b64enc}}'` + "\n")
		b.WriteString(indent + `  - 'printf "E:` + n + `:%s:%s\n" "${` + n + `+set}" "$(printf %s "${` + n + `-}" | base64 -w0)"'` + "\n")
	}
}

// taskfileText is a Taskfile with tasks, and includes when incs is set.
func taskfileText(r *rand.Rand, tasks []string, incs string, bad *bool) string {
	var b strings.Builder
	version := pick(r, "version: '3'", "version: '3'", "version: 3", "version: '3.45.1'", "version: 3.0")
	if *bad && chance(r, 3) {
		*bad = false
		version = pick(r, "version: '2'", "", "version: 3x", "version: '4'")
	}
	b.WriteString(version + "\n")
	taskBlock(r, &b, "vars", "", bad)
	taskBlock(r, &b, "env", "", bad)
	if chance(r, 8) {
		b.WriteString("dotenv: ['.env']\n")
	}
	if chance(r, 12) {
		b.WriteString(pick(r, "silent: true", "x-anchor: &a 1", "output: prefixed", "bogus: 1") + "\n")
	}
	b.WriteString(incs)
	b.WriteString("tasks:\n")
	for _, t := range tasks {
		b.WriteString("  " + t + ":\n")
		if t != "oracle" {
			taskBlock(r, &b, "vars", "    ", bad)
			taskBlock(r, &b, "env", "    ", bad)
		}
		oracleCmds(&b, "    ")
	}
	return b.String()
}

// taskInclude is an include of path under name: a string, or a mapping
// that may give vars.
func taskInclude(r *rand.Rand, name, path string, bad *bool) string {
	if chance(r, 3) {
		return "  " + name + ": " + path + "\n"
	}
	out := "  " + name + ":\n    taskfile: " + path + "\n"
	if !chance(r, 3) {
		out += "    vars:\n"
		for _, i := range r.Perm(len(taskNames))[:1+r.Intn(2)] {
			out += "      " + taskNames[i] + ": " + taskValue(r, bad) + "\n"
		}
	}
	return out
}

func genTask(r *rand.Rand) tcase {
	files := map[string]string{}
	bad := chance(r, 4)
	var incs string
	var tasks []string
	if chance(r, 2) {
		switch r.Intn(10) {
		case 7, 8:
			// root, then a, then b, each include a string or a mapping
			// that may give vars, which go-task orders by its merge.
			files["a.yml"] = taskfileText(r, []string{"ait"}, "includes:\n"+taskInclude(r, "b", "./b.yml", &bad), &bad)
			files["b.yml"] = taskfileText(r, []string{"bit"}, "", &bad)
			incs = "includes:\n" + taskInclude(r, "a", "./a.yml", &bad)
			tasks = append(tasks, "a:ait", "a:b:bit")
		case 9:
			// sibling includes, which go-task merges in an order that
			// varies between runs.
			incs = "includes:\n"
			for _, n := range []string{"one", "two", "three"} {
				incs += taskInclude(r, n, "./"+n+".yml", &bad)
				files[n+".yml"] = taskfileText(r, []string{"it"}, "", &bad)
				tasks = append(tasks, n+":it")
			}
		case 0, 1:
			incs = "includes:\n  inc: ./inc.yml\n"
		case 2:
			incs = "includes:\n  inc:\n    taskfile: ./inc.yml\n    vars:\n      " + pick(r, taskNames...) + ": " + taskValue(r, &bad) + "\n"
		case 3:
			incs = "includes:\n  inc: ./sub\n"
		case 4:
			incs = "includes:\n  inc:\n    taskfile: ./inc.yml\n    flatten: true\n"
		case 5:
			incs = "includes:\n  inc: '{{.A}}/inc.yml'\n"
		default:
			incs = "includes:\n  inc: ./missing.yml\n"
		}
		if len(tasks) == 0 {
			inc := taskfileText(r, []string{"it"}, "", &bad)
			if strings.Contains(incs, "./sub") {
				files["sub/Taskfile.yml"] = inc
			} else {
				files["inc.yml"] = inc
			}
			tasks = append(tasks, "inc:it")
			if strings.Contains(incs, "flatten") {
				tasks[len(tasks)-1] = "it"
			}
		}
	}
	own := []string{"oracle", "build"}
	files["Taskfile.yml"] = taskfileText(r, own, incs, &bad)
	files[".env"] = "A=dotenv\nCGO=dotenv\n"
	var qs []query
	for _, t := range append(own, tasks...) {
		in := t
		if t == "oracle" {
			in = ""
		}
		for _, n := range taskNames {
			qs = append(qs, query{What: "var", Name: n, In: in}, query{What: "env", Name: n, In: in})
		}
	}
	return tcase{Files: files, Queries: qs}
}

// ---- ninja ----

var ninjaNames = []string{"x", "y", "cflags", "a.b"}

var ninjaValues = []string{
	"1", "$x", "${y}", "a$ b", "a$:b", "$$", "  lead", "trail  ", "multi$\n    line", "$x$x", "", "${a.b}", "$a.b",
	"edge$x", "p|q", "c:d", "$\n", "#notacomment", "$in", "${cflags}x", "1", "$x", "v2",
}

func ninjaValue(r *rand.Rand) string {
	if chance(r, 25) {
		return pick(r, "bad$", "$", "${", "${x")
	}
	return pick(r, ninjaValues...)
}

func genNinja(r *rand.Rand) tcase {
	files := map[string]string{}
	q := pick(r, ninjaNames...)
	if chance(r, 4) {
		q = "description"
	}
	// The names a top or subninja binding sets: with description the
	// query, it too, so that a scope's binding meets the rule's.
	bound := ninjaNames
	if q == "description" {
		bound = append(slices.Clone(ninjaNames), q, q)
	}
	nl := "\n"
	if chance(r, 10) {
		nl = "\r\n"
	}
	var b strings.Builder
	w := func(s string) { b.WriteString(strings.ReplaceAll(s, "\n", nl)) }
	if chance(r, 8) {
		w("ninja_required_version = " + pick(r, "1.10", "1.13", "1.14", "2.0", "1.13.9", "0.9") + "\n")
	}
	w("rule cc\n  command = @${" + q + "}@\n")
	if chance(r, 5) || q == "description" && chance(r, 2) {
		w(pick(r, "  description = desc $"+q, "  depfile = $out.d", "  description = $out", "  description = from-rule", "  foo = x", "  pool = p") + "\n")
	}
	if chance(r, 6) {
		files["rules.ninja"] = "rule other\n  command = @${" + q + "}@\n" + pick(r, bound...) + " = " + ninjaValue(r) + "\n"
		w(pick(r, "include rules.ninja", "subninja rules.ninja", "include rules.ninja", "subninja rules.ninja", "include $dir/rules.ninja", "include missing.ninja", "include ../rules.ninja") + "\n")
	}
	if chance(r, 6) {
		w("pool p\n  depth = " + pick(r, "1", "2", "1", "-1", "x") + "\n")
	}
	var targets []string
	for range 1 + r.Intn(7) {
		switch r.Intn(6) {
		case 0, 1:
			w(pick(r, bound...) + " = " + ninjaValue(r) + "\n")
		case 2, 3:
			out := pick(r, "out/a.o", "./out//b.o", "$x.o", "c.o", "d/../e.o", "f.o", "g.o")
			if slices.Contains(targets, out) && !chance(r, 8) {
				continue
			}
			rule := pick(r, "cc", "cc", "cc", "phony", "other", "cc", "cc", "phony", "nope")
			w("build " + out + pick(r, "", " | imp") + ": " + rule + " in.c" + pick(r, "", " | dep", " || oo", " |@ v") + "\n")
			if chance(r, 2) {
				w("  " + pick(r, ninjaNames...) + " = " + ninjaValue(r) + "\n")
			}
			if chance(r, 8) {
				w("  pool = " + pick(r, "p", "console", "console", "nopool") + "\n")
			}
			if rule != "phony" {
				// a phony edge has no command, so the oracle reads
				// nothing through it.
				targets = append(targets, out)
			}
		case 4:
			w(pick(r, "# comment", "  # indented", "default out/a.o", "# comment", "x =", "# comment", "x =", "  # indented", "default nope", "\t", "build : cc", "  y = indented") + "\n")
		default:
			w("\n")
		}
	}
	w("rule __oracle\n  command = @${" + q + "}@\nbuild __oracle_top: __oracle\n")
	if chance(r, 30) {
		w("# final comment")
	}
	files["build.ninja"] = b.String()
	qs := []query{{What: "var", Name: q, In: "-top"}}
	for _, t := range dedupe(targets) {
		if !strings.Contains(t, "$") {
			qs = append(qs, query{What: "var", Name: q, In: t})
		}
	}
	return tcase{Files: files, Queries: qs}
}

// withoutCmds is a Taskfile without the cmds oracleCmds wrote, which the
// kind does not read and which made task.json three times its size.
func withoutCmds(text string) string {
	var out []string
	skip := ""
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		indent := line[:len(line)-len(trimmed)]
		switch {
		case skip != "" && strings.HasPrefix(line, skip+"  "):
			continue
		case trimmed == "cmds:\n":
			skip = indent
			continue
		}
		skip = ""
		out = append(out, line)
	}
	return strings.Join(out, "")
}
