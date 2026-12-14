// Package codeowners is the CODEOWNERS extractor plugin,
// errata-ext-codeowners. It provides one kind, codeowners, which reads the
// owners GitHub or GitLab assigns a path: the CODEOWNERS file each forge
// reads, found where that forge looks for it, its last rule that matches
// the path, and on GitLab the last matching entry of each section, with
// its default owners, its exclusions and its optional sections.
//
// GitLab's reading follows its parser, Gitlab::CodeOwners::File and the
// classes beside it in gitlab-org/gitlab's ee/lib/gitlab/code_owners, and
// matches each pattern as Ruby's File.fnmatch does, ported in fnmatch.go.
// GitHub's parser is not public, so its reading follows GitHub's
// documentation, which says a pattern follows gitignore's rules but for
// the ones it names; a line whose reading the documentation leaves open,
// such as one holding a ! or a [, makes the rule unknown where it could
// decide the path's owners, never an owner.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// wire, one request a run: each entry's description searches the three
// places its forge looks for the file, so errata sends each one there is.
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package codeowners

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "codeowners"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-codeowners/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "forge", Type: wire.TypeString, Required: true},
	{Name: "required", Type: wire.TypeBool},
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
		fmt.Fprintln(stderr, "errata-ext-codeowners:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot read as the forge does is a reply, which makes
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
// entry lists, which cannot show that a CODEOWNERS is not there, and which
// of the three a forge reads depends on which are.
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
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-codeowners speaks %d", version, wire.Protocol3)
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

// built is the result of one entry's spec. Every value is literal: an
// owner is the text the file writes. The description searches the places
// the spec's forge looks for its CODEOWNERS, from the root.
func built(raw json.RawMessage) wire.Built {
	s, err := parseSpec(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	root := "."
	search := wire.Search{Dir: &root, Names: slices.Clone(s.forge.locations)}
	d := wire.Description{Label: Name, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}, Searches: []wire.Search{search}}
	return wire.Built{Spec: s.written(), Description: &d}
}

// extract replies to an extract request with the owners the spec's forge
// assigns its path, from the files the request carries; with an error when
// the file cannot be read as the forge reads it; and with no value, saying
// why, when the forge assigns the path no owner.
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
