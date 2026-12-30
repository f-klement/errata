// Package serve is the server half of an extractor plugin built from this
// repository: it reads the one request a run gets, dispatches describe,
// build and extract, chooses the protocol version and refuses a request
// written in another, builds each entry of a build request in order,
// refusing alone an entry whose label or searches errata would refuse, and
// keeps an extract's count of values across its files. A plugin hands it a
// Kind, which holds only what differs between plugins, and its own package
// keeps its spec, its description of an entry and its read of the files.
//
// It imports nothing of errata's but wire, and from the standard
// library only packages that open no file, start no program and use no
// network, so a plugin that imports it stays inside plugin-is-offline
// (ADR 0024).
package serve

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Protocols are the versions of the protocol this package answers for an
// extractor plugin, lowest first: 1; 3, whose build reply may name the
// searches of an entry's tool; 5, whose describe reply may say the plugin
// reads rendered objects; 7, whose extract request may name the paths
// the searches found to be no directory; and 8, whose searches may name
// directories and match a pattern at any depth. Versions 2, 4 and 6 add only what
// a provider uses, so an extractor plugin speaks the version below one of
// them. A plugin moves to a new version by one change here, which answers
// it, and the version added to its Kind's Speaks.
var Protocols = []int{wire.Protocol, wire.Protocol3, wire.Protocol5, wire.Protocol7, wire.Protocol8}

