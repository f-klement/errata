// Package istio is the Istio routing extractor plugin, errata-ext-istio. It
// provides one kind, istio, which reads the networking.istio.io objects of
// Kubernetes manifests (VirtualService, DestinationRule, Gateway and
// ServiceEntry, at v1, v1beta1 and v1alpha3) and the Services beside them.
// It reads a path in the objects a selector names, and it lists what the
// routes of the VirtualServices name next to what answers each name: the
// destination hosts and the Service or ServiceEntry that answers each, the
// subsets and the DestinationRule that defines each, the ports and the
// Service port that exposes each, and the gateways a VirtualService binds
// next to the Gateways that exist. A rule then holds the two lists to
// each other. It speaks plugin protocols 1 and 5 (docs/plugin-protocol.md)
// through package wire, one request a run; in 5 an entry may read the
// objects a provider renders from a chart or a kustomization.
//
// It parses a manifest as the k8s kind does, through core/workload: the
// same documents, JSON objects and List items, the same refusals of a node
// the file only computes, and the same marks of what a template file
// computes. A short host is resolved as Istio resolves one, by the
// namespace of the object that names it, and a host or DestinationRule an
// object exports away from that namespace answers nothing there.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule istio-is-offline in
// .golangci.yml holds the package to an allow list of imports, and since
// core also holds the built in readers' file reads, a test of
// cmd/errata-ext-istio builds the plugin and holds every function it links
// from os, syscall, golang.org/x/sys, io/fs, path/filepath, net and the
// packages below them to what a baseline program built beside it links.
package istio

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "istio"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-istio/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "virtualservice", Type: wire.TypeMap},
	{Name: "destinationrule", Type: wire.TypeMap},
	{Name: "gateway", Type: wire.TypeMap},
	{Name: "serviceentry", Type: wire.TypeMap},
	{Name: "route", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "names", Type: wire.TypeString},
	{Name: "cluster_domain", Type: wire.TypeString},
	{Name: "root_namespace", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks 1, and 5, in which it says it reads rendered objects, so an entry
// of its kind may read a chart's or a kustomization's render.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol, wire.Protocol5}, Rendered: true,
		Where: wire.WhereFiles, Fields: fields, Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry, the same for every spec. Every
// entry may return a value marked not literal, so its description says so.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order and each file's order; with an error
// when a file does not parse or errata cannot vouch for what it reads; and
// with no value, saying why, when the spec selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, none, err := s.read(req.Files, req.MaxBytes)
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
