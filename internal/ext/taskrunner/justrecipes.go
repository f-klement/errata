package taskrunner

import (
	"fmt"
	"slices"
	"strings"
)

// recipeTable is the recipes just keeps on one system, by name, and the
// aliases, each with the recipe it names.
type recipeTable struct {
	recipes map[string]*jRecipe
	aliases map[string]string
}

// recipesByPlatform holds the recipes to the analyzer's and the recipe
// resolver's checks on each system just runs on, since a recipe's system
// attributes leave it out of the others, and is the table of each.
func (j *justfile) recipesByPlatform() (map[platform]recipeTable, error) {
	out := map[platform]recipeTable{}
	for _, p := range platformNames {
		table, err := j.recipesOn(p.p)
		if err != nil {
			return nil, err
		}
		out[p.p] = table
	}
	return out, nil
}

// recipesOn is the recipes just keeps on the system on, checked.
func (j *justfile) recipesOn(on platform) (recipeTable, error) {
	table := recipeTable{recipes: map[string]*jRecipe{}, aliases: map[string]string{}}
	defined, err := j.aliases(table)
	if err != nil {
		return table, err
	}
	for _, ast := range j.asts {
		for _, r := range ast.recipes {
			if err := j.addRecipe(table, defined, r, on); err != nil {
				return table, err
			}
		}
	}
	return table, j.resolveRecipes(table)
}

// aliases puts every alias in table, and is what each name is defined as.
func (j *justfile) aliases(table recipeTable) (map[string]string, error) {
	defined := map[string]string{}
	for i, ast := range j.asts {
		for _, a := range ast.aliases {
			if _, dup := defined[a[0].text]; dup {
				return nil, j.fail(j.loaded[i], a[0], "%s is defined twice", a[0].text)
			}
			defined[a[0].text], table.aliases[a[0].text] = "alias", a[1].text
		}
	}
	return defined, nil
}

// addRecipe analyzes r and keeps it in table when its attributes enable
// it on the system on, refusing a name defined twice unless
// allow-duplicate-recipes lets a recipe replace a recipe.
func (j *justfile) addRecipe(table recipeTable, defined map[string]string, r *jRecipe, on platform) error {
	if r.enabled()&on == 0 {
		return nil
	}
	if err := j.analyzeRecipe(r); err != nil {
		return err
	}
	if kind, dup := defined[r.name.text]; dup && (kind != "recipe" || !j.flag("allow-duplicate-recipes")) {
		return j.fail(r.file, r.name, "%s is defined twice", r.name.text)
	}
	defined[r.name.text] = "recipe"
	return keepRecipe(table.recipes, r)
}

// keepRecipe keeps r in recipes as the analyzer's table does: the one in
// the file fewest imports deep, the later one in a file, and refused when
// two as deep are in different files.
func keepRecipe(recipes map[string]*jRecipe, r *jRecipe) error {
	old, ok := recipes[r.name.text]
	switch {
	case !ok, r.depth < old.depth, r.depth == old.depth && old.file == r.file && r.order > old.order:
		recipes[r.name.text] = r
	case r.depth == old.depth && old.file != r.file:
		return fmt.Errorf("%s: the recipe %s is defined here and in %s, as many imports deep, and which one just keeps depends on the order it reads its imports in", r.file, r.name.text, old.file)
	}
	return nil
}

// analyzeRecipe is Analyzer::analyze_recipe: no parameter twice, none
// required after one with a default, no extra indentation at the start of
// a line of a recipe that is not a script, and extension only on a script.
func (j *justfile) analyzeRecipe(r *jRecipe) error {
	if err := j.analyzeParams(r); err != nil {
		return err
	}
	if r.script() {
		return nil
	}
	if err := j.analyzeIndentation(r); err != nil {
		return err
	}
	if r.has("extension") {
		return j.fail(r.file, r.name, "the extension attribute is only valid on a script recipe")
	}
	return nil
}

// analyzeParams refuses a parameter given twice, and a required one after
// one with a default.
func (j *justfile) analyzeParams(r *jRecipe) error {
	var seen []string
	passedDefault := false
	for _, p := range r.params {
		if slices.Contains(seen, p.name.text) {
			return j.fail(r.file, p.name, "the parameter %s is given twice", p.name.text)
		}
		seen = append(seen, p.name.text)
		if passedDefault && p.def == nil && p.variadic != '*' {
			return j.fail(r.file, p.name, "the required parameter %s follows one with a default", p.name.text)
		}
		passedDefault = passedDefault || p.def != nil
	}
	return nil
}

// analyzeIndentation refuses a line of a recipe that is no script, and
// does not continue the line before it, that starts with more
// indentation than the recipe's.
func (j *justfile) analyzeIndentation(r *jRecipe) error {
	continued := false
	for _, line := range r.body {
		if !continued && line.first != nil && strings.TrimLeft(line.first.text, " \t") != line.first.text {
			return j.fail(r.file, *line.first, "a line of the recipe starts with more indentation than the recipe's")
		}
		continued = line.last != nil && strings.HasSuffix(line.last.text, "\\")
	}
	return nil
}

