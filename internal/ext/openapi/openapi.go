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
	"fmt"
	"io"
	"regexp"
	"strconv"
	"time"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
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
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 1: an entry lists the files its $refs name, since their
// paths are known only once the document is read (ADR 0030, Consequences),
// so the plugin needs no search.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. A path may end at a
// value marked not literal, a selector never does.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: s.selector == ""}
}

// extract replies to an extract request with the values the spec selects
// in each document of its files, in the files' order and each document's
// order; with an error when a file does not parse, when no file is a
// document, when a $ref cannot be followed or when the spec selects what
// has no value; and with no value, saying so, when the spec selects
// nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) { return s.read(req.Files, req.MaxBytes) })
	switch {
	case err != nil:
		return serve.Failed(err)
	case len(values) == 0:
		return serve.NoValue(s.nothing(req.Files))
	}
	return wire.ExtractReply{Values: values}
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first (serve.Within).
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return late(files) })
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string { return serve.FilesText(files) }

// late is the error of files not read within deadline. A read of a
// document follows its $refs through every file, so the message names the
// reading of the files together, not the parsing of one.
func late(files []wire.File) error {
	return fmt.Errorf("%s: not read within %s, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; reading takes longer on a slower or busier machine, so files near this deadline can pass it on one machine and not on another", filesText(files), deadline)
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second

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

// parseAll parses each file of files, by its clean name (sent.Index),
// which a $ref is looked up by, and lists the documents among them in
// their order.
func parseAll(files []wire.File, maxBytes int64) (map[string]*source, []*source, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, nil, err
	}
	names := x.Names()
	parsed := make(map[string]*source, len(files))
	var docs []*source
	for i, f := range files {
		root, err := parseFile(f.Path, f.Data, maxBytes)
		if err != nil {
			return nil, nil, err
		}
		src := &source{path: f.Path, root: root}
		parsed[names[i]] = src
		if root.kind == mappingNode && (root.member("openapi") != nil || root.member("swagger") != nil) {
			docs = append(docs, src)
		}
	}
	return parsed, docs, nil
}

// readDocument is the values the spec selects in the document d.
func (s spec) readDocument(rd *reader, d *source, limit int) ([]wire.Value, error) {
	root, err := rd.arrive(place{f: d, n: d.root, r: role{at: rd.inVersion(kindDocument)}})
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
