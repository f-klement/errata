//go:build ignore

// Command gen writes the cases the cue kind's oracle asks the cue command
// about, and merges its answers into the file the tests replay. From
// internal/ext/cue/testdata/oracle:
//
//	go run gen.go cases <dir>              # write <dir>/<n>/ with each case's files and its args
//	sh oracle.sh <dir> >answers.txt        # in a pod with cuelang.org/go's cue v0.18.1 on PATH
//	go run gen.go merge <dir> answers.txt  # write ../oracle.json
//
// The cases are seeded, so a run writes the same files. Each case is a
// package cfg in env, the files around it the cue command may read (a
// module's file, files of the package above env, files of other packages,
// files the command leaves out, a library package the entry imports), the
// tags it gives with -t, and the imports the kind's spec names. Some cases
// hold values CUE cannot finish or that fail below the top (trouble): a
// comprehension, an if or a dynamic field over a value that is not
// concrete, a sibling that conflicts or is not concrete, a disjunction it
// cannot resolve, in a struct or a list, nested. The answer is what `cue
// export` prints for the whole package, run in env, or that it failed;
// when it failed, what `cue export -e <path>` prints for each path the
// case names, each top-level field and each path into a trouble value, or
// that it failed. The test asks the kind about paths it draws from those
// outputs.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// tcase is one case.
type tcase struct {
	Files   map[string]string          `json:"files"`
	Entry   string                     `json:"entry"`
	Tags    []string                   `json:"tags"`
	Imports []string                   `json:"imports,omitempty"`
	Fields  []string                   `json:"fields"` // the paths cue export -e is asked for
	Output  json.RawMessage            `json:"output,omitempty"`
	Failed  bool                       `json:"failed,omitempty"`
	Each    map[string]json.RawMessage `json:"each,omitempty"`
	Shape   string                     `json:"shape,omitempty"` // the module search shape a case of shapes draws
}

const count = 600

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

// all is every case, in order: the drawn ones, then shapes.
func all() []tcase {
	r := rand.New(rand.NewSource(20261222))
	out := make([]tcase, count)
	for i := range out {
		out[i] = gen(r)
	}
	return append(out, shapes()...)
}

// modFile is the module file of the module ex.com/m.
const modFile = "module: \"ex.com/m\"\nlanguage: version: \"v0.18.0\"\n"

