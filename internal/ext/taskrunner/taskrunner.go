// Package taskrunner is the task runner extractor plugin,
// errata-ext-taskrunner. It provides one kind, taskrunner, which reads a
// variable of a task runner's file as the tool reads it: a justfile's
// variables, recipe parameter defaults and settings as just reads them, a
// Taskfile's vars and env as go-task resolves them, and a build.ninja's
// variable bindings as ninja binds them.
//
// It reads every format without running the tool (ADR 0002): a value the
// file only computes, such as a just expression, a go-task template or a
// ninja binding that names another variable, is not literal, and a file the
// tool would refuse, or read otherwise than the plugin, makes the rule
// unknown. Each format's reading was measured against the tool itself, just
// 1.43.1, go-task 3.45.5 and ninja 1.13.2 (testdata/oracle).
//
// It speaks plugin protocol 1 (docs/plugin-protocol.md) through package
// wire, one request a run. It reads only the bytes a request carries: a
// file another one imports or includes is read only when the entry sends
// it. It opens no file, starts no program and uses no network: the depguard
// rule taskrunner-is-offline in .golangci.yml holds the package to its
// imports, and a test of cmd/errata-ext-taskrunner holds what the
// executable links, since it reads Taskfiles with errata's YAML reader.
package taskrunner

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "taskrunner"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-taskrunner/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "format", Type: wire.TypeString, Required: true},
	{Name: "var", Type: wire.TypeString},
	{Name: "env", Type: wire.TypeString},
	{Name: "setting", Type: wire.TypeString},
	{Name: "in", Type: wire.TypeString},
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

// describe is the description of an entry, the same for every spec. Every
// format may return a value marked not literal, such as one an expression
// or a template computes, so the description says so.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the value the spec reads in
// each file the entry does not name as context, in the files' order; with
// an error when a file cannot be read as its tool reads it; and with no
// value, saying where it looked, when no file sets what the spec reads.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := s.read(req.Files)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(s.nothing(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
