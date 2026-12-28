// Package dockerbuild is the Docker build configs extractor plugin,
// errata-ext-dockerbuild. It provides one kind, dockerbuild, which reads
// what configures a docker build beside the Dockerfile's instructions,
// which the built in dockerfile kind reads:
//
//   - a target's attribute, or a variable's default, of a buildx bake file,
//     docker-bake.hcl or docker-bake.json, as docker buildx bake --print
//     resolves it: the files merged, a target's inherits merged, ${var}
//     resolved from literal defaults, and bake's defaults filled in;
//   - a parser directive of a Dockerfile or a Containerfile, such as
//     # syntax=, read with BuildKit's own functions;
//   - the patterns of a .dockerignore, as BuildKit's client reads them; and
//     each path a Dockerfile's COPY or ADD reads from the build context
//     that its ignore file excludes, for the ready-made rule that a copied
//     path is not ignored.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// serve, whose searches send it the ignore file BuildKit reads for a
// Dockerfile.
//
// It runs no build and no bake. It parses HCL with the hcl plugin's bounded
// parse, JSON with the json kind's parser, a Dockerfile's instructions with
// the dockerfile kind's reader, and matches patterns with
// moby/patternmatcher, which BuildKit's client matches them with. It opens
// no file, starts no program and uses no network: the depguard rule
// dockerbuild-is-offline in .golangci.yml holds the package to its
// imports, and a test of cmd/errata-ext-dockerbuild holds every package
// and function it links to the offline set and the rows it names.
package dockerbuild

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "dockerbuild"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-dockerbuild/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's.
var fields = []wire.Field{
	{Name: "target", Type: wire.TypeString},
	{Name: "variable", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "directive", Type: wire.TypeString},
	{Name: "ignored", Type: wire.TypeString},
	{Name: "context", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: without its searches errata would not send the
// ignore file BuildKit reads beside a Dockerfile.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. A bake value and a
// copied path may be not literal; a directive and a pattern never are. An
// entry of copies declares the searches of its ignore file.
func describe(s spec) wire.Description {
	d := wire.Description{Label: Name}
	switch s.mode {
	case modeTarget, modeVariable:
		d.NotLiteral = true
	case modeCopies:
		d.NotLiteral, d.Searches = true, s.searches()
	default:
	}
	return d
}

// extract replies to an extract request with the values s selects; with
// an error when a file does not parse, when the spec selects what has no
// value, or when the files are not read within deadline; and with no
// value, saying so, when the spec selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := serve.Within(expired.C, func() ([]wire.Value, error) { return s.read(req) },
		func() error { return serve.Late(serve.FilesText(req.Files), deadline) })
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}

// read is the values s selects in req's files: a bake definition's of all
// of them together, a Dockerfile's copies with its ignore file, and each
// file's own directives or patterns.
func (s spec) read(req wire.ExtractRequest) ([]wire.Value, error) {
	switch s.mode {
	case modeTarget, modeVariable:
		return s.readBake(req.Files, req.MaxBytes)
	case modeCopies:
		return s.readCopies(req.Files, req.MaxBytes)
	default:
	}
	return serve.EachFile(req.Files, func(f wire.File, room int) ([]wire.Value, error) {
		if s.mode == modeDirective {
			return s.readDirectives(f, room)
		}
		return readPatterns(f, room)
	})
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the files
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
