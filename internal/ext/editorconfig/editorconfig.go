// Package editorconfig is the EditorConfig extractor plugin,
// errata-ext-editorconfig. It provides one kind, editorconfig, which reads
// the value EditorConfig gives a key for a path: the .editorconfig files
// from the path's directory up to one whose preamble says root = true,
// their sections matched against the path as the specification's globs
// match, the later section and the nearer file taking precedence. It reads
// what editorconfig-core-c, editorconfig-core-py and editorconfig-core-js
// read alike, and refuses what they read differently. It speaks plugin
// protocol 3 (docs/plugin-protocol.md) through package wire, one request a
// run: each entry's description searches .editorconfig from the path's
// directory up to the root, so errata sends every one of them that exists.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package editorconfig

import (
	"io"
	"path"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "editorconfig"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-editorconfig/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "key", Type: wire.TypeString, Required: true},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a .editorconfig is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every value is
// literal: one the cores derive from another key, such as tab_width from
// indent_size, is the text of that key's pair, which is what the cores give
// the key. The description searches .editorconfig in the path's directory
// and each directory above it, as the cores look for it.
func describe(s spec) wire.Description {
	dir := path.Dir(s.path)
	search := wire.Search{Dir: &dir, Names: []string{fileName}, Up: true}
	return wire.Description{Label: s.label(), Searches: []wire.Search{search}}
}

// extract replies to an extract request with the value EditorConfig gives
// the spec's key for its path, from the files the request carries; with
// an error when the files cannot be read as every core reads them; and
// with no value, saying why, when no file sets the key or the nearest
// setting unsets it.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	return s.resolve(req.Files, req.MaxBytes)
}
