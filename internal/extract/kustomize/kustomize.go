// Package kustomize is the kustomize extractor: the value kustomize build
// gives one field, worked out from a kustomization file and the
// kustomization files of the local resources and components it names, in
// the order kustomize api v0.21 accumulates them. It reads an image's
// newName, newTag or digest, the namespace, the name prefix, a key of a
// ConfigMap a generator makes, from its literals and env files, and the
// version of a helmCharts entry. It reads no manifest and renders nothing:
// the objects kustomize build renders are the provider's (#16). It runs no
// kustomize or helm binary and fetches no remote resource; a step it does
// not read, such as a patch, makes a value it may change not literal.
package kustomize

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec reads one field, which Read names by its key in a kustomization
// file, in File and the kustomization files below it. Name selects the
// image, the generator or the chart; Field is the image's field and Key
// the generator's key.
type Spec struct {
	core.OneFile
	Read  string `json:"read"`
	Name  string `json:"name,omitempty"`
	Field string `json:"field,omitempty"`
	Key   string `json:"key,omitempty"`
}

// The fields Read names.
const (
	readImages    = "images"
	readNamespace = "namespace"
	readPrefix    = "namePrefix"
	readConfigMap = "configMapGenerator"
	readCharts    = "helmCharts"
)

// takes is which selectors a read needs: each one it takes is required,
// and each other one is refused.
type takes struct{ name, field, key bool }

// readKind is a field Read may name and the selectors it takes.
type readKind struct {
	read  string
	takes takes
}

// reads are the fields Read may name, in the order a message lists them.
var reads = []readKind{
	{readImages, takes{name: true, field: true}},
	{readNamespace, takes{}},
	{readPrefix, takes{}},
	{readConfigMap, takes{name: true, key: true}},
	{readCharts, takes{name: true}},
}

// imageFields are the fields of an images entry a rule may read.
var imageFields = []string{"newName", "newTag", "digest"}

// kindKey is the kind's key.
const kindKey = "kustomize"

// Kind is the kustomize kind, which a rule writes under the key kustomize.
var Kind = core.Kind[Spec]{Key: kindKey, Place: Place, Resolve: Resolve, Describe: Describe}

// Place is s with only what decides where it reads: its file cleaned.
func Place(s Spec) Spec {
	s.OneFile = s.Place()
	return s
}

// Resolve is s with its max_bytes written out, for errata list.
func Resolve(s Spec) Spec {
	s.OneFile = s.Resolved()
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, since a template computes what its tags hold, YAML may retype a
// plain scalar, helm resolves a version range, and a patch errata does not
// read may change a value.
func Describe(Spec) check.Description {
	return check.Description{Label: kindKey, NotLiteral: true}
}

// maxName is the longest name, field or key that loads, in bytes. An image
// reference, a ConfigMap key and a chart name are each far shorter, so the
// bound refuses no real one and keeps each comparison a constant cost.
const maxName = 1024

// Build checks s and returns its extractor, which parses each
// kustomization file with p.Noted.
func Build(s Spec, p core.Parsers) (check.Extractor, error) {
	if err := checkSpec(s); err != nil {
		return nil, err
	}
	src, err := s.Check(kindKey)
	if err != nil {
		return nil, err
	}
	return extractor{Source: src, spec: s, parse: p.Noted}, nil
}

// checkSpec refuses a selector over maxName bytes, a read no field names,
// a selector the read needs and the spec leaves out or one it does not
// take, and an image field kustomize does not set.
func checkSpec(s Spec) error {
	for _, f := range []struct{ what, v string }{{"read", s.Read}, {"name", s.Name}, {"field", s.Field}, {"key", s.Key}} {
		if len(f.v) > maxName {
			return fmt.Errorf("kustomize: %s %s is %d bytes long, over the limit of %d", f.what, core.Quote(f.v), len(f.v), maxName)
		}
	}
	i := slices.IndexFunc(reads, func(r readKind) bool { return r.read == s.Read })
	if i < 0 {
		return fmt.Errorf("kustomize: read is %s; write one of %s", core.Quote(s.Read), readNames())
	}
	t := reads[i].takes
	err := errors.Join(selector(s.Read, "name", s.Name, t.name), selector(s.Read, "field", s.Field, t.field), selector(s.Read, "key", s.Key, t.key))
	if err == nil && t.field && !slices.Contains(imageFields, s.Field) {
		return fmt.Errorf("kustomize: field is %s; an image's fields are %s", core.Quote(s.Field), strings.Join(imageFields, ", "))
	}
	return err
}

// readNames are the fields read may name, for a message.
func readNames() string {
	names := make([]string, len(reads))
	for i, r := range reads {
		names[i] = r.read
	}
	return strings.Join(names, ", ")
}

// selector refuses the selector what, of value v, when read takes it and
// v is empty, or does not take it and v is set.
func selector(read, what, v string, taken bool) error {
	switch {
	case taken && v == "":
		return fmt.Errorf("kustomize: read: %s needs %s", read, what)
	case !taken && v != "":
		return fmt.Errorf("kustomize: read: %s takes no %s", read, what)
	}
	return nil
}
