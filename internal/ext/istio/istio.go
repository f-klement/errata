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
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"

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
// does, and returns the status to exit with: 0 with a reply written, 2 with
// a request it cannot answer, whose reason goes to stderr.
func Main(stdin io.Reader, stdout, stderr io.Writer) int {
	request, err := io.ReadAll(stdin)
	if err == nil {
		var reply []byte
		if reply, err = Respond(request); err == nil {
			_, err = stdout.Write(reply)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "errata-ext-istio:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot parse is a reply, which makes the rule unknown.
func Respond(request []byte) ([]byte, error) {
	var head struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(request, &head); err != nil {
		return nil, fmt.Errorf("the request is no JSON object: %w", err)
	}
	switch head.Op {
	case wire.OpDescribe:
		return describe(request)
	case wire.OpBuild:
		return build(request)
	case wire.OpExtract:
		return extract(request)
	}
	return nil, fmt.Errorf("the request's op is %s, none of describe, build and extract", strconv.Quote(head.Op))
}

// speaks are the versions of the protocol the plugin speaks, lowest
// first: 1, and 5, in which it says it reads rendered objects, so an entry
// of its kind may read a chart's or a kustomization's render.
var speaks = []int{wire.Protocol, wire.Protocol5}

// describe replies to a describe request: the newest version of speaks
// that errata offers, else the versions the plugin speaks. In protocol 5
// the reply names extract as its operation and says the plugin reads
// rendered objects.
func describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	chosen := 0
	for _, v := range speaks {
		if slices.Contains(req.Protocols, v) {
			chosen = v
		}
	}
	if chosen == 0 {
		return json.Marshal(wire.Version{Protocols: speaks, Name: Name, Version: Version})
	}
	d := wire.DescribeReply{Protocol: chosen, Name: Name, Version: Version, Where: wire.WhereFiles, Fields: fields}
	if chosen == wire.Protocol5 {
		d.Operations, d.Rendered = []string{wire.OpExtract}, true
	}
	return json.Marshal(d)
}

// checkProtocol refuses a request written in a version the plugin does not
// speak.
func checkProtocol(version int) error {
	if !slices.Contains(speaks, version) {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-istio speaks 1 and 5", version)
	}
	return nil
}

// build replies to a build request with one result for each entry, in
// order: its spec with every default written out and its description, or
// why the spec is refused.
func build(request []byte) ([]byte, error) {
	var req wire.BuildRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if err := checkProtocol(req.Protocol); err != nil {
		return nil, err
	}
	out := wire.BuildReply{Built: make([]wire.Built, len(req.Entries))}
	for i, e := range req.Entries {
		out.Built[i] = built(e.Spec)
	}
	return json.Marshal(out)
}

// built is the result of one entry's spec. Every entry may return a value
// marked not literal, so its description says so.
func built(raw json.RawMessage) wire.Built {
	s, err := parseSpec(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	d := wire.Description{Label: Name, NotLiteral: true, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
	return wire.Built{Spec: s.written(), Description: &d}
}

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order and each file's order; with an error
// when a file does not parse or errata cannot vouch for what it reads; and
// with no value, saying why, when the spec selects nothing.
func extract(request []byte) ([]byte, error) {
	var req wire.ExtractRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if err := checkProtocol(req.Protocol); err != nil {
		return nil, err
	}
	s, err := parseSpec(req.Spec)
	if err != nil {
		return nil, fmt.Errorf("the extract request's spec: %w", err)
	}
	values, none, err := s.read(req.Files, req.MaxBytes)
	if err != nil {
		msg := err.Error()
		return json.Marshal(wire.ExtractReply{Error: &msg})
	}
	if len(values) == 0 {
		return json.Marshal(wire.ExtractReply{NoValue: &none})
	}
	return json.Marshal(wire.ExtractReply{Values: values})
}
