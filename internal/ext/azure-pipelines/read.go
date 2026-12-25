package azurepipelines

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s selects in the pipeline, the first of files, read
// with the templates among the rest.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	l, err := newLoader(s, files, maxBytes)
	if err != nil {
		return nil, err
	}
	p, err := l.readPipeline(files[0])
	if err != nil {
		return nil, err
	}
	var values []wire.Value
	switch {
	case s.raw.Container != nil:
		values, err = p.resource(s, "containers", "container", *s.raw.Container)
	case s.raw.Repository != nil:
		values, err = p.resource(s, "repositories", "repository", *s.raw.Repository)
	default:
		values, err = p.inJob(s)
	}
	if err != nil {
		return nil, err
	}
	return values, bound(values, maxBytes)
}

// bound refuses values past wire.MaxValues, or whose text passes
// maxBytes in all: a matrix repeats a value for each of its jobs.
func bound(values []wire.Value, maxBytes int64) error {
	if len(values) > wire.MaxValues {
		return fmt.Errorf("%s:%d: the pipeline gives more than %d values, the limit", values[0].File, values[0].Line, wire.MaxValues)
	}
	var total int64
	for _, v := range values {
		if total += int64(len(*v.Text)); total > maxBytes {
			return fmt.Errorf("%s:%d: the values pass max_bytes in all; raise max_bytes to read them", v.File, v.Line)
		}
	}
	return nil
}

// inJob is the values s selects in its job: a variable, a key of the job,
// or a key of one of its steps.
func (p *pipeline) inJob(s spec) ([]wire.Value, error) {
	sc, err := p.jobScope(s)
	if err != nil {
		return nil, err
	}
	switch {
	case s.raw.Variable != nil:
		return sc.variable(*s.raw.Variable)
	case s.raw.Step != nil:
		return sc.stepKey(s)
	}
	return sc.jobKey(s.key)
}

// variable is the value of the variable name each job of sc's job sees
// when it starts; none when no level sets it.
func (sc *scope) variable(name string) ([]wire.Value, error) {
	return sc.perJob(func(inst *instance) (result, bool, error) {
		def, err := sc.lookup(name, inst, false)
		if def == nil || err != nil {
			return result{}, false, err
		}
		res, err := valueOf(def)
		return res, true, err
	})
}

// jobKey is the values key selects in sc's job. A job without pool runs
// in its stage's pool, or else the pipeline's ("pool" in Azure's YAML
// schema of a stage and a pipeline); the agent expands $(name) in a pool,
// as the schema's matrix example does with vmImage: $(imageName), and
// nowhere else in a job's keys.
func (sc *scope) jobKey(key []step) ([]wire.Value, error) {
	from, rest, err := sc.jobStart(key)
	if from == nil || err != nil {
		return nil, err
	}
	var leaves []*node
	if err := walk(from, rest, &leaves); err != nil {
		return nil, err
	}
	return sc.values(leaves, reading{macros: readsPool(key)})
}

// jobStart is the node key's walk starts at and the steps left: the job's
// mapping and key, or the pool the job runs in and the steps after pool.
func (sc *scope) jobStart(key []step) (*node, []step, error) {
	if !readsPool(key) || sc.job.get("pool") != nil || sc.job.expression() != nil {
		return sc.job, key, nil
	}
	if pool := sc.stage.get("pool"); pool != nil {
		return pool, key[1:], nil
	}
	pool, err := sc.rootPool()
	return pool, key[1:], err
}

// readsPool reports whether key starts at a job's pool.
func readsPool(key []step) bool { return key[0].kind == stepName && key[0].name == "pool" }

// rootPool is the pool the pipeline's roots set, but the job's own when
// the job is the pipeline's root. A pipeline and a template it extends
// that both set one is an error.
func (sc *scope) rootPool() (*node, error) {
	var got *node
	for _, root := range sc.p.roots {
		pool := root.get("pool")
		switch {
		case pool == nil || root == sc.job:
		case got != nil:
			return nil, fmt.Errorf("%s and %s both set the pool, the pipeline and the template it extends, and Azure Pipelines documents no order between them", got.at(), pool.at())
		default:
			got = pool
		}
	}
	return got, nil
}

