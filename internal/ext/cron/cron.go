// Package cron is the crontab extractor plugin, errata-ext-cron. It provides
// one kind, cron, which reads the schedule of each job of a crontab file as
// Vixie cron, cronie and busybox crond read the file, and speaks plugin
// protocol 1 (docs/plugin-protocol.md) through package wire, one request a
// run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package cron

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "cron"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-cron/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "format", Type: wire.TypeString, Required: true},
	{Name: "command", Type: wire.TypeString},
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

// describe is the description of an entry of spec s. A value under CRON_TZ
// or RANDOM_DELAY is not literal, so the description says the kind can
// return one.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with the schedules the spec
// selects in each file, in the files' order; with an error when a file
// cannot be read as cron reads it; and with no value, saying why, when the
// spec names a command no job runs.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := serve.EachFile(req.Files, s.read)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0 && s.command != nil:
		return serve.NoValue(s.noJob(req.Files))
	}
	return wire.ExtractReply{Values: values}
}
