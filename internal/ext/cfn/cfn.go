// Package cfn is the CloudFormation extractor plugin, errata-ext-cfn. It
// provides one kind, cfn, which reads an AWS CloudFormation or SAM template,
// in YAML or JSON, by section and logical id: a resource's property, a
// parameter's default, an output's value or a mapping's entry. It also reads
// the parameter files a deploy hands the template, the CLI's JSON list and
// samconfig.toml's parameter_overrides, and a CodeBuild buildspec.yml. It
// speaks plugin protocol 1 (docs/plugin-protocol.md) through package wire,
// one request a run.
//
// CloudFormation computes an intrinsic function, such as !Ref, !Sub or
// Fn::GetAtt, when it deploys the stack, so a value one gives is returned
// as the template wrote it and marked not literal. Two resolve from the
// template alone: a !Ref of a parameter whose value the template's default
// or a named parameter file sets, and a !FindInMap whose keys are literal.
// A template with the SAM transform has its Globals applied to each
// AWS::Serverless resource, as SAM documents it.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugin links, yaml.v3's and go-toml's among them, to the same.
package cfn

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "cfn"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-cfn/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "resource", Type: wire.TypeString},
	{Name: "parameter", Type: wire.TypeString},
	{Name: "output", Type: wire.TypeString},
	{Name: "mapping", Type: wire.TypeString},
	{Name: "condition", Type: wire.TypeString},
	{Name: "buildspec", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "names", Type: wire.TypeString},
	{Name: "parameters", Type: wire.TypeStrings},
	{Name: "config_env", Type: wire.TypeString},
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

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order and each file's order; with an error
// when a file does not parse, when the spec selects what has no value, or
// when the files are not read within deadline; and with no value, saying
// so, when the spec selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) { return s.read(req.Files, req.MaxBytes) })
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first (serve.Within).
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return serve.Late(filesText(files), deadline) })
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string { return serve.FilesText(files) }

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
