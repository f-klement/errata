package dependency

import (
	"errors"
	"fmt"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
	"github.com/f-klement/errata/internal/extract/core/workload"
)

// errUnclaimed is a row's refusal of a file its pattern matches but whose
// content it does not read: the next row that matches the name reads it,
// and a file every row declines is a file errata does not read.
var errUnclaimed = errors.New("the file holds nothing the reader reads")

// errOtherObjects is errUnclaimed for a file of Kubernetes objects none of
// which is an Argo CD or Flux object (kubernetes). A glob's match of it
// holds no dependency, so a glob over a Flux tree of plain manifests
// loads; a file an entry names outright is still refused.
var errOtherObjects = fmt.Errorf("%w: it holds Kubernetes objects of other kinds", errUnclaimed)

// readGitOps reads the chart versions of the GitOps resources of a YAML
// manifest (gitopsres.Charts): the targetRevision of each source of an
// Argo CD Application or ApplicationSet that names the chart, and the
// version of a Flux HelmRelease or HelmChart of it. Each is a range, as
// both tools take a semver range there as readily as one version; a
// placeholder no list element fills, a template's tag, a variable Flux
// substitutes, a range other than one exact version and a text YAML 1.1
// reads as no string are not literal (Hit.NotLiteralIn). A manifest that
// holds no Argo CD or Flux object is errUnclaimed, or errOtherObjects when
// it holds Kubernetes objects, so a row after this one that matches its
// name reads it, and a values.yaml is refused rather than read as empty. A
// node the file only computes that may be an object, such as
// --- !Include apps.yaml, is refused (workload.Hidden).
func readGitOps(rd *reading, data []byte) error {
	docs, err := gitOpsDocuments(rd, data)
	if err != nil {
		return err
	}
	claimed := false
	for _, obj := range workload.Objects(docs) {
		claimed = claimed || gitopsres.KindOf(obj) != ""
		if err := gitOpsObject(rd, obj); err != nil {
			return err
		}
	}
	switch {
	case claimed:
		return nil
	case kubernetes(docs):
		return errOtherObjects
	}
	return errUnclaimed
}

// gitOpsDocuments parses data, a YAML manifest, into its documents. A
// file the yaml reader refuses, and one with a node it only computes that
// may be an object (workload.Hidden), is refused.
func gitOpsDocuments(rd *reading, data []byte) ([]*core.Node, error) {
	if rd.x.parsers.YAML == nil {
		return nil, core.LineError(1, "errata was built without the reader for %s", rd.r.name)
	}
	if err := rd.src.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, named{err}
	}
	docs, _, err := rd.x.parsers.YAML(data, 0)
	if err != nil {
		return nil, err
	}
	if err := workload.Hidden(docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// kubernetes reports whether docs are Kubernetes objects as kubectl takes
// them: at least one, each a mapping that writes a string apiVersion and
// kind. A null document, ~, is passed over, as kubectl passes it over;
// the yaml reader gives none for an empty one.
func kubernetes(docs []*core.Node) bool {
	n := 0
	for _, d := range docs {
		if null(d) {
			continue
		}
		if !writes(d, "apiVersion") || !writes(d, "kind") {
			return false
		}
		n++
	}
	return n > 0
}

// writes reports whether the mapping d writes a string other than "" under
// key.
func writes(d *core.Node, key string) bool {
	v := d.Member(key)
	return v != nil && v.Shape == core.Scalar && v.Type == core.TypeString && v.Text != ""
}

// null reports whether n is a null scalar, a null document.
func null(n *core.Node) bool { return n.Shape == core.Scalar && n.Type == core.TypeNull }

// gitOpsObject adds the versions obj gives each chart of the package's
// name, or of a name the file only computes, whose versions are then not
// literal.
func gitOpsObject(rd *reading, obj *core.Node) error {
	cs, err := gitopsres.Charts(obj)
	if err != nil {
		return err
	}
	section := gitopsres.KindOf(obj) + " " + core.Quote(gitopsres.Name(obj))
	for _, c := range cs {
		if !rd.is(c.Name) && !c.NameNotLiteral {
			continue
		}
		for _, h := range c.Versions {
			s, err := text(h.Node, h.At)
			if err != nil {
				return err
			}
			f := found{text: s, section: section + " " + h.At, role: Range, line: h.Node.Line}
			f.notLiteral = h.NotLiteralIn(true) || c.NameNotLiteral
			if err := rd.add(f); err != nil {
				return err
			}
		}
	}
	return nil
}
