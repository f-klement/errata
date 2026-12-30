// Package edn is the EDN extractor plugin, errata-ext-edn. It provides one
// kind, edn, which reads a path in a file of extensible data notation
// (github.com/edn-format/edn): Clojure's deps.edn and bb.edn,
// shadow-cljs.edn, Integrant and Aero configs and data files. It speaks
// plugin protocol 1 (docs/plugin-protocol.md) through package wire, one
// request a run.
//
// It reads EDN with its own reader (read.go), since no maintained Go
// reader of EDN reports lines, into core's tree, and reads the path, as:
// map and as: record with core, as the yaml kind does. A keyword key is a
// step written with its colon. A tagged element other than #inst and
// #uuid, such as Aero's #env or Integrant's #ig/ref, is what the program
// that reads the file computes, so it is not literal and its tag is the
// value's condition.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule edn-is-offline in
// .golangci.yml holds the package to an allow list of imports, and since
// core also holds the built in readers' file reads, a test of
// cmd/errata-ext-edn builds the plugin and holds every function it links
// that could reach out of its request to what a baseline program links.
package edn

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "edn"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-edn/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them: those of the yaml kind it reads as.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "as", Type: wire.TypeString},
	{Name: "fields", Type: wire.TypeMap},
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
		Parse: parseSpec, Written: spec.written, Description: spec.description, Extract: extract}
}

// extract replies to an extract request with the values the spec's path
// selects in each file, in the files' order; with an error when a file is
// not EDN errata can vouch for or the path selects what has no value; and
// with no value, saying so, when the path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	r := newReading(s, req.MaxBytes)
	for _, f := range req.Files {
		if err := r.file(f); err != nil {
			return serve.Failed(err)
		}
	}
	return serve.Reply(r.out, nil, req.Files, func() string { return s.nothing(req.Files) })
}
