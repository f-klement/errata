// Package azurepipelines is the Azure Pipelines extractor plugin,
// errata-ext-azure-pipelines. It provides one kind, azure-pipelines, which
// reads what one job of an Azure Pipelines YAML pipeline sees: a variable,
// a key of the job, such as pool.vmImage, or a key of one of its steps,
// such as inputs.versionSpec; and a key of a container or repository
// resource.
//
// It reads the pipeline as Azure Pipelines documents it, without running
// it (ADR 0002): the three shapes of a pipeline, of stages, of jobs and of
// steps alone; the templates it inserts and extends from the files the
// entry's templates send, and from no other repository; variables at the
// pipeline, stage, job and matrix levels, the innermost first; and the
// three syntaxes that decide when a value is known. A runtime expression,
// $[ ], is not literal, and a template expression, ${{ }}, is not literal
// but for ${{ variables.name }} of a variable the files set literally.
// $(name) is the variable's value where the agent expands macros, and a
// variable group, a predefined variable or a step that may set a variable
// before it keeps a value from being known.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// serve: the entry's templates become searches, so errata sends every file
// they name and the plugin can tell a template that is not there from one
// the entry left out. It opens no file, starts no program and uses no
// network: depguard's plugin-is-offline holds the package to its imports,
// and a test of cmd/errata-ext-azure-pipelines holds what the executable
// links.
package azurepipelines

import (
	"errors"
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "azure-pipelines"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-azure-pipelines/v0.1.0 (ADR 0021); a build from source is
// a development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "stage", Type: wire.TypeString},
	{Name: "job", Type: wire.TypeString},
	{Name: "step", Type: wire.TypeString},
	{Name: "variable", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "container", Type: wire.TypeString},
	{Name: "repository", Type: wire.TypeString},
	{Name: "templates", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a template is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every entry may
// return a value marked not literal, so its description says so.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true, Searches: s.searches()}
}

// errNoFile is the error of a request that holds no file, which errata
// never sends for an entry that names one.
var errNoFile = errors.New("errata sent no file; name the pipeline with file")

// extract replies to an extract request with the values s selects in the
// pipeline, the first of the request's files, read with the templates
// among the rest: an error when a value cannot be known from the files,
// and no value, saying why, when s selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if len(req.Files) == 0 {
		return serve.Failed(errNoFile)
	}
	values, err := s.read(req.Files, req.MaxBytes)
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files[0].Path) })
}

// nothing says why s found no value in the pipeline file.
func (s spec) nothing(file string) string {
	why := "nothing in " + file + " matches " + s.what()
	if s.raw.Variable != nil {
		why += "; no level of the pipeline sets the variable, so it may come from the pipeline's settings, the run, or a variable the agent predefines"
	}
	return why
}
