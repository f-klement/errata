package clusterconfig

import (
	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
)

// k3s reads registries.yaml as rancher/wharfie v0.7.1 does
// (registries.GetPrivateRegistries): its first document, loaded with
// goyaml.v2 into a struct whose mirrors map each registry to the list of
// its endpoints. goyaml.v2 passes over a key the struct does not name, at
// any depth, so a registry written at the top, or endpoints misspelt
// endpoint, configures nothing and k3s says nothing.

// registriesValues is the endpoints of each registry mirror t states.
func registriesValues(_ spec, t *tree) ([]check.Value, string, error) {
	if len(t.docs) == 0 || yaml11.FirstDocumentEmpty(t.data) {
		return nil, t.file + " is empty; k3s configures no mirror", nil
	}
	vs, err := mirrors(t, t.docs[0], false)
	return vs, "", err
}

// mirrors is the endpoints of each mirror of top, a registries.yaml
// document of t, each under its registry's name. A value of another shape
// than the struct's field is an error: goyaml.v2 refuses it, and k3s with
// it. viaJSON reads the document as k3d reads registries.config, with
// sigs.k8s.io/yaml into the struct's JSON fields: a field's name in any
// case, which the plugin refuses, since encoding/json takes the last of
// two, and an endpoint that YAML 1.1 reads as no string refused as JSON
// is.
func mirrors(t *tree, top *core.Node, viaJSON bool) ([]check.Value, error) {
	if top.Shape != core.Mapping {
		return nil, t.shapeError(top, "the document", "k3s reads a mapping and refuses the file")
	}
	r := mirrorReader{t: t, viaJSON: viaJSON}
	ms, err := r.field(top, "mirrors")
	if err != nil || !present(ms) {
		return nil, err
	}
	if ms.Shape != core.Mapping {
		return nil, t.shapeError(ms, "mirrors", "k3s reads a mapping of registries and refuses the file")
	}
	var out []check.Value
	for i, name := range ms.Keys {
		got, err := r.mirror(name, ms.Vals[i])
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// mirrorReader reads the mirrors of a registries.yaml of t, as k3d reads
// one when viaJSON is set (mirrors).
type mirrorReader struct {
	t       *tree
	viaJSON bool
}

// field is n's member name, as the reader's loader finds it.
func (r mirrorReader) field(n *core.Node, name string) (*core.Node, error) {
	if r.viaJSON {
		return k3dMember(r.t, n, name)
	}
	return n.Member(name), nil
}

// mirror is the endpoints of m, the mirror of the registry name.
func (r mirrorReader) mirror(name string, m *core.Node) ([]check.Value, error) {
	t := r.t
	if !present(m) {
		return nil, nil
	}
	if m.Shape != core.Mapping {
		return nil, t.shapeError(m, "the mirror "+core.Quote(name), "k3s reads a mapping and refuses the file")
	}
	eps, err := r.field(m, "endpoint")
	if err != nil || !present(eps) {
		return nil, err
	}
	if eps.Shape != core.Sequence {
		return nil, t.shapeError(eps, "the endpoint of "+core.Quote(name), "k3s reads a list and refuses the file")
	}
	var out []check.Value
	for _, ep := range eps.Items {
		if ep.Shape != core.Scalar {
			return nil, t.shapeError(ep, "an endpoint of "+core.Quote(name), "k3s reads a string and refuses the file")
		}
		v := t.value(ep, ep.Text, r.viaJSON)
		v.NotLiteral = v.NotLiteral || !keyKept(name)
		out = append(out, keyed(v, name))
	}
	return out, nil
}

// keyKept reports whether goyaml.v2 keeps the key name as written when it
// loads it into a map of strings: a key it reads as a number or a bool,
// such as 1.5 or on, it loads as that value's text, which may differ.
func keyKept(name string) bool {
	kept, ok := yaml11.String(name)
	return kept || !ok
}
