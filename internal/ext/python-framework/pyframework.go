// Package pyframework is the Python framework settings plugin,
// errata-ext-python-framework. It provides one kind, python-framework,
// which reads the value a Django, Flask, pydantic (FastAPI) or Celery
// application takes for a setting, from the Python files that set it, as
// the framework reads them:
//
//   - Django: a settings module's names in upper case, with each
//     from m import * at its top resolved among the entry's files in the
//     order Python runs it;
//   - Flask: the names in upper case of a config class and the classes it
//     inherits from, as app.config.from_object takes them, or the keys an
//     app's config.from_mapping, config.update and config[...] set;
//   - pydantic: a BaseSettings class's field default, the variable named
//     from its env_prefix and its alias, and its env_file;
//   - Celery: a config module's setting by its name or its old one, Django's
//     settings under a namespace, or what app.conf.update and app.conf.x
//     set.
//
// The file is read by the literal reader's parse (core/litparse), never
// run. A value the program computes is not literal. A value a program reads
// from the environment with a default, as os.environ.get("X", "d") or
// django-environ's env("X", default="d"), comes twice: the default while
// X is not set, and a value not literal while it is, each with that
// condition. It speaks plugin protocol 1 (docs/plugin-protocol.md) through
// package wire, one request a run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule python-framework-is-offline
// in .golangci.yml holds the package to an allow list of imports, and a
// test of cmd/errata-ext-python-framework holds every function the
// executable links to what a baseline program links.
package pyframework

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "python-framework"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-python-framework/v0.1.0 (ADR 0021); a build from source is
// a development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "framework", Type: wire.TypeString, Required: true},
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "class", Type: wire.TypeString},
	{Name: "namespace", Type: wire.TypeString},
	{Name: "context", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. A value may be
// computed, so every description says one may be.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with the values the framework
// takes for the setting in each file of the request that context does not
// name: an error when a file does not parse or the value depends on what
// errata does not see, or no value, saying why, when no file sets it.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	files, entries, err := s.entries(req)
	if err != nil {
		return serve.Failed(err)
	}
	r := newResolver(files, req.MaxBytes)
	var out []wire.Value
	var none []string
	for _, p := range entries {
		vs, why, err := s.read(r, p)
		if err != nil {
			return serve.Failed(err)
		}
		out = append(out, vs...)
		if why != "" {
			none = append(none, why)
		}
	}
	if len(out) == 0 && len(none) > 0 {
		return serve.NoValue(strings.Join(none, "; "))
	}
	if out, err = held(out, s.name, req.MaxBytes); err != nil {
		return serve.Failed(err)
	}
	return wire.ExtractReply{Values: out}
}

// held is vs, the values of a reply, under one room of maxBytes for the
// whole request, every entry file's values together, counted as errata
// counts a reply against max_bytes: each value's text and condition. Each
// path's values are already held to maxBytes alone (core.Source), but the
// conditions a setting adds after that and the values of several entry
// files can pass it, and errata would then refuse the whole reply. A
// literal value stands not literal, under a short text naming the setting,
// when it would leave too little room for the values after it at their
// least; when even every value at its least passes maxBytes, the reply is
// refused.
func held(vs []wire.Value, name string, maxBytes int64) ([]wire.Value, error) {
	demoted := name + " too long for what max_bytes leaves of the reply"
	least := make([]int64, len(vs)+1) // least[i] is the least vs[i:] hold
	for i := len(vs) - 1; i >= 0; i-- {
		least[i] = least[i+1] + leastSize(vs[i], demoted)
	}
	if least[0] > maxBytes {
		return nil, fmt.Errorf("the values of %s hold more than max_bytes, %d bytes, in all, counting each condition, even with every literal past it not literal; set max_bytes: higher", name, maxBytes)
	}
	left := maxBytes
	for i := range vs {
		if !vs[i].NotLiteral && size(vs[i]) > left-least[i+1] {
			vs[i].Text, vs[i].NotLiteral = &demoted, true
		}
		left -= size(vs[i])
	}
	return vs, nil
}

// leastSize is the least v can hold of max_bytes: its size, or for a
// literal, its size under the text demoted when that is less.
func leastSize(v wire.Value, demoted string) int64 {
	n := size(v)
	if v.NotLiteral {
		return n
	}
	return min(n, n-int64(len(*v.Text))+int64(len(demoted)))
}

// size is what v holds of max_bytes as errata counts it: its text and its
// condition. The kind's values are flat and carry no key.
func size(v wire.Value) int64 {
	n := int64(len(*v.Text))
	if v.Condition != nil {
		n += int64(len(*v.Condition))
	}
	return n
}

// entries are the request's files by path, and the paths of those context
// does not name, in the request's order. A context file the request does
// not hold is an error.
func (s spec) entries(req wire.ExtractRequest) (map[string][]byte, []string, error) {
	files := map[string][]byte{}
	var entries []string
	for _, f := range req.Files {
		files[f.Path] = f.Data
		if !slices.Contains(s.context, f.Path) {
			entries = append(entries, f.Path)
		}
	}
	for _, c := range s.context {
		if _, ok := files[c]; !ok {
			return nil, nil, fmt.Errorf("context names %s, which is none of the entry's files; list it in files too", c)
		}
	}
	return files, entries, nil
}

// read is the values the framework takes for the setting from the entry
// file at p, or why it finds none.
func (s spec) read(r *resolver, p string) ([]wire.Value, string, error) {
	switch s.framework {
	case django:
		return s.django(r, p)
	case celery:
		return s.celery(r, p)
	case flask:
		return s.flask(r, p)
	}
	return s.pydantic(r, p)
}
