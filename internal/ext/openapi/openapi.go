// Package openapi is the OpenAPI extractor plugin, errata-ext-openapi. It
// provides one kind, openapi, which reads an OpenAPI 3.0, 3.1 or 3.2
// document or a Swagger 2.0 one as its tools read it, past each local
// $ref: a path into the document, or a selector for one of the common
// claims about an API, its paths, its operationIds and its server URLs.
// Each value is at the line of the file where it is written, a file a
// $ref names included, not at the line of the $ref.
//
// A $ref is a URI reference whose fragment is a JSON Pointer (RFC 3986,
// RFC 6901). The plugin follows one into the same file or into a file of
// the request, relative to the file it stands in, and refuses a $ref that
// is remote, that leaves the repository, that names a file the request
// does not hold or nothing in one, and one OpenAPI's tools read apart:
// inside an example or an extension, beside other keys, or below a 3.1
// schema's $id.
//
// It speaks plugin protocol 1 (docs/plugin-protocol.md) through package
// wire, one request a run. It reads only the bytes a request carries. It
// opens no file, starts no program and uses no network: the depguard rule
// plugin-is-offline in .golangci.yml holds the package to an allow list of
// imports that do none of these.
package openapi

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "openapi"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-openapi/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString},
	{Name: "select", Type: wire.TypeString},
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
		fmt.Fprintln(stderr, "errata-ext-openapi:", err)
		return 2
	}
	return 0
}

// Respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot read as OpenAPI's tools do is a reply, which
// makes the rule unknown.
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
// else the versions the plugin speaks. An entry lists the files its $refs
// name, since their paths are known only once the document is read (ADR
// 0030, Consequences), so the plugin needs no search.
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
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-openapi speaks %d", version, wire.Protocol)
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

// built is the result of one entry's spec. A path may end at a value
// marked not literal, a selector never does.
func built(raw json.RawMessage) wire.Built {
	s, err := parseSpec(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	d := wire.Description{Label: Name, NotLiteral: s.selector == "", Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
	return wire.Built{Spec: s.written(), Description: &d}
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second

// extract replies to an extract request with the values the spec selects
// in each document of its files, in the files' order and each document's
// order; with an error when a file does not parse, when no file is a
// document, when a $ref cannot be followed or when the spec selects what
// has no value; and with no value, saying so, when the spec selects
// nothing.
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
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) { return s.read(req.Files, req.MaxBytes) })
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

// within is what read returns, or an error naming the files and deadline
// when expired fires first. read runs in a goroutine that hands its result
// to a buffered channel, so it ends when read does, waited on or not, and
// never keeps the process alive: the plugin exits once Main returns.
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	type result struct {
		values []wire.Value
		err    error
	}
	done := make(chan result, 1)
	go func() {
		vs, err := read()
		done <- result{vs, err}
	}()
	select {
	case r := <-done:
		return r.values, r.err
	case <-expired:
		return nil, fmt.Errorf("%s: not read within %s, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; reading takes longer on a slower or busier machine, so files near this deadline can pass it on one machine and not on another", filesText(files), deadline)
	}
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path
	}
	return "the " + strconv.Itoa(len(files)) + " files"
}

// nothing is why the spec found no value in files.
func (s spec) nothing(files []wire.File) string {
	in := filesText(files)
	switch s.selector {
	case selectPaths:
		return "the documents in " + in + " name no path"
	case selectOperationIDs:
		return "no operation of the documents in " + in + " has an operationId"
	case selectServerURLs:
		return "the documents in " + in + " list no server" // a document with none refuses, so only an empty request
	}
	return "nothing in " + in + " matches the path " + pathText(s.steps)
}

