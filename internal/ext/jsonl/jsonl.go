// Package jsonl is the JSON Lines extractor plugin, errata-ext-jsonl. It
// provides one kind, jsonl, which reads a JSON Lines or NDJSON file
// (.jsonl, .ndjson) a document a line: it applies a path to each line's
// document and returns every scalar the path selects, at that line, or each
// mapping or record the json kind hands over. It speaks plugin protocol 1
// (docs/plugin-protocol.md) through package wire, one request a run.
//
// It reads each document with errata's own JSON reader: the json kind's
// parser (internal/extract/json) and the path, filter, map and record reading
// of internal/extract/core, so a line's document gives the values a JSON file
// of that one document gives the json kind, with the same refusals.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule jsonl-is-offline in
// .golangci.yml holds the package to an allow list of imports, and since core
// also holds the json kind's file reads, a test of cmd/errata-ext-jsonl
// builds the plugin and holds every function it links from os, syscall,
// golang.org/x/sys, io/fs, path/filepath, net and the packages below them to
// what a baseline program built beside it links: the linker leaves out every
// function of core the plugin cannot call. forbidigo refuses a raw system
// call through syscall.Syscall or unix.Syscall, which the symbols cannot
// show, in every package.
package jsonl

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "jsonl"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-jsonl/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them: those of the json kind it reads, but
// embedded, and where, as the csv kind takes it.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "where", Type: wire.TypeMap},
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
// selects in each line of each file, in the files' order; with an error
// when a file is not JSON Lines errata can vouch for; and with no value,
// saying why, when the spec's where matches no document.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	r := newReading(s, req.MaxBytes)
	for _, f := range req.Files {
		if err := r.file(f); err != nil {
			return serve.Failed(err)
		}
	}
	if len(r.out) == 0 && len(s.where) > 0 && !r.matched {
		return serve.NoValue(s.noDocument(req.Files))
	}
	return wire.ExtractReply{Values: r.out}
}
