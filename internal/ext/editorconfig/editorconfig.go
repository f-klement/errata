// Package editorconfig is the EditorConfig extractor plugin,
// errata-ext-editorconfig. It provides one kind, editorconfig, which reads
// the value EditorConfig gives a key for a path: the .editorconfig files
// from the path's directory up to one whose preamble says root = true,
// their sections matched against the path as the specification's globs
// match, the later section and the nearer file taking precedence. It reads
// what editorconfig-core-c, editorconfig-core-py and editorconfig-core-js
// read alike, and refuses what they read differently. It speaks plugin
// protocol 3 (docs/plugin-protocol.md) through package wire, one request a
// run: each entry's description searches .editorconfig from the path's
// directory up to the root, so errata sends every one of them that exists.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package editorconfig

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "editorconfig"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-editorconfig/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "key", Type: wire.TypeString, Required: true},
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
		fmt.Fprintln(stderr, "errata-ext-editorconfig:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// files the plugin cannot read as the cores do are a reply, which makes
// the rule unknown.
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

// describe replies to a describe request: protocol 3 when errata offers it,
// else the versions the plugin speaks. Protocol 1 sends only the files an
// entry lists, which cannot show that a .editorconfig is not there.
func describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if !slices.Contains(req.Protocols, wire.Protocol3) {
		return json.Marshal(wire.Version{Protocols: []int{wire.Protocol3}, Name: Name, Version: Version})
	}
	return json.Marshal(wire.DescribeReply{Protocol: wire.Protocol3, Name: Name, Version: Version,
		Operations: []string{wire.OpExtract}, Where: wire.WhereFiles, Fields: fields})
}

// checkProtocol refuses a request written in a version other than 3.
func checkProtocol(version int) error {
	if version != wire.Protocol3 {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-editorconfig speaks %d", version, wire.Protocol3)
	}
	return nil
}

// build replies to a build request with one result for each entry, in
// order: its spec as errata keeps it and its description, or why the spec
// is refused.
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

// built is the result of one entry's spec. Every value is literal: one the
// cores derive from another key, such as tab_width from indent_size, is
// the text of that key's pair, which is what the cores give the key. The
// description searches .editorconfig in the path's directory and each
// directory above it, as the cores look for it.
func built(raw json.RawMessage) wire.Built {
	s, err := parseSpec(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	dir := path.Dir(s.path)
	search := wire.Search{Dir: &dir, Names: []string{fileName}, Up: true}
	d := wire.Description{Label: s.label(), Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}, Searches: []wire.Search{search}}
	return wire.Built{Spec: s.written(), Description: &d}
}

// extract replies to an extract request with the value EditorConfig gives
// the spec's key for its path, from the files the request carries; with
// an error when the files cannot be read as every core reads them; and
// with no value, saying why, when no file sets the key or the nearest
// setting unsets it.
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
	return json.Marshal(s.resolve(req.Files, req.MaxBytes))
}
