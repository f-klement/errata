// Package taskrunner is the task runner extractor plugin,
// errata-ext-taskrunner. It provides one kind, taskrunner, which reads a
// variable of a task runner's file as the tool reads it: a justfile's
// variables, recipe parameter defaults and settings as just reads them, a
// Taskfile's vars and env as go-task resolves them, and a build.ninja's
// variable bindings as ninja binds them.
//
// It reads every format without running the tool (ADR 0002): a value the
// file only computes, such as a just expression, a go-task template or a
// ninja binding that names another variable, is not literal, and a file the
// tool would refuse, or read otherwise than the plugin, makes the rule
// unknown. Each format's reading was measured against the tool itself, just
// 1.43.1, go-task 3.45.5 and ninja 1.13.2 (testdata/oracle).
//
// It speaks plugin protocol 1 (docs/plugin-protocol.md) through package
// wire, one request a run. It reads only the bytes a request carries: a
// file another one imports or includes is read only when the entry sends
// it. It opens no file, starts no program and uses no network: the depguard
// rule taskrunner-is-offline in .golangci.yml holds the package to its
// imports, and a test of cmd/errata-ext-taskrunner holds what the
// executable links, since it reads Taskfiles with errata's YAML reader.
package taskrunner

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "taskrunner"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-taskrunner/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "format", Type: wire.TypeString, Required: true},
	{Name: "var", Type: wire.TypeString},
	{Name: "env", Type: wire.TypeString},
	{Name: "setting", Type: wire.TypeString},
	{Name: "in", Type: wire.TypeString},
	{Name: "context", Type: wire.TypeStrings},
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
		fmt.Fprintln(stderr, "errata-ext-taskrunner:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot read as the tool does is a reply, which makes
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

// describe replies to a describe request: protocol 1 when errata offers it,
// else the versions the plugin speaks.
func describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if !slices.Contains(req.Protocols, wire.Protocol) {
		return json.Marshal(wire.Version{Protocols: []int{wire.Protocol}, Name: Name, Version: Version})
	}
	return json.Marshal(wire.DescribeReply{Protocol: wire.Protocol, Name: Name, Version: Version, Where: wire.WhereFiles, Fields: fields})
}

// checkProtocol refuses a request written in a version other than 1.
func checkProtocol(version int) error {
	if version != wire.Protocol {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-taskrunner speaks %d", version, wire.Protocol)
	}
	return nil
}

// build replies to a build request with one result for each entry, in
// order: its spec written one way and its description, or why the spec is
// refused.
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

// built is the result of one entry's spec. Every format may return a value
// marked not literal, such as one an expression or a template computes, so
// the description says so.
func built(raw json.RawMessage) wire.Built {
	s, err := parseSpec(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	d := wire.Description{Label: Name, NotLiteral: true, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
	return wire.Built{Spec: s.written(), Description: &d}
}

// extract replies to an extract request with the value the spec reads in
// each file the entry does not name as context, in the files' order; with
// an error when a file cannot be read as its tool reads it; and with no
// value, saying where it looked, when no file sets what the spec reads.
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
	values, err := s.read(req.Files)
	if err != nil {
		msg := err.Error()
		return json.Marshal(wire.ExtractReply{Error: &msg})
	}
	if len(values) == 0 {
		msg := s.nothing(req.Files)
		return json.Marshal(wire.ExtractReply{NoValue: &msg})
	}
	return json.Marshal(wire.ExtractReply{Values: values})
}