// read parses every file of the request, so a file that does not parse
// refuses even when no $ref names it, and reads each document among them
// in their order: each file whose top is a mapping with openapi or
// swagger. Every other file is one a $ref may name.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	parsed, docs, err := parseAll(files, maxBytes)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 && len(files) > 0 {
		return nil, errNoDocument
	}
	var out []wire.Value
	visits := maxBytes/4 + 1024
	for _, d := range docs {
		v, err := documentVersion(d)
		if err != nil {
			return nil, err
		}
		rd := &reader{files: parsed, v: v, visits: visits}
		vs, err := s.readDocument(rd, d, wire.MaxValues-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
		visits = rd.visits
	}
	return out, nil
}

// parseAll parses each file of files, by its path, and lists the
// documents among them in their order.
func parseAll(files []wire.File, maxBytes int64) (map[string]*source, []*source, error) {
	parsed := make(map[string]*source, len(files))
	var docs []*source
	for _, f := range files {
		root, err := parseFile(f.Path, f.Data, maxBytes)
		if err != nil {
			return nil, nil, err
		}
		parsed[f.Path] = &source{path: f.Path, root: root}
		if root.kind == mappingNode && (root.member("openapi") != nil || root.member("swagger") != nil) {
			docs = append(docs, parsed[f.Path])
		}
	}
	return parsed, docs, nil
}

// readDocument is the values the spec selects in the document d.
func (s spec) readDocument(rd *reader, d *source, limit int) ([]wire.Value, error) {
	root, err := rd.arrive(place{f: d, n: d.root, r: role{at: kindDocument}})
	if err != nil {
		return nil, err
	}
	if s.selector == "" {
		w := &walk{rd: rd, fans: s.fans(), limit: limit}
		err := w.at(root, s.steps)
		return w.out, err
	}
	sel := &selection{rd: rd, limit: limit, stack: map[*node]bool{}}
	switch s.selector {
	case selectPaths:
		err = sel.paths(root)
	case selectOperationIDs:
		err = sel.operationIDs(root)
	default:
		err = sel.serverURLs(root)
	}
	return sel.out, err
}

// openapiVersion is the version an OpenAPI 3 document declares: 3, its
// minor and its patch, with no suffix.
var openapiVersion = regexp.MustCompile(`^3\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// documentVersion is the version the document d declares in openapi or
// swagger, a string: 2.0, or 3.0.x, 3.1.x or 3.2.x. Any other refuses,
// since the plugin reads a document by its version's rules.
func documentVersion(d *source) (version, error) {
	oa, sw := d.root.member("openapi"), d.root.member("swagger")
	switch {
	case oa != nil && sw != nil:
		return version{}, fmt.Errorf("%s:%d: the document declares both openapi and swagger; keep the one of its version", d.path, sw.line)
	case sw != nil:
		return swaggerVersion(d, sw)
	}
	return openapi3Version(d, oa)
}

// swaggerVersion is the version swagger, sw in the document d, declares:
// the string 2.0, or a refusal.
func swaggerVersion(d *source, sw *node) (version, error) {
	if sw.kind != scalarNode || !sw.str || sw.odd || sw.text != "2.0" {
		return version{}, fmt.Errorf(`%s:%d: swagger is not the string "2.0", the one version Swagger has; write swagger: "2.0"`, d.path, sw.line)
	}
	return version{major: 2}, nil
}

// openapi3Version is the version openapi, oa in the document d, declares:
// a string 3.0.x, 3.1.x or 3.2.x, or a refusal.
func openapi3Version(d *source, oa *node) (version, error) {
	m := openapiVersion.FindStringSubmatch(oa.text)
	if oa.kind != scalarNode || !oa.str || oa.odd || m == nil {
		return version{}, fmt.Errorf("%s:%d: openapi is not a string such as 3.1.0, a version of OpenAPI 3", d.path, oa.line)
	}
	minor, _ := strconv.Atoi(m[1])
	if minor > 2 {
		return version{}, fmt.Errorf("%s:%d: openapi is %s, a version after 3.2, which the plugin does not read yet", d.path, oa.line, oa.text)
	}
	return version{major: 3, minor: minor}, nil
}
