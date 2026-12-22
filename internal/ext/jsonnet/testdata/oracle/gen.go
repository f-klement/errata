//go:build ignore

// Command gen writes the cases the jsonnet kind's oracle asks the jsonnet
// command about, and merges its answers into the file the tests replay.
// From internal/ext/jsonnet/testdata/oracle:
//
//	go run gen.go cases <dir>              # write <dir>/<n>/ with each case's files and args.txt
//	sh oracle.sh <dir> >answers.txt        # in a pod with go-jsonnet's jsonnet 0.22.0 on PATH
//	go run gen.go merge <dir> answers.txt  # write ../oracle.json
//
// The cases are seeded, so a run writes the same files. Each case is an
// entry file, env/main.jsonnet, the files it may import, the -J
// directories, the top-level arguments and external variables the jsonnet
// command takes, and the imports the kind's spec names; the answer is
// what the command prints for the whole file, or that it failed. The test
// asks the kind about paths it draws from that output.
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
	"strconv"
	"strings"
)

// tcase is one case.
type tcase struct {
	Files   map[string]string `json:"files"`
	Jpath   []string          `json:"jpath,omitempty"`
	Imports []string          `json:"imports,omitempty"`
	Tla     map[string]string `json:"tla,omitempty"`
	ExtVars map[string]string `json:"ext_vars,omitempty"`
	Output  json.RawMessage   `json:"output,omitempty"`
	Failed  bool              `json:"failed,omitempty"`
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

// all is every case, in order.
func all() []tcase {
	r := rand.New(rand.NewSource(20261221))
	out := make([]tcase, count)
	for i := range out {
		out[i] = gen(r)
	}
	return out
}

// args are the jsonnet command's arguments for c, run in the case's
// directory.
func args(c tcase) []string {
	var out []string
	for _, d := range c.Jpath {
		out = append(out, "-J", d)
	}
	for _, k := range sortedKeys(c.Tla) {
		out = append(out, "--tla-str", k+"="+c.Tla[k])
	}
	for _, k := range sortedKeys(c.ExtVars) {
		out = append(out, "--ext-str", k+"="+c.ExtVars[k])
	}
	return append(out, "env/main.jsonnet")
}

func sortedKeys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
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
		if err := os.WriteFile(filepath.Join(d, "args.txt"), []byte(strings.Join(args(c), "\n")+"\n"), 0o644); err != nil {
			return err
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
		fields := strings.Fields(s.Text())
		if len(fields) < 2 {
			return fmt.Errorf("answer %q", s.Text())
		}
		i, err := strconv.Atoi(fields[0])
		if err != nil || i < 0 || i >= len(cases) {
			return fmt.Errorf("answer %q", s.Text())
		}
		seen[i] = true
		switch {
		case fields[1] == "failed":
			cases[i].Failed = true
		case fields[1] == "ok" && len(fields) == 3:
			out, err := base64.StdEncoding.DecodeString(fields[2])
			if err != nil {
				return err
			}
			if !json.Valid(out) {
				return fmt.Errorf("case %d: jsonnet printed no JSON", i)
			}
			cases[i].Output = json.RawMessage(out)
		default:
			return fmt.Errorf("answer %q", s.Text())
		}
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

// g writes one case's Jsonnet.
type g struct {
	r      *rand.Rand
	locals []string // names a local binds in scope, each a number
	tla    bool     // the entry is a function of env
	ext    bool     // the case gives the external variable region
	lib    bool     // k is in scope, the library's object
	self   bool     // inside an object, whose field a holds a number
}

var names = []string{"a", "b", "c", "name", "items", "x-y", "spec"}

func (w *g) pick(xs ...string) string { return xs[w.r.Intn(len(xs))] }

// num is an expression that evaluates to a number.
func (w *g) num(depth int) string {
	switch n := w.r.Intn(9); {
	case n == 0 && len(w.locals) > 0:
		return w.locals[w.r.Intn(len(w.locals))]
	case n == 1 && depth > 0:
		return "(" + w.num(depth-1) + " " + w.pick("+", "-", "*") + " " + w.num(depth-1) + ")"
	case n == 2 && depth > 0:
		return "std.length(" + w.pick("'abc'", "[1, 2]", "{ p: 1 }", "''") + ")"
	case n == 3 && w.tla:
		return "(if env == 'prod' then " + w.num(depth-1) + " else " + w.num(depth-1) + ")"
	case n == 4 && w.lib:
		return "k.n"
	case n == 5:
		return w.pick("0.5", "1e3", "-2", "1.25", "100")
	}
	return strconv.Itoa(w.r.Intn(20))
}

// str is an expression that evaluates to a string.
func (w *g) str(depth int) string {
	switch n := w.r.Intn(8); {
	case n == 0 && depth > 0:
		return w.str(depth-1) + " + " + w.str(depth-1)
	case n == 1 && depth > 0:
		return "std.toString(" + w.num(depth-1) + ")"
	case n == 2:
		return "'%s-%d' % ['v', " + strconv.Itoa(w.r.Intn(5)) + "]"
	case n == 3 && w.ext:
		return "std.extVar('region')"
	case n == 4 && w.tla:
		return "env"
	case n == 5 && w.lib:
		return "k.s"
	case n == 6:
		return w.pick(`"q \"x\""`, "'\\u00e9t\\u00e9'", "|||\n  block\n|||", "@'raw\\'", "'tab\\t'")
	}
	return "'" + w.pick("api", "web", "db", "") + "'"
}

// value is an expression of any type.
func (w *g) value(depth int) string {
	switch n := w.r.Intn(10); {
	case n < 3:
		return w.num(depth)
	case n < 5:
		return w.str(depth)
	case n == 5:
		return w.pick("true", "false", "null", "1 < 2", "'a' == 'b'")
	case n == 6 && depth > 0:
		return w.array(depth - 1)
	case n >= 7 && depth > 0:
		return w.object(depth - 1)
	}
	return w.num(0)
}

func (w *g) array(depth int) string {
	switch w.r.Intn(4) {
	case 0:
		return "[i * 2 for i in [1, 2, 3]]"
	case 1:
		var items []string
		for i := range 1 + w.r.Intn(3) {
			items = append(items, "{ name: '"+w.pick("api", "web", "db")+strconv.Itoa(i%2)+"', v: "+w.value(depth)+" }")
		}
		return "[" + strings.Join(items, ", ") + "]"
	}
	var items []string
	for range w.r.Intn(4) {
		items = append(items, w.value(depth))
	}
	return "[" + strings.Join(items, ", ") + "]"
}

func (w *g) key(name string) string {
	if strings.Contains(name, "-") {
		return "'" + name + "'"
	}
	return name
}

// object is an object expression whose fields draw values depth deep.
func (w *g) object(depth int) string {
	saved, savedSelf := w.locals, w.self
	defer func() { w.locals, w.self = saved, savedSelf }()
	var fields []string
	if w.r.Intn(4) == 0 {
		name := "l" + strconv.Itoa(len(w.locals))
		fields = append(fields, "local "+name+" = "+w.num(1))
		w.locals = append(slices.Clone(w.locals), name)
	}
	used := map[string]bool{}
	fields = append(fields, "a: "+w.num(depth))
	used["a"] = true
	w.self = true
	for range w.r.Intn(4) {
		name := names[w.r.Intn(len(names))]
		if used[name] {
			continue
		}
		used[name] = true
		v := w.value(depth)
		if w.r.Intn(6) == 0 {
			v = "self.a"
		}
		fields = append(fields, w.key(name)+w.pick(": ", ": ", ":: ", "::: ")+v)
	}
	if w.r.Intn(8) == 0 {
		fields = append(fields, "[std.toString(1 + 1)]: 'computed'")
	}
	obj := "{ " + strings.Join(fields, ", ") + " }"
	if depth > 0 && w.r.Intn(4) == 0 {
		obj = obj + " + { " + w.pick("a", "b") + ": " + w.value(depth-1) + " }"
	}
	if depth > 0 && w.r.Intn(6) == 0 {
		obj = obj + " { b+: '!' }"
		obj = "({ b: 'x' } + " + obj + ")"
	}
	return obj
}

// gen draws one case.
func gen(r *rand.Rand) tcase {
	w := &g{r: r}
	c := tcase{Files: map[string]string{}}
	w.tla = r.Intn(3) == 0
	w.ext = r.Intn(3) == 0
	if w.ext {
		c.ExtVars = map[string]string{"region": w.pick("eu", "us")}
	}
	var head []string
	switch r.Intn(4) {
	case 0:
		w.lib = true
		c.Jpath = []string{"lib"}
		c.Files["lib/k.libsonnet"] = "{\n  n: " + strconv.Itoa(r.Intn(9)) + ",\n  s: 'lib',\n  obj: { a: 1, b: 'two' },\n}\n"
		if r.Intn(2) == 0 {
			c.Jpath = []string{"lib", "vendor"}
			c.Files["vendor/k.libsonnet"] = "{ n: 70, s: 'vendor', obj: { a: 7 } }\n"
		}
		head = append(head, "local k = import 'k.libsonnet';")
	case 1:
		w.lib = true
		c.Files["env/k.libsonnet"] = "{ n: 5, s: 'beside', obj: { a: 3 } }\n"
		head = append(head, "local k = import 'k.libsonnet';")
	case 2:
		w.lib = true
		c.Files["data/k.json"] = "{\"n\": 8, \"s\": \"json\", \"obj\": {\"a\": [1, 2]}}\n"
		c.Imports = []string{"data/k.json"}
		if r.Intn(4) == 0 {
			c.Imports = nil
		}
		head = append(head, "local k = import '../data/k.json';")
	}
	var body string
	if w.lib && r.Intn(3) == 0 {
		body = "k.obj + " + w.object(2)
	} else {
		body = w.object(2)
	}
	if w.tla {
		if r.Intn(5) > 0 {
			c.Tla = map[string]string{"env": w.pick("prod", "dev")}
		}
		body = "function(env" + w.pick("", "='dev'") + ")\n  " + body
	}
	c.Files["env/main.jsonnet"] = strings.Join(append(head, body), "\n") + "\n"
	return c
}
