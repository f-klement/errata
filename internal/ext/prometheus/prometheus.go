// Package prometheus holds two extractor plugins of errata's,
// errata-ext-prometheus and errata-ext-alertmanager, which share one YAML
// reader. internal/ext/alertmanager holds only the second's version and
// its main, so each plugin's release sets the version of a package of its
// own name. The kind
// prometheus reads a Prometheus configuration, prometheus.yml, by scrape job
// or from its top, and a rule file, or the spec of a PrometheusRule object in
// a manifest, by group and by alerting or recording rule. The kind
// alertmanager reads an Alertmanager configuration, alertmanager.yml, by
// receiver, by the routes a label set reaches, or from its top. Each speaks
// plugin protocol 1 (docs/plugin-protocol.md) through package wire, one
// request a run, and prometheus speaks 5 too, in which an entry may read
// the PrometheusRule objects a provider renders.
//
// A job's scrape_interval and scrape_timeout come from global when the job
// sets none, as Prometheus applies them, and a route's receiver, group_by
// and timings from the route above it, as Alertmanager applies them. A
// scalar that holds {{ is a Go template the tool fills per alert, or a Helm
// template only a chart's render fills, and an external label that holds $
// may be expanded from the environment, so each such value is returned as
// written and marked not literal. errata parses no PromQL: an
// expr is its text.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugins link, yaml.v3's among them, to the same.
package prometheus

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

// Version is errata-ext-prometheus's release as describe writes it,
// without a v. The release sets it with -ldflags "-X <this
// package>.Version=0.1.0", from the tag errata-ext-prometheus/v0.1.0 (ADR
// 0021); a build from source is a development build.
var Version = "0.0.0-dev"

// kind is one of the two plugins: its name, the key of its kind, its
// release, the fields an entry takes besides errata's, in the order errata
// list prints them, and how it reads a spec.
type kind struct {
	name    string
	version string
	fields  []wire.Field
	parse   func(raw json.RawMessage) (spec, error)
	// speaks are the versions of the protocol the plugin speaks, lowest
	// first: 1, and for a kind that reads Kubernetes objects 5, in which
	// it says so and an entry may read a render.
	speaks []int
}

// prometheusKind is errata-ext-prometheus's kind, which reads the
// PrometheusRule objects of a render too.
var prometheusKind = kind{name: "prometheus", parse: parsePrometheus, speaks: []int{wire.Protocol, wire.Protocol5}, fields: []wire.Field{
	{Name: "job", Type: wire.TypeString},
	{Name: "group", Type: wire.TypeString},
	{Name: "alert", Type: wire.TypeString},
	{Name: "record", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "names", Type: wire.TypeString},
	{Name: "annotation", Type: wire.TypeString},
}}

// alertmanagerKind is errata-ext-alertmanager's kind.
var alertmanagerKind = kind{name: "alertmanager", parse: parseAlertmanager, speaks: []int{wire.Protocol}, fields: []wire.Field{
	{Name: "receiver", Type: wire.TypeString},
	{Name: "route", Type: wire.TypeMap},
	{Name: "key", Type: wire.TypeString},
	{Name: "names", Type: wire.TypeString},
}}

// Main is errata-ext-prometheus's main: it answers the one request in
// stdin on stdout and returns the status to exit with, 0 with a reply
// written and 2 with a request it cannot answer, whose reason goes to
// stderr.
func Main(stdin io.Reader, stdout, stderr io.Writer) int {
	k := prometheusKind
	k.version = Version
	return k.main(stdin, stdout, stderr)
}

// Alertmanager is errata-ext-alertmanager's main, as Main is
// errata-ext-prometheus's, describing itself at version, the release
// internal/ext/alertmanager holds.
func Alertmanager(version string, stdin io.Reader, stdout, stderr io.Writer) int {
	k := alertmanagerKind
	k.version = version
	return k.main(stdin, stdout, stderr)
}

