// Package rego is the Rego extractor plugin, errata-ext-rego. It provides
// one kind, rego, which reads a rule of an Open Policy Agent policy by its
// name: the elements of a rule whose value is a constant, its default
// value, and the package and imports of the modules, from .rego files and
// from the Rego a Gatekeeper ConstraintTemplate embeds in YAML. It speaks
// plugin protocol 1 (docs/plugin-protocol.md) through package serve, one
// request a run.
//
// It parses with OPA's own parser, github.com/open-policy-agent/opa/v1/ast,
// and compiles the modules of a request with OPA's compiler, refusing the
// ones `opa check` refuses, but evaluates nothing: no rule is run and no
// built in function is called. A rule whose value depends on input, on
// data, on a call or on a comprehension, or whose body is not constant, is
// returned at its line and marked not literal, so time.now_ns, http.send
// and opa.runtime are never reached. ast links OPA's util and JSON schema
// packages, which import net/http and os for what the compiler does with
// a schema and what the loader does, so the package is held to its own
// import rule, rego-parses, in .golangci.yml, and a test of its source
// holds it to the names of ast that parse and compile offline
// (guard_test.go); a test of cmd/errata-ext-rego holds every package it
// links to the rows of testdata/beyond-offline.txt.
package rego

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "rego"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-rego/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's.
var fields = []wire.Field{
	{Name: "rule", Type: wire.TypeString},
	{Name: "default", Type: wire.TypeBool},
	{Name: "template", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "syntax", Type: wire.TypeString},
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

// describe is the description of an entry, the same for every spec. A
// rule's value may be one the policy computes, so every entry may return
// a value marked not literal.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the values the spec selects
// across the files, in the files' order and each file's order; with an
// error when a file does not parse or is not read within deadline; and
// with no value, saying so, when nothing matches.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	got, err := serve.Within(expired.C, func() (result, error) { return s.read(req.Files, req.MaxBytes) },
		func() error { return serve.Late(serve.FilesText(req.Files), deadline) })
	return serve.Reply(got.values, err, req.Files, func() string { return got.why })
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the files
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
