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
	"io"
	"slices"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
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

// main answers the one request in stdin on stdout (serve.Kind.Main).
func (k kind) main(stdin io.Reader, stdout, stderr io.Writer) int {
	return k.served().Main(stdin, stdout, stderr)
}

// respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func (k kind) respond(request []byte) ([]byte, error) { return k.served().Respond(request) }

// served is k as package serve answers for it. A kind that speaks 5 reads
// the PrometheusRule objects of a render, and says so there.
func (k kind) served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: k.name, Version: k.version, Speaks: k.speaks, Rendered: slices.Contains(k.speaks, wire.Protocol5),
		Where: wire.WhereFiles, Fields: k.fields, Parse: k.parse, Written: spec.written, Description: k.describe, Extract: extract}
}

// describe is the description of an entry of k. Every entry may return a
// value marked not literal, so its description says so.
func (k kind) describe(spec) wire.Description {
	return wire.Description{Label: k.name, NotLiteral: true}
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
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	var why string
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) {
		vs, w, err := s.read(req.Files, req.MaxBytes)
		why = w
		return vs, err
	})
	return serve.Reply(values, err, req.Files, func() string { return "nothing in " + filesText(req.Files) + " matches " + s.what() + why })
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first (serve.Within).
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return serve.Late(filesText(files), deadline) })
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string { return serve.FilesText(files) }
