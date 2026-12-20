// Package codeowners is the CODEOWNERS extractor plugin,
// errata-ext-codeowners. It provides one kind, codeowners, which reads the
// owners GitHub or GitLab assigns a path: the CODEOWNERS file each forge
// reads, found where that forge looks for it, its last rule that matches
// the path, and on GitLab the last matching entry of each section, with
// its default owners, its exclusions and its optional sections.
//
// GitLab's reading follows its parser, Gitlab::CodeOwners::File and the
// classes beside it in gitlab-org/gitlab's ee/lib/gitlab/code_owners, and
// matches each pattern as Ruby's File.fnmatch does, ported in fnmatch.go.
// GitHub's parser is not public, so its reading follows GitHub's
// documentation, which says a pattern follows gitignore's rules but for
// the ones it names; a line whose reading the documentation leaves open,
// such as one holding a ! or a [, makes the rule unknown where it could
// decide the path's owners, never an owner.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// wire, one request a run: each entry's description searches the three
// places its forge looks for the file, so errata sends each one there is.
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package codeowners

import (
	"io"
	"slices"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "codeowners"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-codeowners/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "forge", Type: wire.TypeString, Required: true},
	{Name: "required", Type: wire.TypeBool},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a CODEOWNERS is not there, and which of the three
// a forge reads depends on which are.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every value is
// literal: an owner is the text the file writes. The description searches
// the places the spec's forge looks for its CODEOWNERS, from the root.
func describe(s spec) wire.Description {
	root := "."
	search := wire.Search{Dir: &root, Names: slices.Clone(s.forge.locations)}
	return wire.Description{Label: Name, Searches: []wire.Search{search}}
}

// extract replies to an extract request with the owners the spec's forge
// assigns its path, from the files the request carries; with an error when
// the file cannot be read as the forge reads it; and with no value, saying
// why, when the forge assigns the path no owner.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	return s.resolve(req.Files, req.MaxBytes)
}
