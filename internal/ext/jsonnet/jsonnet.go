// Package jsonnet is the Jsonnet extractor plugin, errata-ext-jsonnet. It
// provides one kind, jsonnet, which evaluates a Jsonnet file with
// go-jsonnet, the library the jsonnet command is built on, and reads the
// values a path selects in what the file evaluates to: what
// `jsonnet -J <jpath> --tla-str ... --ext-str ... <file>` prints at that
// path.
//
// Selection is lazy: only the values the path passes through are
// evaluated, so a field the path does not reach, such as one that needs an
// external variable the entry does not give, does not stop it. Every value
// is literal, since it is the value the tool prints. Its line is the
// literal that writes it, when a walk of the files' syntax along the path
// lands on a literal of the same value, and otherwise the deepest field the
// walk reached (locate.go).
//
// The plugin cannot sit under plugin-is-offline: go-jsonnet's own package
// imports os, and its FileImporter reads any path of the machine. It is
// held instead by its own import rule, jsonnet-evaluates in .golangci.yml,
// and by guards (ADR 0042): every VM reads through the importer, which
// reads only the files errata sent (importer.go), a file that could reach
// a native function or the tool's path is refused (guard.go), and an
// evaluation is bounded in time, memory and stack (bound.go). It speaks
// plugin protocol 3 (docs/plugin-protocol.md), so errata sends the files
// beside the entry's, in its -J directories and its imports that an
// import could name.
package jsonnet

import (
	"errors"
	"io"
	"path"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "jsonnet"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-jsonnet/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "jpath", Type: wire.TypeStrings},
	{Name: "imports", Type: wire.TypeStrings},
	{Name: "tla", Type: wire.TypeMap},
	{Name: "ext_vars", Type: wire.TypeMap},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 7 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a file an import could name is not there, and
// protocols 3 and 5 do not say which searched directory is a file, which
// jsonnet fails on where errata would read the next candidate.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol7}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. No value is ever
// marked not literal: what errata cannot evaluate as the tool would is
// unknown instead.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name, Searches: s.searches()}
}

// extract replies to an extract request with the values the path selects
// in what the entry's file, the first of the request's, evaluates to: an
// error when jsonnet fails, or when the plugin cannot evaluate as jsonnet
// would, and no value, saying so, when the path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if len(req.Files) == 0 {
		return serve.Failed(errNoFile)
	}
	entry := path.Clean(req.Files[0].Path)
	values, err := bounded(entry, func() ([]wire.Value, error) { return s.read(req) })
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue("the path " + s.path + " selects nothing in what " + entry + " evaluates to")
	}
	return wire.ExtractReply{Values: values}
}

// read evaluates the request's files, the entry's first, and returns the
// values the path selects, each placed.
func (s spec) read(req wire.ExtractRequest) ([]wire.Value, error) {
	x, err := sent.Request(req)
	if err != nil {
		return nil, err
	}
	entry := path.Clean(req.Files[0].Path)
	im := newImporter(x, s.searched(path.Dir(entry)), s.jpath, entry, rootCode(entry, s))
	ev := &evaluator{vm: newVM(im, s)}
	matches, err := s.sel.Select(ev.root(), wire.MaxValues)
	if err != nil {
		return nil, err
	}
	w := &walker{im: im, placers: map[string]placer{}}
	out := make([]wire.Value, 0, len(matches))
	for _, m := range matches {
		v, err := value(w, x, entry, m)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// value is the match m as an extract reply carries it: its text, its
// place, and its concrete path as its key when a wildcard or a filter
// chose it.
func value(w *walker, x *sent.Files, entry string, m evaltree.Match) (wire.Value, error) {
	n := m.Node.(*node)
	k, err := n.Kind()
	if err != nil {
		return wire.Value{}, err
	}
	if !k.Scalar() {
		what := "an object"
		if k == evaltree.Array {
			what = "a list"
		}
		return wire.Value{}, errors.New("the path ends at " + what + " at " + evaltree.Text(m.Path) + "; add a step to read one of its values")
	}
	text, err := n.Text()
	if err != nil {
		return wire.Value{}, err
	}
	sp, _ := w.locate(entry, m.Path, n.typ, text)
	f, _ := x.File(sp.file)
	v := wire.Value{Text: &text, File: f.Path, Line: w.placer(f).line(sp.loc)}
	if m.Wild {
		key := evaltree.Text(m.Path)
		v.Key = &key
	}
	return v, nil
}
