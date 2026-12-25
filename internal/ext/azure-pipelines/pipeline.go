package azurepipelines

import (
	"errors"
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// pipeline is a pipeline file read with the templates it extends: roots
// are its root, then the root of each template an extends: names, in
// order, and the last of them holds the stages, jobs or steps that run.
type pipeline struct {
	l     *loader
	roots []*node
}

// body is the root whose stages, jobs or steps run.
func (p *pipeline) body() *node { return p.roots[len(p.roots)-1] }

// readPipeline reads the pipeline f and follows its extends: chain. A
// root whose keys a template expression decides, and an extends: errata
// cannot follow, make every value unknown, since they decide what runs.
func (l *loader) readPipeline(f wire.File) (*pipeline, error) {
	root, err := l.parse(f)
	if err != nil {
		return nil, err
	}
	p := &pipeline{l: l, roots: []*node{root}}
	for {
		cur := p.body()
		if k := cur.expression(); k != nil {
			return nil, fmt.Errorf("%s: the template expression %s decides the pipeline's keys, which errata does not evaluate", k.at(), q(k.text))
		}
		ext := cur.get("extends")
		if ext == nil {
			return p, nil
		}
		next, err := l.extended(ext, len(p.roots))
		if err != nil {
			return nil, err
		}
		p.roots = append(p.roots, next)
	}
}

// extended is the root of the template the extends: value ext names, the
// depth-th of the chain. A template expression that decides the template,
// with no literal template: beside it, is an error naming the expression;
// a literal one beside a conditional one is read, since a run where both
// hold has template twice, which Azure refuses.
func (l *loader) extended(ext *node, depth int) (*node, error) {
	if depth > maxNested {
		return nil, fmt.Errorf("%s: templates nest more than %d levels, which Azure Pipelines refuses", ext.at(), maxNested)
	}
	ref := ext.get("template")
	if ref == nil {
		return nil, noTemplate(ext)
	}
	next, why, err := l.template(ref)
	if next == nil && err == nil {
		err = errors.New(why)
	}
	return next, err
}

// noTemplate is the error of the extends: value ext, which holds no
// literal template: the template expression that decides it, or the
// template Azure Pipelines requires.
func noTemplate(ext *node) error {
	if k := ext.expression(); k != nil {
		return fmt.Errorf("%s: the template expression %s decides the template extends names, which errata does not evaluate", k.at(), q(k.text))
	}
	if ext.kind == scalarNode && strings.Contains(ext.text, "${{") {
		return fmt.Errorf("%s: extends is the template expression %s, which errata does not evaluate", ext.at(), q(ext.text))
	}
	return fmt.Errorf("%s: extends names no template, which Azure Pipelines requires", ext.at())
}

// instance is one job of a matrix: its name and the variables it sets.
type instance struct {
	name string
	vars *node
}

// scope is where a value is read: the pipeline, and for a job the stage
// that holds it (nil for the implicit one), the job's mapping (the body's
// root for a pipeline of steps), its variables and those of its stage,
// innermost first, and the jobs its matrix makes, or why a template
// expression decides them.
type scope struct {
	p         *pipeline
	stage     *node
	job       *node
	levels    [][]entry
	instances []instance
	matrixWhy string
}

// jobScope is the scope of the job s names. A pipeline of stages takes
// job and maybe stage, a pipeline of jobs job alone, and a pipeline of
// steps neither: it is one implicit job.
func (p *pipeline) jobScope(s spec) (*scope, error) {
	b := p.body()
	switch {
	case b.get("stages") != nil:
		return p.inStages(s)
	case b.get("jobs") != nil && s.raw.Stage != nil:
		return nil, fmt.Errorf("%s: the pipeline has jobs and no stages; leave out stage", b.file)
	case b.get("jobs") != nil:
		return p.inJobs(s, nil, b.get("jobs"))
	case b.get("steps") != nil && s.raw.Job != nil:
		return nil, fmt.Errorf("%s: the pipeline has steps alone, one implicit job; leave out job", b.file)
	case b.get("steps") != nil:
		return p.scopeOf(nil, b, false)
	}
	return nil, fmt.Errorf("%s: %w", b.file, errNoBody)
}

// jobRequired is the error of an entry that names no job in a pipeline of
// stages or jobs.
func jobRequired(file string) error {
	return fmt.Errorf("%s: the pipeline has jobs; name the job to read with job", file)
}

// found is a job a search found and the stage that holds it.
type found struct {
	stage, job *node
}

// inStages is the scope of the job s names among the jobs of the
// pipeline's stages, or of the stage s names.
func (p *pipeline) inStages(s spec) (*scope, error) {
	b := p.body()
	if s.raw.Job == nil {
		return nil, jobRequired(b.file)
	}
	stages, err := p.l.list(b.get("stages"), "stages", 0)
	if err != nil {
		return nil, err
	}
	var hits []found
	var whys []string
	for _, e := range stages {
		got, why, err := p.stageJobs(s, e)
		if err != nil {
			return nil, err
		}
		hits, whys = append(hits, got...), append(whys, why...)
	}
	return p.pick(s, hits, whys)
}

// stageJobs is the jobs s names in the stage e, when s names e or no
// stage, and why the search cannot say there are no others.
func (p *pipeline) stageJobs(s spec, e entry) ([]found, []string, error) {
	if e.n == nil {
		return nil, []string{e.why}, nil
	}
	if skip, why := s.skipsStage(e.n.get("stage")); skip {
		return nil, why, nil
	}
	jobs, err := p.l.list(e.n.get("jobs"), "jobs", 0)
	if err != nil {
		return nil, nil, err
	}
	hits, whys := jobsNamed(*s.raw.Job, jobs)
	for i := range hits {
		hits[i].stage = e.n
	}
	return hits, whys, nil
}

// skipsStage reports whether s reads no job of the stage whose name is
// id, and why the stage may still hold the job: its name is a template
// expression.
func (s spec) skipsStage(id *node) (bool, []string) {
	switch {
	case id != nil && strings.Contains(id.text, "${{"):
		return true, []string{fmt.Sprintf("%s: the stage's name is the template expression %s", id.at(), q(id.text))}
	case s.raw.Stage != nil && (id == nil || id.text != *s.raw.Stage):
		return true, nil
	}
	return false, nil
}

// inJobs is the scope of the job s names among the jobs of the list n, in
// the stage stage.
func (p *pipeline) inJobs(s spec, stage, n *node) (*scope, error) {
	if s.raw.Job == nil {
		return nil, jobRequired(n.file)
	}
	jobs, err := p.l.list(n, "jobs", 0)
	if err != nil {
		return nil, err
	}
	hits, whys := jobsNamed(*s.raw.Job, jobs)
	for i := range hits {
		hits[i].stage = stage
	}
	return p.pick(s, hits, whys)
}

// jobsNamed is the jobs of jobs whose id, after job: or deployment:, is
// name, and why the list may hold others errata cannot see.
func jobsNamed(name string, jobs []entry) ([]found, []string) {
	var hits []found
	var whys []string
	for _, e := range jobs {
		if e.n == nil {
			whys = append(whys, e.why)
			continue
		}
		id := jobID(e.n)
		switch {
		case id == nil:
		case strings.Contains(id.text, "${{"):
			whys = append(whys, fmt.Sprintf("%s: the job's name is the template expression %s", id.at(), q(id.text)))
		case id.text == name:
			hits = append(hits, found{job: e.n})
		}
	}
	return hits, whys
}

// jobID is the id of the job n: its job: or its deployment:.
func jobID(n *node) *node {
	if id := n.get("job"); id != nil {
		return id
	}
	return n.get("deployment")
}

// pick is the scope of the one job a search found. A job no list holds is
// an error, and so is one that two stages hold, until stage names one. A
// list errata cannot read may hold the job too, or a second one, so
// whys make the search's result unknown unless the job was found and its
// stage named, since Azure refuses two jobs of one name in one stage.
func (p *pipeline) pick(s spec, hits []found, whys []string) (*scope, error) {
	switch {
	case len(hits) > 1:
		return nil, fmt.Errorf("%s and %s both hold a job %s; name its stage with stage", hits[0].job.at(), hits[1].job.at(), q(*s.raw.Job))
	case len(whys) > 0 && (len(hits) == 0 || s.raw.Stage == nil && hits[0].stage != nil):
		return nil, fmt.Errorf("the job %s is unknown: %s", q(*s.raw.Job), whys[0])
	case len(hits) == 0:
		return nil, fmt.Errorf("%s holds no job %s", p.roots[0].file, q(*s.raw.Job))
	}
	return p.scopeOf(hits[0].stage, hits[0].job, true)
}

// scopeOf is the scope of the job job in stage. own says job is a job's
// mapping whose variables are its own; a pipeline of steps is its own
// job, whose variables are the pipeline's.
func (p *pipeline) scopeOf(stage, job *node, own bool) (*scope, error) {
	sc := &scope{p: p, stage: stage, job: job}
	var err error
	if own {
		if err = sc.addLevel(job); err != nil {
			return nil, err
		}
	}
	if stage != nil {
		if err = sc.addLevel(stage); err != nil {
			return nil, err
		}
	}
	sc.instances, sc.matrixWhy, err = matrix(job.get("strategy"))
	return sc, err
}

// addLevel adds the variables of the mapping n as the next level out.
func (sc *scope) addLevel(n *node) error {
	vars, err := sc.p.l.vars(n.get("variables"), "variables", 0)
	sc.levels = append(sc.levels, vars)
	return err
}

// rootScope is the scope of the pipeline alone, where its resources are
// read.
func (p *pipeline) rootScope() *scope { return &scope{p: p} }

// matrix is the jobs the strategy n's matrix makes, in its order, or why a
// template expression decides them. A matrix maps each job's name to the
// variables it sets ("strategy: matrix, maxParallel" in Azure's YAML
// schema).
func matrix(n *node) ([]instance, string, error) {
	if k := n.expression(); k != nil {
		return nil, fmt.Sprintf("%s: the template expression %s decides the job's strategy", k.at(), q(k.text)), nil
	}
	m := n.get("matrix")
	switch {
	case m == nil:
		return nil, "", nil
	case m.kind == scalarNode:
		return nil, fmt.Sprintf("%s: the matrix is the expression %s, which the run evaluates", m.at(), q(m.text)), nil
	case m.kind != mappingNode:
		return nil, "", fmt.Errorf("%s: the matrix is a list, where Azure Pipelines reads a mapping of jobs", m.at())
	}
	if k := m.expression(); k != nil {
		return nil, fmt.Sprintf("%s: the template expression %s decides the matrix's jobs", k.at(), q(k.text)), nil
	}
	return instances(m)
}

// instances are the jobs of the matrix m, a mapping of each job's name to
// its variables.
func instances(m *node) ([]instance, string, error) {
	var out []instance
	for i, k := range m.keys {
		v := m.vals[i]
		if v.kind != mappingNode {
			return nil, "", fmt.Errorf("%s: the matrix job %s is %s, where Azure Pipelines reads a mapping of variables", v.at(), q(k.text), shapes[v.kind])
		}
		if e := v.expression(); e != nil {
			return nil, fmt.Sprintf("%s: the template expression %s decides the matrix job's variables", e.at(), q(e.text)), nil
		}
		out = append(out, instance{name: k.text, vars: v})
	}
	return out, "", nil
}
