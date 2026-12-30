package encrypted

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
	ej "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// parsers are the yaml and json kinds' parsers, which workload.Parse reads
// a manifest with, as the facade hands them to the k8s kind. The YAML one
// sets *typed to the first key of the file that sops would not load
// (sopsTyped), if there is one, for a SOPS file to refuse.
func parsers(typed **yaml.Key) core.Parsers {
	note := func(k yaml.Key) {
		if *typed == nil && sopsTyped(k) {
			*typed = &k
		}
	}
	return core.Parsers{
		YAML: func(data []byte, expanded int) ([]*core.Node, int, error) {
			return yaml.ParseKeyed(data, expanded, nil, note, nil)
		},
		JSON: ej.Parse,
	}
}

// sopsTyped reports whether sops refuses the key k: sops 3.13.3 loads a
// YAML file with yaml.v3 into values of any type and refuses a key that
// is no string, so a key yaml.v3 resolves to a null, a bool, a number or
// a time, such as a plain True, ~, 0x10, 1.10 or 2001-01-01, or one under
// those tags, makes it refuse the file, to encrypt and to decrypt, where
// errata's tree names the key by its text
// (internal/extract/yaml/testdata/keys/sops.tsv). Under any other tag
// yaml.v3 loads a key as a string, which sops reads: !!binary as its
// decoded bytes, as errata's tree names it, and a local tag such as
// !custom, or a tag yaml.v3 does not know, as its text. A merge key
// resolves to !!merge, and is the reader's to read.
func sopsTyped(k yaml.Key) bool { return sopsTypedTags[k.Resolved] }

// sopsTypedTags are the tags of the keys yaml.v3 loads as no string.
var sopsTypedTags = map[string]bool{"!!null": true, "!!bool": true, "!!int": true, "!!float": true, "!!timestamp": true}

// format is how a file is read, chosen by its name as sops chooses it.
type format int

const (
	tree   format = iota // YAML or JSON
	dotenv               // a name that ends in .env
	ini                  // a name that ends in .ini
)

// formatOf is the format of file, by the end of its name as sops chooses
// it: dotenv for .env, INI for .ini, and YAML or JSON for .yaml, .yml and
// .json. sops reads any other name as binary, which holds no keys, and the
// kind refuses it; a template that renders a manifest, such as
// deploy.yaml.j2, is such a name.
func formatOf(file string) (format, error) {
	switch {
	case strings.HasSuffix(file, ".env"):
		return dotenv, nil
	case strings.HasSuffix(file, ".ini"):
		return ini, nil
	case strings.HasSuffix(file, ".yaml"), strings.HasSuffix(file, ".yml"), strings.HasSuffix(file, ".json"):
		return tree, nil
	}
	return 0, fmt.Errorf("%s: the kind reads YAML (.yaml, .yml), JSON (.json), dotenv (.env) and INI (.ini) files, by their names as sops reads them, and sops reads this name as a binary file", file)
}

// source is one file as the kind reads it: its documents and, for a SOPS
// file, its metadata, read and checked, with every value its data holds
// encrypted marked not literal.
type source struct {
	file string
	data []byte
	docs []*core.Node
	sops *metadata
}

// reading is the values of one extract request, over its files in order.
// Its counts hold the values together to wire.MaxValues and max_bytes, and
// its spent shares the parse and filter work across the files, as a file
// set's files share it in the built in kinds.
type reading struct {
	s      spec
	limit  int64
	spent  *core.Spent
	out    []wire.Value
	values int
	bytes  int64
	found  bool // a file held a source of what the spec reads
}

// newReading is a reading of s with the request's max_bytes.
func newReading(s spec, maxBytes int64) *reading {
	return &reading{s: s, limit: maxBytes, spent: &core.Spent{}, out: []wire.Value{}}
}

// file adds the values f gives the spec.
func (r *reading) file(f wire.File) error {
	src, err := r.load(f)
	if err != nil {
		return err
	}
	vs, err := r.read(src)
	if err != nil {
		return err
	}
	for _, v := range vs {
		if err := r.add(v); err != nil {
			return err
		}
	}
	return nil
}

