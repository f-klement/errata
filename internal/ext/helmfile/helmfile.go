// Package helmfile is the Helmfile extractor plugin, errata-ext-helmfile.
// It provides one kind, helmfile, which reads what a Helmfile state file
// declares as Helmfile 1.9 reads it: a release's chart, version, namespace
// and values files, a repository's URL, and an environment's values files.
//
// Each file an entry names is read as `helmfile --file <file>` reads it: its
// parts split at a line of ---, Helmfile's checks of the order of its top
// keys, its documents decoded strictly against Helmfile's own types (both
// core/helmfilestate's, which the dependency kind shares), the parts and
// documents merged as Helmfile merges them, its bases layered under it,
// each release with the release templates it inherits and the kube context
// it takes. A sub-helmfile is not followed. A file Helmfile would refuse
// makes the rule unknown. It never runs Helmfile (ADR 0002): a value with a Go
// template expression in it, which Helmfile renders, is not literal, and a
// .gotmpl file, which Helmfile renders as a whole, is read for its literal
// YAML only (template.go). Its reading was measured against Helmfile
// v1.9.0 itself (testdata/oracle).
//
// It speaks plugin protocol 1 (docs/plugin-protocol.md) through package
// wire, one request a run. It reads only the bytes a request carries: a
// base is read only when the entry sends it, as context. It opens no file,
// starts no program and uses no network: the depguard rule
// helmfile-is-offline in .golangci.yml holds the package to its imports,
// and a test of cmd/errata-ext-helmfile holds what the executable links,
// since it reads YAML with errata's YAML reader.
package helmfile

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "helmfile"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-helmfile/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "release", Type: wire.TypeString},
	{Name: "repository", Type: wire.TypeString},
	{Name: "environment", Type: wire.TypeString},
	{Name: "field", Type: wire.TypeString, Required: true},
	{Name: "context", Type: wire.TypeStrings},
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

// describe is the description of an entry, the same for every spec: any
// field may hold a template expression, which makes its value not literal.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the values the spec reads in
// each file the entry does not name as context, in the files' order; with
// an error when a file cannot be read as Helmfile reads it; and with no
// value, saying where it looked, when no file declares what the spec reads.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := s.read(req.Files)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(s.nothing(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
