// Package gitops is the gitops extractor: one field of the Argo CD and Flux
// resources of manifest files, each object selected by its kind, namespace
// and name. The fields are the ones a rule over a GitOps repository
// compares: a source's URL, its revision, a chart and its version, a path,
// a destination, sync options and an interval, read where each kind writes
// them (core/gitopsres). It reads the files as they are written: it runs
// neither argocd nor flux, renders nothing and fetches nothing a source
// names. A value a template computes, a placeholder of an ApplicationSet
// that no list element fills, and a ${var} Flux substitutes, are not
// literal.
package gitops

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
)

// Spec reads Field in every object of the file, or the files, that Object
// selects.
type Spec struct {
	core.Where
	Object Object `json:"object"`
	Field  string `json:"field"`
}

// Object selects GitOps objects: Kind always, one of the kinds
// core/gitopsres reads, and Namespace and Name each when it is set.
// Namespace matches the object's metadata.namespace, or default for an
// object that writes none; left out, it matches every namespace.
type Object struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
}

// kindKey is the kind's key.
const kindKey = "gitops"

// Kind is the gitops kind, which a rule writes under the key gitops.
var Kind = core.Kind[Spec]{Key: kindKey, Place: Place, Resolve: Resolve, Describe: Describe}

// Place is s with only what decides where it reads: its where part as
// core.Where.Place writes it.
func Place(s Spec) Spec {
	s.Where = s.Place()
	return s
}

// Resolve is s with its max_bytes written out and its files copied, for
// errata list.
func Resolve(s Spec) Spec {
	s.Where = s.Resolved()
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, since a template computes what its tags hold and an
// ApplicationSet's generators fill its placeholders.
func Describe(Spec) check.Description {
	return check.Description{Label: kindKey, NotLiteral: true}
}

// maxName is the longest namespace or name that loads, in bytes.
// Kubernetes allows none over 253, so the bound refuses no real one and
// keeps each comparison a constant cost.
const maxName = 1024

// Build checks s and returns its extractor, which parses a .json file with
// p.JSON and any other with p.YAML: of File, or a core.FileSet of one for
// each file Files names.
func Build(s Spec, p core.Parsers) (check.Extractor, error) {
	if err := checkSpec(s); err != nil {
		return nil, err
	}
	return core.BuildOneOrSet(kindKey, s.Where, func(src core.Source, inSet bool) (core.FileReader, error) {
		return extractor{Source: src, spec: s, parsers: p, inSet: inSet, valueLimit: core.MaxValues}, nil
	})
}

// checkSpec refuses a kind errata does not read, a field the kind does not
// write, and a namespace or name over maxName bytes.
func checkSpec(s Spec) error {
	for _, f := range []struct{ what, v string }{{"object.namespace", s.Object.Namespace}, {"object.name", s.Object.Name}} {
		if len(f.v) > maxName {
			return fmt.Errorf("gitops: %s %s is %d bytes long, over the limit of %d", f.what, core.Quote(f.v), len(f.v), maxName)
		}
	}
	fields := gitopsres.Fields(s.Object.Kind)
	switch {
	case s.Object.Kind == "":
		return errors.New("gitops: object.kind is required; write the kind of the objects to read, such as Application or HelmRelease")
	case fields == nil:
		return fmt.Errorf("gitops: object.kind %s is no kind errata reads; it reads %s", core.Quote(s.Object.Kind), strings.Join(gitopsres.Kinds(), ", "))
	case s.Field == "":
		return fmt.Errorf("gitops: field is required; a %s writes %s", s.Object.Kind, strings.Join(fields, ", "))
	case !slices.Contains(fields, s.Field):
		return fmt.Errorf("gitops: a %s writes no field %s; it writes %s", s.Object.Kind, core.Quote(s.Field), strings.Join(fields, ", "))
	}
	return nil
}
