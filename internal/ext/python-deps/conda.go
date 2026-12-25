package pythondeps

import (
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/pep508"
)

// readEnvironment reads the ranges a conda environment file gives the
// package, as conda's EnvironmentYaml reads its dependencies: each string
// is a match spec (matchspec.go), and a mapping's pip list holds pip's
// requirements, of which conda keeps the last mapping's, as its
// Dependencies.update does. Any other item conda refuses.
func readEnvironment(rd *reading, data []byte) error {
	t, err := rd.yamlTree(data)
	if err != nil {
		return err
	}
	deps, err := condaList(t.Member("dependencies"), "dependencies")
	if err != nil {
		return err
	}
	var pip *core.Node
	for _, item := range deps {
		if item.Shape == core.Mapping {
			if p := item.Member("pip"); p != nil {
				pip = p
			}
			continue
		}
		if err := condaDependency(rd, item); err != nil {
			return err
		}
	}
	return pipList(rd, pip)
}

// condaList is the items of the list n, none for a key absent or null,
// or the refusal of anything else, which conda refuses. what names n.
func condaList(n *core.Node, what string) ([]*core.Node, error) {
	switch {
	case n == nil || n.Shape == core.Scalar && n.Type == core.TypeNull:
		return nil, nil
	case n.Shape != core.Sequence:
		return nil, core.LineError(n.Line, "%s is %s, not a list, which conda refuses", what, shapeOf(n))
	}
	return n.Items, nil
}

// condaDependency adds the version of the match spec item when it names
// the package.
func condaDependency(rd *reading, item *core.Node) error {
	s, err := str(item, "a dependency")
	if err != nil {
		return err
	}
	channel, name, rest := matchSpec(s)
	if !rd.s.is(name) {
		return nil
	}
	if f, ok := condaFound(rest, channel, item.Line); ok {
		return rd.add(f)
	}
	return nil
}

// pipList adds the range of each of pip's requirements in the list n,
// which conda hands pip as the lines of a requirements file.
func pipList(rd *reading, n *core.Node) error {
	items, err := condaList(n, "pip")
	if err != nil {
		return err
	}
	for _, item := range items {
		s, err := str(item, "a pip requirement")
		if err != nil {
			return err
		}
		if err := pipLine(rd, s, item.Line); err != nil {
			return err
		}
	}
	return nil
}

// pipLine adds the range of s, one line of a pip requirements file, at
// line, when it names the package: none for an option, such as -r or -e,
// past a comment and the options after the requirement, as pip's req_file
// reads a line. A URL names no version and is not literal, and so is a
// range with a ${VAR}, which pip takes from the environment.
func pipLine(rd *reading, s string, line int) error {
	s = strings.TrimSpace(s)
	if i := pep508.CommentAt(s); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if s == "" || s[0] == '-' {
		return nil
	}
	if i := pep508.OptionAt(s); i >= 0 {
		s = s[:i]
	}
	r := pep508.Parse(s)
	switch {
	case r.Name == "" || !rd.s.is(r.Name):
		return nil
	case r.HasURL:
		return rd.add(found{text: r.URL, line: line, notLiteral: true})
	case r.Spec == "":
		return nil
	}
	return rd.add(found{text: r.Spec, line: line, notLiteral: strings.Contains(r.Spec, "${")})
}