// Kind is one extractor plugin: what it says of itself in describe, and the
// functions of its own package that read a spec, describe an entry and
// read an extract request's files. S is its spec.
type Kind[S any] struct {
	// Name is the key of its kind; the plugin is errata-ext-<Name>.
	Name string
	// Version is its release as describe writes it, without a v.
	Version string
	// Speaks are the versions of the protocol it speaks, lowest first, each
	// one of Protocols. describe chooses the newest of them errata offers.
	Speaks []int
	// Rendered says it reads Kubernetes objects, which describe says in
	// protocol 5 and later, so an entry of its kind may read a render.
	Rendered bool
	// NeedsFile says an entry of its kind must name its file, which
	// describe says in protocol 8 and later, so errata refuses an entry
	// whose searches would stand in for it.
	NeedsFile bool
	// Where is describe's where: wire.WhereFile or wire.WhereFiles.
	Where string
	// Fields are the keys an entry takes besides errata's, in the order
	// errata list prints them.
	Fields []wire.Field
	// Parse reads an entry's spec, or says why it is refused.
	Parse func(raw json.RawMessage) (S, error)
	// Written is a spec as build returns it, every default written out.
	Written func(s S) json.RawMessage
	// Description is what an entry of spec s returns. A Shape left empty is
	// flat, and Fields and Reads left nil are empty: wire writes a nil
	// slice as null, which errata refuses in every member.
	Description func(s S) wire.Description
	// Extract is the reply to an extract request whose spec Parse read as
	// s: values, an error, or why there is no value.
	Extract func(s S, req wire.ExtractRequest) wire.ExtractReply
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with: 0 with a reply written, 2
// with a request it cannot answer, whose reason goes to stderr.
func (k Kind[S]) Main(stdin io.Reader, stdout, stderr io.Writer) int {
	request, err := io.ReadAll(stdin)
	if err == nil {
		var reply []byte
		if reply, err = k.Respond(request); err == nil {
			_, err = stdout.Write(reply)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "errata-ext-"+k.Name+":", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol,
// or a Kind this package cannot answer for; a file the plugin cannot parse
// is a reply, which makes the rule unknown.
func (k Kind[S]) Respond(request []byte) ([]byte, error) {
	if err := k.check(); err != nil {
		return nil, err
	}
	var head struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(request, &head); err != nil {
		return nil, fmt.Errorf("the request is no JSON object: %w", err)
	}
	switch head.Op {
	case wire.OpDescribe:
		return k.describe(request)
	case wire.OpBuild:
		return k.build(request)
	case wire.OpExtract:
		return k.extract(request)
	}
	return nil, fmt.Errorf("the request's op is %s, none of describe, build and extract", strconv.Quote(head.Op))
}

// check refuses a Kind whose Speaks is empty, out of order, or names a
// version Protocols does not hold, or that is Rendered and speaks no
// version that can say so, or that needs an entry's file and speaks no
// version that can say so. It holds every plugin to what this package
// answers: each plugin's tests send their requests through Respond, so a
// plugin that states another version fails them all.
func (k Kind[S]) check() error {
	if len(k.Speaks) == 0 {
		return fmt.Errorf("errata-ext-%s speaks no version of the protocol", k.Name)
	}
	for i, v := range k.Speaks {
		if !slices.Contains(Protocols, v) {
			return fmt.Errorf("errata-ext-%s speaks protocol %d, which package serve does not answer; it answers %s", k.Name, v, versions(Protocols))
		}
		if i > 0 && v <= k.Speaks[i-1] {
			return fmt.Errorf("errata-ext-%s lists the versions it speaks as %s, not lowest first", k.Name, versions(k.Speaks))
		}
	}
	return k.checkSays()
}

// checkSays refuses a Kind that is Rendered, or needs an entry's file,
// and speaks no version that can say so.
func (k Kind[S]) checkSays() error {
	newest := k.Speaks[len(k.Speaks)-1]
	if k.Rendered && newest < wire.Protocol5 {
		return fmt.Errorf("errata-ext-%s reads rendered objects and speaks %s, none of which says so", k.Name, versions(k.Speaks))
	}
	if k.NeedsFile && newest < wire.Protocol8 {
		return fmt.Errorf("errata-ext-%s needs an entry's file and speaks %s, none of which says so", k.Name, versions(k.Speaks))
	}
	return nil
}

// describe replies to a describe request: the newest version of Speaks
// that errata offers, else the versions the plugin speaks. From protocol 2
// on the reply names extract as its operation, from 5 on it says
// whether the plugin reads rendered objects, and from 8 on whether an
// entry must name its file.
func (k Kind[S]) describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	chosen := 0
	for _, v := range k.Speaks {
		if slices.Contains(req.Protocols, v) {
			chosen = v
		}
	}
	if chosen == 0 {
		return json.Marshal(wire.Version{Protocols: k.Speaks, Name: k.Name, Version: k.Version})
	}
	d := wire.DescribeReply{Protocol: chosen, Name: k.Name, Version: k.Version, Where: k.Where, Fields: k.Fields}
	if chosen > wire.Protocol {
		d.Operations = []string{wire.OpExtract}
	}
	if chosen >= wire.Protocol5 {
		d.Rendered = k.Rendered
	}
	if chosen >= wire.Protocol8 {
		d.NeedsFile = k.NeedsFile
	}
	return json.Marshal(d)
}

// checkProtocol refuses a request written in a version the plugin does
// not speak.
func (k Kind[S]) checkProtocol(version int) error {
	if !slices.Contains(k.Speaks, version) {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-%s speaks %s", version, k.Name, versions(k.Speaks))
	}
	return nil
}

// versions are vs as a message names them: 1, or 1 and 5.
func versions(vs []int) string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = strconv.Itoa(v)
	}
	return strings.Join(out, " and ")
}

// build replies to a build request with one result for each entry, in
// order: its spec written out and its description, or why the spec is
// refused.
func (k Kind[S]) build(request []byte) ([]byte, error) {
	var req wire.BuildRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if err := k.checkProtocol(req.Protocol); err != nil {
		return nil, err
	}
	out := wire.BuildReply{Built: make([]wire.Built, len(req.Entries))}
	for i, e := range req.Entries {
		out.Built[i] = k.built(e, req.Protocol)
	}
	return json.Marshal(out)
}

// built is the result of one entry of a build request in protocol. An
// entry whose description holds a label or searches errata would refuse
// is refused alone, naming its rule: errata refuses a reply that holds
// one, and every entry of the kind would be unknown.
func (k Kind[S]) built(e wire.Entry, protocol int) wire.Built {
	s, err := k.Parse(e.Spec)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	d := k.Description(s)
	if d.Shape == "" {
		d.Shape = wire.ShapeFlat
	}
	if d.Fields == nil {
		d.Fields = []string{}
	}
	if d.Reads == nil {
		d.Reads = []string{}
	}
	if err := checkDescription(d, protocol); err != nil {
		msg := fmt.Sprintf("errata-ext-%s describes the entry of rule %s with what errata refuses: %v", k.Name, strconv.Quote(e.Rule), err)
		return wire.Built{Error: &msg}
	}
	return wire.Built{Spec: k.Written(s), Description: &d}
}

// checkDescription refuses d, a description in protocol, by the rules
// errata reads a build reply with: its label (wire.CheckLabel) and its
// searches (wire.Description.CheckSearches), whose paths wire.CheckPath
// checks.
func checkDescription(d wire.Description, protocol int) error {
	if err := wire.CheckLabel(d.Label); err != nil {
		return err
	}
	return d.CheckSearches(protocol)
}

// extract replies to an extract request with what Extract makes of its
// spec and files. A spec Parse refuses breaks the protocol, since errata
// sends only a spec the build returned.
func (k Kind[S]) extract(request []byte) ([]byte, error) {
	var req wire.ExtractRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if err := k.checkProtocol(req.Protocol); err != nil {
		return nil, err
	}
	s, err := k.Parse(req.Spec)
	if err != nil {
		return nil, fmt.Errorf("the extract request's spec: %w", err)
	}
	return json.Marshal(k.Extract(s, req))
}
