// Package nix is the Nix extractor plugin, errata-ext-nix. It provides one
// kind, nix, which reads an attribute of a Nix file's value, such as a
// flake.nix's inputs.nixpkgs.url, or a let binding at its top, such as a
// default.nix's version, as Nix 2.36.1's parser reads the file and without
// running Nix, and speaks plugin protocol 1 (docs/plugin-protocol.md)
// through package wire, one request a run. A value Nix would compute is
// not literal, so nothing is evaluated, imported or fetched.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package nix

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "nix"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-nix/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString},
	{Name: "let", Type: wire.TypeString},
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

// describe is the description of an entry of spec s. A value Nix computes
// is not literal, so the description says the kind can return one.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with the values the spec names in
// each file, in the files' order; with an error when a file cannot be read
// as Nix reads it; and with no value, saying why, when no file gives one.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := serve.EachFile(req.Files, s.read)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(s.noValue(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
