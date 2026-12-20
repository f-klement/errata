// Package makefile is the Makefile extractor plugin, errata-ext-make. It
// provides one kind, make, which reads a Makefile as GNU make reads it, or
// as BSD make does when the entry says so: the value a variable holds once
// make has read the file and the files it includes, the prerequisites of a
// target, or the recipe lines of a target that match a pattern.
//
// No Go library reads a Makefile as make does with each value's line, so
// the reader is written here, after GNU make 4.4's read.c and the GNU make
// manual, and checked against GNU make 4.4.1's own database (make -p) over
// generated files (oracle_test.go). It expands what make expands while it
// reads, from the variables the files define, and runs nothing: a value
// that needs a shell, a function, the environment, the command line or a
// branch of a conditional is not literal, and a line that could define
// anything, such as $(eval ...) or an include errata cannot read, makes
// every value after it not literal.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// wire, one request a run: each entry's description searches the
// Makefiles make prefers to the entry's own and the files the entry's
// includes names. It reads only the bytes a request carries. It opens no
// file, starts no program and uses no network: the depguard rule
// plugin-is-offline in .golangci.yml holds the package to an allow list of
// imports that do none of these.
package makefile

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "make"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-make/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "variable", Type: wire.TypeString},
	{Name: "target", Type: wire.TypeString},
	{Name: "recipe", Type: wire.TypeString},
	{Name: "dialect", Type: wire.TypeString},
	{Name: "includes", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a file an include names is not there, or that a
// GNUmakefile beside the Makefile is.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every entry may return
// a value marked not literal, so its description says so.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true, Searches: s.searches()}
}

// extract replies to an extract request with the values the spec reads in
// the files the request carries: an error when make would read them
// otherwise than the plugin can tell, and no value, saying why, when the
// files define none.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	return s.resolve(req.Files, req.MaxBytes)
}
