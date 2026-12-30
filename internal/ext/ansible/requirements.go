package ansible

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A requirements file as ansible-galaxy 2.21 reads one
// (GalaxyCLI._parse_requirements_file): a mapping of collections and roles,
// or, in the older form, a list of roles. A collection is its name, or a
// mapping of name, version, source and type, read as the file writes them.
// A role is read as RoleRequirement.role_yaml_parse reads it: a string
// "src[,version[,name]]", a mapping with role (the older form), or a
// mapping with src, whose name, when the file leaves it out, ansible-galaxy
// makes from src, and whose scm it takes from a git+ before src. A role
// that includes another file is read by no one but ansible-galaxy, so the
// entry is unknown.

// reqValue is one key of a requirement, with its line.
type reqValue struct {
	value
	set bool
}

// requirement is one collection or role of the file, by key.
type requirement map[string]reqValue

// readRequirements answers s from f, a requirements file.
func (s spec) readRequirements(f wire.File) ([]wire.Value, string, error) {
	d, err := parseYAML(f, galaxyTag, "ansible-galaxy's safe loader")
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", f.Path, err)
	}
	reqs, err := s.requirements(d)
	if err != nil {
		return nil, "", err
	}
	what, name := "collection", s.collection
	if s.role != "" {
		what, name = "role", s.role
	}
	var out []wire.Value
	named := false
	for _, r := range reqs {
		if r["name"].text != name || !r["name"].set {
			continue
		}
		named = true
		if v := r[s.key]; v.set {
			text, key := v.text, s.key
			out = append(out, wire.Value{Text: &text, File: v.file, Line: v.line, NotLiteral: v.notLiteral, Key: &key})
		}
	}
	if !named {
		return nil, fmt.Sprintf("%s names no %s %s", f.Path, what, strconv.Quote(name)), nil
	}
	return out, fmt.Sprintf("the %s %s sets no %s in %s", what, strconv.Quote(name), s.key, f.Path), nil
}

// requirements are the collections or the roles of d, as s reads them.
func (s spec) requirements(d *yamlDoc) ([]requirement, error) {
	root := d.root
	switch {
	case root == nil:
		return nil, nil
	case root.Shape == core.Sequence && s.role != "":
		return roles(d, root)
	case root.Shape == core.Sequence:
		return nil, nil
	case root.Shape != core.Mapping:
		return nil, fmt.Errorf("%s: is neither a list nor a mapping, which ansible-galaxy refuses", d.where(root.Line))
	}
	list, err := s.listOf(d, root)
	if err != nil || list == nil {
		return nil, err
	}
	if s.role != "" {
		return roles(d, list)
	}
	return collections(d, list)
}

// listOf is the list of roles or collections root, the file's mapping,
// holds for s, nil for none.
func (s spec) listOf(d *yamlDoc, root *core.Node) (*core.Node, error) {
	for _, k := range root.Keys {
		if k != "roles" && k != "collections" {
			return nil, fmt.Errorf("%s: has the key %s, and ansible-galaxy takes only roles and collections", d.where(root.Field[k].LineOfKey()), strconv.Quote(k))
		}
	}
	list := root.Field["collections"]
	if s.role != "" {
		list = root.Field["roles"]
	}
	switch {
	case d.null(list):
		return nil, nil
	case list.Shape != core.Sequence:
		return nil, fmt.Errorf("%s: is no list, which ansible-galaxy reads it as", d.where(list.Line))
	}
	return list, nil
}

// collections are the collections of list, each read as the file writes
// it.
func collections(d *yamlDoc, list *core.Node) ([]requirement, error) {
	out := make([]requirement, 0, len(list.Items))
	for _, it := range list.Items {
		r := requirement{}
		switch it.Shape {
		case core.Mapping:
			for _, k := range collectionKeys {
				if n := it.Field[k]; n != nil {
					r[k] = reqValue{value: reqScalar(d, n), set: true}
				}
			}
		case core.Scalar:
			r["name"] = reqValue{value: reqScalar(d, it), set: true}
		default:
			return nil, fmt.Errorf("%s: a collection is a name or a mapping, which ansible-galaxy reads it as", d.where(it.Line))
		}
		out = append(out, r)
	}
	return out, nil
}

// reqScalar is the value of n, a key of a requirement: literal when
// ansible-galaxy reads a string the file writes, since it reads no
// template; a number, such as the version 1.10, which YAML 1.1 reads as
// 1.1, is not.
func reqScalar(d *yamlDoc, n *core.Node) value {
	v := d.value(n)
	v.notLiteral = !d.str(n)
	return v
}

