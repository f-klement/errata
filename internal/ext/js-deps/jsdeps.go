// Package jsdeps is the plugin of JavaScript's other package managers,
// errata-ext-js-deps. It provides one kind, js-deps, which reads one
// package's range and resolved version where the dependency extractor does
// not: the catalogs of a pnpm workspace and the package.json ranges that
// name them, Bun's text lockfile, and Deno's configuration and lockfile.
// It speaks plugin protocol 1 (docs/plugin-protocol.md) through package
// serve, one request a run.
//
// It reads each file with errata's own readers: package.json and deno.lock
// with the json kind's parser, pnpm-workspace.yaml with the yaml kind's,
// bun.lock, deno.json and deno.jsonc with the jsonc kind's, and npm's
// reading of a range with core/npmrange, the dependency extractor's. So a
// package.json range here is the one that extractor reads, and a file it
// refuses is refused here too.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule js-deps-is-offline in
// .golangci.yml holds the package to an allow list of imports, and since
// core also holds the reads of files a built in reader makes, a test of
// cmd/errata-ext-js-deps builds the plugin and holds every function it
// links from os, syscall, golang.org/x/sys, io/fs, path/filepath, net and
// the packages below them to what a baseline program built beside it
// links.
package jsdeps

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "js-deps"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-js-deps/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's.
var fields = []wire.Field{
	{Name: "name", Type: wire.TypeString, Required: true},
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

// extract replies to an extract request with the package's values in each
// file, in the files' order, or with an error when a file is one the
// plugin cannot vouch for. A package.json range catalog: needs the
// workspace file that defines the catalog among the files, so every
// pnpm-workspace.yaml is read first.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	r, err := newReading(s, req)
	if err == nil {
		err = r.all(req.Files)
	}
	if err != nil {
		return serve.Failed(err)
	}
	return wire.ExtractReply{Values: r.out}
}
