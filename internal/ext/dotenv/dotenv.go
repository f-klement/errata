// Package dotenv is the dotenv extractor plugin, errata-ext-dotenv. It
// provides one kind, dotenv, which reads a dotenv file as a named loader
// reads it, and speaks plugin protocol 1 (docs/plugin-protocol.md) through
// package wire, one request a run. Each dialect is one loader at one
// release, read from its source:
//
//   - node: motdotla/dotenv 16.6.1, and with expand dotenv-expand 11.0.7;
//   - python: python-dotenv 1.0.1, which interpolates unless told not to;
//   - ruby: bkeepers/dotenv 3.2.0;
//   - vite: Vite 7.3.8's loadEnv, with the dotenv 17.2.3 and the
//     dotenv-expand 12.0.3 it bundles, the latter with Vite's patch.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these. Ruby's dotenv runs a $(command) in a value; the plugin never
// does, and marks such a value not literal.
package dotenv

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "dotenv"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-dotenv/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "dialect", Type: wire.TypeString, Required: true},
	{Name: "name", Type: wire.TypeString},
	{Name: "expand", Type: wire.TypeBool},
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

// describe is the description of an entry of spec s.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with the values the spec names in
// each file, in the files' order; with an error when a file is one the
// dialect's loader refuses or skips a line of; and with no value, saying
// why, when the spec names a key no file sets.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	left := newReply(req.MaxBytes)
	values, err := serve.EachFile(req.Files, func(f wire.File, room int) ([]wire.Value, error) { return s.read(f, req.MaxBytes, room, left) })
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0 && s.name != nil:
		return serve.NoValue(s.noKey(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
