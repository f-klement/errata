// Package webserver is the web server configuration extractor plugin,
// errata-ext-webserver. It provides one kind, webserver, which reads the
// arguments of directives in an nginx configuration, a Caddyfile or an
// HAProxy configuration, selected by one path grammar over one tree of
// directives that a lexer of each server's own fills.
//
// It reads every format without running the server (ADR 0002). Each lexer
// is a port of the server's own: nginx's ngx_conf_read_token, Caddy's
// caddyfile lexer and parser, and HAProxy's parse_line and the section and
// conditional handling of its cfgparse.c. nginx's includes and Caddy's
// imports are read from the files the request carries, through the
// entry's includes and mounts; HAProxy's proxies take what their defaults
// section sets. A variable, an environment placeholder or a runtime
// placeholder is returned as written and marked not literal.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// serve: the entry's includes become searches, so errata sends every file
// a pattern matches and the plugin can tell a file that is not there from
// one the entry left out. It opens no file, starts no program and uses no
// network: depguard's plugin-is-offline holds the package to its imports,
// and a test of cmd/errata-ext-webserver holds what the executable links.
package webserver

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "webserver"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-webserver/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "format", Type: wire.TypeString, Required: true},
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "includes", Type: wire.TypeStrings},
	{Name: "mounts", Type: wire.TypeMap},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a file an include's pattern matches is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every entry may
// return a value marked not literal, so its description says so.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name + ", " + string(s.format), NotLiteral: true, Searches: s.searches()}
}

// extract replies to an extract request with the values the path selects
// in the entry's file, the first of the request's, read with the files
// its includes or imports name: an error when the server would read them
// otherwise than the plugin can tell, and no value, saying where it
// looked, when the path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if len(req.Files) == 0 {
		return serve.Failed(errNoFile)
	}
	t, err := s.read(req.Files)
	if err != nil {
		return serve.Failed(err)
	}
	values, err := t.selectValues(s.sel)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue("the path " + s.path + " selects nothing in " + req.Files[0].Path)
	}
	return wire.ExtractReply{Values: values}
}
