package makefile

import (
	"fmt"
	"strings"
)

// target is what make holds of one target: its rules, in the order the
// files give them.
type target struct {
	rules  []*rule
	double bool
	// force marks a BSD target whose rules take !, which bmake stops on
	// beside a rule with :.
	force bool
	// scriptWhy is why no line of the target's script is literal, as
	// bmake releases keep another.
	scriptWhy string
}

// rule is one rule line of a target: its prerequisites, each with why it
// is not literal, which prereqs gives the target named target only when a
// spec asks for them, so a static pattern rule of many targets builds the
// list of one; its recipe lines; and where it stands.
type rule struct {
	prereqs func(string) []prereq
	target  string
	lines   *[]recipeLine
	at      string
	file    string
	line    int
	why     string
	recipes bool
	step    int
}

// prereq is one prerequisite as a rule names it.
type prereq struct {
	text      string
	orderOnly bool
	why       string
}

// recipeLine is one line of a recipe, as make hands it to the shell before
// it expands it, and where it stands.
type recipeLine struct {
	text string
	file string
	line int
	why  string
	step int
}

// ruleCtx is the rules a recipe line adds to: those of the rule line read
// last, which stands at at, in the conditional branch branch. none is set when that line named no target, so make drops its
// recipe; unsure when the plugin cannot tell whether a line that starts
// with a tab is a recipe line, and why.
type ruleCtx struct {
	rules []*rule
	// recipe is the recipe lines read so far, which every rule of the
	// line shares.
	recipe *[]recipeLine
	none   bool
	unsure string
	at     string
	branch int
	// why is why none of the rule's recipe lines is literal: a ; in its
	// prerequisites, which errata cannot see whole, starts the recipe.
	why string
}

// scopedValue is one target-specific or pattern-specific value of a
// variable: the targets it is for, its operator and value as written, and
// where. held is the text make holds, which it expands again where it uses
// the value, and why is why errata could not compute it; override marks an
// override line, and maybe one set inside a conditional make may skip.
type scopedValue struct {
	targets  string
	op       string
	text     string
	held     string
	why      string
	override bool
	maybe    bool
	file     string
	line     int
}

// recipe is the rule whose recipe make runs for t: the last rule with one,
// for a double-colon target too, since the plugin reads each rule's lines;
// with keepFirst, as bmake keeps the first script and warns of the others
// (parse.c ParseAddCmd), the first. nil when no rule has a recipe.
func (t *target) recipe(keepFirst bool) *rule {
	if t == nil {
		return nil
	}
	for i := range t.rules {
		j := len(t.rules) - 1 - i
		if keepFirst {
			j = i
		}
		if t.rules[j].recipes {
			return t.rules[j]
		}
	}
	return nil
}

// addRule records a rule line of the targets names, whose prerequisites
// prereqs gives each, and makes it the context of the recipe lines that
// follow.
func (r *reader) addRule(names []string, prereqs func(string) []prereq, double bool) *ruleCtx {
	ctx := &ruleCtx{none: len(names) == 0, at: r.at(), branch: r.branch()}
	for _, n := range names {
		t := r.targets[n]
		if t == nil {
			t = &target{double: double}
			r.targets[n] = t
			r.order = append(r.order, n)
		}
		if t.double != double {
			r.fail(fmt.Errorf("%s: %s has both : and :: rules, which make stops on", r.at(), n))
			return &ruleCtx{none: true, at: r.at(), branch: r.branch()}
		}
		ru := &rule{prereqs: prereqs, target: n, at: r.at(), file: r.file, line: r.line, why: r.condWhy(), step: r.step}
		t.rules = append(t.rules, ru)
		ctx.rules = append(ctx.rules, ru)
	}
	r.special(names)
	return ctx
}

// special reads the special targets that change how make reads what
// follows: .SECONDEXPANSION expands prerequisites again, and .POSIX
// changes how lines continue, which the plugin does not follow.
func (r *reader) special(names []string) {
	for _, n := range names {
		switch n {
		case ".SECONDEXPANSION":
			r.secondExpand = true
		case ".EXPORT_ALL_VARIABLES":
			r.exportAll = true
		case ".POSIX":
			r.makeOpaque(r.at() + " names .POSIX, which makes make read the lines after it otherwise")
		}
	}
}

// addRecipe adds text, a recipe line without its tab, to the rules of the
// context, whose rules share one list of lines, so a rule line of many
// targets costs no more than one. A continuation line's leading tab is
// dropped, as make drops it.
func (r *reader) addRecipe(text string) {
	if r.ctx.none {
		return
	}
	text = strings.ReplaceAll(text, "\\\n\t", "\\\n")
	if r.ctx.recipe == nil {
		r.ctx.recipe = &[]recipeLine{}
		for _, ru := range r.ctx.rules {
			ru.recipes, ru.lines = true, r.ctx.recipe
		}
	}
	*r.ctx.recipe = append(*r.ctx.recipe, recipeLine{text: text, file: r.file, line: r.line, why: first(r.condWhy(), r.ctx.why), step: r.step})
}

// condWhy is why a line inside a conditional is not literal, "" outside one.
func (r *reader) condWhy() string {
	if site := r.condSite(); site != "" {
		return "if the conditional at " + site + " reads this line"
	}
	return ""
}

// condSite is where the innermost conditional open stands, in the file
// being read or one that includes it, or "".
func (r *reader) condSite() string {
	switch {
	case len(r.conds) > 0:
		return r.conds[len(r.conds)-1]
	case len(r.outer) > 0:
		return r.outer[len(r.outer)-1]
	}
	return ""
}

// splitPrereqs splits text, a rule's prerequisites as make expanded them,
// into its words, those after a | order-only.
func splitPrereqs(text, why string) []prereq {
	var out []prereq
	normal, order, _ := strings.Cut(text, "|")
	for _, w := range strings.Fields(normal) {
		out = append(out, prereq{text: w, why: first(why, gnuGlobbed(w))})
	}
	for _, w := range strings.Fields(order) {
		out = append(out, prereq{text: w, orderOnly: true, why: first(why, gnuGlobbed(w))})
	}
	return out
}

// gnuGlobbed is why the prerequisite w is not literal when GNU make
// expands it as it reads the rule: a wildcard into the files it matches,
// and lib(a.o b.o) into the archive members lib(a.o) and lib(b.o).
func gnuGlobbed(w string) string {
	if strings.ContainsAny(w, "*?[()") {
		return "as make expands the wildcard or archive member in it"
	}
	return ""
}

// staticPattern is the prerequisites a static pattern rule gives target:
// each pattern of prereqs with its % replaced by the stem target's match
// of pattern takes.
func staticPattern(target, pattern, prereqs, why string) []prereq {
	pre, post, ok := strings.Cut(pattern, "%")
	if !ok || !matches(pattern, target) {
		return []prereq{{text: prereqs, why: "as make matches " + target + " against the pattern " + pattern}}
	}
	stem := target[len(pre) : len(target)-len(post)]
	var words []string
	for _, w := range strings.Fields(prereqs) {
		a, b, ok := strings.Cut(w, "%")
		if ok {
			w = a + stem + b
		}
		words = append(words, w)
	}
	return splitPrereqs(strings.Join(words, " "), why)
}
