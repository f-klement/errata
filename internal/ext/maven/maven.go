// Package maven is the Maven extractor plugin, errata-ext-maven. It
// provides one kind, maven, which reads the effective value of a path in a
// pom.xml: the value Maven's model builder gives it once the POM has
// inherited from its parents, imported its BOMs and had its ${...}
// expressions interpolated, worked out from the files a request carries
// and never by running Maven. It speaks plugin protocol 1
// (docs/plugin-protocol.md) through package wire, one request a run.
//
// What errata cannot see is never guessed. A value a profile can change,
// since whether a profile is active depends on the machine, and a value
// that reads an environment variable, a setting, the build's time or a
// CI friendly version (${revision}, ${sha1}, ${changelist}) is returned
// as the POM writes it and marked not literal. A value that depends on a
// parent or a BOM the request does not carry, one from a repository, is
// an error that names its coordinates. The rules are Maven 3.9's, as ADR
// 0029 cites them from the model builder's source.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package, and the XML parse it shares with the
// xml reader, core/xmlparse, to an allow list of imports that do none of
// these.
package maven

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "maven"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-maven/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "context", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry, the same for every spec. Every
// entry may return a value marked not literal, such as one a profile can
// change, so its description says so.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the values the spec's path
// selects in each POM it reads values from, in the files' order; with an
// error when a file does not parse, when what the path selects depends on
// a file errata did not send, or when the files are not read within
// deadline; and with no value, saying so, when the path selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) { return s.read(req.Files, req.MaxBytes) })
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first (serve.Within).
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return serve.Late(filesText(files), deadline) })
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string { return serve.FilesText(files) }

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
