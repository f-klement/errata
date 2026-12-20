// Package proto is the Protocol Buffers extractor plugin, errata-ext-proto.
// It provides one kind, proto, which reads what a .proto file declares by
// path: its package, syntax or edition, an option, a message's field
// numbers, an enum's values, a service's methods and what a message or an
// enum reserves. It speaks plugin protocol 1 (docs/plugin-protocol.md)
// through package wire, one request a run.
//
// emicklei/proto parses the file for its statements; every value is read
// from errata's own tokens of it, which follow protoc's tokenizer, and a
// statement the two read differently makes the file unknown. No import is
// read, so a value whose meaning an imported file decides, such as a
// custom option's or a default of an imported enum, is returned as the
// file writes it and marked not literal. errata makes some of the checks
// protoc makes, those docs/reference.md lists, such as a reserved number
// reused, and a file that fails one is unknown. It makes no check that
// needs an imported file, such as a type resolved, and not every check
// protoc makes of one file: a file protoc refuses may still give values,
// each one as the file writes it.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugin links to the same.
package proto

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "proto"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-proto/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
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

// extract replies to an extract request with the values the spec's path
// selects in each file, in the files' order and each file's order; with an
// error when a file does not parse or protoc refuses it, or when the files
// are not read within deadline; and with no value, saying so, when the
// path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := serve.EachFile(req.Files, func(f wire.File, room int) ([]wire.Value, error) {
		return within(expired.C, f.Path, func() ([]wire.Value, error) { return s.read(f, room, req.MaxBytes) })
	})
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}

// within is what read returns, or an error naming path and deadline when
// expired fires first (serve.Within).
func within(expired <-chan time.Time, path string, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return serve.Late(path, deadline) })
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
