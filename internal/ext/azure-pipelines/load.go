package azurepipelines

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Azure Pipelines' limits on templates ("Imposed limits on template
// updates" in Azure's Templates page): at most 100 files included,
// directly or not, and at most 100 levels of templates that include
// templates. errata refuses past them as Azure does.
const (
	maxFiles  = 100
	maxNested = 100
)

// entry is an item of a list of stages, jobs, steps or variables, after
// the templates it inserts: the item's mapping, or why the list may hold
// items here that errata cannot read, when a template expression decides
// them or a template is out of reach.
type entry struct {
	n   *node
	why string
}

// opaque is the entry that stands for the items why says errata cannot
// read.
func opaque(why string) entry { return entry{why: why} }

// loader reads a pipeline and the templates it inserts from the files of
// one request, each parsed once, within Azure's limits and a budget of
// items that keeps a template inserted many times from growing without
// bound.
type loader struct {
	s        spec
	x        *sent.Files
	maxBytes int64
	parsed   map[string]*node
	budget   int64
}

// newLoader is a loader of files for s.
func newLoader(s spec, files []wire.File, maxBytes int64) (*loader, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, err
	}
	return &loader{s: s, x: x, maxBytes: maxBytes, parsed: map[string]*node{}, budget: maxBytes}, nil
}

// parse is the root of the file f, parsed once.
func (l *loader) parse(f wire.File) (*node, error) {
	name := path.Clean(f.Path)
	if n, ok := l.parsed[name]; ok {
		return n, nil
	}
	if len(l.parsed) > maxFiles {
		return nil, fmt.Errorf("%s: the pipeline includes more than %d files, which Azure Pipelines refuses", f.Path, maxFiles)
	}
	n, err := parseFile(f.Path, f.Data, l.maxBytes)
	if err != nil {
		return nil, err
	}
	l.parsed[name] = n
	return n, nil
}

// spend takes one item from the budget, refusing past it.
func (l *loader) spend(at *node) error {
	if l.budget--; l.budget < 0 {
		return fmt.Errorf("%s: the templates insert more items than max_bytes allows; raise max_bytes to read this pipeline", at.at())
	}
	return nil
}

// template is the root of the file the template: reference ref names, at
// ref's place, or why errata cannot read it: a path a template expression
// writes, a template of another repository, one outside the repository,
// one the entry does not send, and one that is not there.
func (l *loader) template(ref *node) (*node, string, error) {
	if ref.kind != scalarNode || ref.null {
		return nil, "", fmt.Errorf("%s: template is %s, where Azure Pipelines reads a path", ref.at(), shapes[ref.kind])
	}
	written := ref.text
	if strings.Contains(written, "${{") || strings.Contains(written, "$(") {
		return nil, fmt.Sprintf("%s: the template %s is named by an expression, which decides its file when the run starts", ref.at(), q(written)), nil
	}
	local, ok := ownRepository(written)
	if !ok {
		return nil, fmt.Sprintf("%s: the template %s is in the repository resource after the @, which errata does not read", ref.at(), q(written)), nil
	}
	name, err := templateName(path.Dir(ref.file), local)
	if err != nil {
		return nil, fmt.Sprintf("%s: the template %s: %v", ref.at(), q(written), err), nil
	}
	f, ok := l.x.File(name)
	switch {
	case ok:
		n, err := l.parse(f)
		return n, "", err
	case l.s.listed(name):
		return nil, fmt.Sprintf("%s: the template %s is not in the repository, and Azure Pipelines refuses the run", ref.at(), name), nil
	}
	return nil, fmt.Sprintf("%s: the template %s is not sent; add %s to templates", ref.at(), name, name), nil
}

// ownRepository is the path of the template written, and whether it is in
// the pipeline's own repository: a path alone, or one followed by @self,
// which names the repository the pipeline is in; any other @alias names
// a repository resource ("Use other repositories" in Azure's Templates
// page).
func ownRepository(written string) (string, bool) {
	p, alias, found := strings.Cut(written, "@")
	return p, !found || alias == "self"
}

// templateName is the repository path of a template written in a file of
// the directory dir: from the top for a path that starts with /, else from
// dir ("Reference template paths" in Azure's Templates page).
func templateName(dir, written string) (string, error) {
	if rest, ok := strings.CutPrefix(written, "/"); ok {
		dir, written = ".", rest
	}
	return sent.Name(dir, written)
}

