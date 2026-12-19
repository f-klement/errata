//go:build ignore

// Writes testdata/oracle.json: generated Makefiles, each with what GNU make
// holds once it has read them, as make -p and $(info ...) print it. It
// runs the make named by its argument, in a directory of its own for each
// case, twice: with an empty environment but PATH, and with env besides,
// which sets each variable the conditionals test, so a value that depends
// on the environment shows. It asks for a goal of its own so no recipe
// runs:
//
//	go run gen.go make >../oracle.json
//	go run gen.go make 1759 2500 >other.json
//
// The cases are seeded, so a run with the same make writes the same file;
// a seed and a count after the make's name write another corpus, which
// ERRATA_MAKE_ORACLE gives oracle_test.go in place of oracle.json.
// oracle_test.go reads it: each value the plugin gives as literal must be
// make's in both runs.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// cases is how many files the oracle generates: the first half of every
// form, the second of the plain forms most Makefiles hold, whose values are
// literal more often.
const cases = 5000

// names are the variables a case sets and the oracle asks make for.
var names = []string{"V1", "V2", "V3", "V4", "VX"}

// makeNames are variables make sets itself, or takes from the environment,
// which a case assigns now and then; the oracle asks make for each but
// .VARIABLES, whose value is every variable's name.
var makeNames = []string{".DEFAULT_GOAL", "MAKEFILE_LIST", ".VARIABLES", ".SHELLSTATUS", "GNUMAKEFLAGS", "MAKEFILES", "CURDIR", "MAKE_VERSION", "CC", "MAKELEVEL", ".FEATURES", "MAKEFLAGS"}

// queried are the variables query.mk prints.
var queried = append(append([]string{}, names...), ".DEFAULT_GOAL", "MAKEFILE_LIST", ".SHELLSTATUS", "GNUMAKEFLAGS", "MAKEFILES", "CURDIR", "MAKE_VERSION", "CC", "MAKELEVEL", ".FEATURES", "MAKEFLAGS")

// targets are the targets a case's rules name.
var targets = []string{"t1", "t2", "t3", "t4"}

var atoms = []string{
	"a", "1.2.3", "x y", "$(V1)", "${V2}", "$$z", "$(V3:a=b)", "$(V4:%.c=%.o)", "$(V1:.c=)",
	"$(subst a,b,$(V1))", "$(shell echo s)", "$(wildcard *.mk)", "$(info i)", "$(VX)", "$(VY)",
	"\\#h", "\\\\#h", "\\\\\\#h", " # c", "a \\\n  b", "a\\\\\\\n b", "$\\\n b", "x  ", "\t", "$(V1)$(V2)", "f.c g.c",
	"$@", "$(origin V1)", "$(V$(N))", "$(", "a=b", "a:b", "%", "$(V2 )", "${V1}x", "$(foreach w,a,$(eval V3 = f))",
	"$(if $(V1),y,n)", "$(value V2)", "#", "\\", "$", "a;b", "$(call F)", "$(eval V2 := e)", "$${V1}",
	"$(if $(V1),y,$(error u))", "$(or $(V2),$(error u))", "$(and $(V1),x)", "$(if , a,b)", "$(if x, a ,b)",
	"$(or ,  ,c)", "$(and a, b)", "$(if a,(b,c),d)", "$(or $(VZ),z)", "$(if $(if ,x),a,b)",
	"$(.DEFAULT_GOAL)", "$(MAKEFILE_LIST)", "$(.SHELLSTATUS)", "$(shell exit 3)", "$(CC)", "$(MAKELEVEL)", "$(.FEATURES)",
}

// env is the environment of the second run: each variable a conditional
// tests, set so the conditional reads the other branch, the ones only
// references read, and ones make sets itself or defaults.
var env = []string{"V1=a", "V2=e2", "V3=e3", "V4=e4", "VX=ex", "VY=ey", "CC=ecc", "CFLAGS=-O9", "MAKELEVEL=4", "MAKE_VERSION=9.9", "MAKEFILE_LIST=em", "CURDIR=/nowhere", "VPATH=src", "HOME=/h", "PWD=/p"}

// plainAtoms are the parts of values most Makefiles write.
var plainAtoms = []string{"a", "1.2.3", "x y", "$(V1)", "${V2}", "$$z", "$(V3:a=b)", "$(V4:%.c=%.o)", " # c", "\\#h", "a \\\n  b", "f.c g.c", "v1.55.2", "-O2 -Wall", "  ", "$(V1) $(V2)"}

var plainOps = []string{"=", ":=", "::=", "+=", "=", ":="}

var ops = []string{"=", ":=", "::=", ":::=", "?=", "+=", "!=", " =", " := ", "="}

