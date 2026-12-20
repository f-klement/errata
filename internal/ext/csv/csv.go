// Package csv is the CSV extractor plugin, errata-ext-csv. It provides one
// kind, csv, which reads a cell of a CSV or TSV file by its column and by
// the other cells of its row, and speaks plugin protocol 1
// (docs/plugin-protocol.md) through package wire, one request a run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package csv

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "csv"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-csv/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "column", Type: wire.TypeString, Required: true},
	{Name: "where", Type: wire.TypeMap},
	{Name: "header", Type: wire.TypeBool},
	{Name: "dialect", Type: wire.TypeString},
	{Name: "delimiter", Type: wire.TypeString},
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

// describe is what an entry of spec s returns.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label()}
}

// extract is the reply to an extract request: the cells the spec names in
// each file, in the files' order; an error when a file does not parse; and
// no value, saying why, when the spec's where matches no row.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := serve.EachFile(req.Files, s.read)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0 && len(s.where) > 0:
		return serve.NoValue(s.noRow(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