// expanded are the first keys of a step's key under which the agent
// expands $(name): a task's inputs, its env, and a script's text, which
// are the inputs of the task the step runs ("Macro syntax variables" in
// Azure's Define variables page).
var expanded = []string{"inputs", "env", "script", "bash", "pwsh", "powershell"}

// stepKey is the values s's key selects in the step s names of sc's job.
func (sc *scope) stepKey(s spec) ([]wire.Value, error) {
	steps, err := sc.p.l.list(sc.job.get("steps"), "steps", 0)
	if err != nil {
		return nil, err
	}
	if sc.job.get("steps") == nil {
		return nil, fmt.Errorf("%s: the job holds no steps; a deployment job's steps are under its strategy, which errata does not read", sc.job.at())
	}
	i, err := stepAt(sc.job, steps, *s.raw.Step)
	if err != nil {
		return nil, err
	}
	var leaves []*node
	if err := walk(steps[i].n, s.key, &leaves); err != nil {
		return nil, err
	}
	first := s.key[0]
	return sc.values(leaves, reading{macros: first.kind == stepName && slices.Contains(expanded, first.name), before: steps[:i]})
}

// stepAt is the place among steps of job of the step whose name, its id,
// is name, or else the one step whose displayName is name. A step errata
// cannot read may be the one named, and so may a step whose name or
// displayName a template expression writes, unless a step's id is name,
// which Azure Pipelines lets one step of a job have.
func stepAt(job *node, steps []entry, name string) (int, error) {
	id, shown, why := stepsNamed(steps, name)
	switch {
	case id >= 0:
		return id, nil
	case why != "":
		return 0, fmt.Errorf("the step %s is unknown: %s", q(name), why)
	case len(shown) == 1:
		return shown[0], nil
	case len(shown) > 1:
		return 0, fmt.Errorf("%s and %s both have the displayName %s and no name; give the step a name and select it by that", steps[shown[0]].n.at(), steps[shown[1]].n.at(), q(name))
	}
	return 0, fmt.Errorf("%s: the job holds no step whose name or displayName is %s", job.at(), q(name))
}

// stepsNamed is the place among steps of the step whose id is name, or
// -1, the places of those whose displayName is name, and why a step
// errata cannot read may be the one named. A step found by its id is taken
// beside a step errata cannot read because Azure refuses two steps of one
// name in a job when it compiles the pipeline, after templates and
// expressions have inserted theirs: "Step names must be unique within a
// job" (Azure's error, as quoted in Azure/data-landing-zone issue 53).
// Microsoft's steps reference does not state the rule.
func stepsNamed(steps []entry, name string) (int, []int, string) {
	var shown []int
	var why string
	for i, e := range steps {
		switch {
		case e.n == nil:
			why = e.why
		case textOf(e.n.get("name")) == name:
			return i, nil, ""
		case writtenName(e.n) != "":
			why = writtenName(e.n)
		case textOf(e.n.get("displayName")) == name:
			shown = append(shown, i)
		}
	}
	return -1, shown, why
}

// writtenName is why the step n may have any name: a template expression
// writes its name or its displayName; "" when none does.
func writtenName(n *node) string {
	for _, k := range []string{"name", "displayName"} {
		if v := n.get(k); v != nil && strings.Contains(v.text, "${{") {
			return fmt.Sprintf("%s: the step's %s is the template expression %s", v.at(), k, q(v.text))
		}
	}
	return ""
}

// textOf is n's text, "" for no node.
func textOf(n *node) string {
	if n == nil {
		return ""
	}
	return n.text
}

