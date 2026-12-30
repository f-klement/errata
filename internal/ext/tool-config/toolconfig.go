// Package toolconfig is the language toolchain configuration plugin,
// errata-ext-tool-config. It provides one kind, tool-config, which reads the
// setting a tool of the Go, Rust, Ruby and PHP toolchains would use:
// golangci-lint, rustfmt, Clippy, Cargo, RuboCop, PHPStan or PHPUnit. Each
// tool looks for its configuration in an order of its own, and some layer
// several files: Cargo merges every .cargo/config.toml from the directory up,
// RuboCop follows inherit_from and PHPStan its includes. The plugin finds the
// files as the tool does (tools.go cites each tool's documentation and the
// release its order was measured with) and returns the setting, at the line
// that sets it. It speaks plugin protocol 3 (docs/plugin-protocol.md)
// through package serve, one request a run: each entry's description
// searches the names its tool tries, so errata sends every one of them that
// exists.
//
// It never runs a tool and evaluates nothing: a value the tool would read
// as other text, such as YAML's 0x10 or PHPStan's %rootDir%, is returned as
// the file wrote it and marked not literal.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package toolconfig

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "tool-config"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-tool-config/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "tool", Type: wire.TypeString, Required: true},
	{Name: "key", Type: wire.TypeString, Required: true},
	{Name: "dir", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a file the tool would read first is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s: its values may be
// not literal, and it searches the names the tool tries, from dir.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true, Searches: s.searches()}
}

// extract replies to an extract request with the setting the tool would
// use, found among the request's files as the tool finds its
// configuration: the values, an error when a file the tool reads does not
// parse or the tool's choice depends on what errata does not see, or no
// value, saying why, when no file the tool reads sets the key.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, none, err := s.find(req, req.MaxBytes)
	switch {
	case err != nil:
		return serve.Failed(err)
	case none != "":
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
