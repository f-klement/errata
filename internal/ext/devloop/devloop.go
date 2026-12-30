// Package devloop is the dev loop config extractor plugin, errata-ext-devloop.
// It provides one kind, devloop, which reads the files of three tools that
// build and deploy an application to a cluster while it is developed:
// Skaffold's skaffold.yaml, DevSpace's devspace.yaml and Tilt's Tiltfile.
//
// Of a skaffold.yaml or a devspace.yaml it reads a path in the effective
// configuration: the file with the profiles an entry names applied, as
// each tool applies them (skaffold.go, devspace.go). Of a Tiltfile, which
// is Starlark, it reads an argument of a call, such as the dockerfile a
// docker_build passes, through the Starlark parse the bazel kind reads
// with (tilt.go). It also lists every image the files build and every
// profile they define.
//
// It runs none of the tools and evaluates nothing: a value a template, a
// variable or Starlark computes is returned as the file wrote it and
// marked not literal, and so is one a profile errata cannot apply may
// change, such as one that activates itself from the environment. What the
// plugin does not follow, such as a configuration another file requires,
// makes the rule unknown and names it.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule devloop-is-offline in
// .golangci.yml holds the package to an allow list of imports, and a test
// of cmd/errata-ext-devloop builds the plugin and holds every function it
// links from os, syscall, golang.org/x/sys, io/fs, path/filepath, net and
// the packages below them to what a baseline program built beside it
// links.
package devloop

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "devloop"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-devloop/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "tool", Type: wire.TypeString},
	{Name: "profiles", Type: wire.TypeStrings},
	{Name: "key", Type: wire.TypeString},
	{Name: "call", Type: wire.TypeString},
	{Name: "arg", Type: wire.TypeString},
	{Name: "where", Type: wire.TypeMap},
	{Name: "list", Type: wire.TypeString},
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

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order and each file's order; with an error
// when a file cannot be read as its tool reads it, or not within deadline;
// and with no value, saying why, when the spec selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	out := &output{limit: req.MaxBytes, values: []wire.Value{}}
	for _, f := range req.Files {
		_, err := serve.Within(expired.C, func() (struct{}, error) { return struct{}{}, s.read(f, req.Files, out) },
			func() error { return serve.Late(f.Path, deadline) })
		if err != nil {
			return serve.Failed(err)
		}
	}
	if len(out.values) > 0 || len(req.Files) == 0 {
		return wire.ExtractReply{Values: out.values}
	}
	return serve.NoValue(s.nothing(req.Files))
}