// resolveRecipes is RecipeResolver::resolve_recipes and the analyzer's
// checks after it: every dependency is a recipe, taking as many arguments
// as it is given, and none depends on itself; every variable a default, a
// dependency's argument or a line's interpolation names is defined; one
// recipe at most is the default; and every alias names a recipe.
func (j *justfile) resolveRecipes(table recipeTable) error {
	state := map[string]int{} // 1 while its dependencies are resolved, 2 once they are
	defaults := 0
	for _, name := range sortedKeys(table.recipes) {
		r := table.recipes[name]
		if err := j.visitRecipe(table, state, r); err != nil {
			return err
		}
		if err := j.resolveVariables(r); err != nil {
			return err
		}
		if r.has("default") {
			if defaults++; defaults > 1 {
				return j.fail(r.file, r.name, "more than one recipe has the default attribute")
			}
		}
	}
	for _, name := range sortedKeys(table.aliases) {
		if table.recipes[table.aliases[name]] == nil {
			return fmt.Errorf("just refuses the files: the alias %s names %s, which is no recipe", name, table.aliases[name])
		}
	}
	return nil
}

// visitRecipe resolves r's dependencies, and theirs, unless state holds
// that it was: each is a recipe that does not depend on r, and takes as
// many arguments as r gives it.
func (j *justfile) visitRecipe(table recipeTable, state map[string]int, r *jRecipe) error {
	if state[r.name.text] != 0 {
		return nil
	}
	state[r.name.text] = 1
	for _, d := range r.deps {
		dep, ok := table.recipes[d.name.text]
		switch {
		case !ok:
			return j.fail(r.file, d.name, "the recipe %s depends on %s, which is no recipe", r.name.text, d.name.text)
		case state[d.name.text] == 1:
			return j.fail(r.file, d.name, "the recipe %s depends on itself", r.name.text)
		}
		if err := j.visitRecipe(table, state, dep); err != nil {
			return err
		}
		if lo, hi := dep.argRange(); len(d.args) < lo || len(d.args) > hi {
			return j.fail(r.file, d.name, "the dependency %s takes %d to %d arguments and is given %d", d.name.text, lo, hi, len(d.args))
		}
	}
	state[r.name.text] = 2
	return nil
}

// argRange is how many arguments a recipe takes: its required parameters
// at least, and its parameters at most, or any number with a variadic
// one.
func (r *jRecipe) argRange() (int, int) {
	lo, hi := 0, len(r.params)
	for _, p := range r.params {
		if p.def == nil && p.variadic != '*' {
			lo++
		}
		if p.variadic != 0 {
			hi = 1 << 30
		}
	}
	return lo, hi
}

// resolveVariables holds r's variables to resolve_variable: a default may
// name a variable or a parameter before it, a dependency's argument and a
// line's interpolation any of its parameters. A comment line is passed over
// under ignore-comments.
func (j *justfile) resolveVariables(r *jRecipe) error {
	all := make([]string, 0, len(r.params))
	for _, p := range r.params {
		all = append(all, p.name.text)
	}
	for i, p := range r.params {
		if err := j.definedIn(r, p.def, all[:i]); err != nil {
			return err
		}
	}
	for _, d := range r.deps {
		if err := j.allDefinedIn(r, d.args, all); err != nil {
			return err
		}
	}
	for _, line := range r.body {
		if j.commentLine(line) {
			continue
		}
		if err := j.allDefinedIn(r, line.interps, all); err != nil {
			return err
		}
	}
	return nil
}

// commentLine reports whether just passes line over as a comment, under
// ignore-comments.
func (j *justfile) commentLine(line jLine) bool {
	return j.flag("ignore-comments") && line.first != nil && strings.HasPrefix(line.first.text, "#")
}

// allDefinedIn holds each of es to definedIn.
func (j *justfile) allDefinedIn(r *jRecipe, es []*jExpr, params []string) error {
	for _, e := range es {
		if err := j.definedIn(r, e, params); err != nil {
			return err
		}
	}
	return nil
}

// definedIn refuses a variable e names that is no assignment, none of
// params and no constant; a nil e names none.
func (j *justfile) definedIn(r *jRecipe, e *jExpr, params []string) error {
	if e == nil {
		return nil
	}
	for _, v := range e.vars {
		if j.assigned[v.text] == nil && !slices.Contains(params, v.text) && !slices.Contains(justConstants, v.text) {
			return j.fail(r.file, v, "the variable %s is not defined", v.text)
		}
	}
	return nil
}

// parameterDefaults is the default of s's parameter of the recipe s.in,
// or of the recipe an alias of that name names, on each system: one value
// for each recipe just keeps on some system, with the systems as its
// condition when they are not all of them.
func (j *justfile) parameterDefaults(s spec, root string, tables map[platform]recipeTable) ([]found, error) {
	order, on := recipesNamed(s.in, tables)
	if len(order) == 0 {
		return nil, fmt.Errorf("%s: no recipe of the files is named %s", root, s.in)
	}
	var out []found
	for _, r := range order {
		i := slices.IndexFunc(r.params, func(p jParam) bool { return p.name.text == s.name })
		if i < 0 {
			return nil, fmt.Errorf("%s: the recipe %s has no parameter %s", r.file, s.in, s.name)
		}
		p := r.params[i]
		if p.def == nil {
			continue
		}
		f := exprFound(r.file, p.name, p.def, j.src(r.file))
		f.condition = conditionOn(on[r])
		out = append(out, f)
	}
	return out, nil
}

// recipesNamed is each recipe just runs for name on some system, the
// recipe of that name or the one an alias of that name names, in the
// order of the systems, and the systems each runs on.
func recipesNamed(name string, tables map[platform]recipeTable) ([]*jRecipe, map[*jRecipe]platform) {
	var order []*jRecipe
	on := map[*jRecipe]platform{}
	for _, p := range platformNames {
		t := tables[p.p]
		r := t.recipes[name]
		if r == nil {
			r = t.recipes[t.aliases[name]]
		}
		if r == nil {
			continue
		}
		if on[r] == 0 {
			order = append(order, r)
		}
		on[r] |= p.p
	}
	return order, on
}