// main answers the one request in stdin on stdout.
func (k kind) main(stdin io.Reader, stdout, stderr io.Writer) int {
	request, err := io.ReadAll(stdin)
	if err == nil {
		var reply []byte
		if reply, err = k.respond(request); err == nil {
			_, err = stdout.Write(reply)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "errata-ext-"+k.name+":", err)
		return 2
	}
	return 0
}

// respond reads one request and returns the reply to write. An error is a
// request the plugin cannot answer, such as one that breaks the protocol;
// a file the plugin cannot parse is a reply, which makes the rule unknown.
func (k kind) respond(request []byte) ([]byte, error) {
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

// describe replies to a describe request: the newest version of the
// kind's speaks that errata offers, else the versions it speaks. In
// protocol 5 the reply names extract as its operation and says the plugin
// reads rendered objects.
func (k kind) describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	chosen := 0
	for _, v := range k.speaks {
		if slices.Contains(req.Protocols, v) {
			chosen = v
		}
	}
	if chosen == 0 {
		return json.Marshal(wire.Version{Protocols: k.speaks, Name: k.name, Version: k.version})
	}
	d := wire.DescribeReply{Protocol: chosen, Name: k.name, Version: k.version, Where: wire.WhereFiles, Fields: k.fields}
	if chosen == wire.Protocol5 {
		d.Operations, d.Rendered = []string{wire.OpExtract}, true
	}
	return json.Marshal(d)
}

// checkProtocol refuses a request written in a version the kind does not
// speak.
func (k kind) checkProtocol(version int) error {
	if !slices.Contains(k.speaks, version) {
		return fmt.Errorf("the request is written in protocol %d, and errata-ext-%s speaks %s", version, k.name, versions(k.speaks))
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
// order: its spec written one way and its description, or why the spec is
// refused.
func (k kind) build(request []byte) ([]byte, error) {
	var req wire.BuildRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if err := k.checkProtocol(req.Protocol); err != nil {
		return nil, err
	}
	out := wire.BuildReply{Built: make([]wire.Built, len(req.Entries))}
	for i, e := range req.Entries {
		out.Built[i] = k.built(e.Spec)
	}
	return json.Marshal(out)
}

// built is the result of one entry's spec. Every entry may return a value
// marked not literal, so its description says so.
func (k kind) built(raw json.RawMessage) wire.Built {
	s, err := k.parse(raw)
	if err != nil {
		msg := err.Error()
		return wire.Built{Error: &msg}
	}
	d := wire.Description{Label: k.name, NotLiteral: true, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
	return wire.Built{Spec: s.written(), Description: &d}
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: 10 s below wire.ExtractTimeout, errata's 30 s
// for an extract, so the plugin still answers with an error that names the
// file before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order and each file's order; with an error
// when a file does not parse, when the spec selects what holds no value,
// or when the files are not read within deadline; and with no value,
// saying why, when the spec selects nothing.
func (k kind) extract(request []byte) ([]byte, error) {
	var req wire.ExtractRequest
	if err := wire.Decode(request, &req); err != nil {
		return nil, err
	}
	if err := k.checkProtocol(req.Protocol); err != nil {
		return nil, err
	}
	s, err := k.parse(req.Spec)
	if err != nil {
		return nil, fmt.Errorf("the extract request's spec: %w", err)
	}
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	var why string
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) {
		vs, w, err := s.read(req.Files, req.MaxBytes)
		why = w
		return vs, err
	})
	if err != nil {
		msg := err.Error()
		return json.Marshal(wire.ExtractReply{Error: &msg})
	}
	if len(values) == 0 && len(req.Files) > 0 {
		msg := "nothing in " + filesText(req.Files) + " matches " + s.what() + why
		return json.Marshal(wire.ExtractReply{NoValue: &msg})
	}
	return json.Marshal(wire.ExtractReply{Values: values})
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first. read runs in a goroutine that hands its result
// to a buffered channel, so it ends when read does, waited on or not, and
// never keeps the process alive: the plugin exits once main returns.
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
		return nil, fmt.Errorf("%s: not read within %s, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another", filesText(files), deadline)
	}
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path
	}
	return "the " + strconv.Itoa(len(files)) + " files"
}
