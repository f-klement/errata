// Package terraform is the Terraform and OpenTofu extractor plugin,
// errata-ext-terraform. It provides one kind, terraform, which reads a fact
// of a root module with Terraform's meaning: the provider version and
// hashes the lock file pins, the constraint and source required_providers
// writes, a module call's source and version, required_version and the
// backend's settings, and the value a variable takes from its default,
// the tfvars files Terraform loads on its own and the -var-file arguments
// the entry names, in Terraform's order of precedence. Override files
// merge as Terraform merges them, and for OpenTofu a .tofu file takes the
// place of the .tf file of the same name.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md): each entry's
// description searches the module's directory for its .tf, .tf.json,
// .tofu, .tofu.json and tfvars files and its lock file, so errata sends
// every one that exists, and a file the request lacks is one the
// directory lacks.
//
// It parses the native syntax through the hcl plugin's Parse, under the
// hcl kind's bounds, and the JSON syntax with hcl/v2's json package under
// bounds of its own. It evaluates only what Terraform evaluates with no
// variable and no function, as Terraform reads a default or a tfvars
// value: a reference, a function call and an interpolation are never
// evaluated, and a value the file only computes is not literal. It never
// runs Terraform, and reads only the bytes a request carries: the
// depguard rule plugin-is-offline in .golangci.yml holds the package to
// an allow list of imports that open no file, start no program and use no
// network.
package terraform

import (
	"io"
	"slices"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "terraform"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-terraform/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "dir", Type: wire.TypeString, Required: true},
	{Name: "tool", Type: wire.TypeString},
	{Name: "provider", Type: wire.TypeString},
	{Name: "module", Type: wire.TypeString},
	{Name: "variable", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "var_files", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry
// lists, which cannot show that a tfvars file is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// The files Terraform takes from a root module's directory: by name, and
// by the suffixes of its configuration and its tfvars files.
const (
	lockName    = ".terraform.lock.hcl"
	tfvarsName  = "terraform.tfvars"
	tfvarsJSON  = "terraform.tfvars.json"
	autoSuffix  = ".auto.tfvars"
	autoJSON    = ".auto.tfvars.json"
	tfSuffix    = ".tf"
	tfJSON      = ".tf.json"
	tofuSuffix  = ".tofu"
	tofuJSON    = ".tofu.json"
	jsonSuffix  = ".json"
	overrideStr = "override"
)

// describe is the description of an entry of spec s. Any value may be
// one a file computes, so it says that values may be not literal. Its
// first search sends every file of the directory Terraform or OpenTofu
// reads, and the var files; its second sends the files Terraform opens by
// name in any case, since on a file system that ignores case Terraform
// opens Terraform.tfvars for terraform.tfvars.
func describe(s spec) wire.Description {
	dir := s.dir
	names := []string{lockName, tfvarsName, tfvarsJSON}
	for _, f := range s.varFiles {
		if !slices.Contains(names, f) {
			names = append(names, f)
		}
	}
	all := wire.Search{Dir: &dir, Names: names,
		Patterns: []string{"*" + tfSuffix, "*" + tfJSON, "*" + tofuSuffix, "*" + tofuJSON, "*" + autoSuffix, "*" + autoJSON}}
	folded := wire.Search{Dir: &dir, Names: []string{}, Patterns: names, Fold: true}
	return wire.Description{Label: s.label(), NotLiteral: true, Searches: []wire.Search{all, folded}}
}

// extract replies to an extract request with the values the spec reads
// in the module the request's files make up; with an error when a file
// Terraform would read does not parse, when Terraform would refuse the
// module, or when the files are not read within deadline; and with no
// value, saying why, when the module does not set what the spec reads.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	r, err := serve.Within(expired.C, func() (result, error) { return s.read(req.Files, req.MaxBytes) },
		func() error { return serve.Late(serve.FilesText(req.Files), deadline) })
	switch {
	case err != nil:
		return serve.Failed(err)
	case r.nothing != "":
		return serve.NoValue(r.nothing)
	}
	return wire.ExtractReply{Values: r.values}
}

// result is what a read found: values, or why there is none.
type result struct {
	values  []wire.Value
	nothing string
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error before errata kills
// it. Tests set it shorter.
var deadline = 20 * time.Second
