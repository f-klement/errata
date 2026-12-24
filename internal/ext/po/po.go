// Package po is the Gettext PO extractor plugin, errata-ext-po. It provides
// one kind, po, which reads a PO or POT catalog (the gettext 0.22 manual,
// "The Format of PO Files"): the translation of one message, chosen by its
// msgid and msgctxt; one field of the header; or every entry as a record of
// its msgctxt, msgid, msgid_plural, msgstr forms, flags, extracted comments
// and references. It speaks plugin protocol 1 (docs/plugin-protocol.md)
// through package serve, one request a run.
//
// It reads a file as GNU gettext 0.23.1's msgfmt does, measured against it
// (oracle_test.go), and refuses a file msgfmt --use-fuzzy refuses, since
// it reads a fuzzy message too. Where msgfmt reads a
// text errata cannot vouch for, the file is refused too, so the rule is
// unknown rather than wrong: a charset other than UTF-8 or ASCII, a byte
// that is not UTF-8, an escape that makes one or that writes NUL (msgfmt
// ends the text there), and a CR no LF follows (errata ends a line there,
// msgfmt reads it as a blank or as part of a comment).
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package po

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "po"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-po/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "msgid", Type: wire.TypeString},
	{Name: "msgctxt", Type: wire.TypeString},
	{Name: "header", Type: wire.TypeString},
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
		Parse: parseSpec, Written: spec.written, Description: spec.description, Extract: extract}
}

// extract is the reply to an extract request: the values the spec selects
// in each file, in the files' order; an error when a file does not read;
// and no value, saying why, when the spec names a message or a header
// field no file holds.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	r := reading{s: s, maxBytes: req.MaxBytes, out: []wire.Value{}}
	for _, f := range req.Files {
		if err := r.file(f); err != nil {
			return serve.Failed(err)
		}
	}
	if len(r.out) == 0 && len(req.Files) > 0 && s.mode() != modeRecords {
		return serve.NoValue(r.nothing(req.Files))
	}
	return wire.ExtractReply{Values: r.out}
}
