package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin"
)

// stepFormats are the formats of an embedded step errata reads itself,
// with the format left out, which core refuses with its own message.
var stepFormats = []string{"", "yaml", "json", "toml"}

// stepSpec is an embedded step of a built in kind's entry whose format is
// a plugin's kind (ADR 0040): its place in the config, at, the built in
// kind's key, the step's index and format, its path when a string, its
// keys but format as written, and once the plugin has built it, the
// reader of its strings.
type stepSpec struct {
	at     string
	key    string
	index  int
	format string
	path   string
	fields map[string]json.RawMessage
	reader core.StringReader
}

// steps reads each embedded step of raw, the entry of the built in kind
// key of extractor name in check i, whose rule is id, that names a
// format errata does not read and a plugin could: one in a step before the
// last, or of a plugin the lock does not pin, is refused with the reason;
// any other is decoded by the plugin's kind and goes to its build request.
// A format that is no plugin's name is left to core, which refuses it as
// a format errata does not read, naming yaml, json and toml, and so is an
// entry that is no object or whose embedded is no list of objects, which
// the kind's decode refuses.
func (r *pluginReader) steps(i int, id, name, key string, raw json.RawMessage) {
	var e struct {
		Embedded []map[string]json.RawMessage `json:"embedded"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	for k, step := range e.Embedded {
		var format string
		if json.Unmarshal(step["format"], &format) != nil || slices.Contains(stepFormats, format) || plugin.CheckName(format) != nil {
			continue
		}
		at := fmt.Sprintf("extract.%s.%s.embedded[%d]", name, key, k)
		st := &stepSpec{at: at, key: key, index: k, format: format, fields: maps.Clone(step)}
		delete(st.fields, "format")
		_ = json.Unmarshal(step["path"], &st.path)
		ps := r.stepSpec(id, at, st, k == len(e.Embedded)-1, stepNode(entryNode(r.first, i, name, key), k))
		ps.step = st
		r.add(i, name, ps)
	}
}

// nearStepFormat is the first of yaml, json and toml that format is one
// edit from, a byte left out, added or changed, as yml is from yaml, or ""
// when it is none of them.
func nearStepFormat(format string) string {
	for _, f := range stepFormats[1:] {
		if oneEdit(format, f) {
			return f
		}
	}
	return ""
}

// oneEdit is whether a, which is not b, becomes b by leaving out, adding
// or changing one byte: past their common start, the rest of the shorter
// is the rest of the longer after one byte, or for two of one length,
// both rests after one byte are the same.
func oneEdit(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	switch {
	case i == len(a):
		return len(b) == len(a)+1
	case len(a) == len(b):
		return a[i+1:] == b[i+1:]
	}
	return a[i:] == b[i+1:]
}

// stepSpec decodes st, the step at at, as an entry of the kind of its
// format, whose node n is the step's in the config's document, nil when
// the document does not hold it where it can be placed. last says it is
// the last step. A format no pinned plugin reads that is one edit from
// yaml, json or toml, such as yml, may be a typo of one of them or a
// plugin to install, such as errata's own jsonl, so its refusal names
// both, in any step.
func (r *pluginReader) stepSpec(id, at string, st *stepSpec, last bool, n *yaml.Node) pluginSpec {
	near := nearStepFormat(st.format)
	switch {
	case near != "" && !r.set.Has(st.format):
		return pluginSpec{err: fmt.Errorf("%s: format %s is not yaml, json or toml, and %s, or write %s if that is the format meant", at, st.format, plugin.NotPinned(st.format), near)}
	case !last:
		return pluginSpec{err: core.PluginStepNotLast(at, st.format)}
	case !r.set.Has(st.format):
		return pluginSpec{err: fmt.Errorf("%s: format %s is not yaml, json or toml, and %s", at, st.format, plugin.NotPinned(st.format))}
	}
	kind := r.set.Kind(r.ctx, st.format)
	raw, _ := json.Marshal(st.fields) // raw JSON members, which marshal
	if kind.Spec.Kind() == reflect.Struct && n != nil {
		var err error
		raw, err = pluginJSON(withoutKey(n, "format"), kind.Spec, at)
		if err != nil {
			return pluginSpec{kind: kind, err: err}
		}
	}
	spec, err := kind.Decode(raw)
	if err != nil {
		return pluginSpec{kind: kind, err: fmt.Errorf("%s: %w", at, err)}
	}
	spec = kind.ForRule(spec, id)
	r.built = append(r.built, spec)
	return pluginSpec{kind: kind, spec: spec}
}

// stepNode is step k of the embedded list of n, a built in kind's entry in
// the config's document, or nil.
func stepNode(n *yaml.Node, k int) *yaml.Node {
	if n == nil {
		return nil
	}
	seq := valueOf(n, "embedded")
	if seq == nil {
		return nil
	}
	if seq = resolve(seq); seq.Kind != yaml.SequenceNode || k >= len(seq.Content) {
		return nil
	}
	return seq.Content[k]
}

// withoutKey is a mapping of the pairs of n, merges brought in, but the
// one of key.
func withoutKey(n *yaml.Node, key string) *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: n.Line, Column: n.Column}
	for _, p := range pairs(n, nil) {
		if p.key.Value != key {
			out.Content = append(out.Content, p.key, p.value)
		}
	}
	return out
}

// readSteps gives each step the plugins built its reader, or the refusal
// of its entry at the step's place, which refuses the check.
func (p pluginSpecs) readSteps() {
	for _, e := range p {
		for _, specs := range e {
			for j := range specs {
				s := &specs[j]
				if s.step != nil && s.err == nil {
					if s.step.reader, s.err = plugin.StringReader(s.spec); s.err != nil {
						s.err = fmt.Errorf("%s: %w", s.step.at, s.err)
					}
				}
			}
		}
	}
}

// stripStep is raw, a built in kind's entry, with its step k cut down to
// its format: the step's other keys are the plugin's, which the kind's
// decode of a step refuses, and its reader is set once the check decodes
// (addTo).
func stripStep(raw json.RawMessage, k int, format string) json.RawMessage {
	var spec map[string]json.RawMessage
	var steps []json.RawMessage
	if json.Unmarshal(raw, &spec) != nil || json.Unmarshal(spec["embedded"], &steps) != nil || k >= len(steps) {
		return raw
	}
	steps[k], _ = json.Marshal(map[string]string{"format": format})
	spec["embedded"], _ = json.Marshal(steps)
	out, err := json.Marshal(spec)
	if err != nil {
		return raw
	}
	return out
}

// embedded is st as the step the check's extractor reads.
func (st *stepSpec) embedded() core.Embedded {
	return core.PluginStep(st.format, st.path, st.fields, st.reader)
}