// load reads f by its format, or refuses it.
func (r *reading) load(f wire.File) (source, error) {
	fm, err := formatOf(f.Path)
	if err != nil {
		return source{}, err
	}
	if fm == tree {
		return r.loadTree(f)
	}
	if err := checkFlat(f.Path, f.Data, r.limit); err != nil {
		return source{}, err
	}
	if fm == dotenv {
		return loadDotenv(f)
	}
	return loadINI(f)
}

// loadTree reads a YAML or JSON file: a SOPS file when its first document
// is a mapping with a sops key, whose value is the metadata; sops removes
// that key from every document. Any other file is read as a manifest, each
// value that holds {{ not literal, and a SealedSecret's ciphertext hidden.
func (r *reading) loadTree(f wire.File) (source, error) {
	var typed *yaml.Key
	docs, err := workload.Parse(core.Source{File: f.Path, Limit: r.limit}, parsers(&typed), f.Data, r.spent)
	if err != nil {
		return source{}, err
	}
	src := source{file: f.Path, data: f.Data, docs: docs}
	if len(docs) == 0 || docs[0].Shape != core.Mapping || docs[0].Field["sops"] == nil {
		for _, d := range docs {
			markTemplated(d)
		}
		hideSealed(docs)
		return src, nil
	}
	if typed != nil {
		return source{}, fmt.Errorf("%s:%d: sops cannot load the file: the key %s is a %s to its YAML loader, yaml.v3, and sops refuses a key that is no string; quote it",
			f.Path, typed.Line, core.Quote(typed.Text), typed.Resolved)
	}
	meta := docs[0].Field["sops"]
	for _, d := range docs {
		drop(d, "sops")
	}
	return src.withMetadata(meta)
}

// withMetadata is src as a SOPS file whose metadata is meta: the metadata
// read and checked, and each value of the documents sops holds encrypted
// marked not literal.
func (src source) withMetadata(meta *core.Node) (source, error) {
	md, err := readMetadata(src.file, meta)
	if err != nil {
		return source{}, err
	}
	for _, d := range src.docs {
		if err := md.mark(src.file, d, nil); err != nil {
			return source{}, err
		}
	}
	src.sops = &md
	return src, nil
}

// drop removes key from the mapping n, if n is one that holds it.
func drop(n *core.Node, key string) {
	if n.Shape != core.Mapping || n.Field[key] == nil {
		return
	}
	delete(n.Field, key)
	for i, k := range n.Keys {
		if k == key {
			n.Keys = append(n.Keys[:i:i], n.Keys[i+1:]...)
			n.Vals = append(n.Vals[:i:i], n.Vals[i+1:]...)
			return
		}
	}
}

// loadDotenv reads a dotenv file: a SOPS file when a key starts with
// sops_, each such key a flattened path of the metadata, as sops reads it.
func loadDotenv(f wire.File) (source, error) {
	entries, err := readDotenv(f.Path, f.Data)
	if err != nil {
		return source{}, err
	}
	doc := mapping(1)
	var meta []entry
	for _, e := range entries {
		if k, ok := strings.CutPrefix(e.key, "sops_"); ok {
			meta = append(meta, entry{key: k, value: e.value, line: e.line})
			continue
		}
		put(doc, e.key, scalar(e.value, e.line))
	}
	src := source{file: f.Path, data: f.Data, docs: []*core.Node{doc}}
	if meta == nil {
		return src, nil
	}
	md, err := unflatten(f.Path, meta, false, meta[0].line)
	if err != nil {
		return source{}, err
	}
	return src.withMetadata(md)
}

// loadINI reads an INI file: a SOPS file when it has a section named sops,
// whose keys are flattened paths of the metadata, as sops reads it. Each
// other section is a mapping of the document, its keys mappings of text.
func loadINI(f wire.File) (source, error) {
	secs, err := readINI(f.Path, f.Data)
	if err != nil {
		return source{}, err
	}
	doc := mapping(1)
	var meta *section
	for i, s := range secs {
		if s.name == "sops" {
			meta = &secs[i]
			continue
		}
		m := mapping(s.line)
		for _, e := range s.entries {
			put(m, e.key, scalar(e.value, e.line))
		}
		put(doc, s.name, m)
	}
	src := source{file: f.Path, data: f.Data, docs: []*core.Node{doc}}
	if meta == nil {
		return src, nil
	}
	md, err := unflatten(f.Path, meta.entries, true, meta.line)
	if err != nil {
		return source{}, err
	}
	return src.withMetadata(md)
}

