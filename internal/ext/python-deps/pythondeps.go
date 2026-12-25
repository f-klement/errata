// Package pythondeps is the Python package manifest plugin,
// errata-ext-python-deps. It provides one kind, python-deps, which reads one
// package's versions in the files that Pipenv, conda, pixi, PDM and
// setuptools keep them in: the range a Pipfile, a conda environment file, a
// pixi.toml or a setup.cfg accepts, and the version a Pipfile.lock, a
// pixi.lock or a pdm.lock resolved. Names compare as PEP 503 folds them, so
// a rule can hold these files and the ones the dependency kind reads to one
// version (read.go has the table of files).
//
// A conda match spec is returned as a PEP 440 range only in the forms that
// mean the same in both (matchspec.go); any other form, a version a file
// leaves open, such as Pipenv's "*", and one a URL, a path or a VCS names
// are returned as written and not literal. It never runs a tool.
//
// It speaks plugin protocol 1 (docs/plugin-protocol.md) through package
// wire, one request a run, and reads only the bytes a request carries. It
// parses TOML, YAML, JSON and INI with the readers of the toml, yaml, json
// and ini kinds, and a requirement with core/pep508, which the dependency
// kind reads with too. It opens no file, starts no program and uses no
// network: the depguard rule python-deps-is-offline in .golangci.yml holds
// the package to its imports, and a test of cmd/errata-ext-python-deps
// holds what the executable links.
package pythondeps

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "python-deps"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-python-deps/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's.
var fields = []wire.Field{{Name: "name", Type: wire.TypeString, Required: true}}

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

// describe is the description of an entry, the same for every spec: flat
// values, some not literal, such as Pipenv's "*" or a conda build string.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the package's values in each
// file, in the files' order and each file's in the order of their lines; with
// an error when a file is none the kind reads or does not parse as its tool
// reads it; and with no value, saying where it looked, when no file names
// the package.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := s.read(req.Files, req.MaxBytes)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(s.nothing(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