var mods = []string{"", "", "", "override ", "export ", "private ", "unexport ", "export override ", "override export "}

// plain is whether the case being generated takes the plain forms, and
// inInc whether the piece is inc.mk's, which never includes itself: make
// reads such a file again until it runs out of memory.
var plain, inInc bool

// value is one to three atoms.
func value(r *rand.Rand) string {
	from := atoms
	if plain {
		from = plainAtoms
	}
	n := 1 + r.IntN(3)
	var b strings.Builder
	for range n {
		b.WriteString(from[r.IntN(len(from))])
	}
	return b.String()
}

// plainPiece is one construct of the plain forms.
func plainPiece(r *rand.Rand, depth int) string {
	switch k := r.IntN(10); {
	case k < 5:
		return pick(r, names[:4]) + " " + pick(r, plainOps) + " " + value(r) + "\n"
	case k == 5 && depth < 1:
		return conditional(r, depth)
	case k == 6 && !inInc:
		return pick(r, []string{"include inc.mk\n", "include inc.mk\n", "-include in*.mk\n"})
	case k == 7:
		return "export " + pick(r, names[:4]) + " = " + value(r) + "\n"
	}
	out := pick(r, []string{"t1: p1 p2", "t1: $(V1)", "t2: p3 | o1", "t3: $(V2) p4", "t1 t4: p5", "t4:", ".PHONY: t1 t2"}) + "\n"
	for range r.IntN(3) {
		out += pick(r, []string{"\tgo build ./...\n", "\techo $(V1)\n", "\t@echo $$HOME\n", "\tgo install x@v1.2.3 \\\n\t  y\n", "\n"})
	}
	return out
}

func pick(r *rand.Rand, s []string) string { return s[r.IntN(len(s))] }

// piece is one construct of a Makefile, its lines ending in a newline.
func piece(r *rand.Rand, depth int) string {
	if plain {
		return plainPiece(r, depth)
	}
	switch k := r.IntN(20); {
	case k < 7:
		op := pick(r, ops)
		if op == "!=" {
			return pick(r, mods) + pick(r, names) + " != echo sh\n"
		}
		return pick(r, mods) + pick(r, names) + " " + op + " " + value(r) + "\n"
	case k == 7:
		return defineBlock(r)
	case k == 8:
		return pick(r, []string{"undefine ", "override undefine "}) + pick(r, names) + "\n"
	case k == 9 && depth < 2:
		return conditional(r, depth)
	case k == 10 && !inInc:
		return pick(r, []string{"include inc.mk\n", "-include inc.mk\n", "sinclude inc.mk\n", "-include missing.mk\n", "include $(F)\n", "-include inc.mk missing.mk\n", "include in*.mk\n", "-include mi*.mk\n"})
	case k == 10:
		return pick(r, []string{"-include missing.mk\n", "undefine V1\n"})
	case k < 15:
		return ruleBlock(r)
	case k == 15:
		return pick(r, []string{"$(info x)\n", "$(eval V3 := ev)\n", "$(warning w)\n", "$(V1)\n", "\n", "# V1 = c\n", "  \n", "\t\n", "$(foreach v,a,$(info $(v)))\n"})
	case k == 16:
		return "\t" + pick(r, names) + " = tab\n"
	case k == 17 && r.IntN(3) == 0:
		return makePiece(r)
	case k == 17:
		return pick(r, []string{".SECONDEXPANSION:\n", "export V1\n", "unexport V2\n", "vpath %.c src\n", "export\n", "N = 1\n", "F = inc.mk\n", ".PHONY: t1\n", ".EXPORT_ALL_VARIABLES:\n"})
	case k == 18:
		return pick(r, names) + pick(r, []string{"=", ":=", "+=", "?="}) + value(r) + pick(r, []string{"", " ", " # c", "#c"}) + "\n"
	}
	return pick(r, names) + " = " + value(r) + " \\\n  " + value(r) + "\n"
}

