package cfn

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s selects in files, in the files' order and each
// file's order. The files s names with parameters are parameter files,
// which set the values a Ref of a parameter gives in each of the others;
// each must be one of files. A file that does not parse is an error naming
// it, and so is a key that selects a mapping or a list. The values may
// spend max_bytes on their text in all, and the walks visit at most one
// node for each byte of it.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	docs, paramFiles, err := s.split(files)
	if err != nil {
		return nil, err
	}
	overrides, err := readOverrides(paramFiles, s.env, maxBytes)
	if err != nil {
		return nil, err
	}
	w := &walk{s: s, values: []wire.Value{}, bytes: maxBytes, visits: maxBytes}
	for _, f := range docs {
		root, err := parseDocument(f.Path, f.Data, maxBytes)
		if err != nil {
			return nil, err
		}
		w.d = newDoc(f.Path, root, s.selector != "buildspec", overrides)
		if w.run(); w.err != nil {
			return nil, w.err
		}
	}
	return w.values, nil
}

// split is files parted into the documents s reads values from and the
// parameter files it names, refusing a name that is none of files. Each
// file is known by its clean name (sent.Index), as s.params are written.
func (s spec) split(files []wire.File) (docs, params []wire.File, err error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range s.params {
		if !x.Has(p) {
			return nil, nil, fmt.Errorf("parameters names %s, which is none of the entry's files; list it under file or files too", strconv.Quote(p))
		}
	}
	names := x.Names()
	for i, f := range files {
		if slices.Contains(s.params, names[i]) {
			params = append(params, f)
		} else {
			docs = append(docs, f)
		}
	}
	return docs, params, nil
}

// run walks the walk's document: the names it lists, as the file writes
// them, or the steps of the spec's selector and key from the top, with
// SAM's Globals applied to the resources, whichever selector or key
// reaches them.
func (w *walk) run() {
	if w.s.names != "" {
		w.names()
		return
	}
	root := w.d.root
	if w.d.sam {
		root = w.d.withGlobals()
	}
	a := along{file: w.d.file, dollar: w.s.selector == "buildspec" && w.s.name == "runtime-versions"}
	a.computed = w.s.selector == "buildspec" && (w.s.name == "parameter-store" || w.s.name == "secrets-manager")
	w.at(root, w.s.steps(), a)
}

// steps are the steps from a file's top to what s selects: the section and
// the logical id of its selector, or a buildspec's part, then its key.
func (s spec) steps() []step {
	var out []step
	if sec, ok := sections[s.selector]; ok {
		out = append(out, nameStep(sec), nameStep(s.name))
		if s.name == "*" {
			out[1] = step{kind: stepAll}
		}
	}
	for _, p := range buildspecParts[s.name] {
		if s.selector == "buildspec" {
			out = append(out, nameStep(p))
		}
	}
	return append(out, s.key...)
}