// shapes are the module searches errata cannot see whole: a cue.mod that
// is a file, a cue.mod with no module.cue, at the module's top, above it
// or in the entry's own directory, beside imports or not, and packages
// vendored under cue.mod/gen or cue.mod/usr. A file of package cfg above
// the entry's directory is what the command reads only when the root is
// at or above it.
func shapes() []tcase {
	const (
		main   = "package cfg\n\na: 1\n"
		useLib = "package cfg\n\nimport \"ex.com/m/lib\"\n\na: lib.n\n"
		top    = "package cfg\n\nb: 2\n"
		other  = "package other\n\nnope: 1\n"
		lib    = "package lib\n\nn: 7\n"
	)
	c := func(shape, entry string, imports []string, files ...string) tcase {
		t := tcase{Shape: shape, Entry: entry, Imports: imports, Files: map[string]string{}}
		for i := 0; i+1 < len(files); i += 2 {
			t.Files[files[i]] = files[i+1]
		}
		for _, f := range []string{"a", "b"} {
			for _, text := range t.Files {
				if strings.Contains(text, "\n"+f+": ") {
					t.Fields = append(t.Fields, f)
					break
				}
			}
		}
		return t
	}
	lm := []string{"m/lib"}
	return []tcase{
		c("cue.mod a file above", "m/env/main.cue", nil, "m/cue.mod", "module: \"ex.com/m\"\n", "m/env/main.cue", main, "m/top.cue", top),
		c("cue.mod a file above, with imports", "m/env/main.cue", lm, "m/cue.mod", "module: \"ex.com/m\"\n", "m/env/main.cue", main, "m/top.cue", top, "m/lib/lib.cue", lib),
		c("cue.mod a file above, importing", "m/env/main.cue", lm, "m/cue.mod", "module: \"ex.com/m\"\n", "m/env/main.cue", useLib, "m/lib/lib.cue", lib),
		c("cue.mod a file in the entry's directory", "m/env/main.cue", nil, "m/env/cue.mod", "", "m/env/main.cue", main, "m/cue.mod/module.cue", modFile, "m/top.cue", top),
		c("cue.mod a file at the top", "env/main.cue", nil, "cue.mod", "", "env/main.cue", main, "top.cue", top),
		c("cue.mod without module.cue above", "m/env/main.cue", nil, "m/cue.mod/README", "x\n", "m/env/main.cue", main, "m/top.cue", top),
		c("cue.mod without module.cue above, other package", "m/env/main.cue", nil, "m/cue.mod/README", "x\n", "m/env/main.cue", main, "m/top.cue", other),
		c("cue.mod without module.cue at the top", "env/main.cue", nil, "cue.mod/README", "x\n", "env/main.cue", main, "top.cue", top),
		c("cue.mod without module.cue in the entry's directory", "m/env/main.cue", nil, "m/env/cue.mod/README", "x\n", "m/env/main.cue", main, "m/cue.mod/module.cue", modFile, "m/top.cue", top),
		c("cue.mod without module.cue in the entry's directory, importing", "m/env/main.cue", lm, "m/env/cue.mod/README", "x\n", "m/env/main.cue", useLib, "m/cue.mod/module.cue", modFile, "m/lib/lib.cue", lib),
		c("cue.mod without module.cue in the entry's directory, with imports", "m/env/main.cue", lm, "m/env/cue.mod/README", "x\n", "m/env/main.cue", main, "m/cue.mod/module.cue", modFile, "m/top.cue", top, "m/lib/lib.cue", lib),
		c("a module with imports", "m/env/main.cue", lm, "m/cue.mod/module.cue", modFile, "m/env/main.cue", useLib, "m/top.cue", top, "m/lib/lib.cue", lib),
		c("vendored under gen, imports not naming it", "m/env/main.cue", nil, "m/cue.mod/module.cue", modFile,
			"m/env/main.cue", "package cfg\n\nimport \"ex.com/x\"\n\na: x.n\n", "m/cue.mod/gen/ex.com/x/x.cue", "package x\n\nn: 3\n"),
		c("vendored under gen, imports naming it", "m/env/main.cue", []string{"m/cue.mod/gen/ex.com/x"}, "m/cue.mod/module.cue", modFile,
			"m/env/main.cue", "package cfg\n\nimport \"ex.com/x\"\n\na: x.n\n", "m/cue.mod/gen/ex.com/x/x.cue", "package x\n\nn: 3\n"),
		c("vendored under gen and usr, imports naming both", "m/env/main.cue", []string{"m/cue.mod/gen/ex.com/x", "m/cue.mod/usr/ex.com/x"}, "m/cue.mod/module.cue", modFile,
			"m/env/main.cue", "package cfg\n\nimport \"ex.com/x\"\n\na: x.n\nb: x.k\n", "m/cue.mod/gen/ex.com/x/x.cue", "package x\n\nn: 3\n", "m/cue.mod/usr/ex.com/x/x.cue", "package x\n\nk: 4\n"),
	}
}

// args are the cue command's arguments for c, run in the entry's
// directory, without the -e of one field.
func args(c tcase) []string {
	var out []string
	for _, t := range c.Tags {
		out = append(out, "-t", t)
	}
	head := c.Files[c.Entry]
	if strings.Contains(head, "package cfg") {
		return append(out, ".:cfg")
	}
	return append(out, "./"+filepath.Base(c.Entry))
}

