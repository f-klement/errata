// Package pythontool is the Python tool configuration plugin,
// errata-ext-python-tool. It provides one kind, python-tool, which reads
// the setting a Python tool would use: ruff, black, mypy, pyright, pytest,
// flake8, isort, coverage or pylint. Each tool looks for its configuration
// among pyproject.toml, setup.cfg, tox.ini and files of its own, in an order
// of its own, and reads one of them; the plugin finds that file as the tool
// does (tools.go cites each tool's documentation and source for its order)
// and returns the setting from it, at the line that sets it. It speaks
// plugin protocol 1 (docs/plugin-protocol.md) through package wire, one
// request a run.
//
// It never runs a tool and evaluates nothing: a value the tool would expand,
// such as coverage's ${VAR} or configparser's %(name)s, is returned as the
// file wrote it and marked not literal.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugin links, go-toml's among them, to the same.
package pythontool

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "python-tool"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-python-tool/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "tool", Type: wire.TypeString, Required: true},
	{Name: "key", Type: wire.TypeString, Required: true},
	{Name: "dir", Type: wire.TypeString},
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

// describe is the description of an entry of spec s. A value the tool would
// expand is marked not literal, so every description says one may be.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with the setting the tool would
// use, found among the request's files as the tool finds its configuration:
// the values, an error when a file the tool reads does not parse or the
// tool's choice depends on what errata does not see, or no value, saying
// why, when no file the tool reads sets the key.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, none, err := s.find(req.Files, req.MaxBytes)
	switch {
	case err != nil:
		return serve.Failed(err)
	case none != "":
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