// read is the values src gives the spec's read.
func (r *reading) read(src source) ([]check.Value, error) {
	switch r.s.read {
	case readKeys:
		return r.keys(src)
	case readValues:
		return r.valuesOf(src)
	case readRecipients:
		return r.recipients(src), nil
	case readLastModified:
		return r.lastModified(src), nil
	case readScope:
		return r.scopes(src)
	case readSecretKeys:
		return r.secretKeys(src)
	}
	return r.secretRefs(src)
}

// secretRefs is the references of src's workloads to a key of a Secret
// the spec keeps: with a name, also each whose Secret's name the file only
// computes, which may be that name, so a computed name cannot empty the
// references a rule reads.
func (r *reading) secretRefs(src source) ([]check.Value, error) {
	if err := hidden(src); err != nil {
		return nil, err
	}
	rs, err := secretRefs(src.file, src.docs)
	if err != nil {
		return nil, err
	}
	var out []check.Value
	for _, ref := range rs {
		if ref.computed || r.s.keeps(ref.name) {
			out = append(out, ref.value)
		}
	}
	r.found = r.found || len(out) > 0
	return out, nil
}

// keeps is o as the spec keeps it, and whether it does: every object when
// the spec names none, and else one of that name, or one whose name the
// file only computes, marked unsure.
func (r *reading) keeps(o object) (object, bool) {
	if !r.s.hasName || r.s.keeps(o.name()) && !o.nameNotLiteral() {
		return o, true
	}
	o.unsure = o.nameNotLiteral()
	return o, o.unsure
}

// unsure is vs, the values of o, each not literal when o is unsure.
func unsure(o object, vs []check.Value) []check.Value {
	if o.unsure {
		for i := range vs {
			vs[i].NotLiteral = true
		}
	}
	return vs
}

// sealed is each SealedSecret of src's documents the spec keeps: none of a
// SOPS file, whose documents are its data.
func (r *reading) sealed(src source) []object {
	if src.sops != nil {
		return nil
	}
	var out []object
	for _, o := range objectsOf(src.docs) {
		if o, ok := r.keeps(o); ok && o.kind == "SealedSecret" {
			out = append(out, o)
		}
	}
	r.found = r.found || len(out) > 0
	return out
}

// hidden refuses src when a document of a manifest, or an item of one of
// its Lists, is a node the file only computes that may load as an object
// (workload.Hidden).
func hidden(src source) error {
	if err := workload.Hidden(src.docs); err != nil {
		return fmt.Errorf("%s: %w", src.file, err)
	}
	return nil
}

