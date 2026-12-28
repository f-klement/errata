// Package cue is the CUE extractor plugin, errata-ext-cue. It provides one
// kind, cue, which evaluates the package of a CUE file with cuelang.org/go,
// the library the cue command is built on, and reads the values a path
// selects in what the package evaluates to: what `cue export -e <path>
// -t <tag> ... .:<package>` prints, run in the file's directory.
//
// A path reads what `cue export -e <path>` reads: lazily at the top, so a
// top-level field the path does not reach, such as one that is not
// concrete or that fails, does not stop it, and below the top as the
// command evaluates each value it passes through, so a struct or a list
// CUE cannot finish, or one of whose values fails, stops every path into
// it (eval.go). Every value is literal, since
// it is the value the tool prints. Its line is the literal that writes it,
// when CUE's source of the value is a literal of the same value, and
// otherwise the line CUE gives the value, or the nearest value above it
// (locate.go).
//
// The plugin cannot sit under plugin-is-offline: cuelang.org/go's loader
// imports os and the registry client, which reaches the network. It is
// held instead by its own import rule, cue-evaluates in .golangci.yml, and
// by guards (ADR 0044): every load reads through a file system of the
// files errata sent and a registry that fetches nothing (load.go, files.go),
// a file that reads files by itself through @extern or @embed is refused,
// the plugin refuses to run with CUE_EXPERIMENT or CUE_DEBUG set, and an
// evaluation is bounded in time, memory and stack (bound.go). It speaks
// plugin protocol 7 (docs/plugin-protocol.md), so errata sends the CUE
// files of the package's directory and those above it up to the module's
// root, and of each directory of imports, and names in not_dirs each
// cue.mod its searches found to be a file.
package cue

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"cuelang.org/go/cue/cuecontext"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "cue"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-cue/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "tags", Type: wire.TypeStrings},
	{Name: "imports", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 7 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a file of the package is not there, and before 7
// a cue.mod that is a file reads as none, and the plugin cannot tell where
// the entry's walk stopped.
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

// unsettling are the variables that change what cuelang.org/go evaluates
// or reads: CUE_EXPERIMENT turns on experiments, and CUE_DEBUG debugging
// behaviour, each read from the process's environment.
var unsettling = []string{"CUE_EXPERIMENT", "CUE_DEBUG"}

// lookupEnv is how the plugin reads its environment, a variable so the
// tests can set one.
var lookupEnv = os.LookupEnv

// settled is the error of an environment that sets one of unsettling.
func settled() error {
	for _, k := range unsettling {
		if _, ok := lookupEnv(k); ok {
			return fmt.Errorf("the environment sets %s, which changes what cuelang.org/go evaluates, so errata cannot say what the cue command prints: unset it", k)
		}
	}
	return nil
}

// extract replies to an extract request with the values the path selects
// in what the entry's package, the first file of the request, evaluates
// to: an error when cue fails, or when the plugin cannot evaluate as cue
// would, and no value, saying so, when the path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if err := settled(); err != nil {
		return serve.Failed(err)
	}
	if len(req.Files) == 0 {
		return serve.Failed(errNoFile)
	}
	entry := path.Clean(req.Files[0].Path)
	values, err := bounded(entry, func() ([]wire.Value, error) { return s.read(req) })
	switch {
	case err != nil:
		return serve.Failed(brief(err))
	case len(values) == 0:
		return serve.NoValue("the path " + s.path + " selects nothing in what the package of " + entry + " evaluates to")
	}
	return wire.ExtractReply{Values: values}
}

// errNoFile is the error of a request with no file, which errata never
// sends for an entry of this kind.
var errNoFile = errors.New("errata sent no file; name the entry's CUE file with file")

// read loads and evaluates the request's files, the entry's first, and
// returns the values the path selects, each placed.
func (s spec) read(req wire.ExtractRequest) ([]wire.Value, error) {
	x, err := sent.Request(req)
	if err != nil {
		return nil, err
	}
	entry := path.Clean(req.Files[0].Path)
	inst, _, err := s.loadEntry(x, entry)
	if err != nil {
		return nil, err
	}
	ctx := cuecontext.New()
	root := ctx.BuildInstance(inst)
	matches, err := s.sel.Select(&node{v: root}, wire.MaxValues)
	if err != nil {
		return nil, err
	}
	p := newPlacer(ctx, x)
	f, _ := x.File(entry)
	out := make([]wire.Value, 0, len(matches))
	for _, m := range matches {
		v, err := value(p, f, m)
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
func value(p *placer, entry wire.File, m evaltree.Match) (wire.Value, error) {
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
		return wire.Value{}, fmt.Errorf("the path ends at %s at %s; add a step to read one of its values", what, evaltree.Text(m.Path))
	}
	text, err := n.Text()
	if err != nil {
		return wire.Value{}, err
	}
	printed, _ := n.concrete().MarshalJSON()
	f, line, _ := p.place(entry, n.v, n.way(), printed)
	v := wire.Value{Text: &text, File: f.Path, Line: line}
	if m.Wild {
		key := evaltree.Text(m.Path)
		v.Key = &key
	}
	return v, nil
}