// roles are the roles of list, each read as role_yaml_parse reads it.
func roles(d *yamlDoc, list *core.Node) ([]requirement, error) {
	out := make([]requirement, 0, len(list.Items))
	for _, it := range list.Items {
		r, err := role(d, it)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// role is one role of a requirements file.
func role(d *yamlDoc, n *core.Node) (requirement, error) {
	switch {
	case d.str(n) && strings.Contains(n.Text, "include"):
		return nil, fmt.Errorf("%s: the role %s holds include, which ansible-galaxy reads as a role that includes another file and refuses", d.where(n.Line), strconv.Quote(n.Text))
	case d.str(n):
		return stringRole(d, n)
	case n.Shape != core.Mapping:
		return nil, fmt.Errorf("%s: a role is a string or a mapping, which ansible-galaxy reads it as", d.where(n.Line))
	case n.Field["include"] != nil:
		return nil, fmt.Errorf("%s: the role includes another requirements file, which errata does not read", d.where(n.Line))
	}
	return mappingRole(d, n)
}

// stringRole reads a role written "src[,version[,name]]".
func stringRole(d *yamlDoc, n *core.Node) (requirement, error) {
	at := value{file: d.file, line: n.Line, scalar: true}
	parts := []string{n.Text}
	if strings.Contains(n.Text, ",") {
		parts = strings.SplitN(strings.TrimSpace(n.Text), ",", 3)
		if strings.Count(n.Text, ",") > 2 {
			return nil, fmt.Errorf("%s: the role %s has more than two commas, which ansible-galaxy refuses", d.where(n.Line), strconv.Quote(n.Text))
		}
	}
	r := requirement{}
	set := func(k, text string) { v := at; v.text = text; r[k] = reqValue{value: v, set: true} }
	src := parts[0]
	if len(parts) > 1 {
		set("version", parts[1])
	}
	if len(parts) > 2 {
		set("name", parts[2])
	} else {
		set("name", roleName(src))
	}
	if scm, rest, ok := strings.Cut(src, "+"); ok {
		set("scm", scm)
		src = rest
	}
	set("src", src)
	return r, nil
}

// mappingRole reads a role written as a mapping.
func mappingRole(d *yamlDoc, n *core.Node) (requirement, error) {
	r := requirement{}
	for _, k := range []string{"name", "src", "version", "scm"} {
		if v := n.Field[k]; v != nil {
			r[k] = reqValue{value: reqScalar(d, v), set: true}
		}
	}
	if old := n.Field["role"]; old != nil {
		if strings.Contains(old.Text, ",") {
			return nil, fmt.Errorf("%s: an older role %s holds a comma, which ansible-galaxy refuses", d.where(old.Line), strconv.Quote(old.Text))
		}
		r["name"] = reqValue{value: reqScalar(d, old), set: true}
		return r, nil
	}
	if src, ok := r["src"]; ok {
		if err := r.fromSrc(d, n.Field["src"], src); err != nil {
			return nil, err
		}
	}
	if !r["name"].set && !r["src"].set {
		return nil, fmt.Errorf("%s: the role sets neither name nor src, which ansible-galaxy refuses", d.where(n.Line))
	}
	return r, nil
}

// fromSrc reads what role_yaml_parse makes of a mapping's src: a GitHub
// URL over http with no + becomes git+ and the URL; a + splits the scm off
// src; and the name, when the mapping has none, is made from src.
func (r requirement) fromSrc(d *yamlDoc, n *core.Node, src reqValue) error {
	if !d.str(n) {
		return errors.New(d.where(n.Line) + ": the role's src is no string, which ansible-galaxy refuses")
	}
	text := src.text
	if strings.Contains(text, "github.com") && strings.Contains(text, "http") && !strings.Contains(text, "+") && !strings.HasSuffix(text, ".tar.gz") {
		text = "git+" + text
	}
	if strings.Count(text, "+") > 1 {
		return errors.New(d.where(n.Line) + ": the role's src holds more than one +, which ansible-galaxy refuses")
	}
	if scm, rest, ok := strings.Cut(text, "+"); ok {
		v := src
		v.text = scm
		r["scm"] = v
		text = rest
	}
	src.text = text
	r["src"] = src
	if !r["name"].set {
		v := src
		v.text = roleName(text)
		r["name"] = v
	}
	return nil
}

// roleName is the name ansible-galaxy makes of a role's src
// (repo_url_to_role_name): src itself unless it holds :// or @, else its
// last path name without .git or .tar.gz and anything after a comma.
func roleName(src string) string {
	if !strings.Contains(src, "://") && !strings.Contains(src, "@") {
		return src
	}
	name := src[strings.LastIndex(src, "/")+1:]
	name = strings.TrimSuffix(name, ".git")
	name = strings.TrimSuffix(name, ".tar.gz")
	name, _, _ = strings.Cut(name, ",")
	return name
}