// list is the items of the list n, the value of keyword in its mapping,
// with each template: item replaced by the items of the template's own
// keyword, nested at depth. A list a template expression writes is one
// opaque entry, and so is an item that is a template expression: a key
// such as ${{ if ... }}: or ${{ each ... }}:, or a scalar such as
// ${{ parameters.steps }}, which inserts the items its value holds.
func (l *loader) list(n *node, keyword string, depth int) ([]entry, error) {
	return l.items(n, keyword, depth, l.list)
}

// items is list's work, with read the reader of an inserted template's
// keyword: list for stages, jobs and steps, vars for variables, whose
// template may write either form.
func (l *loader) items(n *node, keyword string, depth int, read func(*node, string, int) ([]entry, error)) ([]entry, error) {
	switch {
	case n == nil:
		return nil, nil
	case n.kind == scalarNode && strings.Contains(n.text, "${{"):
		return []entry{opaque(fmt.Sprintf("%s: %s is the template expression %s, which decides its items", n.at(), keyword, q(n.text)))}, nil
	case n.kind != sequenceNode:
		return nil, fmt.Errorf("%s: %s is %s, where Azure Pipelines reads a list", n.at(), keyword, shapes[n.kind])
	}
	var out []entry
	for _, item := range n.vals {
		got, err := l.item(item, keyword, depth, read)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// item is the entries one item of a list of keyword stands for.
func (l *loader) item(item *node, keyword string, depth int, read func(*node, string, int) ([]entry, error)) ([]entry, error) {
	if err := l.spend(item); err != nil {
		return nil, err
	}
	if k := item.expression(); k != nil {
		return []entry{opaque(fmt.Sprintf("%s: the template expression %s decides items of %s", k.at(), q(k.text), keyword))}, nil
	}
	if item.kind == scalarNode && strings.Contains(item.text, "${{") {
		return []entry{opaque(fmt.Sprintf("%s: the template expression %s inserts items of %s", item.at(), q(item.text), keyword))}, nil
	}
	ref := item.get("template")
	if ref == nil {
		if item.kind != mappingNode {
			return nil, fmt.Errorf("%s: an item of %s is %s, where Azure Pipelines reads a mapping", item.at(), keyword, shapes[item.kind])
		}
		return []entry{{n: item}}, nil
	}
	return l.insert(ref, keyword, depth, read)
}

// insert is the entries of keyword in the template ref names, read by
// read one level deeper, or one opaque entry when errata cannot read the
// template or a template expression decides its keys.
func (l *loader) insert(ref *node, keyword string, depth int, read func(*node, string, int) ([]entry, error)) ([]entry, error) {
	if depth >= maxNested {
		return nil, fmt.Errorf("%s: templates nest more than %d levels, which Azure Pipelines refuses", ref.at(), maxNested)
	}
	root, why, err := l.template(ref)
	if root == nil {
		return []entry{opaque(why)}, err
	}
	if k := root.expression(); k != nil {
		return []entry{opaque(fmt.Sprintf("%s: the template expression %s decides the template's keys", k.at(), q(k.text)))}, nil
	}
	body := root.get(keyword)
	if body == nil {
		return nil, fmt.Errorf("%s: the template %s holds no %s, which Azure Pipelines inserts here", ref.at(), root.file, keyword)
	}
	return read(body, keyword, depth+1)
}

// vars is the entries of a variables: value n, in either form Azure
// Pipelines reads: a mapping of names to values, or a list of name and
// value, group and template items, a template's variables in its place.
// Each entry is a mapping that holds name and value, or group; a mapping
// form's pair is made one.
func (l *loader) vars(n *node, keyword string, depth int) ([]entry, error) {
	if n == nil || n.kind != mappingNode {
		out, err := l.items(n, keyword, depth, l.vars)
		if err == nil {
			err = checkVariables(out)
		}
		return out, err
	}
	var out []entry
	for i, k := range n.keys {
		if err := l.spend(k); err != nil {
			return nil, err
		}
		if strings.Contains(k.text, "${{") {
			out = append(out, opaque(fmt.Sprintf("%s: the template expression %s decides variables", k.at(), q(k.text))))
			continue
		}
		pair := &node{kind: mappingNode, file: k.file, line: k.line, keys: []*node{{kind: scalarNode, text: "name"}, {kind: scalarNode, text: "value"}},
			vals: []*node{k, n.vals[i]}, index: map[string]int{"name": 0, "value": 1}}
		out = append(out, entry{n: pair})
	}
	return out, nil
}

// errNoBody is the error of a pipeline that holds no stages, jobs or steps.
var errNoBody = errors.New("holds no stages, jobs, steps or extends, one of which a pipeline holds")