// keys is the key path of each value of a SOPS file, in the file's order,
// or the keys of each SealedSecret's encryptedData. A SOPS file of several
// YAML documents names the document of each path as its condition.
func (r *reading) keys(src source) ([]check.Value, error) {
	if src.sops == nil {
		return r.sealedKeys(src)
	}
	if r.s.hasName {
		return nil, nil
	}
	r.found = true
	var out []check.Value
	for i, d := range src.docs {
		cond := ""
		if len(src.docs) > 1 {
			cond = fmt.Sprintf("document %d", i+1)
		}
		err := leaves(d, nil, func(l leaf) error {
			if len(l.steps) == 0 {
				return nil
			}
			last := l.steps[len(l.steps)-1]
			v := check.Value{Text: pathText(l.steps), At: check.Location{File: src.file, Line: l.node.Line}, Condition: cond}
			if last.index < 0 {
				v.Key, v.HasKey = last.key, true
			}
			out = append(out, v)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sealedKeys is the keys of the encryptedData of each SealedSecret of a
// manifest that the spec keeps.
func (r *reading) sealedKeys(src source) ([]check.Value, error) {
	if err := hidden(src); err != nil {
		return nil, err
	}
	var out []check.Value
	for _, o := range r.sealed(src) {
		vs, err := o.sealedKeys(src.file)
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	return out, nil
}

// valuesOf is the values the spec's path selects in each document of a
// SOPS file, or in each SealedSecret the spec keeps, with every value sops
// or the controller holds encrypted not literal.
func (r *reading) valuesOf(src source) ([]check.Value, error) {
	if src.sops != nil {
		if r.s.hasName {
			return nil, nil
		}
		r.found = true
		return r.pathValues(src, src.docs, "")
	}
	if err := hidden(src); err != nil {
		return nil, err
	}
	var out []check.Value
	for _, o := range r.sealed(src) {
		o.markComputed()
		vs, err := r.pathValues(src, []*core.Node{o.node}, o.origin())
		if err != nil {
			return nil, err
		}
		out = append(out, unsure(o, vs)...)
	}
	return out, nil
}

// pathValues is what the spec's path selects in roots, each value with
// the condition cond.
func (r *reading) pathValues(src source, roots []*core.Node, cond string) ([]check.Value, error) {
	vs, err := core.Source{File: src.file, Limit: r.limit}.EmbeddedValues(r.s.path, core.Embedding{}, core.Reading{Last: core.LastLine(src.data)}, r.spent, roots...)
	if err != nil {
		return nil, r.spent.SharedAliases(err)
	}
	for i := range vs {
		vs[i].Condition = cond
	}
	return vs, nil
}

// recipients is the master keys of a SOPS file the spec keeps, by its
// type: each with its type as key and, in a key group, the group as its
// condition.
func (r *reading) recipients(src source) []check.Value {
	if src.sops == nil {
		return nil
	}
	r.found = true
	var out []check.Value
	for _, k := range src.sops.recipients {
		if r.s.keyType != "" && k.typ != r.s.keyType {
			continue
		}
		out = append(out, check.Value{Text: k.text, At: check.Location{File: src.file, Line: k.line}, NotLiteral: k.notLiteral, Key: k.typ, HasKey: true, Condition: k.group})
	}
	return out
}

// lastModified is a SOPS file's sops.lastmodified.
func (r *reading) lastModified(src source) []check.Value {
	if src.sops == nil {
		return nil
	}
	r.found = true
	n := src.sops.lastModified
	return []check.Value{{Text: n.Text, At: check.Location{File: src.file, Line: n.Line}, NotLiteral: n.NotLiteral, Key: "lastmodified", HasKey: true}}
}

// scopes is the sealing scope of each SealedSecret the spec keeps.
func (r *reading) scopes(src source) ([]check.Value, error) {
	if err := hidden(src); err != nil {
		return nil, err
	}
	var out []check.Value
	for _, o := range r.sealed(src) {
		v, err := o.scope(src.file)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// secretKeys is name/key for each key of each Secret and SealedSecret of
// src the spec keeps, a SOPS file's documents read as a manifest's.
func (r *reading) secretKeys(src source) ([]check.Value, error) {
	if err := hidden(src); err != nil {
		return nil, err
	}
	var out []check.Value
	for _, o := range objectsOf(src.docs) {
		o, ok := r.keeps(o)
		if !ok {
			continue
		}
		r.found = true
		vs, err := o.secretKeys(src.file)
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	return out, nil
}

// add adds v to the reply, and refuses the values past wire.MaxValues or
// max_bytes in all, counted as errata counts them: the text, the key and
// the condition.
func (r *reading) add(v check.Value) error {
	text := v.Text
	w := wire.Value{File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral, Text: &text}
	size := int64(len(text))
	if v.HasKey {
		key := v.Key
		w.Key, size = &key, size+int64(len(key))
	}
	if v.Condition != "" {
		cond := v.Condition
		w.Condition, size = &cond, size+int64(len(cond))
	}
	if r.values++; r.values > wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the files or the read", w.File, w.Line, wire.MaxValues)
	}
	if r.bytes += size; r.bytes > r.limit {
		return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; narrow the files or the read, or set max_bytes: higher", w.File, w.Line, r.limit)
	}
	r.out = append(r.out, w)
	return nil
}
