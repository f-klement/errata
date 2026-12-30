// Command fake is the plugin the plugin host's tests build and run. It
// speaks protocol 1 through package wire, and protocol 2, 3, 4 or 5 under
// the names describe2 lists, and misbehaves on purpose: its
// executable's name chooses how it describes itself, and an entry's or a
// provider request's mode how it builds, extracts, renders, reads and
// predicts. Its kind reads lines that hold the entry's word.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// fixedName and version are what the fake describes itself as. An
// install's tests set them with -ldflags -X, to build one fake for each
// release; fixedName left empty takes the name from the executable's.
var (
	fixedName string
	version   = "0.1.0"
	// fixedProtocol, when 4, makes the names describe2 lists speak
	// protocol 4: a test that needs a provider named kubernetes, whose
	// objects errata selects itself, in protocol 4 builds the fake with
	// fixedName=kubernetes and fixedProtocol=4.
	fixedProtocol string
)

func main() {
	name := fixedName
	if name == "" {
		name = strings.TrimSuffix(strings.TrimPrefix(filepath.Base(os.Args[0]), "errata-ext-"), ".exe")
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail(err)
	}
	var op struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(in, &op); err != nil {
		fail(err)
	}
	switch op.Op {
	case wire.OpDescribe:
		describe(name)
	case wire.OpBuild:
		build(name, in)
	case wire.OpExtract:
		extract(name, in)
	case wire.OpRender, wire.OpRead, wire.OpPredict:
		provide(in)
	case wire.OpSpec:
		specs(in)
	default:
		fail(fmt.Errorf("no op %q", op.Op))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(2)
}

func reply(v any) {
	out, err := json.Marshal(v)
	if err != nil {
		fail(err)
	}
	os.Stdout.Write(out)
}

func describe(name string) {
	if d, ok := describe2(name); ok {
		reply(d)
		return
	}
	switch name {
	case "newer":
		reply(map[string]any{"protocols": []int{9, 10}, "name": name, "version": version})
		return
	case "liar":
		name = "other"
	case "hang":
		time.Sleep(time.Minute)
	case "broken":
		os.Stdout.WriteString(`{"protocol": 1, "name": "broken", "version": "` + version + `", "where": "files", "fields": [], "extra": 1}`)
		return
	}
	where := wire.WhereFiles
	if name == "single" {
		where = wire.WhereFile // a kind that reads one file, and no set
	}
	reply(wire.DescribeReply{Protocol: 1, Name: name, Version: version, Where: where, Fields: fields})
}

// spec is an entry of the fake kind as a request carries it.
type spec struct {
	Word  string          `json:"word"`
	Mode  string          `json:"mode,omitempty"`
	Tags  []wire.KeyValue `json:"tags,omitempty"`
	Limit int64           `json:"limit,omitempty"`
	Loud  bool            `json:"loud"`
	Names []string        `json:"names,omitempty"`
}

func build(name string, in []byte) {
	var req wire.BuildRequest
	if err := wire.Decode(in, &req); err != nil {
		fail(err)
	}
	chose(name, req.Protocol)
	if name == "short" {
		reply(wire.BuildReply{Built: []wire.Built{}})
		return
	}
	// The requests the fake has seen, one line each, for a test that counts
	// them.
	if log := buildLog(req); log != "" {
		f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintf(f, "%d\n", len(req.Entries))
		f.Close()
	}
	out := wire.BuildReply{Built: make([]wire.Built, len(req.Entries))}
	for i, e := range req.Entries {
		var s spec
		if err := wire.DecodeSpec(e.Spec, &s); err != nil {
			fail(err)
		}
		out.Built[i] = builtOf(s, e.Rule)
	}
	reply(out)
}

// buildLog is the file a build request's entry names in a tag "log", or "".
func buildLog(req wire.BuildRequest) string {
	for _, e := range req.Entries {
		var s spec
		_ = json.Unmarshal(e.Spec, &s)
		for _, t := range s.Tags {
			if t.Key == "log" {
				return t.Value
			}
		}
	}
	return ""
}

func builtOf(s spec, rule string) wire.Built {
	if s.Mode == "refuse" {
		msg := "the word " + s.Word + " is refused\nin rule " + rule
		return wire.Built{Error: &msg}
	}
	d := wire.Description{Label: "fake", Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
	switch s.Mode {
	case "computed":
		d.NotLiteral = true
	case "reads":
		d.Reads = []string{"other"}
	case "record", "dupkey":
		d.Shape, d.Fields = wire.ShapeRecord, []string{"word"}
	case "badshape":
		d.Shape = "tree"
	case "search":
		d.Searches = []wire.Search{searchOf(s)}
	case "reorder":
		return wire.Built{Spec: json.RawMessage(`{"loud": false, "tags": [{"key": "z", "value": "1"}, {"key": "a", "value": "2"}], "mode": "reorder", "word": "w"}`), Description: &d}
	case "dupspec":
		return wire.Built{Spec: json.RawMessage(`{"word": "a", "word": "b", "loud": false}`), Description: &d}
	case "strint":
		return wire.Built{Spec: json.RawMessage(`{"word": "a", "limit": "5", "loud": false}`), Description: &d}
	}
	raw, _ := json.Marshal(s) // writes loud out, false by default
	return wire.Built{Spec: raw, Description: &d}
}

// searchOf is the search an entry of mode search declares: its names, []
// when it has none, the directory its tag dir names, a walk upward when its
// tag up is set, the stop names its tag stop lists and the patterns its
// tag patterns lists and the dir names its tag dirs lists, each joined by
// commas, and fold when its tag fold is set. An extract of mode search
// with no file replies no_value.
func searchOf(s spec) wire.Search {
	search := wire.Search{Names: s.Names}
	if search.Names == nil {
		search.Names = []string{}
	}
	for _, t := range s.Tags {
		switch t.Key {
		case "dir":
			search.Dir = &t.Value
		case "up":
			search.Up = true
		case "stop":
			search.Stop = strings.Split(t.Value, ",")
		case "patterns":
			search.Patterns = strings.Split(t.Value, ",")
		case "fold":
			search.Fold = true
		case "dirs":
			search.Dirs = strings.Split(t.Value, ",")
		}
	}
	return search
}

func extract(name string, in []byte) {
	var req wire.ExtractRequest
	if err := wire.Decode(in, &req); err != nil {
		fail(err)
	}
	chose(name, req.Protocol)
	var s spec
	if err := wire.DecodeSpec(req.Spec, &s); err != nil {
		fail(err)
	}
	first := ""
	if len(req.Files) > 0 {
		first = req.Files[0].Path
	}
	switch s.Mode {
	case "env":
		reply(wire.ExtractReply{Values: texts(first, os.Environ())})
	case "cwd":
		entries, _ := os.ReadDir(".")
		wd, _ := os.Getwd()
		reply(wire.ExtractReply{Values: texts(first, []string{strconv.Itoa(len(entries)), wd})})
	case "files", "search":
		var paths []string
		for _, f := range req.Files {
			paths = append(paths, f.Path+"="+string(f.Data))
		}
		for _, d := range req.NotDirs {
			paths = append(paths, "not a dir: "+d)
		}
		for _, d := range req.Dirs {
			paths = append(paths, "a dir: "+d)
		}
		if len(paths) == 0 {
			msg := "no file found; the tool looks in the home directory next"
			reply(wire.ExtractReply{NoValue: &msg})
		} else {
			reply(wire.ExtractReply{Values: texts(first, paths)})
		}
	case "maxbytes":
		reply(wire.ExtractReply{Values: texts(first, []string{strconv.FormatInt(req.MaxBytes, 10)})})
	case "sleep":
		time.Sleep(time.Minute)
	case "stderr":
		os.Stderr.Write(bytes.Repeat([]byte("e"), 2<<20))
		time.Sleep(time.Minute)
	case "stdout":
		os.Stdout.Write(bytes.Repeat([]byte(" "), int(s.Limit)))
		time.Sleep(time.Minute)
	case "exit":
		os.Stderr.WriteString("first line\nboom\n")
		os.Exit(3)
	case "error":
		msg := "cannot read\nthis"
		reply(wire.ExtractReply{Error: &msg})
	case "novalue":
		msg := "nothing here"
		reply(wire.ExtractReply{NoValue: &msg})
	case "dupkey":
		a, b := "a", "b"
		reply(wire.ExtractReply{Values: []wire.Value{{File: first, Line: 1, Data: &wire.Node{Line: 1, Map: []wire.Pair{
			{Key: "word", Value: wire.Node{Line: 1, Scalar: &a}},
			{Key: "word", Value: wire.Node{Line: 1, Scalar: &b}},
		}}}}})
	case "raw":
		// The reply as names[0] writes it, and names[1], if any, on stderr.
		os.Stdout.WriteString(s.Names[0])
		if len(s.Names) > 1 {
			os.Stderr.WriteString(s.Names[1])
		}
	case "reads":
		var out []wire.Value
		for _, v := range req.Values["other"] {
			out = append(out, wire.Value{Text: v.Text, File: v.File, Line: v.Line})
		}
		reply(wire.ExtractReply{Values: out})
	default:
		reply(wire.ExtractReply{Values: lines(s, req.Files)})
	}
}

// texts are values of each of ts in file, on no line.
func texts(file string, ts []string) []wire.Value {
	out := []wire.Value{}
	for _, t := range ts {
		out = append(out, wire.Value{Text: &t, File: file})
	}
	return out
}

// lines are the lines of files that hold the word, each the text after
// it. The mode bends one value the way a test asks.
func lines(s spec, files []wire.File) []wire.Value {
	out := []wire.Value{}
	for _, f := range files {
		for i, l := range strings.Split(string(f.Data), "\n") {
			_, after, ok := strings.Cut(l, s.Word)
			if !ok {
				continue
			}
			text := strings.TrimSpace(after)
			v := wire.Value{Text: &text, File: f.Path, Line: i + 1}
			for _, t := range s.Tags {
				switch t.Key {
				case "key", "condition":
					val := strings.Repeat(t.Value, int(max(s.Limit, 1)))
					if t.Key == "key" {
						v.Key = &val
					} else {
						v.Condition = &val
					}
				}
			}
			out = append(out, bend(s.Mode, v))
		}
	}
	return out
}

func bend(mode string, v wire.Value) wire.Value {
	switch mode {
	case "computed", "notliteral":
		v.NotLiteral = true
	case "badfile":
		v.File = "elsewhere"
	case "badline":
		v.Line = 9999
	case "record":
		v.Data = &wire.Node{Line: v.Line, Map: []wire.Pair{{Key: "word", Value: wire.Node{Line: v.Line, Scalar: v.Text}}}}
		v.Text = nil
	}
	return v
}

// fields are the fields of the fake kind.
var fields = []wire.Field{
	{Name: "word", Type: wire.TypeString, Required: true},
	{Name: "mode", Type: wire.TypeString},
	{Name: "tags", Type: wire.TypeMap},
	{Name: "limit", Type: wire.TypeInt},
	{Name: "loud", Type: wire.TypeBool},
	{Name: "names", Type: wire.TypeStrings},
}

// describe2 is the protocol 2 to 6 reply of the names that speak it:
// kube and kubernetes, a provider of render, read and predict whose read
// and predict need FAKE_KUBE and FAKE_ABSENT; argo, kube in protocol 4;
// paths, kube in protocol 6;
// baremetal, of read alone, as a host's provider is; metal3, baremetal
// in protocol 3; metal4, baremetal in protocol 4, which answers spec
// requests (specs); metal7, metal4 in protocol 7; renderer, of render
// alone; both, of extract and read; badops, which names an operation the
// protocol lacks; searcher, an extractor plugin of protocol 3; seeker,
// searcher in protocol 7; delver, searcher in protocol 8; insister,
// delver that needs an entry's file; and manifests, an extractor plugin of
// protocol 5 that reads rendered objects.
func describe2(name string) (wire.DescribeReply, bool) {
	d := wire.DescribeReply{Protocol: wire.Protocol2, Name: name, Version: version}
	switch name {
	case "kube", "kubernetes", "argo", "paths":
		d.Operations, d.Env = []string{wire.OpRender, wire.OpRead, wire.OpPredict}, []string{"FAKE_KUBE", "FAKE_ABSENT"}
		switch name {
		case "argo":
			d.Protocol = wire.Protocol4
		case "paths":
			d.Protocol = wire.Protocol6
		}
	case "baremetal", "metal3", "metal4", "metal7":
		d.Operations = []string{wire.OpRead}
		switch name {
		case "metal3":
			d.Protocol = wire.Protocol3
		case "metal4":
			d.Protocol = wire.Protocol4
		case "metal7":
			d.Protocol = wire.Protocol7
		}
	case "renderer":
		d.Operations = []string{wire.OpRender}
	case "both":
		d.Operations, d.Where, d.Fields = []string{wire.OpExtract, wire.OpRead}, wire.WhereFiles, fields
	case "badops":
		d.Operations = []string{"apply"}
	case "searcher", "seeker", "delver", "insister":
		d.Protocol, d.Operations, d.Where, d.Fields = wire.Protocol3, []string{wire.OpExtract}, wire.WhereFiles, fields
		switch name {
		case "seeker":
			d.Protocol = wire.Protocol7
		case "delver":
			d.Protocol = wire.Protocol8
		case "insister":
			d.Protocol, d.NeedsFile = wire.Protocol8, true
		}
	case "manifests":
		d.Protocol, d.Operations, d.Where, d.Fields, d.Rendered = wire.Protocol5, []string{wire.OpExtract}, wire.WhereFiles, fields, true
	default:
		return d, false
	}
	if fixedProtocol == "4" {
		d.Protocol = wire.Protocol4
	}
	return d, true
}

// chose fails a request that is not written in the version name chose.
func chose(name string, protocol int) {
	want := wire.Protocol
	if d, ok := describe2(name); ok {
		want = d.Protocol
	}
	if protocol != want {
		fail(fmt.Errorf("the request is written in protocol %d, and %s chose %d", protocol, name, want))
	}
}

// provide answers a render, read or predict request by its spec's mode.
// With no mode it replies with echo, or with render for a spec that names
// a dir.
func provide(in []byte) {
	var req wire.ProviderRequest
	if err := wire.Decode(in, &req); err != nil {
		fail(err)
	}
	var s struct {
		Mode     string          `json:"mode"`
		Size     int             `json:"size"`
		Null     bool            `json:"null"`
		Dir      string          `json:"dir"`
		Kind     string          `json:"kind"`
		Name     string          `json:"name"`
		Host     string          `json:"host"`
		File     string          `json:"file"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(req.Spec, &s); err != nil {
		fail(err)
	}
	var settings []struct{ Key, Value string }
	_ = json.Unmarshal(s.Settings, &settings)
	for _, st := range settings {
		if st.Key == "mode" {
			s.Mode = st.Value
		}
	}
	msg := "no cluster\nhere"
	if req.Op == wire.OpRead && s.Kind != "" {
		live(req.Protocol, s.Kind, s.Name)
		return
	}
	if req.Op == wire.OpRead && s.File != "" {
		hostFile(req.Spec, s.Host, s.File)
		return
	}
	switch s.Mode {
	case "elsewhere":
		reply(wire.ProviderReply{Files: []wire.File{{Path: "z.yaml", Data: []byte("kind: A\nmetadata: {name: a}\n")}}})
	case "marked", "markednothing":
		path := "/mode"
		if s.Mode == "markednothing" {
			path = "/owner"
		}
		reply(wire.ProviderReply{Files: []wire.File{{Path: "stat.json", Data: []byte(`{"type":"file","mode":""}`)}, {Path: "other.json", Data: []byte(`{}`)}}, NotLiteral: []wire.NotLiteral{{File: "stat.json", Paths: []string{path}}}})
	case "error":
		reply(wire.ProviderReply{Error: &msg})
	case "gap":
		reply(wire.ProviderReply{Gap: &msg})
	case "refused", "refusedelsewhere", "refusedat0":
		reply(wire.ProviderReply{Refused: refusals(s.Mode)})
	case "badpath":
		reply(wire.ProviderReply{Files: []wire.File{{Path: "a/../b", Data: []byte("x")}}})
	case "dup":
		reply(wire.ProviderReply{Files: []wire.File{{Path: "a", Data: []byte("x")}, {Path: "a", Data: []byte("y")}}})
	case "big":
		reply(wire.ProviderReply{Files: []wire.File{{Path: "a", Data: bytes.Repeat([]byte("x"), s.Size)}}})
	case "sleep":
		time.Sleep(time.Minute)
	case "longest":
		longest(req.MaxBytes, s.Size, s.Null)
	case "":
		if req.Op == wire.OpPredict && s.Settings != nil {
			predicted(req)
			return
		}
		if s.Dir == "" {
			reply(wire.ProviderReply{Files: echo(req)})
			return
		}
		render(req, s.Dir)
	default:
		reply(wire.ProviderReply{Files: echo(req)})
	}
}

// live answers a read of a kind's objects as a cluster would: None has
// none, Gap is a cluster not reached, Other replies with an object of
// another kind, and any other kind has an object named name, or api and
// web, in the namespace prod, with 3 replicas. In protocol 4, Tracked's
// objects each have the reconciler FAKE_KUBE holds as JSON, as a cluster
// of Argo CD's replies, or the next of a sequence of them (sequenced),
// where the line error is a read the API server fails and gap a cluster
// not reached; protocols 2 and 3 have no member for it.
func live(protocol int, kind, name string) {
	msg := "no cluster here"
	switch kind {
	case "None":
		reply(wire.ProviderReply{Files: []wire.File{}})
		return
	case "Gap":
		reply(wire.ProviderReply{Gap: &msg})
		return
	}
	names := []string{name}
	if name == "" {
		names = []string{"api", "web"}
	}
	var out []wire.File
	for _, n := range names {
		k := kind
		if kind == "Other" {
			k = "Service"
		}
		doc := `{"apiVersion": "apps/v1", "kind": "` + k + `", "metadata": {"name": "` + n + `", "namespace": "prod"}, "spec": {"replicas": 3}}`
		out = append(out, wire.File{Path: "apps/v1/" + k + "/prod/" + n + ".json", Data: []byte(doc)})
	}
	var recs []wire.Reconciler
	if protocol >= wire.Protocol4 && kind == "Tracked" {
		kube := sequenced()
		switch kube {
		case "error":
			msg := "the API server answered 503"
			reply(wire.ProviderReply{Error: &msg})
			return
		case "gap":
			reply(wire.ProviderReply{Gap: &msg})
			return
		}
		recs = tracked(kube, out)
	}
	reply(wire.ProviderReply{Files: out, Reconcilers: recs})
}

// sequenced is FAKE_KUBE, or, when it is @ and a file's path, the first
// line of that file, which it removes unless it is the last, so each read
// of a test takes the next line and the last line stays. Each read adds a
// line to the file's path with .reads after it, for a test that counts
// them.
func sequenced() string {
	v := os.Getenv("FAKE_KUBE")
	path, ok := strings.CutPrefix(v, "@")
	if !ok {
		return v
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	first, rest, more := strings.Cut(strings.TrimSpace(string(data)), "\n")
	if more {
		if err := os.WriteFile(path, []byte(rest), 0o600); err != nil {
			fail(err)
		}
	}
	f, err := os.OpenFile(path+".reads", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fail(err)
	}
	fmt.Fprintln(f, first)
	f.Close()
	return first
}

// tracked is the reconciler of each of files: the one kube holds as JSON,
// with the file's path.
func tracked(kube string, files []wire.File) []wire.Reconciler {
	var rc wire.Reconciler
	if err := json.Unmarshal([]byte(kube), &rc); err != nil {
		fail(err)
	}
	out := make([]wire.Reconciler, len(files))
	for i, f := range files {
		out[i] = rc
		out[i].File = f.Path
	}
	return out
}

// hostFile answers a read of a host's file as a host provider would: one
// file under the path the spec names, its leading / dropped, since a
// reply's path is relative, holding the spec as it came, so a test sees it
// unchanged, and the host's name, in the ini format.
func hostFile(spec json.RawMessage, host, file string) {
	data := "spec = " + string(spec) + "\nhost = " + host + "\n"
	reply(wire.ProviderReply{Files: []wire.File{{Path: strings.TrimPrefix(file, "/"), Data: []byte(data)}}})
}

// echo is a file op holding the request's op and protocol, a file env
// holding the fake's environment, and each file of the request under in/.
func echo(req wire.ProviderRequest) []wire.File {
	out := []wire.File{
		{Path: "op", Data: []byte(req.Op + " " + strconv.Itoa(req.Protocol) + " " + strconv.FormatInt(req.MaxBytes, 10))},
		{Path: "env", Data: []byte(strings.Join(os.Environ(), "\n"))},
	}
	for _, f := range req.Files {
		out = append(out, wire.File{Path: "in/" + f.Path, Data: f.Data})
	}
	return out
}

// render answers a render request whose spec names dir as a renderer
// would: each file under dir is a source of the objects its bytes hold,
// returned under its own path, and dir/spec.yaml also holds the request's
// spec as an object of kind Spec.
func render(req wire.ProviderRequest, dir string) {
	var out []wire.File
	for _, f := range req.Files {
		if !strings.HasPrefix(f.Path, dir+"/") {
			continue
		}
		if f.Path == dir+"/spec.yaml" {
			f.Data = append(f.Data, "\n---\n{\"kind\": \"Spec\", \"metadata\": {\"name\": \"spec\"}, \"spec\": "+string(req.Spec)+"}\n"...)
		}
		out = append(out, f)
	}
	reply(wire.ProviderReply{Files: out})
}

// longest writes the longest reply whose files errata admits for maxBytes:
// wire.MaxFiles files of no data, nil when null, else empty, whose paths, of <, > and &, which JSON writes in 6 bytes
// each, are maxBytes together, then a newline and pad spaces. The paths are the shortest strings of the three in turn, and
// the last is < alone, as long as the rest of maxBytes, which must be
// longer than the others and at most 4096 bytes.
func longest(maxBytes int64, pad int, null bool) {
	data := []byte{}
	if null {
		data = nil
	}
	files := make([]wire.File, 0, wire.MaxFiles)
	var total int64
	for path := []byte("<"); len(files) < wire.MaxFiles-1; path = nextPath(path) {
		files = append(files, wire.File{Path: string(path), Data: data})
		total += int64(len(path))
	}
	last := maxBytes - total
	if last <= int64(len(files[len(files)-1].Path)) || last > 4096 {
		fail(fmt.Errorf("max_bytes %d leaves a last path of %d bytes", maxBytes, last))
	}
	files = append(files, wire.File{Path: strings.Repeat("<", int(last)), Data: data})
	reply(wire.ProviderReply{Files: files})
	os.Stdout.WriteString("\n" + strings.Repeat(" ", pad))
}

// nextPath is the string of <, > and & after path, the shortest first.
func nextPath(path []byte) []byte {
	const letters = "<>&"
	next := append([]byte{}, path...)
	for i := len(next) - 1; i >= 0; i-- {
		if at := strings.IndexByte(letters, next[i]); at < len(letters)-1 {
			next[i] = letters[at+1]
			return next
		}
		next[i] = letters[0]
	}
	return append(next, letters[0])
}

// predicted answers a predict request whose spec holds settings as a
// cluster would: each file comes back under its own path, each object as
// it was sent, and the first file also holds the request's spec as an
// object of kind Spec.
func predicted(req wire.ProviderRequest) {
	out := make([]wire.File, len(req.Files))
	for i, f := range req.Files {
		if i == 0 {
			f.Data = append(f.Data, "\n---\n{\"kind\": \"Spec\", \"metadata\": {\"name\": \"spec\"}, \"spec\": "+string(req.Spec)+"}\n"...)
		}
		out[i] = f
	}
	reply(wire.ProviderReply{Files: out})
}

// refusals are the refused objects of a predict reply in mode: two objects
// of m/a.yaml, one of z.yaml, which errata did not send, or one at place 0.
func refusals(mode string) []wire.Refusal {
	cm := wire.Refusal{File: "m/a.yaml", Index: 1, APIVersion: "v1", Kind: "ConfigMap", Namespace: "prod", Name: "a", Message: `ConfigMap "a" is invalid: data: Invalid value: "x"`}
	switch mode {
	case "refusedelsewhere":
		cm.File = "z.yaml"
	case "refusedat0":
		cm.Index = 0
	}
	second := cm
	second.Index, second.Name, second.Message = 2, "b", `admission webhook "deny.example.com" denied the request: no`
	return []wire.Refusal{cm, second}
}

// specs answers a spec request as its first entry's object asks with its
// member spec: "" takes each entry, with the paths its object's root
// lists, and refuses one whose object holds refuse; any other value
// writes a reply that breaks the protocol in one way, or none. A line
// for each request, its entries' readers and FAKE_KUBE when the plugin
// has it, goes to the file its first object's log names, for a test that
// counts them or looks for the variable.
func specs(in []byte) {
	var req wire.SpecRequest
	if err := wire.Decode(in, &req); err != nil {
		fail(err)
	}
	var first struct {
		Spec string `json:"spec"`
		Log  string `json:"log"`
	}
	_ = json.Unmarshal(req.Entries[0].Object, &first)
	if first.Log != "" {
		f, _ := os.OpenFile(first.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		for _, e := range req.Entries {
			fmt.Fprintf(f, "%s ", e.Reader)
		}
		if v, ok := os.LookupEnv("FAKE_KUBE"); ok {
			fmt.Fprintf(f, "FAKE_KUBE=%s ", v)
		}
		fmt.Fprintln(f)
		f.Close()
	}
	switch first.Spec {
	case "":
	case "none":
		return
	case "fail":
		fail(fmt.Errorf("no spec\nhere"))
	default:
		os.Stdout.WriteString(first.Spec)
		return
	}
	out := wire.SpecReply{Specs: make([]wire.SpecResult, len(req.Entries))}
	for i, e := range req.Entries {
		var o struct {
			Refuse string   `json:"refuse"`
			Root   []string `json:"root"`
		}
		_ = json.Unmarshal(e.Object, &o)
		if o.Refuse != "" {
			msg := o.Refuse + " under " + e.Reader
			out.Specs[i] = wire.SpecResult{Error: &msg}
			continue
		}
		out.Specs[i] = wire.SpecResult{Root: o.Root}
	}
	reply(out)
}
