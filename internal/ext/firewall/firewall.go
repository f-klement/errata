// Package firewall is the firewall ruleset extractor plugin,
// errata-ext-firewall. It provides one kind, firewall, which reads a host
// firewall's saved rules into one record for each rule and each chain: an
// iptables-restore file, such as ufw's user.rules, as iptables-restore and
// ip6tables-restore read it, or an nftables config as nft -f reads it, with
// its includes followed among the request's files and its defines
// substituted. It speaks plugin protocol 1 (docs/plugin-protocol.md)
// through package wire, one request a run.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package firewall

import (
	"io"
	"slices"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "firewall"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-firewall/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "format", Type: wire.TypeString, Required: true},
	{Name: "etc", Type: wire.TypeString},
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

// describe is the description of an entry of spec s. Every entry returns
// records of recordFields, and a record that depends on what the files do
// not hold, such as a define or an include errata cannot resolve, is not
// literal.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true, Shape: wire.ShapeRecord, Fields: slices.Clone(recordFields)}
}

// extract replies to an extract request with the records of the files, in
// the order the tool would load them, or with an error when a file cannot
// be read as the tool reads it.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	recs, err := s.read(req.Files, req.MaxBytes)
	if err != nil {
		return serve.Failed(err)
	}
	values, err := toValues(recs)
	if err != nil {
		return serve.Failed(err)
	}
	return wire.ExtractReply{Values: values}
}
