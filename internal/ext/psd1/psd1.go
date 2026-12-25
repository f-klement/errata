// Package psd1 is the PowerShell data file plugin, errata-ext-psd1. It
// provides one kind, psd1, which reads the values a path selects in a
// .psd1 file: a module manifest, PSScriptAnalyzer settings or PSDepend
// requirements, each a hashtable in PowerShell's restricted language. It
// reads the subset Import-PowerShellDataFile takes with a reader of its
// own, never runs PowerShell, and speaks plugin protocol 1
// (docs/plugin-protocol.md) through package serve, one request a run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package psd1

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "psd1"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-psd1/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "as", Type: wire.TypeString},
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

// extract replies to an extract request with the values the spec selects
// in each file, in the files' order; with an error when a file is not one
// PowerShell loads as data, or errata cannot vouch that it is; and with no
// value, saying why, when the path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := serve.EachFile(req.Files, func(f wire.File, room int) ([]wire.Value, error) {
		return s.read(f, room, req.MaxBytes)
	})
	return serve.Reply(values, err, req.Files, func() string { return s.noValue(req.Files) })
}
