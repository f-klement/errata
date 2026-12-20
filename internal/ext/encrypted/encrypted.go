// Package encrypted is the encrypted secrets extractor plugin,
// errata-ext-encrypted. It provides one kind, encrypted, which reads what a
// repository states about its encrypted secrets without decrypting them:
// the key paths, master keys and lastmodified of a SOPS file in YAML, JSON,
// dotenv or INI, the keys, scope and template of a Bitnami SealedSecret, and
// the name and key of each Secret key a workload reads beside the Secret keys
// those sources make. It speaks plugin protocol 1 (docs/plugin-protocol.md)
// through package wire, one request a run.
//
// A value the file holds encrypted is not literal, and its text is
// ENC[AES256_GCM] or <sealed> in place of its ciphertext, which no reply
// carries. The plugin reads no key, runs neither sops nor kubeseal and
// reaches no key service.
//
// It reads YAML and JSON with errata's own parsers (internal/extract/yaml and
// internal/extract/json), a manifest's objects and pod specs with
// core/workload, the object model the k8s kind reads with, and a path with
// core's path reading. It reads only the bytes a request carries. It opens
// no file, starts no program and uses no network: the depguard rule
// encrypted-is-offline in .golangci.yml holds the package to an allow list
// of imports, and since core also holds the built in readers' file reads, a
// test of cmd/errata-ext-encrypted builds the plugin and holds every
// function it links from os, syscall, golang.org/x/sys, io/fs,
// path/filepath, net and the packages below them to what a baseline program
// built beside it links, as the jsonl plugin's test does.
package encrypted

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "encrypted"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-encrypted/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "read", Type: wire.TypeString, Required: true},
	{Name: "path", Type: wire.TypeString},
	{Name: "name", Type: wire.TypeString},
	{Name: "type", Type: wire.TypeString},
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

// describe is the description of an entry of spec s.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name + ", " + s.read, NotLiteral: true}
}

// extract replies to an extract request with the values the spec reads
// from each file, in the files' order; with an error when a file is one
// the kind cannot read as sops or kubectl would; and with no value, saying
// why, when no file holds what the spec reads.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	r := newReading(s, req.MaxBytes)
	for _, f := range req.Files {
		if err := r.file(f); err != nil {
			return serve.Failed(err)
		}
	}
	if !r.found {
		return serve.NoValue(s.nothing(len(req.Files)))
	}
	return wire.ExtractReply{Values: r.out}
}
