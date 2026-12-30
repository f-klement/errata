// Package accepttest is the unit test harness of an extractor plugin of
// this repository: it sends requests to the plugin's Respond in the test's
// process and reads each reply as errata reads the reply of a plugin it
// runs, through internal/plugin's AcceptBuild, AcceptBuilt and
// AcceptExtract. A plugin's unit tests and fuzz oracles cross only this,
// so a reply errata would refuse (a spec written out with a member the
// plugin does not declare, a value on a line its file does not have, in a
// file the request did not send, past max_bytes) fails them, and not only
// the end to end test of the plugin's executable; and no oracle restates
// errata's checks by hand, where a copy can drift from them.
//
// Only test files import it, so no plugin links internal/plugin, and each
// plugin's executable stays inside the offline rows plugintest holds it
// to. It is a package apart from plugintest because plugintest links
// errata's whole command line to run errata check end to end, and every
// plugin's unit tests import this one.
package accepttest

import (
	"encoding/json"
	"fmt"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// MaxBytes is the max_bytes of an extract request of a Plugin whose
// MaxBytes is 0.
const MaxBytes = 32 << 20

// T is what the harness needs of a test: *testing.T, *testing.B and
// *testing.F have it, and so does the narrower interface a plugin's tests
// share between a test and a fuzz target.
type T interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

// Plugin is an extractor plugin under test, run in the test's process.
type Plugin struct {
	// Respond answers one request, as the plugin's main answers stdin: its
	// package level Respond, or a serve.Kind's.
	Respond func(request []byte) ([]byte, error)
	// Protocol is the version each request is written in; 0 is
	// wire.Protocol.
	Protocol int
	// MaxBytes is each extract request's max_bytes, the bound errata holds
	// the values to; 0 is the package's MaxBytes.
	MaxBytes int64
	// NotDirs are each extract request's not_dirs, from protocol 7 on: the
	// paths errata's searches found to be no directory.
	NotDirs []string
	// Dirs are each extract request's dirs, from protocol 8 on: the paths
	// of errata's searches' dirs that are directories.
	Dirs []string
}

// Within is p with max_bytes maxBytes.
func (p Plugin) Within(maxBytes int64) Plugin {
	p.MaxBytes = maxBytes
	return p
}

// WithNotDirs is p with the not_dirs paths, as errata sends them when its
// searches found each to be no directory.
func (p Plugin) WithNotDirs(paths ...string) Plugin {
	p.NotDirs = paths
	return p
}

// WithDirs is p with the dirs paths, as errata sends them when the dirs
// of its searches name each and each is a directory.
func (p Plugin) WithDirs(paths ...string) Plugin {
	p.Dirs = paths
	return p
}

// protocol is the version p's requests are written in.
func (p Plugin) protocol() int {
	if p.Protocol == 0 {
		return wire.Protocol
	}
	return p.Protocol
}

// maxBytes is the max_bytes of p's extract requests.
func (p Plugin) maxBytes() int64 {
	if p.MaxBytes == 0 {
		return MaxBytes
	}
	return p.MaxBytes
}

// Send sends req, marshalled, and returns the reply, failing t when
// Respond returns an error: a request the plugin cannot answer.
func (p Plugin) Send(t T, req any) []byte {
	t.Helper()
	in, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Respond(in)
	if err != nil {
		t.Fatalf("%s: %v", in, err)
	}
	return out
}

// Build sends spec, a JSON object, in a build request of one entry and
// returns its result, failing t when errata refuses the reply as
// plugin.AcceptBuild reads it against the plugin's describe reply: one it
// cannot decode, one that does not hold one result, or a result that takes
// the entry with a spec written out that holds a member the plugin does
// not declare or one of another type, or a description errata refuses.
func (p Plugin) Build(t T, spec string) wire.Built {
	t.Helper()
	desc := p.Describe(t)
	out := p.Send(t, wire.BuildRequest{Protocol: p.protocol(), Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(spec)}}})
	built, err := plugin.AcceptBuild(desc, out, 1)
	if err != nil {
		t.Fatalf("errata refuses the build reply %s: %v", out, err)
	}
	return built[0]
}

// Describe is the plugin's reply to a describe request that offers p's
// protocol alone, failing t when the reply does not decode, its members
// break wire's DescribeReply.Check, or it chooses another protocol.
func (p Plugin) Describe(t T) wire.DescribeReply {
	t.Helper()
	out := p.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{p.protocol()}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("errata refuses the describe reply %s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("errata refuses the describe reply %s: %v", out, err)
	}
	if d.Protocol != p.protocol() {
		t.Fatalf("the describe reply %s chooses protocol %d, and errata offered %d alone", out, d.Protocol, p.protocol())
	}
	return d
}

// Refusal is the error a build of spec replies with, or "" when it builds.
func (p Plugin) Refusal(t T, spec string) string {
	t.Helper()
	b := p.Build(t, spec)
	if b.Error == nil {
		return ""
	}
	return *b.Error
}

// Extract builds spec, sends the spec the build wrote out and files in an
// extract request, and returns the reply, failing t when the build refuses
// spec or errata refuses the reply.
func (p Plugin) Extract(t T, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := p.Build(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	return p.ExtractBuilt(t, b, files...)
}

// ExtractBuilt is Extract of b, a result Build returned that takes its
// entry.
func (p Plugin) ExtractBuilt(t T, b wire.Built, files ...wire.File) wire.ExtractReply {
	t.Helper()
	reply, _, err := p.Accept(t, b, files...)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

// Accept sends the spec of b, a result Build returned that takes its
// entry, and files in an extract request, and returns the reply and its
// values as errata holds them, or why errata refuses the reply. A reply
// that holds an error or no_value has no values.
func (p Plugin) Accept(t T, b wire.Built, files ...wire.File) (wire.ExtractReply, []check.Value, error) {
	t.Helper()
	if b.Description == nil {
		t.Fatalf("the build result %s takes no entry", JSON(b))
	}
	d, err := plugin.AcceptBuilt(*b.Description, p.protocol())
	if err != nil {
		t.Fatalf("errata refuses the build result %s: %v", JSON(b), err)
	}
	if files == nil {
		files = []wire.File{}
	}
	out := p.Send(t, wire.ExtractRequest{Protocol: p.protocol(), Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: p.maxBytes(), NotDirs: p.NotDirs, Dirs: p.Dirs})
	reply, values, err := plugin.AcceptExtract(d, out, files, p.maxBytes())
	if err != nil {
		return reply, nil, fmt.Errorf("errata refuses the extract reply %s: %w", out, err)
	}
	return reply, values, nil
}

// Data is the bytes of the file of files that v lies in, nil when none
// holds it. A reply Accept takes has each value in a file the request
// sent, on a line it has, so an oracle reads v's line from Data and checks
// neither again.
func Data(files []wire.File, v wire.Value) []byte {
	for _, f := range files {
		if f.Path == v.File {
			return f.Data
		}
	}
	return nil
}

// File is a file of an extract request, path holding data.
func File(path, data string) wire.File { return wire.File{Path: path, Data: []byte(data)} }

// JSON is v marshalled, for a message; a value that does not marshal is
// empty.
func JSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
