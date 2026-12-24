// Package turtle is the Turtle extractor plugin, errata-ext-turtle. It
// provides one kind, turtle, which reads the triples an RDF 1.1 Turtle
// file, or an N-Triples file, which is a subset of Turtle, states that
// match a pattern, giving the position the pattern leaves open, or the
// namespaces the file binds a prefix to, and speaks plugin protocol 1 (docs/plugin-protocol.md) through package wire, one request a
// run.
//
// The reader is written here: the RDF libraries for Go report no line for
// a triple. It reads only the bytes a request carries. It opens no file,
// starts no program and uses no network: the depguard rule
// plugin-is-offline in .golangci.yml holds the package to an allow list of
// imports that do none of these.
package turtle

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "turtle"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-turtle/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "subject", Type: wire.TypeString},
	{Name: "predicate", Type: wire.TypeString},
	{Name: "object", Type: wire.TypeString},
	{Name: "prefix", Type: wire.TypeString},
	{Name: "prefixes", Type: wire.TypeMap},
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

// describe is what an entry of spec s returns: flat values, of which a
// blank node is not literal.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract is the reply to an extract request: the values the spec selects
// in each file, in the files' order; an error when a file does not parse
// or a name cannot be expanded; and no value, saying why, when the files
// state no triple the spec selects.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := serve.EachFile(req.Files, func(f wire.File, room int) ([]wire.Value, error) {
		return s.read(f, room, req.MaxBytes)
	})
	return serve.Reply(values, err, req.Files, func() string {
		return serve.FilesText(req.Files) + s.missing(len(req.Files) == 1)
	})
}
