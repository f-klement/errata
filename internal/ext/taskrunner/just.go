package taskrunner

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// justConstants are the names just defines for every justfile,
// src/constants.rs, which an expression may name without defining them.
var justConstants = []string{
	"HEX", "HEXLOWER", "HEXUPPER", "PATH_SEP", "PATH_VAR_SEP", "CLEAR", "NORMAL", "BOLD", "ITALIC", "UNDERLINE",
	"INVERT", "HIDE", "STRIKETHROUGH", "BLACK", "RED", "GREEN", "YELLOW", "BLUE", "MAGENTA", "CYAN", "WHITE",
	"BG_BLACK", "BG_RED", "BG_GREEN", "BG_YELLOW", "BG_BLUE", "BG_MAGENTA", "BG_CYAN", "BG_WHITE",
}

// platform is a set of the systems just runs on, by which a recipe's
// [linux], [macos], [openbsd], [unix] and [windows] attributes enable it.
type platform int

const (
	onLinux platform = 1 << iota
	onMacos
	onOpenbsd
	onWindows
	onOtherUnix // a unix that is none of the three, such as FreeBSD
	onUnix      = onLinux | onMacos | onOpenbsd | onOtherUnix
	onAll       = onUnix | onWindows
)

// platformNames names each system in a value's condition.
var platformNames = []struct {
	p    platform
	name string
}{{onLinux, "linux"}, {onMacos, "macos"}, {onOpenbsd, "openbsd"}, {onWindows, "windows"}, {onOtherUnix, "another unix"}}

// enabled is the systems a recipe is enabled on, Recipe::enabled.
func (r *jRecipe) enabled() platform {
	var on platform
	for attr, p := range map[string]platform{"linux": onLinux, "macos": onMacos, "openbsd": onOpenbsd, "windows": onWindows, "unix": onUnix} {
		if r.has(attr) {
			on |= p
		}
	}
	if on == 0 {
		return onAll
	}
	return on
}

// justfile is a justfile and its imports, as just's compiler loads them.
type justfile struct {
	t        tree
	loaded   []string
	order    int
	asts     []*jAST
	sets     map[string]*jSet
	assigned map[string]*jAssignment
}

// readJust is the value s reads in root, a justfile, with its imports.
func readJust(s spec, t tree, root wire.File) ([]found, error) {
	j := &justfile{t: t, sets: map[string]*jSet{}, assigned: map[string]*jAssignment{}}
	if err := j.load(root, 0); err != nil {
		return nil, err
	}
	if err := j.analyze(); err != nil {
		return nil, err
	}
	recipes, err := j.recipesByPlatform()
	if err != nil {
		return nil, err
	}
	switch {
	case s.what == readSetting:
		return j.setting(s.name), nil
	case s.hasIn:
		return j.parameterDefaults(s, root.Path, recipes)
	}
	if a, ok := j.assigned[s.name]; ok {
		return []found{exprFound(a.file, a.name, a.value, j.src(a.file))}, nil
	}
	return nil, nil
}

// src is the text of the loaded file name.
func (j *justfile) src(name string) string {
	f, _ := j.t.File(name)
	return string(f.Data)
}

// exprFound is the value an expression at name gives: its string when it
// is a plain string literal, and else the text the file wrote, not
// literal.
func exprFound(file string, name jToken, e *jExpr, src string) found {
	f := found{file: file, line: lineAt([]byte(src), name.off)}
	if e.kind == jeString && e.plain {
		f.text, f.literal = e.cooked, true
		return f
	}
	f.text = src[e.start:e.end]
	return f
}

