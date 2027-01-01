// Package qmake is the qmake extractor plugin, errata-ext-qmake. It
// provides one kind, qmake, which reads the list a variable of a Qt
// project file holds once qmake has read the .pro file and the .pri files
// it includes, such as VERSION, TARGET, QT or DEFINES, without running
// qmake, and speaks plugin protocol 1 (docs/plugin-protocol.md) through
// package wire, one request a run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package qmake

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "qmake"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-qmake/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "variable", Type: wire.TypeString, Required: true},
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

// describe is the description of an entry of spec s. An element qmake
// computes, or sets only in a scope, is not literal, so the description
// says the kind can return one.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true}
}

// extract replies to an extract request with each element of the
// variable's list once qmake has read the project, the request's first
// file, and the files it includes; with an error when a file cannot be
// read as qmake reads it or the project includes a file the request does
// not carry; and with no value, saying why, when the list is empty.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	x, err := sent.Index(req.Files)
	if err != nil {
		return serve.Failed(err)
	}
	e := newEvaluator(x)
	if err := e.evalFile(req.Files[0], false); err != nil {
		return serve.Failed(err)
	}
	values := s.values(e)
	if len(values) == 0 {
		return serve.NoValue(s.noValue(req.Files[0].Path))
	}
	return wire.ExtractReply{Values: values}
}
