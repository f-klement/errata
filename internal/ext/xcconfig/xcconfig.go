// Package xcconfig is the Xcode build settings file extractor plugin,
// errata-ext-xcconfig. It provides one kind, xcconfig, which reads the
// value an .xcconfig file and the files it includes give a build setting,
// as Xcode's build system reads them: the newest assignment whose
// conditions hold, such as [sdk=iphoneos*] or [config=Debug], with each
// $(NAME) reference and $(inherited) evaluated from the assignments the
// files hold.
//
// The reader follows Swift Build, the build system Xcode runs, which Apple
// published as source: MacroConfigFileParser for the syntax,
// MacroConfigFileLoader for where an include is looked for, and
// MacroEvaluationScope for which assignment applies and what a reference
// takes. testdata/oracle holds a corpus and what Swift Build itself made
// of it, which TestOracle replays. A value that depends on what the files
// do not show, such as a setting the project or the target sets, a
// condition on a parameter the entry does not give, or an SDK's fallback
// names, is not literal.
//
// It speaks plugin protocol 3 (docs/plugin-protocol.md) through package
// serve, one request a run: an entry's includes are a search, so the
// request shows which of the files Xcode looks for are not there. It reads
// only the bytes a request carries. It opens no file, starts no program
// and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do
// none of these.
package xcconfig

import (
	"errors"
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "xcconfig"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-xcconfig/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "setting", Type: wire.TypeString, Required: true},
	{Name: "sdk", Type: wire.TypeString},
	{Name: "config", Type: wire.TypeString},
	{Name: "arch", Type: wire.TypeString},
	{Name: "srcroot", Type: wire.TypeString},
	{Name: "includes", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the file an entry names,
// which cannot show that a file an include names is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. A value may refer to
// what the files do not show, so it may be not literal.
func describe(s spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true, Searches: s.searches()}
}

// deadline is how long the plugin reads one extract request before it
// refuses it: below wire.ExtractTimeout, errata's 30 s for an extract, so
// the plugin still answers with an error before errata kills it. Tests set
// it shorter.
var deadline = 20 * time.Second

// extract replies to an extract request whose first file is the entry's
// xcconfig: the value the files give the setting, an error when Xcode
// would read them otherwise than the plugin can tell, and no value, saying
// so, when no assignment of the setting applies.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if len(req.Files) == 0 {
		return serve.Failed(errors.New("errata sent no xcconfig; name it with file"))
	}
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	got, err := serve.Within(expired.C, func() (outcome, error) { return s.read(req.Files, req.MaxBytes) },
		func() error { return serve.Late(req.Files[0].Path, deadline) })
	switch {
	case err != nil:
		return serve.Failed(err)
	case got.value == nil:
		return serve.NoValue(got.none)
	}
	return wire.ExtractReply{Values: []wire.Value{*got.value}}
}

// outcome is what a read finds: the value, or why there is none.
type outcome struct {
	value *wire.Value
	none  string
}

// read is the value files, the first of them the entry's xcconfig, give
// the setting: the files loaded as Xcode loads them, includes looked up in
// the request, and the newest assignment that holds evaluated.
func (s spec) read(files []wire.File, maxBytes int64) (outcome, error) {
	x, err := sent.Index(files)
	if err != nil {
		return outcome{}, err
	}
	l := newLoader(s, x, maxBytes)
	root := files[0]
	if err := l.load(root, nil); err != nil {
		return outcome{}, err
	}
	e := &evaluator{s: s, byName: l.byName, maxBytes: maxBytes}
	k, why := e.first(s.setting, len(l.byName[s.setting]))
	if k < 0 && why == "" {
		return outcome{none: "no assignment in " + root.Path + " or the files it includes sets " + s.setting + " here; Xcode takes it from the project, the target or its defaults"}, nil
	}
	if why != "" {
		return outcome{value: notLiteral(l.byName[s.setting][k], why)}, nil
	}
	a := l.byName[s.setting][k]
	text, why, err := e.expand(a, []frame{{s.setting, k}})
	switch {
	case err != nil:
		return outcome{}, err
	case why != "":
		return outcome{value: notLiteral(a, why)}, nil
	}
	return outcome{value: &wire.Value{Text: &text, File: a.file, Line: a.line}}, nil
}

// notLiteral is a as a value that is not literal for the reason why: its
// text as written.
func notLiteral(a assignment, why string) *wire.Value {
	text := a.value
	return &wire.Value{Text: &text, File: a.file, Line: a.line, NotLiteral: true, Condition: &why}
}
