// Package makefile is the Makefile extractor plugin, errata-ext-make. It
// provides one kind, make, which reads a Makefile as GNU make reads it, or
// as BSD make does when the entry says so: the value a variable holds once
// make has read the file and the files it includes, the prerequisites of a
// target, or the recipe lines of a target that match a pattern.
//
// No Go library reads a Makefile as make does with each value's line, so
// the reader is written here, after GNU make 4.4's read.c and the GNU make
// manual, and checked against GNU make 4.4.1's own database (make -p) over
// generated files (oracle_test.go). It expands what make expands while it
// reads, from the variables the files define, and runs nothing: a value
// that needs a shell, a function, the environment, the command line or a
// branch of a conditional is not literal, and a line that could define
// anything, such as $(eval ...) or an include errata cannot read, makes
// every value after it not literal.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// wire, one request a run: each entry's description searches the
// Makefiles make prefers to the entry's own and the files the entry's
// includes names. It reads only the bytes a request carries. It opens no
// file, starts no program and uses no network: the depguard rule
// plugin-is-offline in .golangci.yml holds the package to an allow list of
// imports that do none of these.
package makefile

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "make"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-make/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "variable", Type: wire.TypeString},
	{Name: "target", Type: wire.TypeString},
	{Name: "recipe", Type: wire.TypeString},
	{Name: "dialect", Type: wire.TypeString},
	{Name: "includes", Type: wire.TypeStrings},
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
		fmt.Fprintln(stderr, "errata-ext-make:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot read as make does is a reply, which makes the
// rule unknown.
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
// entry lists, which cannot show that a file an include names is not
// there, or that a GNUmakefile beside the Makefile is.
func describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if !slices.Contains(req.Protocols, wire.Protocol3) {
		return json.Marshal(wire.Version{Protocols: []int{wire.Protocol3}, Name: Name, Version: Version})
	}
	return json.Marshal(wire.DescribeReply{Protocol: wire.Protocol3, Name: Name, Version: Version,
		Operations: []string{wire.OpExtract}, Where: wire.WhereFile, Fields: fields})
}

// checkProtocol refuses a request written in a version other than 3.
func checkProtocol(version int) error {
	if version != wire.Protocol3 {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-make speaks %d", version, wire.Protocol3)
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

// built is the result of one entry's spec. Every entry may return a value
// marked not literal, so its description says so.
func built(raw json.RawMessage) wire.Built {
	s, err := parseSpec(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	d := wire.Description{Label: Name, NotLiteral: true, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}, Searches: s.searches()}
	return wire.Built{Spec: s.written(), Description: &d}
}

// extract replies to an extract request with the values the spec reads in
// the files the request carries: an error when make would read them
// otherwise than the plugin can tell, and no value, saying why, when the
// files define none.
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
