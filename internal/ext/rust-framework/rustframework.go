// Package rustframework is the Rust framework configuration plugin,
// errata-ext-rust-framework. It provides one kind, rust-framework, which
// reads the setting a framework would use from the configuration files it
// reads: Rocket's Rocket.toml, its default, selected and global profiles
// merged as figment merges them; Tauri's tauri.conf.json, tauri.conf.json5
// or Tauri.toml, with the platform's file merged in as a JSON merge patch;
// and Trunk's Trunk.toml or the first of its other files, with the
// settings Trunk moves at load moved as Trunk moves them. Each file is
// parsed by errata's own reader of its format (internal/extract/toml, json,
// jsonc and yaml), so a file gives the values the toml, json, json5 and
// yaml kinds give, with the same refusals.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// wire, one request a run: each entry's description searches the names its
// framework tries, so errata sends every one of them that exists, and the
// plugin finds the file the framework would take as the framework does.
//
// It never runs a framework and evaluates nothing. What only the running
// program decides is out of its reach, and the reference says so: the
// ROCKET_, TRUNK_ and TAURI_CONFIG environment variables and command line
// options that override a file, and a version Tauri reads from a
// package.json, which is returned as the file wrote it and marked not
// literal.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network. Since its readers' packages also hold the
// reads of files a built in reader makes, a test of
// cmd/errata-ext-rust-framework builds the plugin and holds every function
// it links that could reach out of the request to what a baseline program
// links (internal/plugin/plugintest).
package rustframework

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "rust-framework"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-rust-framework/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "framework", Type: wire.TypeString, Required: true},
	{Name: "key", Type: wire.TypeString, Required: true},
	{Name: "dir", Type: wire.TypeString},
	{Name: "profile", Type: wire.TypeString},
	{Name: "platform", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a file the framework tries first is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s: the names its
// framework tries in the entry's dir, and above it for Rocket, which
// searches each directory up from where it runs. A Tauri version may be a
// path, and a TOML date is a table of its own to every framework, so a
// value may be not literal.
func describe(s spec) wire.Description {
	dir := s.dir
	if dir == "" {
		dir = "."
	}
	search := wire.Search{Dir: &dir, Names: s.fw.names(s), Up: s.fw == rocket}
	return wire.Description{Label: s.label(), NotLiteral: true, Searches: []wire.Search{search}}
}

// extract replies to an extract request with the setting the framework
// would use, from the files the request carries: the values, an error when
// a file the framework reads does not parse or the framework would refuse
// it, or no value, saying why, when the file it reads sets no such key.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	x, err := sent.Index(req.Files)
	if err != nil {
		return serve.Failed(err)
	}
	values, none, err := s.fw.read(s, x)
	switch {
	case err != nil:
		return serve.Failed(err)
	case none != "":
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
