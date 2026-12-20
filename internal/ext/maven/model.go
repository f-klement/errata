package maven

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// project is every file of one request: its POMs, by path, and its
// maven.config files, and the effective model of each POM, built as a
// lookup first needs it.
type project struct {
	poms    map[string]*pom
	order   []*pom
	configs []*config
	models  map[*pom]*model
	budget  int64 // the bytes interpolation may still write, max_bytes in all
	imports []string
}

// model is one POM's effective model as errata works it out: the POM, its
// parents in order, and where the chain stops short of Maven's super POM,
// at a parent errata did not read.
type model struct {
	pr    *project
	chain []*pom
	hole  error // the parent the chain stops at, when it does not end at a root
	user  map[string]text
	memo  map[string]resolved
	stack []string
	// mgmt is the effective dependencyManagement, once mgmtDone
	mgmt     []*item
	mgmtDone bool
}

// errHole marks the error of a parent Maven reads from a repository rather
// than from the files (an empty relativePath, a version range, or a file at
// the relativePath that names another parent), and of a BOM the request does
// not carry. A parent not sent or outside the repository carries
// *sent.NotSent or *sent.Outside instead.
var errHole = errors.New("not among the files")

// model is the effective model of p.
func (pr *project) model(p *pom) (*model, error) {
	if m, ok := pr.models[p]; ok {
		return m, nil
	}
	user, err := pr.userProps(p)
	if err != nil {
		return nil, err
	}
	m := &model{pr: pr, user: user, memo: map[string]resolved{}}
	m.chain, m.hole = pr.chain(p)
	pr.models[p] = m
	return m, nil
}

// userProps are the properties the maven.config that applies to p sets,
// refusing a POM two of them apply to: which one Maven reads depends on the
// directory it runs in.
func (pr *project) userProps(p *pom) (map[string]text, error) {
	var found *config
	for _, c := range pr.configs {
		if !c.applies(p.file) {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("%s: both %s and %s apply to it, and which one Maven reads depends on the directory it runs in", p.file, path.Join(found.top, configName), path.Join(c.top, configName))
		}
		found = c
	}
	if found == nil {
		return map[string]text{}, nil
	}
	return found.props, nil
}

// chain is p and its parents, nearest first, as far as the files go; and
// the error a lookup that needs the next parent gives, or nil when the
// last POM has no parent element.
func (pr *project) chain(p *pom) ([]*pom, error) {
	out := []*pom{p}
	for at := p; at.parent != nil; {
		next, err := pr.parentOf(at)
		if err != nil {
			return out, err
		}
		for _, seen := range out {
			if seen == next {
				return out, fmt.Errorf("%s: its parents come back to it through %s, and Maven refuses a cycle of parents", p.file, at.file)
			}
		}
		out = append(out, next)
		at = next
	}
	return out, nil
}

// parentOf is the POM among the files that p's parent element names, as
// Maven 3.9's readParentLocally finds it: at relativePath, ../pom.xml when
// it is left out, with the groupId, artifactId and version the element
// names, and packaging pom. Where Maven would look in a repository
// instead, an empty relativePath, a path outside the repository, a POM
// errata was not sent or one with other coordinates, the error names the
// parent's coordinates.
func (pr *project) parentOf(p *pom) (*pom, error) {
	ref := p.parent
	gav := ref.group.s + ":" + ref.artifact.s + ":" + ref.version.s
	rel := "../pom.xml"
	if ref.rel.set {
		rel = ref.rel.s
	}
	if rel == "" {
		return nil, fmt.Errorf("%s: the parent %s has an empty relativePath, so Maven reads it from a repository, which errata does not: %w", p.file, gav, errHole)
	}
	at, err := sent.Name(p.dir(), rel)
	if err != nil {
		return nil, fmt.Errorf("%s: the parent %s: %w; Maven reads it from there or a repository", p.file, gav, err)
	}
	cand := pr.poms[at]
	if cand == nil {
		cand = pr.poms[path.Join(at, "pom.xml")]
	}
	if cand == nil {
		return nil, fmt.Errorf("%s: the parent %s, at %w; list its pom.xml under files and context", p.file, gav, &sent.NotSent{Name: at})
	}
	return cand, pr.matches(p, cand, gav)
}

// matches refuses cand as p's parent unless its coordinates are the ones
// p's parent element names, each as written, and its packaging is pom.
func (pr *project) matches(p, cand *pom, gav string) error {
	got := cand.own("groupId") + ":" + cand.fields["artifactId"].s + ":" + cand.own("version")
	switch {
	case strings.ContainsAny(p.parent.version.s, "[("):
		return fmt.Errorf("%s: the parent %s names a version range, which Maven resolves in a repository: %w", p.file, gav, errHole)
	case got != gav:
		return fmt.Errorf("%s: the parent element names %s, and %s at its relativePath is %s, so Maven reads the parent from a repository, which errata does not: %w", p.file, gav, cand.file, got, errHole)
	case cand.fields["packaging"].s != "pom":
		return fmt.Errorf("%s: its parent %s has packaging %s, and Maven takes only pom for a parent", p.file, cand.file, cand.packaging())
	}
	return nil
}

// own is the groupId or version p gives itself: its own element, or its
// parent element's.
func (p *pom) own(field string) string {
	if t, ok := p.fields[field]; ok {
		return t.s
	}
	if p.parent == nil {
		return ""
	}
	return map[string]text{"groupId": p.parent.group, "version": p.parent.version}[field].s
}

// packaging is p's packaging, jar when it is left out.
func (p *pom) packaging() string {
	if t, ok := p.fields["packaging"]; ok {
		return t.s
	}
	return "jar"
}

// levels is each POM of m's chain that look needs, nearest first: look is
// called on each until it says it is done. Running past the chain's end
// at a parent errata did not read is that error.
func (m *model) levels(look func(i int, p *pom) bool) error {
	for i, p := range m.chain {
		if look(i, p) {
			return nil
		}
	}
	return m.hole
}

// all is every POM of m's chain, or the error of the parent it stops at:
// a collection, whose entries any parent may add to, needs them all.
func (m *model) all() ([]*pom, error) {
	if m.hole != nil {
		return nil, m.hole
	}
	return m.chain, nil
}
