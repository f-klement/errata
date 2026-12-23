// Package bazel is the Bazel extractor plugin, errata-ext-bazel. It
// provides one kind, bazel, which reads an argument of a call in a Bazel
// file: a BUILD or WORKSPACE file, a MODULE.bazel, a REPO.bazel or a .bzl
// file, such as the version a MODULE.bazel's bazel_dep passes for one
// module, selected by its other arguments.
//
// It parses with buildtools' build package, buildifier's parser, and runs
// nothing: Starlark is a language, and only a literal argument, a string,
// an int, True, False or None, is a literal value. Anything the file
// computes, a name, a call, a load's binding, select(), an operator or a
// string's formatting, is returned as the file wrote it and marked not
// literal, and so is any argument of a call that may run more than once
// or not at all, such as one in a def's body. buildtools reads more than
// Bazel does, so the plugin refuses what Bazel refuses where it knows it
// (checker), rather than read a value from a file Bazel never loads.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these, and a test of internal/plugin/install holds every package the
// plugin links, buildtools' among them, to the same.
package bazel

import (
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "bazel"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-bazel/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "call", Type: wire.TypeString, Required: true},
	{Name: "arg", Type: wire.TypeString, Required: true},
	{Name: "where", Type: wire.TypeMap},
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
// entry may return a value marked not literal, so its description says so.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true}
}

// extract replies to an extract request with the values the spec selects
// in each file, in the files' order and each file's order; with an error
// when a file cannot be read as Bazel reads it, or not within deadline;
// and with no value, saying why, when no call passes the arg. When a
// MODULE.bazel includes a file the entry does not send (sent.NotSent),
// the reply is an error naming it, values found or not, since calls
// there would go unread and a rule over many calls would pass on a part
// of them; and so it is when the files sent include one another in a
// cycle, which Bazel refuses wherever the MODULE.bazel reaches it.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	all := found{values: []wire.Value{}}
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	for _, f := range req.Files {
		left := room{values: wire.MaxValues - len(all.values), text: req.MaxBytes - all.text}
		got, err := within(expired.C, f.Path, func() (found, error) { return s.read(f, left, req.MaxBytes) })
		if err != nil {
			return serve.Failed(err)
		}
		all.values = append(all.values, got.values...)
		all.text += got.text
		all.calls += got.calls
		all.includes = append(all.includes, got.includes...)
	}
	x, err := sent.Index(req.Files)
	if err != nil {
		return serve.Failed(err)
	}
	if c := cycle(all.includes, x); c != nil {
		return serve.Failed(errors.New(c[0] + " includes " + strings.Join(c[1:], ", which includes ") + "; Bazel refuses a cycle of includes"))
	}
	if missing := unsent(all.includes, x); len(missing) > 0 {
		notSent := &sent.NotSent{Name: strings.Join(paths(missing), ", ")}
		return serve.Failed(errors.New(missing[0].from + " includes " + notSent.Error() + ", and calls of " + s.callText() + " there would go unread; add them to files"))
	}
	if len(all.values) > 0 || len(req.Files) == 0 {
		return wire.ExtractReply{Values: all.values}
	}
	return serve.NoValue(s.nothing(req.Files, all.calls))
}

// within is what read returns, or an error naming path and deadline when
// expired fires first (serve.Within).
func within(expired <-chan time.Time, path string, read func() (found, error)) (found, error) {
	return serve.Within(expired, read, func() error { return serve.Late(path, deadline) })
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second

// unsent are the includes of files x does not hold, each file once, in
// order.
func unsent(includes []include, x *sent.Files) []include {
	seen := make(map[string]bool, len(includes))
	var out []include
	for _, inc := range includes {
		if !x.Has(inc.path) && !seen[inc.path] {
			seen[inc.path] = true
			out = append(out, inc)
		}
	}
	return out
}

// cycle is the first cycle of includes among the files x holds, by
// their clean names, the first file again at its end, such as [a b a];
// or nil when there is none. Bazel refuses a file that includes itself,
// or one that includes it, wherever the MODULE.bazel reaches the file;
// errata refuses it among any files sent, as it reads them all. The
// files are walked in the request's order and each file's includes in
// the file's order.
func cycle(includes []include, x *sent.Files) []string {
	w := cycleWalk{edges: map[string][]string{}, state: map[string]int{}}
	for _, inc := range includes {
		from := path.Clean(inc.from)
		w.edges[from] = append(w.edges[from], inc.path)
	}
	for _, name := range x.Names() {
		if c := w.visit(name); c != nil {
			return c
		}
	}
	return nil
}

// The states of a file in a cycleWalk.
const (
	unseen = iota
	open   // on the walk's path
	done   // and every file it reaches, with no cycle
)

// cycleWalk is a depth first walk of the includes among the files sent:
// what each file includes, how far the walk is with each, and the path
// from where it started.
type cycleWalk struct {
	edges map[string][]string
	state map[string]int
	path  []string
}

// visit walks from the file name, unless the walk has been there, and
// returns the first cycle it finds there, or nil.
func (w *cycleWalk) visit(name string) []string {
	if w.state[name] != unseen {
		return nil
	}
	w.state[name] = open
	w.path = append(w.path, name)
	for _, next := range w.edges[name] {
		if w.state[next] == open {
			return append(slices.Clone(w.path[slices.Index(w.path, next):]), next)
		}
		if c := w.visit(next); c != nil {
			return c
		}
	}
	w.path = w.path[:len(w.path)-1]
	w.state[name] = done
	return nil
}

// paths are the included paths of includes.
func paths(includes []include) []string {
	out := make([]string, len(includes))
	for i, inc := range includes {
		out[i] = inc.path
	}
	return out
}