// resource is the values s's key selects in the resource of kind list,
// such as containers, whose field, such as container, is alias, in the
// pipeline's root or a template it extends. The agent expands no macro in
// resources ("Macro syntax variables" in Azure's Define variables page).
func (p *pipeline) resource(s spec, list, field, alias string) ([]wire.Value, error) {
	var hits []*node
	for _, root := range p.roots {
		got, err := resourcesOf(root, list, field, alias)
		if err != nil {
			return nil, err
		}
		hits = append(hits, got...)
	}
	switch {
	case len(hits) == 0:
		return nil, fmt.Errorf("%s declares no %s resource %s", p.roots[0].file, field, q(alias))
	case len(hits) > 1:
		return nil, fmt.Errorf("%s and %s both declare the %s resource %s", hits[0].at(), hits[1].at(), field, q(alias))
	}
	var leaves []*node
	if err := walk(hits[0], s.key, &leaves); err != nil {
		return nil, err
	}
	return p.rootScope().values(leaves, reading{})
}

// resourcesOf is the items of root's resources' list whose field is alias.
// A template expression in the way may declare it too, which is an error.
func resourcesOf(root *node, list, field, alias string) ([]*node, error) {
	res := root.get("resources")
	if k := res.expression(); k != nil {
		return nil, fmt.Errorf("the %s resource %s is unknown: %s: the template expression %s decides the resources", field, q(alias), k.at(), q(k.text))
	}
	items := res.get(list)
	if items == nil {
		return nil, nil
	}
	if items.kind != sequenceNode {
		return nil, fmt.Errorf("%s: %s is %s, where Azure Pipelines reads a list", items.at(), list, shapes[items.kind])
	}
	var hits []*node
	for _, item := range items.vals {
		if k := item.expression(); k != nil {
			return nil, fmt.Errorf("the %s resource %s is unknown: %s: the template expression %s decides resources", field, q(alias), k.at(), q(k.text))
		}
		if textOf(item.get(field)) == alias {
			hits = append(hits, item)
		}
	}
	return hits, nil
}

// walk adds to leaves the scalars steps select from n. A step that finds
// no key or item adds nothing, nor does a null; a key that ends at a
// mapping or a list is an error, since it holds no value to compare, and
// so is a step n's shape cannot take. A mapping whose keys a template
// expression may add to is an error, since the expression may set the
// key.
func walk(n *node, steps []step, leaves *[]*node) error {
	switch {
	case n.null:
		return nil
	case len(steps) == 0:
		return leaf(n, leaves)
	}
	if k := n.expression(); k != nil {
		return fmt.Errorf("%s: the template expression %s may set the keys below it, which errata does not evaluate", k.at(), q(k.text))
	}
	if err := takes(n, steps[0]); err != nil {
		return err
	}
	return walkStep(n, steps, leaves)
}

// walkStep walks on from n by the first of steps, which n's shape takes.
func walkStep(n *node, steps []step, leaves *[]*node) error {
	switch st := steps[0]; st.kind {
	case stepName:
		if v := n.get(st.name); v != nil {
			return walk(v, steps[1:], leaves)
		}
	case stepIndex:
		if st.index < len(n.vals) {
			return walk(n.vals[st.index], steps[1:], leaves)
		}
	default: // stepAll
		for _, v := range n.vals {
			if err := walk(v, steps[1:], leaves); err != nil {
				return err
			}
		}
	}
	return nil
}

// leaf adds n, where a walk's steps end, or refuses a mapping or a list.
func leaf(n *node, leaves *[]*node) error {
	if n.kind != scalarNode {
		return fmt.Errorf("%s: the key selects %s, which holds no value to compare; name a key or an item below it, or [*] for each", n.at(), shapes[n.kind])
	}
	*leaves = append(*leaves, n)
	return nil
}

// stepShapes are the shape each step takes, and none for [*], which takes
// a mapping or a list.
var stepShapes = map[stepKind]nodeKind{stepName: mappingNode, stepIndex: sequenceNode}

// takes refuses the step st at n when n's shape has no such step.
func takes(n *node, st step) error {
	k, one := stepShapes[st.kind]
	if one && n.kind == k || !one && n.kind != scalarNode {
		return nil
	}
	return fmt.Errorf("%s: %s has no %s", n.at(), shapes[n.kind], pathText([]step{st}))
}
