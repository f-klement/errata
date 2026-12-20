// Package meson is the Meson extractor plugin, errata-ext-meson. It
// provides one kind, meson, which reads an argument of each call of a
// function in a meson.build or meson_options.txt, such as project's
// version, dependency's version or option's value, as Meson's parser
// reads the file and without running Meson, and speaks plugin protocol 1
// (docs/plugin-protocol.md) through package wire, one request a run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package meson

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// Name is the plugin's name, the key of its kind.
const Name = "meson"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-meson/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "call", Type: wire.TypeString, Required: true},
	{Name: "kwarg", Type: wire.TypeString},
	{Name: "positional", Type: wire.TypeInt},
	{Name: "name", Type: wire.TypeString},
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

// describe is the description of an entry of spec s. An argument Meson
// computes is not literal, so the description says the kind can return one.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with the values of the argument
// the spec names in each file, in the files' order; with an error when a
// file cannot be read as Meson reads it; and with no value, saying why,
// when no call gives one.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	x, err := sent.Index(req.Files)
	if err != nil {
		return serve.Failed(err)
	}
	values, err := serve.EachFile(req.Files, func(f wire.File, room int) ([]wire.Value, error) { return s.read(f, x, room) })
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(s.noValue(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