// makePiece is a line about a variable make sets itself or takes from the
// environment: an assignment, an undefine, a shell that sets .SHELLSTATUS,
// or a conditional on one.
func makePiece(r *rand.Rand) string {
	switch r.IntN(5) {
	case 0:
		return pick(r, makeNames) + " " + pick(r, []string{"=", ":=", "+=", "?="}) + pick(r, []string{"", " x", " t2", " inc.mk", " -k", " $(V1)"}) + "\n"
	case 1:
		return "undefine " + pick(r, []string{"MAKEFILE_LIST", ".SHELLSTATUS", "CC", "MAKELEVEL", ".DEFAULT_GOAL"}) + "\n"
	case 2:
		return pick(r, names) + " != exit " + pick(r, []string{"0", "1", "2"}) + "\n"
	case 3:
		return pick(r, []string{"define .DEFAULT_GOAL\nendef\n", "MAKEFILES = inc.mk\n", "GNUMAKEFLAGS = V1=gm\n", "GNUMAKEFLAGS = -e\n"})
	}
	head := pick(r, []string{"ifeq ($(MAKE_VERSION),4.4.1)\n", "ifdef MAKELEVEL\n", "ifneq ($(filter target-specific,$(.FEATURES)),)\n", "ifeq ($(CC),cc)\n", "ifeq ($(.DEFAULT_GOAL),)\n"})
	return head + pick(r, names) + " = c\n" + pick(r, []string{"", "t1: pc\n"}) + "endif\n"
}

func defineBlock(r *rand.Rand) string {
	head := pick(r, []string{"define ", "override define ", "export define "}) + pick(r, names) + pick(r, []string{"", " =", " :=", " +=", " ?=", " ::="}) + "\n"
	var b strings.Builder
	for range r.IntN(3) {
		b.WriteString(pick(r, []string{"a", "$(V1)", "\tb", "c \\", "  d # e", "define X", "endef", "$$q", ""}) + "\n")
	}
	body := b.String()
	if strings.Count(body, "define X") > strings.Count(body, "endef") {
		body += "endef\n"
	}
	return head + body + "endef\n"
}

func conditional(r *rand.Rand, depth int) string {
	head := pick(r, []string{"ifeq ($(V1),a)\n", "ifdef V2\n", "ifndef V3\n", "ifneq ($(V4),)\n", "ifeq \"$(V1)\" \"\"\n", "ifdef $(V1)\n"})
	out := head + piece(r, depth+1)
	if r.IntN(2) == 0 {
		out += pick(r, []string{"else\n", "else ifdef V1\n"}) + piece(r, depth+1)
	}
	return out + "endif\n"
}

func ruleBlock(r *rand.Rand) string {
	heads := []string{
		"t1: p1 p2", "t1: $(V1)", "t1 t2: p3", "t2:: p4", "t1: | o1", "t1: V1 = tv", "%.o: V2 += pv", "t3: ; echo hi",
		"t1 t4: t%: p%", "t3: p5 # c", "t4: $(V2) | $(V3)", "$(V1): p6", "t2: V3 := $(V1)", "t1: p1;echo $(V1)",
		"t3 :: p7", "t4 &: p8", "t1: private V4 = pt", "t2: override V1 = ot", "t3: p9\\", "t4: $$x", "t1:p0",
		"inc.mk: ; echo remake", "%.mk: ; echo pat",
	}
	out := pick(r, heads) + "\n"
	for range r.IntN(3) {
		out += pick(r, []string{"\techo $(V1)\n", "\techo a \\\n\tb\n", "\t@echo $$HOME\n", "\techo x # not comment\n", "\n", "# c\n", "\tV1 = rec\n", "\tifeq\n"})
	}
	return out
}

// makefile is one case's Makefile and, half the time, its inc.mk.
func makefile(r *rand.Rand) map[string]string {
	files := map[string]string{}
	var b strings.Builder
	for range 1 + r.IntN(8) {
		b.WriteString(piece(r, 0))
	}
	files["Makefile"] = b.String()
	if r.IntN(2) == 0 {
		var inc strings.Builder
		inInc = true
		for range 1 + r.IntN(3) {
			inc.WriteString(piece(r, 1))
		}
		inInc = false
		files["inc.mk"] = inc.String()
	}
	return files
}

// query is the makefile read after the case's: it prints @@read, so a
// case make stopped reading does not, then each variable's origin, flavor
// and value as make holds it, a recursive one unexpanded, so printing it
// runs no eval and stops on no reference; and it gives a goal whose recipe
// does nothing, and a rule to e, ep and x, which a case's .EXTRA_PREREQS
// may name: without one make stops as it builds the goal, after it read
// the files, and the case read as one make stopped on (the #59 verify-5
// review).
var query = "$(info @@read)\n$(foreach v," + strings.Join(queried, " ") + ",$(info @@var|$(v)|$(origin $(v))|$(flavor $(v))|$(value $(v))|@@end))\n.oracle-goal: ; @:\ne ep x: ; @:\n"

// targetVar is a line of make -p's files that prints a target-specific
// variable, which is no rule, though a value with a newline puts it in a
// block of its own.
var targetVar = regexp.MustCompile(`^[^:#\t]+:\s*((override|private|export) )*[^\s:=]+ *(:::|::|[:+?!])?= `)

