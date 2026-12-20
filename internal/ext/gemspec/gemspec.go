// Package gemspec is the gemspec extractor plugin, errata-ext-gemspec. It
// provides one kind, gemspec, which reads a Ruby gem's specification, a
// *.gemspec file: an attribute the block of Gem::Specification.new sets,
// such as its version, or the requirements of one dependency it adds. It
// speaks plugin protocol 1 (docs/plugin-protocol.md) through package wire,
// one request a run.
//
// A gemspec is Ruby, and RubyGems runs it to read it. This package runs
// nothing and evaluates nothing: it lexes the file as Ruby does, finds the
// block, and reads only the literals assigned in it, as RubyGems 3.6.7
// would store them. Each construct it knows to change a value makes that
// value not literal, or the file refused. It follows a gemspec written in
// good faith: a file written to mislead it, through a required file or a
// method of Ruby's its refusals miss, can still give a value RubyGems would
// not store (docs/reference.md, The gemspec plugin).
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package gemspec

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "gemspec"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-gemspec/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them. An entry sets exactly one of them.
var fields = []wire.Field{
	{Name: "attribute", Type: wire.TypeString},
	{Name: "dependency", Type: wire.TypeString},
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
// entry may return a value marked not literal, so its description says so.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the values the spec names in
// each file, in the files' order and each file's order; with an error when
// a file is refused; and with no value, saying so, when no file sets what
// the spec names.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := serve.EachFile(req.Files, s.read)
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}
