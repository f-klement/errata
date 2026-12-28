// Package grafana is errata's Grafana extractor plugin, errata-ext-grafana.
// The kind grafana reads Grafana's provisioning files, by datasource,
// dashboard provider, contact point or alert rule group, or from a file's
// top; the same files inside a Helm values file under the keys the Grafana
// chart takes them by; and dashboards in Grafana's JSON model, by dashboard
// uid, by panel title, rows' panels included, and by variable. It lists the
// datasource names and uids the provisioning files define and the ones the
// dashboards' panels name, and the dashboards' uids, for the ready-made
// rules that every datasource a panel names is provisioned and that no two
// dashboards share a uid. It speaks plugin protocol 1
// (docs/plugin-protocol.md) through package serve, one request a run.
//
// Grafana expands $NAME, ${NAME}, $__env{}, $__file{} and $__vault{} in
// most strings of a provisioning file when it loads them, and $$ is a $
// there; a string such an expansion decides is not literal, and one it
// leaves alone is the text Grafana keeps. A dashboard's string that refers
// to a dashboard variable is not literal either, but for a datasource that
// names a constant in the same file, or a datasource variable of one
// option whose current value is the uid of a datasource of a type the
// page lists that a provisioning file among the entry's files provisions
// in the organization the entry's dashboard providers load the dashboard
// into. Which strings Grafana expands, and what it keeps of each, was
// read from an instance of grafana/grafana 12.3.1 (testdata/oracle).
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugin links, yaml.v3's among them, to the same.
package grafana

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Version is errata-ext-grafana's release as describe writes it, without
// a v. The release sets it with -ldflags "-X <this package>.Version=0.1.0",
// from the tag errata-ext-grafana/v0.1.0 (ADR 0021); a build from source
// is a development build.
var Version = "0.0.0-dev"

// fields are the keys an entry takes besides errata's, in the order errata
// list prints them.
var fields = []wire.Field{
	{Name: "datasource", Type: wire.TypeString},
	{Name: "provider", Type: wire.TypeString},
	{Name: "contact_point", Type: wire.TypeString},
	{Name: "group", Type: wire.TypeString},
	{Name: "dashboard", Type: wire.TypeString},
	{Name: "panel", Type: wire.TypeString},
	{Name: "variable", Type: wire.TypeString},
	{Name: "values", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "names", Type: wire.TypeString},
}

// kind is the plugin as package serve answers for it, at version.
func kind(version string) serve.Kind[spec] {
	return serve.Kind[spec]{Name: "grafana", Version: version, Speaks: []int{wire.Protocol}, Where: wire.WhereFiles,
		Fields: fields, Parse: parse, Written: spec.written, Description: describe, Extract: extract}
}

// Main is errata-ext-grafana's main: it answers the one request in stdin
// on stdout and returns the status to exit with, 0 with a reply written
// and 2 with a request it cannot answer, whose reason goes to stderr.
func Main(stdin io.Reader, stdout, stderr io.Writer) int {
	return kind(Version).Main(stdin, stdout, stderr)
}

// respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func respond(request []byte) ([]byte, error) { return kind(Version).Respond(request) }

// describe is the description of an entry. Every entry may return a value
// marked not literal, so its description says so.
func describe(spec) wire.Description {
	return wire.Description{Label: "grafana", NotLiteral: true}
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
	return serve.Reply(values, err, req.Files, func() string { return "nothing in " + serve.FilesText(req.Files) + " matches " + s.what() + why })
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first (serve.Within).
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return serve.Late(serve.FilesText(files), deadline) })
}

// read is the values s selects in files and the reasons it found none.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, string, error) {
	c := newCollector(maxBytes)
	var err error
	if s.dashboards() {
		err = s.readDashboards(c, files, maxBytes)
	} else {
		err = s.readProvisioning(c, files, maxBytes)
	}
	return c.values, c.why(), err
}