var varLine = regexp.MustCompile(`(?s)@@var\|([^|]*)\|([^|]*)\|([^|]*)\|(.*?)\|@@end`)

// answer is what make holds once it has read a case, with no environment
// and with env.
type answer struct {
	Exit    int                  `json:"exit"`
	Read    bool                 `json:"read"`
	Errors  []string             `json:"errors"`
	Vars    map[string][3]string `json:"vars"`
	Targets map[string][]entry   `json:"targets"`
}

// entry is one entry of make -p's files for a target: its deps line after
// the target's name and colon, and its recipe lines.
type entry struct {
	Deps   string   `json:"deps"`
	Recipe []string `json:"recipe"`
}

func run(mk string, files map[string]string, extra []string) (answer, error) {
	dir, err := os.MkdirTemp("", "oracle-")
	if err != nil {
		return answer{}, err
	}
	defer os.RemoveAll(dir)
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return answer{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "query.mk"), []byte(query), 0o644); err != nil {
		return answer{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mk, "-pn", "-f", "Makefile", "-f", "query.mk", ".oracle-goal")
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, extra...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	a := answer{Vars: map[string][3]string{}, Targets: map[string][]entry{}}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errorsAs(err, &ee) {
			return a, err
		}
		a.Exit = ee.ExitCode()
	}
	a.Read = strings.Contains(out.String(), "@@read\n")
	for _, m := range varLine.FindAllStringSubmatch(out.String(), -1) {
		// Only a value a file sets is ever compared with a literal one,
		// so the others keep their origin alone, which keeps the file
		// small.
		if m[2] != "file" && m[2] != "override" {
			m[3], m[4] = "", ""
		}
		a.Vars[m[1]] = [3]string{m[2], m[3], m[4]}
	}
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, "*** ") {
			a.Errors = append(a.Errors, l)
		}
	}
	parseFiles(out.String(), &a)
	return a, nil
}

func errorsAs(err error, ee **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError)
	*ee = e
	return ok
}

// parseFiles reads the entries of make -p's # Files section for the
// targets a case names. A prerequisite whose name holds a newline goes on
// past its head line, as make prints the name as it is, so a line right
// after the head that is no comment, recipe line or target-specific
// variable is more of the head.
func parseFiles(out string, a *answer) {
	_, files, ok := strings.Cut(out, "\n# Files\n")
	if !ok {
		return
	}
	files, _, _ = strings.Cut(files, "\n# files hash-table stats:")
	for _, block := range strings.Split(files, "\n\n") {
		var head string
		var recipe []string
		afterHead := false
		for _, l := range strings.Split(block, "\n") {
			wasAfterHead := afterHead
			afterHead = false
			switch {
			case strings.HasPrefix(l, "\t"):
				if n := len(recipe); n > 0 && strings.HasSuffix(recipe[n-1], "\\") && !strings.HasSuffix(recipe[n-1], "\\\\") {
					recipe[n-1] += "\n" + l[1:]
				} else {
					recipe = append(recipe, l[1:])
				}
			case l == "" || strings.HasPrefix(l, "#") || targetVar.MatchString(l):
			case wasAfterHead:
				head += "\n" + l
				afterHead = true
			default:
				head = l
				afterHead = true
			}
		}
		name, deps, ok := strings.Cut(head, ":")
		if !ok || !isTarget(name) {
			continue
		}
		deps = strings.TrimPrefix(deps, ":")
		a.Targets[name] = append(a.Targets[name], entry{Deps: strings.TrimSpace(deps), Recipe: recipe})
	}
}

func isTarget(name string) bool {
	for _, t := range targets {
		if t == name {
			return true
		}
	}
	return name == "%.o" || name == "inc.mk"
}

func main() {
	mk := os.Args[1]
	version, err := exec.Command(mk, "--version").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	seed, stream, n := uint64(59), uint64(4), cases
	if len(os.Args) > 3 {
		fmt.Sscan(os.Args[2], &seed)
		fmt.Sscan(os.Args[3], &n)
		stream = seed
	}
	r := rand.New(rand.NewPCG(seed, stream))
	type kase struct {
		Files  map[string]string `json:"files"`
		Answer answer            `json:"answer"`
		Env    answer            `json:"env"`
	}
	doc := struct {
		Make  string `json:"make"`
		Cases []kase `json:"cases"`
	}{Make: strings.SplitN(string(version), "\n", 2)[0]}
	for i := range n {
		plain = i >= n/2
		files := makefile(r)
		a, err := run(mk, files, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		e, err := run(mk, files, env)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		doc.Cases = append(doc.Cases, kase{files, a, e})
	}
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(doc); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