func writeCases(dir string) error {
	for i, c := range all() {
		d := filepath.Join(dir, strconv.Itoa(i))
		for name, text := range c.Files {
			p := filepath.Join(d, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				return err
			}
		}
		meta := map[string]string{
			"args.txt":   strings.Join(args(c), "\n") + "\n",
			"dir.txt":    filepath.Dir(c.Entry) + "\n",
			"fields.txt": strings.Join(c.Fields, "\n") + "\n",
		}
		for name, text := range meta {
			if err := os.WriteFile(filepath.Join(d, name), []byte(text), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func merge(dir, answers string) error {
	cases := all()
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	seen := map[int]bool{}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<24)
	for s.Scan() {
		i, err := answer(cases, s.Text())
		if err != nil {
			return err
		}
		seen[i] = true
	}
	if err := s.Err(); err != nil {
		return err
	}
	if len(seen) != len(cases) {
		return fmt.Errorf("%d answers for %d cases", len(seen), len(cases))
	}
	data, err := json.MarshalIndent(cases, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join("..", "oracle.json"), append(data, '\n'), 0o644)
}

// answer merges one line of answers into cases: "<case> ok <base64>",
// "<case> failed", "<case> field <name> ok <base64>" or "<case> field
// <name> failed".
func answer(cases []tcase, line string) (int, error) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, fmt.Errorf("answer %q", line)
	}
	i, err := strconv.Atoi(fields[0])
	if err != nil || i < 0 || i >= len(cases) {
		return 0, fmt.Errorf("answer %q", line)
	}
	c := &cases[i]
	switch {
	case fields[1] == "failed" && len(fields) == 2:
		c.Failed = true
	case fields[1] == "ok" && len(fields) == 3:
		c.Output, err = decoded(fields[2])
	case fields[1] == "field" && len(fields) == 4 && fields[3] == "failed":
	case fields[1] == "field" && len(fields) == 5 && fields[3] == "ok":
		if c.Each == nil {
			c.Each = map[string]json.RawMessage{}
		}
		c.Each[fields[2]], err = decoded(fields[4])
	default:
		return 0, fmt.Errorf("answer %q", line)
	}
	return i, err
}

// decoded is the JSON the base64 text b64 holds.
func decoded(b64 string) (json.RawMessage, error) {
	out, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	if !json.Valid(out) {
		return nil, fmt.Errorf("cue printed no JSON: %.200s", out)
	}
	return json.RawMessage(out), nil
}

// g writes one case's CUE.
type g struct {
	r       *rand.Rand
	lib     bool            // the entry's files import ex.com/m/lib as lib
	def     bool            // the package defines #D
	tag     bool            // the package has the field env, which @tag(env) sets
	nums    []string        // top-level fields that hold a number
	strs    []string        // top-level fields that hold a string
	stdlib  map[string]bool // the packages the file being written imports
	inMain  bool            // the file being written is the entry's
	defined map[string]bool // the top-level fields the file being written holds
}

var names = []string{"a", "b", "c", "name", "items", "x-y", "spec", "v"}

func (w *g) pick(xs ...string) string { return xs[w.r.Intn(len(xs))] }

// num is an expression that evaluates to a number.
func (w *g) num(depth int) string {
	switch n := w.r.Intn(10); {
	case n == 0 && len(w.nums) > 0:
		return w.nums[w.r.Intn(len(w.nums))]
	case n == 1 && depth > 0:
		return "(" + w.num(depth-1) + " " + w.pick("+", "-", "*") + " " + w.num(depth-1) + ")"
	case n == 2 && depth > 0:
		return "len(" + w.pick(`"abc"`, "[1, 2]", "{p: 1}", `""`) + ")"
	case n == 3 && depth > 0:
		w.stdlib["math"] = true
		return "math.Floor(" + w.pick("1.5", "2", "-0.5") + ")"
	case n == 4 && w.lib:
		w.stdlib["ex.com/m/lib"] = true
		return "lib.n"
	case n == 5:
		return w.pick("0.5", "1e3", "-2", "1.25", "100", "0.1", "1.0", "123456789012345678901234567890", "0x1f", "1_000", "2Ki")
	case n == 6 && depth > 0:
		return "div(" + strconv.Itoa(w.r.Intn(20)) + ", 3)"
	case n == 7 && depth > 0:
		return w.pick("10 / 4", "1 / 3", "2.5 * 2")
	}
	return strconv.Itoa(w.r.Intn(20))
}

// str is an expression that evaluates to a string.
func (w *g) str(depth int) string {
	switch n := w.r.Intn(9); {
	case n == 0 && depth > 0:
		return w.str(depth-1) + " + " + w.str(depth-1)
	case n == 1 && depth > 0 && len(w.nums) > 0:
		return `"v-\(` + w.nums[w.r.Intn(len(w.nums))] + `)"`
	case n == 2 && depth > 0:
		w.stdlib["strings"] = true
		return "strings.ToUpper(" + w.str(depth-1) + ")"
	case n == 3 && w.tag:
		return "env"
	case n == 4 && w.lib:
		w.stdlib["ex.com/m/lib"] = true
		return "lib.s"
	case n == 5:
		return w.pick(`"q \"x\""`, `"été"`, `"tab\t"`, "\"\"\"\n\tblock\n\t\"\"\"", `#"raw\n"#`, `"<a&b>"`)
	case n == 6 && len(w.strs) > 0:
		return w.strs[w.r.Intn(len(w.strs))]
	}
	return `"` + w.pick("api", "web", "db", "") + `"`
}

// value is an expression of any type.
func (w *g) value(depth int) string {
	switch n := w.r.Intn(12); {
	case n < 3:
		return w.num(depth)
	case n < 5:
		return w.str(depth)
	case n == 5:
		return w.pick("true", "false", "null", "1 < 2", `"a" == "b"`)
	case n == 6 && depth > 0:
		return w.list(depth - 1)
	case n == 7:
		return "*" + w.num(0) + " | " + w.pick("int", "number", "string")
	case n == 8:
		return w.pick("int", "number") + " & >=0 & " + strconv.Itoa(w.r.Intn(9))
	case n == 9 && w.def && w.inMain:
		return "#D & {x: " + strconv.Itoa(w.r.Intn(9)) + "}"
	case n >= 10 && depth > 0:
		return w.object(depth - 1)
	}
	return w.num(0)
}

func (w *g) list(depth int) string {
	switch w.r.Intn(5) {
	case 0:
		return "[for i in [1, 2, 3] {i * 2}]"
	case 1:
		var items []string
		for i := range 1 + w.r.Intn(3) {
			items = append(items, `{name: "`+w.pick("api", "web", "db")+strconv.Itoa(i%2)+`", v: `+w.value(depth)+"}")
		}
		return "[" + strings.Join(items, ", ") + "]"
	case 2:
		w.stdlib["list"] = true
		return "list.Concat([[1], [" + w.num(0) + "]])"
	}
	var items []string
	for range w.r.Intn(4) {
		items = append(items, w.value(depth))
	}
	return "[" + strings.Join(items, ", ") + "]"
}

func label(name string) string {
	if strings.Contains(name, "-") {
		return `"` + name + `"`
	}
	return name
}

// object is a struct whose fields draw values depth deep.
func (w *g) object(depth int) string {
	used := map[string]bool{}
	fields := []string{"a: " + w.num(depth)}
	used["a"] = true
	for range w.r.Intn(4) {
		name := names[w.r.Intn(len(names))]
		if used[name] {
			continue
		}
		used[name] = true
		fields = append(fields, label(name)+w.pick(": ", ": ", ": ", "?: ")+w.value(depth))
	}
	switch w.r.Intn(8) {
	case 0:
		fields = append(fields, "_h: 1")
	case 1:
		fields = append(fields, "if 1 < 2 {cond: \"yes\"}")
	case 2:
		fields = append(fields, `for k, x in {p: 1, q: 2} {"f\(k)": x}`)
	}
	return "{" + strings.Join(fields, ", ") + "}"
}

// field writes one top-level field of the file being written, name: v,
// and records its name.
func (w *g) field(name, v string) string {
	w.defined[name] = true
	return label(name) + ": " + v
}

// file is a file of package pkg holding fields, with the imports its
// expressions use.
func (w *g) file(head, pkg string, fields []string) string {
	var b strings.Builder
	if head != "" {
		b.WriteString(head + "\n")
	}
	if pkg != "" {
		b.WriteString("package " + pkg + "\n\n")
	}
	var imps []string
	for _, p := range slices.Sorted(func(yield func(string) bool) {
		for k := range w.stdlib {
			if !yield(k) {
				return
			}
		}
	}) {
		imps = append(imps, strconv.Quote(p))
	}
	if len(imps) > 0 {
		b.WriteString("import (\n")
		for _, i := range imps {
			b.WriteString("\t" + i + "\n")
		}
		b.WriteString(")\n\n")
	}
	b.WriteString(strings.Join(fields, "\n") + "\n")
	return b.String()
}

// gen draws one case.
func gen(r *rand.Rand) tcase {
	w := &g{r: r, stdlib: map[string]bool{}, defined: map[string]bool{}}
	c := tcase{Files: map[string]string{}}
	module := r.Intn(5) > 0
	root := "."
	if module {
		root = "m"
		c.Files["m/cue.mod/module.cue"] = "module: \"ex.com/m\"\nlanguage: version: \"v0.18.0\"\n"
		if r.Intn(4) > 0 {
			w.lib = true
			c.Files["m/lib/lib.cue"] = "package lib\n\nn: " + strconv.Itoa(r.Intn(9)) + "\ns: \"lib\"\nobj: {a: 1, b: \"two\"}\n"
			if r.Intn(5) > 0 {
				c.Imports = []string{"m/lib"}
			}
		}
	}
	c.Entry = filepath.Join(root, "env", "main.cue")
	pkg := "cfg"
	if r.Intn(10) == 0 {
		pkg = ""
		w.lib = false
	}
	w.def = r.Intn(3) == 0
	w.tag = pkg != "" && r.Intn(5) == 0
	if pkg != "" && r.Intn(3) == 0 {
		c.Tags = []string{}
	}
	// Numbers and strings other fields refer to, in this file or another,
	// drawn before any field may name them, and with no import.
	saveLib := w.lib
	w.lib = false
	shared := []string{"n0: " + w.num(0), "s0: " + w.str(0)}
	w.lib = saveLib
	w.nums = []string{"n0"}
	w.strs = []string{"s0"}
	w.inMain = true
	var main []string
	if w.def {
		main = append(main, "#D: {x: int, y: *2 | int}")
	}
	if w.tag {
		main = append(main, `env: *"dev" | string @tag(env)`)
		if c.Tags != nil || r.Intn(2) == 0 {
			c.Tags = []string{"env=" + w.pick("prod", "dev")}
		}
	}
	used := map[string]bool{}
	for range 2 + r.Intn(4) {
		name := w.pick("a", "b", "c", "name", "items", "spec", "v", "list", "obj")
		if used[name] {
			continue
		}
		used[name] = true
		main = append(main, w.field(name, w.value(2)))
	}
	switch r.Intn(6) {
	case 0:
		main = append(main, w.field("bad", "1 & 2"))
	case 1:
		main = append(main, w.field("inc", w.pick("int", "string", ">=1")))
	}
	if w.lib && r.Intn(3) == 0 {
		w.stdlib["ex.com/m/lib"] = true
		main = append(main, w.field("libobj", "lib.obj"))
	}
	if r.Intn(4) == 0 {
		main = append(main, "o?: 1", "_hidden: 2")
	}
	var probes []string
	if r.Intn(3) == 0 {
		main = append(main, w.field("u", "_"), w.field("us", "string"))
		for i := range 1 + r.Intn(2) {
			name := "t" + strconv.Itoa(i)
			text, paths := w.troubled()
			main = append(main, w.field(name, text))
			for _, p := range paths {
				if p != "" {
					probes = append(probes, name+p)
				}
			}
		}
		switch r.Intn(4) {
		case 0:
			main = append(main, "for k, x in u {(k): x}")
		case 1:
			main = append(main, "if u.on {top: 1}")
		}
	}
	// The shared fields go to another file of the package when there is
	// one, so a reference crosses files.
	where := r.Intn(3)
	if pkg == "" {
		where = 0
	}
	if where == 0 {
		main = append(main, w.field("n0", strings.TrimPrefix(shared[0], "n0: ")), w.field("s0", strings.TrimPrefix(shared[1], "s0: ")))
	}
	c.Files[c.Entry] = w.file("", pkg, main)
	w.stdlib = map[string]bool{}
	w.inMain = false
	more := []string{}
	if where != 0 {
		w.defined["n0"], w.defined["s0"] = true, true
		more = append(more, shared...)
	}
	// A constraint on a field main.cue sets, which unifies with it.
	if used["a"] && r.Intn(2) == 0 {
		more = append(more, "a: _")
	}
	if len(more) > 0 {
		switch where {
		case 1:
			c.Files[filepath.Join(root, "env", "extra.cue")] = w.file("", pkg, more)
		default:
			if module {
				c.Files[filepath.Join(root, "top.cue")] = w.file("", pkg, more)
			} else {
				c.Files[filepath.Join(root, "env", "extra.cue")] = w.file("", pkg, more)
			}
		}
	}
	if pkg != "" {
		// Files the command leaves out: another package, a name it
		// skips, a test and a tool file, and a file an @if keeps out
		// unless debug is given.
		left := map[string]string{
			"other.cue":  "package other\n\nnope: 1\n",
			"_skip.cue":  "package cfg\n\nnope: 2\n",
			"x_test.cue": "package cfg\n\nnope: 3\n",
			"x_tool.cue": "package cfg\n\nnope: 4\n",
		}
		// In the names' order, so a seeded run draws the same files.
		for _, name := range slices.Sorted(maps.Keys(left)) {
			if r.Intn(4) == 0 {
				c.Files[filepath.Join(root, "env", name)] = left[name]
			}
		}
		if r.Intn(6) == 0 {
			c.Files[filepath.Join(root, "env", "debug.cue")] = "@if(debug)\n\npackage cfg\n\ndebugging: true\n"
			if c.Tags != nil && r.Intn(2) == 0 {
				c.Tags = append(c.Tags, "debug")
			}
		}
		if module && r.Intn(4) == 0 {
			c.Files[filepath.Join(root, "other.cue")] = "package other\n\nnope: 5\n"
		}
	}
	for name := range w.defined {
		if !strings.HasPrefix(name, "#") && !strings.Contains(name, "-") {
			c.Fields = append(c.Fields, name)
		}
	}
	slices.Sort(c.Fields)
	c.Fields = append(c.Fields, probes...)
	return c
}

// trouble are values CUE cannot finish, or that fail below the top, or
// neither, written over u: _ and us: string, each with the paths into it
// the oracle asks about, from the value.
var trouble = []struct {
	text  string
	paths []string
}{
	{"{for k, x in u {(k): x}, b: 1}", []string{"", ".b"}},
	{"[1, for x in u {x}]", []string{"", "[0]"}},
	{"{(us): 1, b: 2}", []string{"", ".b"}},
	{"{if u.on {x: 1}, b: 3}", []string{"", ".b"}},
	{"[1, if u.on {2}]", []string{"", "[0]"}},
	{"{a: 1, if u > 1 {b: 2}}", []string{"", ".a"}},
	{"{a: 1, b: 1 & 2}", []string{"", ".a"}},
	{"{a: 1, b: int}", []string{"", ".a", ".b"}},
	{"[1, int]", []string{"", "[0]", "[1]"}},
	{"[1, 1 & 2]", []string{"", "[0]"}},
	{"[{a: 1}, {b: 1 & 2}]", []string{"", "[0]", "[0].a"}},
	{"{a: 1} | {b: 2}", []string{"", ".a"}},
	{"[1, 2] | [3]", []string{"", "[0]"}},
	{"*{a: 1} | {b: 2}", []string{"", ".a"}},
	{"*[1] | [2, 3]", []string{"", "[0]"}},
	{"{a: *1 | 2, b: 2 | 3}", []string{"", ".a", ".b"}},
	{"{a: 1, if 1 < 2 {b: 2}}", []string{"", ".a", ".b"}},
	{"{a: 1, b: [for x in u {x}]}", []string{"", ".a", ".b"}},
	{"{a: 1, z: {for k, x in u {(k): x}}}", []string{"", ".a", ".z"}},
}

// troubled is a trouble value, bare or nested in a struct or a list one
// or two deep, and the paths into it the oracle asks about.
func (w *g) troubled() (string, []string) {
	t := trouble[w.r.Intn(len(trouble))]
	text, paths := t.text, t.paths
	for range w.r.Intn(3) {
		var out []string
		switch w.r.Intn(2) {
		case 0:
			text = "{k: 1, w: " + text + "}"
			out = append(out, "", ".k")
			for _, p := range paths {
				out = append(out, ".w"+p)
			}
		default:
			text = "[" + text + ", {k: 1}]"
			out = append(out, "")
			for _, p := range paths {
				out = append(out, "[0]"+p)
			}
			out = append(out, "[1].k")
		}
		paths = out
	}
	return text, paths
}
