// Package bazel is the Bazel extractor plugin, errata-ext-bazel. It
// provides one kind, bazel, which reads an argument of a call in a Bazel
// file: a BUILD or WORKSPACE file, a MODULE.bazel, a REPO.bazel or a .bzl
// file, such as the version a MODULE.bazel's bazel_dep passes for one
// module, selected by its other arguments.
//
// It parses with buildtools' build package, buildifier's parser, and runs
// nothing: Starlark is a language, and only a literal argument, a string,
// an int, True, False or None, is a literal value. Anything the file
// computes, a name, a call, a load's binding, select(), an operator or a
// string's formatting, is returned as the file wrote it and marked not
// literal, and so is any argument of a call that may run more than once
// or not at all, such as one in a def's body. buildtools reads more than
// Bazel does, so the plugin refuses what Bazel refuses where it knows it
// (checker), rather than read a value from a file Bazel never loads.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugin links, buildtools' among them, to the same.
package bazel

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "bazel"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-bazel/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "call", Type: wire.TypeString, Required: true},
	{Name: "arg", Type: wire.TypeString, Required: true},
	{Name: "where", Type: wire.TypeMap},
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
		fmt.Fprintln(stderr, "errata-ext-bazel:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot read as Bazel does is a reply, which makes the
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
		return builds(request)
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
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-bazel speaks %d", version, wire.Protocol)
	}
	return nil
}

// builds replies to a build request with one result for each entry, in
// order: its spec as errata keeps it and its description, or why the spec
// is refused.
func builds(request []byte) ([]byte, error) {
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

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second

// extract replies to an extract request with the values the spec selects
// in each file, in the files' order and each file's order; with an error
// when a file cannot be read as Bazel reads it, or not within deadline;
// and with no value, saying why, when no call passes the arg. When a
// MODULE.bazel includes a file the request does not carry, the reply is
// an error naming it, values found or not, since calls there would go
// unread and a rule over many calls would pass on a part of them.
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
	all := found{values: []wire.Value{}}
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	for _, f := range req.Files {
		left := room{values: wire.MaxValues - len(all.values), text: req.MaxBytes - all.text}
		got, err := within(expired.C, f.Path, func() (found, error) { return s.read(f, left, req.MaxBytes) })
		if err != nil {
			msg := err.Error()
			return json.Marshal(wire.ExtractReply{Error: &msg})
		}
		all.values = append(all.values, got.values...)
		all.text += got.text
		all.calls += got.calls
		all.includes = append(all.includes, got.includes...)
	}
	if missing := unsent(all.includes, req.Files); len(missing) > 0 {
		msg := missing[0].from + " includes " + strings.Join(paths(missing), ", ") + ", which the request's files do not hold, and calls of " + s.callText() + " there would go unread; add them to files"
		return json.Marshal(wire.ExtractReply{Error: &msg})
	}
	if len(all.values) > 0 || len(req.Files) == 0 {
		return json.Marshal(wire.ExtractReply{Values: all.values})
	}
	msg := s.nothing(req.Files, all.calls)
	return json.Marshal(wire.ExtractReply{NoValue: &msg})
}

// unsent are the includes of files that files does not hold, each file
// once, in order.
func unsent(includes []include, files []wire.File) []include {
	seen := make(map[string]bool, len(files)+len(includes))
	for _, f := range files {
		seen[f.Path] = true
	}
	var out []include
	for _, inc := range includes {
		if !seen[inc.path] {
			seen[inc.path] = true
			out = append(out, inc)
		}
	}
	return out
}

// paths are the included paths of includes.
func paths(includes []include) []string {
	out := make([]string, len(includes))
	for i, inc := range includes {
		out[i] = inc.path
	}
	return out
}

// within is what read returns, or an error naming path and deadline when
// expired fires first. read runs in a goroutine that hands its result to
// a buffered channel, so it ends when read does, waited on or not, and
// never keeps the process alive: the plugin exits once Main returns.
func within(expired <-chan time.Time, path string, read func() (found, error)) (found, error) {
	type result struct {
		found found
		err   error
	}
	done := make(chan result, 1)
	go func() {
		got, err := read()
		done <- result{got, err}
	}()
	select {
	case r := <-done:
		return r.found, r.err
	case <-expired:
		return found{}, fmt.Errorf("%s: not read within %s, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another", path, deadline)
	}
}