// load parses f and each file it imports, depth being how many imports
// deep it is, as the compiler loads them.
func (j *justfile) load(f wire.File, depth int) error {
	if err := checkBytes(f); err != nil {
		return err
	}
	name := f.Path
	if slices.Contains(j.loaded, name) {
		return fmt.Errorf("%s: the file is imported more than once, and which import just reads it at decides which of its definitions win", name)
	}
	j.loaded = append(j.loaded, name)
	ast, err := parseJust(name, string(f.Data), depth, &j.order)
	if err != nil {
		return err
	}
	j.asts = append(j.asts, ast)
	for _, imp := range ast.imports {
		line := lineAt(f.Data, imp.path.tok.off)
		if !imp.path.plain {
			return fmt.Errorf("%s:%d: the import's path is x'...', which the shell expands and the kind does not", name, line)
		}
		g, err := j.t.file(name, line, dirOf(name), imp.path.cooked)
		if err != nil {
			return err
		}
		if err := j.load(g, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// analyze holds the files to the analyzer's checks of settings, unstable
// features and variables, and picks the definition of each variable just
// keeps.
func (j *justfile) analyze() error {
	unexports, err := j.collectSets()
	if err != nil {
		return err
	}
	if err := j.checkUnstable(); err != nil {
		return err
	}
	for _, ast := range j.asts {
		for _, a := range ast.assignments {
			if err := j.assign(a, unexports); err != nil {
				return err
			}
		}
	}
	return j.resolveAssignments()
}

// fail is an error of just's at tok in file.
func (j *justfile) fail(file string, tok jToken, format string, args ...any) error {
	return justError{file, lineAt([]byte(j.src(file)), tok.off), fmt.Sprintf(format, args...)}
}

// flag reports whether the bool setting name is set true.
func (j *justfile) flag(name string) bool {
	set, ok := j.sets[name]
	return ok && set.values[0].cooked == "true"
}

// checkUnstable refuses a feature just holds behind set unstable: && and
// ||, which, the script attribute and the script-interpreter setting.
// just also takes JUST_UNSTABLE or --unstable from the run, which the file
// cannot show.
func (j *justfile) checkUnstable() error {
	if j.flag("unstable") {
		return nil
	}
	for i, ast := range j.asts {
		file := j.loaded[i]
		if len(ast.unstable) > 0 {
			return j.fail(file, ast.unstable[0], "%s is unstable, and the file does not set unstable", ast.unstable[0].text)
		}
		for _, r := range ast.recipes {
			if r.has("script") {
				return j.fail(file, r.name, "the script attribute is unstable, and the file does not set unstable")
			}
		}
	}
	if set, ok := j.sets["script-interpreter"]; ok {
		return j.fail(set.file, set.name, "the script-interpreter setting is unstable, and the file does not set unstable")
	}
	return nil
}

// assign keeps a, as the analyzer's table keeps a variable's definition:
// a second one is refused unless allow-duplicate-variables, and the one in
// the file fewest imports deep wins, the later one in a file. Two in
// different files as deep are refused, since which one wins then depends on
// the order just reads the imports in.
func (j *justfile) assign(a *jAssignment, unexports []string) error {
	name := a.name.text
	if slices.Contains(unexports, name) {
		return j.fail(a.file, a.name, "the variable %s is unexported and defined", name)
	}
	old, ok := j.assigned[name]
	switch {
	case !ok:
		j.assigned[name] = a
	case !j.flag("allow-duplicate-variables"):
		return j.fail(a.file, a.name, "the variable %s has more than one definition", name)
	case old.depth == a.depth && old.file != a.file:
		return j.fail(a.file, a.name, "the variable %s is defined in %s and in this file, as many imports deep, and which one just keeps depends on the order it reads its imports in", name, old.file)
	case a.depth < old.depth || a.depth == old.depth && a.order > old.order:
		j.assigned[name] = a
	}
	return nil
}

// resolveAssignments is AssignmentResolver::resolve_assignments: every
// variable a kept definition names is defined, and none names itself
// through others.
func (j *justfile) resolveAssignments() error {
	done := map[string]bool{}
	for _, name := range sortedKeys(j.assigned) {
		if err := j.visitAssignment(done, name, nil); err != nil {
			return err
		}
	}
	return nil
}

// visitAssignment resolves the variables name's value names, unless done
// holds that it was: each is a constant or an assignment that does not
// depend on a name of stack, the assignments being resolved.
func (j *justfile) visitAssignment(done map[string]bool, name string, stack []string) error {
	if done[name] {
		return nil
	}
	a := j.assigned[name]
	stack = append(stack, name)
	for _, v := range a.value.vars {
		switch {
		case done[v.text] || slices.Contains(justConstants, v.text):
		case slices.Contains(stack, v.text):
			return j.fail(a.file, a.name, "the variable %s depends on itself", v.text)
		case j.assigned[v.text] == nil:
			return j.fail(a.file, v, "the variable %s is not defined", v.text)
		default:
			if err := j.visitAssignment(done, v.text, stack); err != nil {
				return err
			}
		}
	}
	done[name] = true
	return nil
}

// collectSets keeps each file's settings, refusing one set twice, and is
// the names the files unexport, refusing one unexported twice.
func (j *justfile) collectSets() ([]string, error) {
	var unexports []string
	for _, ast := range j.asts {
		for _, set := range ast.sets {
			if _, dup := j.sets[set.name.text]; dup {
				return nil, j.fail(set.file, set.name, "the setting %s is set twice", set.name.text)
			}
			j.sets[set.name.text] = set
		}
		for _, u := range ast.unexports {
			if slices.Contains(unexports, u.text) {
				return nil, fmt.Errorf("just refuses the files: %s is unexported twice", u.text)
			}
			unexports = append(unexports, u.text)
		}
	}
	return unexports, nil
}

// sortedKeys is m's keys in order, so a refusal names the same variable
// on every run.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// setting is the values of the setting name: true for a bool setting set
// with no value, a string's text, or each word of an interpreter, at the
// line of the set statement. A setting the files do not set gives none.
func (j *justfile) setting(name string) []found {
	set, ok := j.sets[name]
	if !ok {
		return nil
	}
	src := []byte(j.src(set.file))
	out := make([]found, 0, len(set.values))
	for _, v := range set.values {
		f := found{file: set.file, line: lineAt(src, set.name.off), text: v.cooked, literal: v.plain}
		if !v.plain {
			f.text = string(src[v.start : v.tok.off+len(v.tok.text)])
		}
		out = append(out, f)
	}
	return out
}

// conditionOn is the condition of a value that holds on the systems on:
// none when it holds on all of them.
func conditionOn(on platform) string {
	if on == onAll {
		return ""
	}
	var names []string
	for _, p := range platformNames {
		if on&p.p != 0 {
			names = append(names, p.name)
		}
	}
	return "on " + strings.Join(names, ", ")
}
