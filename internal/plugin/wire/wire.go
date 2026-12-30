// Package wire holds the messages of the plugin protocol
// (docs/plugin-protocol.md) as Go types, and the strict decode both sides
// read them with. errata's plugin host writes requests and reads replies
// with it, and a plugin built from this repository imports it to read
// requests and write replies, so the two cannot drift apart. Of errata it
// imports only internal/check/acted, the runes errata refuses in a label,
// which imports only unicode. A plugin built from this repository
// imports this package, and internal/extract/core/lineend to count lines as
// errata does, which imports only bytes; it imports nothing else of errata.
//
// Every type decodes strictly, as the protocol asks of both sides: a member
// the type does not define, one named in another case, one written twice,
// a member of the wrong JSON type, a member the protocol does not mark as
// optional left out, and null anywhere are refused. Decode adds what a type
// cannot see on its own: the message is valid UTF-8 and one JSON value with
// nothing after it but white space. DecodeSpec reads a plugin's spec as
// strictly, and DescribeReply.Check holds a describe reply to what the
// protocol allows of its where and fields.
package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check/acted"
)

// Protocol is version 1 of the protocol, which an extractor plugin speaks;
// it is the version the extractor plugins of this repository choose.
const Protocol = 1

// Protocol2 is version 2, which adds the provider operations render, read
// and predict beside extract (docs/plugin-protocol.md, Protocol 2).
const Protocol2 = 2

// Protocol3 is version 3, which adds searches to a build reply's
// description: the files the tool an entry stands for may read, which
// errata reads where they exist and sends beside the entry's own
// (docs/plugin-protocol.md, Protocol 3).
const Protocol3 = 3

// Protocol4 is version 4, which adds reconcilers to a read reply: the
// reconciler of each object the read returns and its facts
// (docs/plugin-protocol.md, Protocol 4).
const Protocol4 = 4

// Protocol5 is version 5, which adds rendered to a describe reply: an
// extractor plugin that reads Kubernetes objects says so, and an entry of
// its kind may then name a render, whose objects errata sends it in place
// of the files the render read (docs/plugin-protocol.md, Protocol 5).
const Protocol5 = 5

// Protocol6 is version 6, which adds NotLiteralPathsAnnotation to a render
// reply: an object marked by the paths a varying source writes, in place
// of the whole object (docs/plugin-protocol.md, Protocol 6).
const Protocol6 = 6

// Protocol7 is version 7, which adds not_dirs to an extract request and
// not_literal to a read reply. not_dirs holds the paths an entry's
// searches looked in as directories and found to be something else, such
// as a file, which a tool that opens a path through one fails on.
// not_literal holds the values of a reply's file that the plugin cannot
// read for sure, each a pointer into the file's JSON document
// (docs/plugin-protocol.md, Protocol 7).
const Protocol7 = 7

// Protocol8 is version 8, which adds dirs to a search and to an extract
// request, and gives a pattern's name ** its meaning: any run of
// directories, so group_vars/** matches every file below group_vars. A
// name of a search's dirs is looked at in each directory of the walk, and
// the request's dirs holds each such path that is a directory. It adds
// needs_file to describe's reply too, which makes errata refuse an entry
// that names no file of its own (docs/plugin-protocol.md, Protocol 8).
const Protocol8 = 8

// Protocols are the versions a describe request offers, lowest first:
// every version this package speaks.
var Protocols = []int{Protocol, Protocol2, Protocol3, Protocol4, Protocol5, Protocol6, Protocol7, Protocol8}

// RenderField is the key of errata's under which an entry of a kind whose
// plugin reads rendered objects names the render it reads, so a plugin
// that declares rendered may declare no field of that name.
const RenderField = "render"

// MaxCandidates is the most paths an entry's searches may name: the names,
// patterns and stop names of every search together, and the paths a walk
// upward makes of them, a pattern counting once in each directory.
const MaxCandidates = 1024

// MaxValues is the most values an extract reply may hold, each node of a
// mapping one: check.MaxValues, which errata holds every extractor to. A
// plugin stops reading at one more and replies with an error, as a built
// in reader does, so it never builds a reply errata would refuse.
const MaxValues = 100_000

// ExtractTimeout is how long errata waits for an extract reply before it
// kills the plugin (docs/plugin-protocol.md, Bounds). A plugin that keeps
// a deadline of its own keeps it below this, so it still answers.
const ExtractTimeout = 30 * time.Second

// The requests' ops.
const (
	OpDescribe = "describe"
	OpBuild    = "build"
	OpExtract  = "extract"
	OpRender   = "render"
	OpRead     = "read"
	OpPredict  = "predict"
)

// Operations are the operations a protocol 2 plugin may provide, as
// describe's operations names them.
var Operations = []string{OpExtract, OpRender, OpRead, OpPredict}

// ProviderTimeout is how long errata waits for a render, read or predict
// reply before it kills the plugin (docs/plugin-protocol.md, Protocol 2).
const ProviderTimeout = 60 * time.Second

// MaxFiles is the most files a render, read or predict reply may hold.
const MaxFiles = 100_000

// MaxEnv is the most variable names describe's env may list.
const MaxEnv = 32

// The variables errata itself reads: TokenEnv, the token errata plugin
// install sends to GitHub's releases API, and SourceEnv, the mirror it
// installs from.
const (
	TokenEnv  = "GITHUB_TOKEN" //nolint:gosec // the variable's name, never its value
	SourceEnv = "ERRATA_PLUGIN_SOURCE"
)

// ErrataEnv are the variables errata itself reads, as a credential or as
// a setting of its own. describe's env may name none of them, in any case,
// since Windows looks a variable up in any case: errata's credential is
// for errata, and no provider needs it to reach a live system. It is the
// one list of them; a test of package plugin holds every read of a
// variable in errata's code to it, and one of docs/plugin-protocol.md
// holds the spec's list to it.
var ErrataEnv = []string{TokenEnv, SourceEnv}

// The types of a field a plugin declares, as describe's reply names them.
const (
	TypeString  = "string"
	TypeInt     = "int"
	TypeBool    = "bool"
	TypeStrings = "strings"
	TypeMap     = "map"
)

// The values of a describe reply's where.
const (
	WhereFile  = "file"
	WhereFiles = "files"
)

// The shapes of a description.
const (
	ShapeFlat   = "flat"
	ShapeMap    = "map"
	ShapeRecord = "record"
)

// Decode reads data, one message, into v, which is a pointer to one of this
// package's types. It refuses data that is not valid UTF-8, that holds a
// null, or that holds more than one JSON value, and then decodes it with
// v's own strict decode.
func Decode(data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("the message is not valid UTF-8")
	}
	if err := oneValueNoNull(data); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// oneValueNoNull refuses data unless it is one JSON value, with only white
// space after it, that holds no null.
func oneValueNoNull(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	depth := 0
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return errors.New("the message is empty")
		}
		if err != nil {
			return err
		}
		if tok == nil {
			return errors.New("the message holds null, which is no value for any member")
		}
		depth += nesting(tok)
		if depth == 0 {
			break
		}
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("the message holds more than one JSON value")
	}
	return nil
}

// nesting is how far tok moves the depth of a JSON value: +1 for an opening
// delimiter, -1 for a closing one, 0 for anything else.
func nesting(tok json.Token) int {
	switch tok {
	case json.Delim('{'), json.Delim('['):
		return 1
	case json.Delim('}'), json.Delim(']'):
		return -1
	}
	return 0
}

// DecodeSpec reads data, the spec of an entry as a build request carries
// it, into v, a pointer to a plugin's struct of its fields, as strictly as
// this package reads its own messages: Decode's checks, then a member v
// does not define, one named in another case than v's, and one written
// twice are refused.
func DecodeSpec(data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("the spec is not valid UTF-8")
	}
	if err := oneValueNoNull(data); err != nil {
		return err
	}
	return strict(data, v)
}

// strict decodes data, a JSON object, into v, a pointer to a struct with
// no methods of its own, refusing a member v does not define, one named in
// another case than v's json tag, and one written twice, and then refuses
// it when a member named in required is left out. encoding/json alone
// would read a member in any case and keep the last of two.
func strict(data []byte, v any, required ...string) error {
	if err := exactNames(data, v); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	return present(data, required...)
}

// exactNames refuses data, a JSON object, when it writes a member twice or
// names one of v's members in another case. A member v does not define at
// all is left to the decode, which names it.
func exactNames(data []byte, v any) error {
	names, err := memberNames(data)
	if err != nil {
		return err
	}
	return namesWritten(names, jsonNames(reflect.TypeOf(v).Elem()))
}

// namesWritten refuses names, an object's member names in their order,
// when one is written twice or names one of tags in another case.
func namesWritten(names, tags []string) error {
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		if seen[n] {
			return fmt.Errorf("the member %q is written twice", n)
		}
		seen[n] = true
		if tag, ok := foldMatch(n, tags); ok && tag != n {
			return fmt.Errorf("the member %q must be written %q", n, tag)
		}
	}
	return nil
}

// memberNames are the names of data's members, data a JSON object, in
// their order, duplicates kept.
func memberNames(data []byte) ([]string, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("an object is required")
	}
	var names []string
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var skip json.RawMessage
		if err := d.Decode(&skip); err != nil {
			return nil, err
		}
		names = append(names, k.(string))
	}
	return names, nil
}

// jsonNames are the member names of t, a struct, as its json tags name
// them.
func jsonNames(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
			out = append(out, name)
		}
	}
	return out
}

// foldMatch is the first of names that n matches when case is ignored.
func foldMatch(n string, names []string) (string, bool) {
	for _, name := range names {
		if strings.EqualFold(n, name) {
			return name, true
		}
	}
	return "", false
}

// present refuses data, a JSON object, unless it holds every member of
// names.
func present(data []byte, names ...string) error {
	if len(names) == 0 {
		return nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	for _, n := range names {
		if _, ok := members[n]; !ok {
			return fmt.Errorf("the member %q is missing", n)
		}
	}
	return nil
}

// members is the set of the members data, a JSON object, holds.
func members(data []byte) (map[string]bool, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out, nil
}

// DescribeRequest asks a plugin to describe itself and choose a version.
type DescribeRequest struct {
	Op        string `json:"op"`
	Protocols []int  `json:"protocols"`
}

// UnmarshalJSON reads a describe request strictly (Decode).
func (r *DescribeRequest) UnmarshalJSON(data []byte) error {
	type plain DescribeRequest
	return strict(data, (*plain)(r), "op", "protocols")
}

// Version is the part of a describe reply that is the same in every version
// of the protocol: the version the plugin chose, or the versions it speaks
// when it speaks none of those offered, and its name and release. It
// decodes leniently, since the rest of the reply is the chosen version's.
type Version struct {
	Protocol  int    `json:"protocol,omitempty"`
	Protocols []int  `json:"protocols,omitempty"`
	Name      string `json:"name"`
	Version   string `json:"version"`
}

// Chose reports whether the reply chose a version, rather than listing the
// versions the plugin speaks.
func (v Version) Chose() bool { return v.Protocols == nil }

// ReadVersion reads the members of a describe reply that every version
// shares, and refuses one that holds neither or both of protocol and
// protocols, or leaves out name or version.
func ReadVersion(data []byte) (Version, error) {
	if err := Decode(data, &json.RawMessage{}); err != nil {
		return Version{}, err
	}
	var v Version
	if err := json.Unmarshal(data, &v); err != nil {
		return Version{}, err
	}
	m, err := members(data)
	if err != nil {
		return Version{}, err
	}
	if m["protocol"] == m["protocols"] {
		return Version{}, errors.New("the describe reply holds neither or both of protocol and protocols")
	}
	if err := present(data, "name", "version"); err != nil {
		return Version{}, err
	}
	return v, nil
}

// DescribeReply is a plugin's description of itself: the version it
// chose, its name and release, and from protocol 2 on the operations it
// provides and the environment variables its read and predict requests
// need. Where an entry of its kind reads, and the fields an entry takes
// besides errata's, are set when it provides extract, which a protocol 1
// plugin always does. Rendered, from protocol 5 on and with extract alone,
// says the plugin reads Kubernetes objects, so an entry of its kind may
// read the objects a provider renders. NeedsFile, from protocol 8 on and
// with extract alone, says an entry of its kind must name the files it
// reads, so its searches never stand in for its own file.
type DescribeReply struct {
	Protocol   int      `json:"protocol"`
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	Operations []string `json:"operations,omitempty"`
	Env        []string `json:"env,omitempty"`
	Where      string   `json:"where,omitempty"`
	Fields     []Field  `json:"fields,omitempty"`
	Rendered   bool     `json:"rendered,omitempty"`
	NeedsFile  bool     `json:"needs_file,omitempty"`
}

// UnmarshalJSON reads a describe reply strictly, with every member its
// version requires and none it does not define.
func (r *DescribeReply) UnmarshalJSON(data []byte) error {
	type plain DescribeReply
	if err := strict(data, (*plain)(r), "protocol", "name", "version"); err != nil {
		return err
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	return r.versionMembers(data, m)
}

// versionMembers refuses a reply, whose members are m, that leaves out a
// member its version requires or holds one its version does not define:
// protocol 1 has no operations and no env, in protocol 2 where and fields
// come with extract alone, rendered is protocol 5's and needs_file
// protocol 8's. The describe reply of protocols 3 and 4 is protocol 2's,
// protocol 5's is theirs with rendered, protocol 6's and 7's are protocol
// 5's, and protocol 8's is theirs with needs_file.
func (r *DescribeReply) versionMembers(data []byte, m map[string]bool) error {
	if m["rendered"] && r.Protocol < Protocol5 {
		return fmt.Errorf("protocol %d has no member rendered", r.Protocol)
	}
	if m["needs_file"] && r.Protocol < Protocol8 {
		return fmt.Errorf("protocol %d has no member needs_file", r.Protocol)
	}
	switch r.Protocol {
	case Protocol:
		if m["operations"] || m["env"] {
			return errors.New("protocol 1 has no member operations or env")
		}
		return present(data, "where", "fields")
	case Protocol2, Protocol3, Protocol4, Protocol5, Protocol6, Protocol7, Protocol8:
		return r.operationMembers(data, m)
	}
	return fmt.Errorf("protocol %d is not one this errata speaks", r.Protocol)
}

// operationMembers refuses a reply of protocol 2 on, whose members are m,
// that leaves out operations, or that holds where, fields, rendered or
// needs_file without extract among its operations.
func (r *DescribeReply) operationMembers(data []byte, m map[string]bool) error {
	if err := present(data, "operations"); err != nil {
		return err
	}
	if slices.Contains(r.Operations, OpExtract) {
		return present(data, "where", "fields")
	}
	if m["where"] || m["fields"] || m["rendered"] || m["needs_file"] {
		return errors.New("where, fields, rendered and needs_file are for a plugin that provides extract")
	}
	return nil
}

// MarshalJSON writes r as its version writes it: where and fields, even
// when fields is empty, for a plugin that provides extract, and operations
// and env from protocol 2 on.
func (r DescribeReply) MarshalJSON() ([]byte, error) {
	type plain DescribeReply
	out := struct {
		plain
		Where  *string  `json:"where,omitempty"`
		Fields *[]Field `json:"fields,omitempty"`
	}{plain: plain(r)}
	if r.Provides(OpExtract) {
		fields := r.Fields
		if fields == nil {
			fields = []Field{}
		}
		out.Where, out.Fields = &r.Where, &fields
	}
	return json.Marshal(out)
}

// Provides reports whether the plugin provides op: from protocol 2 on each
// operation its operations names, and in protocol 1 extract alone.
func (r DescribeReply) Provides(op string) bool {
	if r.Protocol < Protocol2 {
		return op == OpExtract
	}
	return slices.Contains(r.Operations, op)
}

// Check refuses a describe reply whose operations, env, where, fields,
// rendered or needs_file its version does not allow. errata checks every
// reply with it, and a plugin's tests can check the reply the plugin
// writes.
func (r DescribeReply) Check() error {
	if r.Protocol >= Protocol2 {
		if err := r.checkOperations(); err != nil {
			return err
		}
	}
	if err := r.checkFlags(); err != nil {
		return err
	}
	if !r.Provides(OpExtract) {
		return nil
	}
	if r.Where != WhereFile && r.Where != WhereFiles {
		return fmt.Errorf("where is %s, neither file nor files", strconv.Quote(r.Where))
	}
	seen := map[string]bool{}
	for _, f := range r.Fields {
		if err := f.check(seen); err != nil {
			return err
		}
		seen[f.Name] = true
	}
	return nil
}

// checkRendered refuses rendered in a reply of a protocol below 5, of a
// plugin that does not provide extract or whose where is not files, since
// a render returns the objects of many files, and beside a field named
// RenderField, the key errata reads the render from.
func (r DescribeReply) checkRendered() error {
	switch {
	case !r.Rendered:
		return nil
	case r.Protocol < Protocol5:
		return fmt.Errorf("protocol %d has no member rendered", r.Protocol)
	case !r.Provides(OpExtract):
		return errors.New("rendered is for a plugin that provides extract")
	case r.Where != WhereFiles:
		return errors.New("rendered is for a plugin whose where is files, since a render returns the objects of many files")
	case slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Name == RenderField }):
		return fmt.Errorf("the field %s is errata's in a plugin that reads rendered objects", RenderField)
	}
	return nil
}

// checkFlags refuses rendered or needs_file where its version or the
// plugin's operations do not allow it (checkRendered, checkNeedsFile).
func (r DescribeReply) checkFlags() error {
	if err := r.checkRendered(); err != nil {
		return err
	}
	return r.checkNeedsFile()
}

// checkNeedsFile refuses needs_file in a reply of a protocol below 8, or
// of a plugin that does not provide extract.
func (r DescribeReply) checkNeedsFile() error {
	switch {
	case !r.NeedsFile:
		return nil
	case r.Protocol < Protocol8:
		return fmt.Errorf("protocol %d has no member needs_file", r.Protocol)
	case !r.Provides(OpExtract):
		return errors.New("needs_file is for a plugin that provides extract")
	}
	return nil
}

// checkOperations refuses a reply of protocol 2 or later whose operations is empty,
// names one the protocol does not have or one twice, or whose env the
// protocol does not allow (checkEnv).
func (r DescribeReply) checkOperations() error {
	if len(r.Operations) == 0 {
		return errors.New("operations names no operation")
	}
	for i, op := range r.Operations {
		if !slices.Contains(Operations, op) {
			return fmt.Errorf("operations names %s, which is none of extract, render, read and predict", strconv.Quote(op))
		}
		if slices.Contains(r.Operations[:i], op) {
			return fmt.Errorf("operations names %s twice", op)
		}
	}
	return r.checkEnv()
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// checkEnv refuses an env that lists a name that is no variable's, one of
// ErrataEnv, a name twice, or more than MaxEnv names, or that a plugin
// providing neither read nor predict lists at all.
func (r DescribeReply) checkEnv() error {
	if len(r.Env) == 0 {
		return nil
	}
	if !r.Provides(OpRead) && !r.Provides(OpPredict) {
		return errors.New("env is for read and predict, and the plugin provides neither")
	}
	if len(r.Env) > MaxEnv {
		return fmt.Errorf("env lists %d names, more than %d", len(r.Env), MaxEnv)
	}
	for i, n := range r.Env {
		if !envName.MatchString(n) {
			return fmt.Errorf("env lists %s, which is not ASCII letters, digits and _, not starting with a digit, at most 64 bytes", strconv.Quote(n))
		}
		if slices.Contains(r.Env[:i], n) {
			return fmt.Errorf("env lists %s twice", n)
		}
		if e := errataOwn(n); e != "" {
			return fmt.Errorf("env lists %s, which is %s, a variable errata itself reads: errata passes its own credential and settings to no plugin", n, e)
		}
	}
	return nil
}

// errataOwn is the one of ErrataEnv that name is in some case, or "".
func errataOwn(name string) string {
	for _, e := range ErrataEnv {
		if strings.EqualFold(name, e) {
			return e
		}
	}
	return ""
}

var fieldName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// check refuses a field whose name or type the protocol does not allow,
// or whose name is among seen, the names declared before it.
func (f Field) check(seen map[string]bool) error {
	switch {
	case !fieldName.MatchString(f.Name):
		return fmt.Errorf("the field name %s is not lower case letters, digits and _, starting with a letter", strconv.Quote(f.Name))
	case f.Name == "file" || f.Name == "files" || f.Name == "max_bytes":
		return fmt.Errorf("the field %s is errata's", f.Name)
	case seen[f.Name]:
		return fmt.Errorf("the field %s is declared twice", f.Name)
	case !slices.Contains([]string{TypeString, TypeInt, TypeBool, TypeStrings, TypeMap}, f.Type):
		return fmt.Errorf("the field %s has the type %s, which protocol 1 does not have", f.Name, strconv.Quote(f.Type))
	}
	return nil
}

// Field is one key an entry of the plugin's kind takes.
type Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
}

// UnmarshalJSON reads a field of a describe reply strictly, with its name and type.
func (f *Field) UnmarshalJSON(data []byte) error {
	type plain Field
	return strict(data, (*plain)(f), "name", "type")
}

// BuildRequest sends every entry of the plugin's kind in a config.
type BuildRequest struct {
	Protocol int     `json:"protocol"`
	Op       string  `json:"op"`
	Entries  []Entry `json:"entries"`
}

// UnmarshalJSON reads a build request strictly, with every member it requires.
func (r *BuildRequest) UnmarshalJSON(data []byte) error {
	type plain BuildRequest
	return strict(data, (*plain)(r), "protocol", "op", "entries")
}

// Entry is one entry of a build request: the id of the rule it belongs to,
// and the plugin's fields as the entry writes them, a JSON object.
type Entry struct {
	Rule string          `json:"rule"`
	Spec json.RawMessage `json:"spec"`
}

// UnmarshalJSON reads an entry of a build request strictly, with its rule and spec.
func (e *Entry) UnmarshalJSON(data []byte) error {
	type plain Entry
	return strict(data, (*plain)(e), "rule", "spec")
}

// BuildReply is the result of each entry of a build request, in order.
type BuildReply struct {
	Built []Built `json:"built"`
}

// UnmarshalJSON reads a build reply strictly, with its results.
func (r *BuildReply) UnmarshalJSON(data []byte) error {
	type plain BuildReply
	return strict(data, (*plain)(r), "built")
}

// Built is the result of one entry: its spec with every default written
// out and its description, or the error the plugin refuses the spec with.
type Built struct {
	Spec        json.RawMessage `json:"spec,omitempty"`
	Description *Description    `json:"description,omitempty"`
	Error       *string         `json:"error,omitempty"`
}

// UnmarshalJSON reads one result of a build reply: error alone, or spec and description.
func (b *Built) UnmarshalJSON(data []byte) error {
	type plain Built
	if err := strict(data, (*plain)(b)); err != nil {
		return err
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	if m["error"] {
		if len(m) != 1 {
			return errors.New("a result that holds error holds nothing else")
		}
		return nil
	}
	return present(data, "spec", "description")
}

// Description is what an entry's extractor returns, as check.Description
// holds it for a built in kind, and in protocol 3 the searches of the tool
// the entry stands for, nil when the description leaves them out.
type Description struct {
	Label      string   `json:"label"`
	NotLiteral bool     `json:"not_literal"`
	Shape      string   `json:"shape"`
	Fields     []string `json:"fields"`
	Reads      []string `json:"reads"`
	Searches   []Search `json:"searches,omitempty"`
}

// CheckSearches refuses searches in a description of a protocol below 3,
// which does not define them, dirs or a recursive pattern below protocol
// 8, and searches that name a path that is not names joined by /
// (CheckPath), a name twice in one search's names, its patterns, its
// stop or its dirs, a pattern checkPatterns refuses, fold on a search
// with no pattern, a search with no name, no pattern and no dir name, or
// more than MaxCandidates names, patterns, stop names and dir names in
// all. errata checks every build reply with it, and a plugin's tests can
// check the descriptions it writes.
func (d Description) CheckSearches(protocol int) error {
	if d.Searches == nil {
		return nil
	}
	if protocol < Protocol3 {
		return fmt.Errorf("protocol %d has no member searches", protocol)
	}
	total := 0
	for i, s := range d.Searches {
		if err := s.check(protocol); err != nil {
			return fmt.Errorf("search %d: %w", i, err)
		}
		total += len(s.Names) + len(s.Patterns) + len(s.Stop) + len(s.Dirs)
	}
	if total > MaxCandidates {
		return fmt.Errorf("the searches name %d paths, more than %d", total, MaxCandidates)
	}
	return nil
}

// Search is one place a tool looks for its configuration: each of Names
// in Dir, the directory it starts from, and when Up is set in each
// directory above it to the root, nearest first. Dir is relative to the
// root, "." for the root itself; nil starts from the directory of the
// entry's file. A walk upward ends after the first directory that holds
// one of Stop, of any kind, as mypy's ends at a .git or a .hg. errata
// reads each of the paths that exists and sends it in the extract
// request, and only looks whether each of Stop is there
// (docs/plugin-protocol.md, Protocol 3).
//
// Patterns are names errata matches against what each directory holds,
// where Names are read by their own path: in each name of a pattern a *
// matches any run of bytes, none too, and FileToken stands for the name of
// the entry's file. A * may stand in a pattern's last name alone, but for
// a name that is ** alone, which from protocol 8 on may be the last name
// or the one before it and matches any run of directories, none too
// (Recursive). With Fold, each name of a pattern matches in any case.
//
// Dirs, from protocol 8 on, are names errata looks at in each directory
// of the walk, as it looks at a stop name, and reports in the request's
// dirs when each is a directory. A name of Names that Dirs holds too is
// sent when it is a file and reported when it is a directory, where a
// name of Names alone that is a directory refuses the entry.
type Search struct {
	Dir      *string  `json:"dir,omitempty"`
	Names    []string `json:"names"`
	Patterns []string `json:"patterns,omitempty"`
	Fold     bool     `json:"fold,omitempty"`
	Up       bool     `json:"up,omitempty"`
	Stop     []string `json:"stop,omitempty"`
	Dirs     []string `json:"dirs,omitempty"`
}

// FileToken stands, in a search's pattern, for the name of the entry's
// file, its last name alone: App.csproj for src/App/App.csproj, so the
// pattern {file}.user matches src/App/App.csproj.user in a search from
// the file's directory.
const FileToken = "{file}"

// Recursive is the name of a pattern that, from protocol 8 on, matches any
// run of directories, none too: group_vars/** matches each file below
// group_vars at any depth, and templates/**/*.yaml each file named so
// there. Below protocol 8 it is a name like any other, two * that match
// any run of bytes.
const Recursive = "**"

// UnmarshalJSON reads a search strictly, with its names.
func (s *Search) UnmarshalJSON(data []byte) error {
	type plain Search
	return strict(data, (*plain)(s), "names")
}

// check refuses a search of protocol with no name, no pattern and no dir
// name, a name twice in names, patterns, stop or dirs, a pattern
// checkPatterns refuses, dirs below protocol 8, or a dir, a name, a
// pattern, a stop name or a dir name that is no path of names joined by
// /; dir may be "." too.
func (s Search) check(protocol int) error {
	if err := s.checkShape(protocol); err != nil {
		return err
	}
	if err := checkNames(s.Names); err != nil {
		return err
	}
	if err := checkPatterns(s.Patterns, s.Fold, protocol); err != nil {
		return fmt.Errorf("its patterns: %w", err)
	}
	if err := checkNames(s.Stop); err != nil {
		return fmt.Errorf("its stop: %w", err)
	}
	if err := checkNames(s.Dirs); err != nil {
		return fmt.Errorf("its dirs: %w", err)
	}
	return nil
}

// checkShape refuses a search of protocol whose dir is no path, that
// holds dirs below protocol 8, or that names no file, no pattern and no
// dir name.
func (s Search) checkShape(protocol int) error {
	if s.Dir != nil && *s.Dir != "." {
		if err := CheckPath(*s.Dir); err != nil {
			return fmt.Errorf("its dir: %w", err)
		}
	}
	if s.Dirs != nil && protocol < Protocol8 {
		return fmt.Errorf("protocol %d has no member dirs in a search", protocol)
	}
	if len(s.Names) == 0 && len(s.Patterns) == 0 && len(s.Dirs) == 0 {
		return errors.New("it names no file")
	}
	return nil
}

// checkPatterns refuses patterns that hold a path that is not names joined
// by / (CheckPath), one path twice, or a * before the last name, and fold
// on a search with no pattern, which folds nothing. From protocol 8 on a
// pattern may hold one name Recursive, as its last name or the one before
// it; a second one, or one further up, is refused.
func checkPatterns(patterns []string, fold bool, protocol int) error {
	if fold && len(patterns) == 0 {
		return errors.New("fold folds the case of patterns, and the search has none")
	}
	if err := checkNames(patterns); err != nil {
		return err
	}
	for _, p := range patterns {
		if err := checkStars(p, protocol); err != nil {
			return err
		}
	}
	return nil
}

// checkStars refuses a pattern p of protocol with a * before its last
// name, but for one name Recursive in the last two from protocol 8 on.
func checkStars(p string, protocol int) error {
	names := strings.Split(p, "/")
	before := names[:len(names)-1]
	deep := protocol >= Protocol8 && slices.Contains(names, Recursive)
	if deep && recursives(names) > 1 {
		return fmt.Errorf("%s holds %s twice", strconv.Quote(p), Recursive)
	}
	for i, n := range before {
		if deep && n == Recursive {
			if i < len(before)-1 {
				return fmt.Errorf("%s holds %s before the name before its last; it may stand last or just before the last name", strconv.Quote(p), Recursive)
			}
			continue
		}
		if strings.Contains(n, "*") {
			return fmt.Errorf("%s holds a * before its last name", strconv.Quote(p))
		}
	}
	return nil
}

// recursives is how many of names are Recursive.
func recursives(names []string) int {
	n := 0
	for _, name := range names {
		if name == Recursive {
			n++
		}
	}
	return n
}

// checkNames refuses names that holds a path that is not names joined by
// / (CheckPath), or one path twice.
func checkNames(names []string) error {
	for i, n := range names {
		if err := CheckPath(n); err != nil {
			return err
		}
		if slices.Contains(names[:i], n) {
			return fmt.Errorf("it names %s twice", strconv.Quote(n))
		}
	}
	return nil
}

// MaxPath is the longest path a search may name, and the longest of a file
// a render, read or predict reply may hold.
const MaxPath = 4096

// CheckPath refuses a path longer than MaxPath, one with a \ or a control
// character, and one that is not names joined by /, each neither empty,
// . nor ...
func CheckPath(path string) error {
	if len(path) > MaxPath {
		return fmt.Errorf("a path is %d bytes, longer than %d", len(path), MaxPath)
	}
	if strings.ContainsFunc(path, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return fmt.Errorf("the path %s holds a \\ or a control character", strconv.Quote(path))
	}
	for name := range strings.SplitSeq(path, "/") {
		if name == "" || name == "." || name == ".." {
			return fmt.Errorf("the path %s is not names joined by /, with no name empty, . or .. alone", strconv.Quote(path))
		}
	}
	return nil
}

// CheckLabel refuses a label errata refuses in an entry's description: an
// empty one, and one holding a rune acted.On names, which a terminal or a
// viewer would act on where errata prints the label. errata checks every
// build reply with it, and serve every description it writes.
func CheckLabel(label string) error {
	if label == "" || strings.ContainsFunc(label, acted.On) {
		return fmt.Errorf("the label %s is empty or holds a control character, a direction control or a line or paragraph separator", strconv.Quote(label))
	}
	return nil
}

// UnmarshalJSON reads an entry's description strictly, with every member.
func (d *Description) UnmarshalJSON(data []byte) error {
	type plain Description
	return strict(data, (*plain)(d), "label", "not_literal", "shape", "fields", "reads")
}

// ExtractRequest asks for the values of one entry in its files.
// MaxBytes is the entry's max_bytes, its default written out: the bound
// on its files together, which a plugin divides to bound the work it does
// on them, as a built in reader does (owner, 2026-11-20).
type ExtractRequest struct {
	Protocol int                `json:"protocol"`
	Op       string             `json:"op"`
	Spec     json.RawMessage    `json:"spec"`
	Files    []File             `json:"files"`
	Values   map[string][]Value `json:"values"`
	MaxBytes int64              `json:"max_bytes"`
	// NotDirs, from protocol 7 on, are the paths the entry's searches
	// looked in as directories and found to be no directory, each once:
	// left out when there is none.
	NotDirs []string `json:"not_dirs,omitempty"`
	// Dirs, from protocol 8 on, are the paths the dirs of the entry's
	// searches name that are directories, each once: left out when there
	// is none.
	Dirs []string `json:"dirs,omitempty"`
}

// UnmarshalJSON reads an extract request strictly, with every member it
// requires, and refuses a max_bytes below 1, which errata never sends,
// not_dirs below protocol 7 and dirs below protocol 8, and either empty,
// or holding a path twice or one that is not names joined by /.
func (r *ExtractRequest) UnmarshalJSON(data []byte) error {
	type plain ExtractRequest
	if err := strict(data, (*plain)(r), "protocol", "op", "spec", "files", "values", "max_bytes"); err != nil {
		return err
	}
	if r.MaxBytes < 1 {
		return fmt.Errorf("max_bytes is %d; errata sends a bound of 1 byte or more", r.MaxBytes)
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	if m["not_dirs"] {
		if err := checkPaths("not_dirs", r.NotDirs, r.Protocol, Protocol7, "no search found a path that is no directory"); err != nil {
			return err
		}
	}
	if m["dirs"] {
		return checkPaths("dirs", r.Dirs, r.Protocol, Protocol8, "no name of a search's dirs is a directory")
	}
	return nil
}

// checkPaths refuses paths, the request member, in a request of protocol
// below since, empty, or holding a path twice or one CheckPath refuses;
// none says when errata leaves the member out.
func checkPaths(member string, paths []string, protocol, since int, none string) error {
	switch {
	case protocol < since:
		return fmt.Errorf("protocol %d has no member %s", protocol, member)
	case len(paths) == 0:
		return fmt.Errorf("%s is empty; errata leaves it out when %s", member, none)
	}
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if seen[p] {
			return fmt.Errorf("%s names %s twice", member, strconv.Quote(p))
		}
		seen[p] = true
		if err := CheckPath(p); err != nil {
			return fmt.Errorf("%s: %w", member, err)
		}
	}
	return nil
}

// File is one file of an extract request: its path from the root, with
// slashes, and its bytes, which JSON carries as base64.
type File struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

// MarshalJSON writes f with nil data as "", as an empty file: Go writes a
// nil []byte as null, which no member takes (Decode), so a plugin that
// sent a file of nil data would have its reply refused.
func (f File) MarshalJSON() ([]byte, error) {
	type plain File
	if f.Data == nil {
		f.Data = []byte{}
	}
	return json.Marshal(plain(f))
}

// UnmarshalJSON reads a file of an extract request strictly, with its path and data.
func (f *File) UnmarshalJSON(data []byte) error {
	type plain File
	return strict(data, (*plain)(f), "path", "data")
}

// ExtractReply is the values a plugin found, or the error it could not read
// its files for, or why it found no value. Exactly one is set: Values is
// set, and maybe empty, when the reply holds values.
type ExtractReply struct {
	Values  []Value `json:"values,omitempty"`
	Error   *string `json:"error,omitempty"`
	NoValue *string `json:"no_value,omitempty"`
}

// UnmarshalJSON reads an extract reply that holds exactly one of values, error and no_value.
func (r *ExtractReply) UnmarshalJSON(data []byte) error {
	type plain ExtractReply
	if err := strict(data, (*plain)(r)); err != nil {
		return err
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	if len(m) != 1 {
		return errors.New("an extract reply holds exactly one of values, error and no_value")
	}
	if m["values"] && r.Values == nil {
		r.Values = []Value{}
	}
	return nil
}

// MarshalJSON writes r with its one member, values even when it is empty.
func (r ExtractReply) MarshalJSON() ([]byte, error) {
	switch {
	case r.Error != nil:
		return json.Marshal(struct {
			Error string `json:"error"`
		}{*r.Error})
	case r.NoValue != nil:
		return json.Marshal(struct {
			NoValue string `json:"no_value"`
		}{*r.NoValue})
	}
	values := r.Values
	if values == nil {
		values = []Value{}
	}
	return json.Marshal(struct {
		Values []Value `json:"values"`
	}{values})
}

// Value is one value of an extract reply or of an extract request's values.
// Text is set for a flat value, and Data for one handed over whole.
type Value struct {
	Text       *string `json:"text,omitempty"`
	File       string  `json:"file"`
	Line       int     `json:"line"`
	NotLiteral bool    `json:"not_literal,omitempty"`
	Key        *string `json:"key,omitempty"`
	Condition  *string `json:"condition,omitempty"`
	Data       *Node   `json:"data,omitempty"`
}

// UnmarshalJSON reads a value strictly, with its file and line.
func (v *Value) UnmarshalJSON(data []byte) error {
	type plain Value
	return strict(data, (*plain)(v), "file", "line")
}

// Node is one node of a value handed over whole: a scalar, a mapping or a
// list, with the line it starts on. Exactly one of Scalar, Map and List is
// set; a Map or a List that is set and empty is an empty slice, not nil.
type Node struct {
	Line   int     `json:"line"`
	Scalar *string `json:"scalar,omitempty"`
	Map    []Pair  `json:"map,omitempty"`
	List   []Node  `json:"list,omitempty"`
}

// MarshalJSON writes n with its line and its one kind, a map or a list even
// when it is empty.
func (n Node) MarshalJSON() ([]byte, error) {
	switch {
	case n.Scalar != nil:
		return json.Marshal(struct {
			Line   int    `json:"line"`
			Scalar string `json:"scalar"`
		}{n.Line, *n.Scalar})
	case n.Map != nil:
		return json.Marshal(struct {
			Line int    `json:"line"`
			Map  []Pair `json:"map"`
		}{n.Line, n.Map})
	}
	list := n.List
	if list == nil {
		list = []Node{}
	}
	return json.Marshal(struct {
		Line int    `json:"line"`
		List []Node `json:"list"`
	}{n.Line, list})
}

// Pair is one key of a mapping node and its value.
type Pair struct {
	Key   string `json:"key"`
	Value Node   `json:"value"`
}

// UnmarshalJSON reads a node that holds its line and exactly one of
// scalar, map and list, and every node below it, in one pass (treeReader).
// A map or a list that is set and empty decodes as an empty slice, not nil.
func (n *Node) UnmarshalJSON(data []byte) error {
	return readTree(data, n, (*treeReader).node)
}

// UnmarshalJSON reads a pair of a mapping node strictly, with its key and
// value, and every node below it, in one pass (treeReader).
func (p *Pair) UnmarshalJSON(data []byte) error {
	return readTree(data, p, (*treeReader).pair)
}

// KeyValue is one key of a field of type map in a spec: {"key": k,
// "value": v}, in the config's order.
type KeyValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// UnmarshalJSON reads a key and value of a map field strictly.
func (kv *KeyValue) UnmarshalJSON(data []byte) error {
	type plain KeyValue
	return strict(data, (*plain)(kv), "key", "value")
}

// ProviderRequest asks a protocol 2 plugin to render, read or predict: what
// to, in Spec, a JSON object of the plugin's own members, from Files, and
// the bound on the reply's files, their paths and bytes together.
type ProviderRequest struct {
	Protocol int             `json:"protocol"`
	Op       string          `json:"op"`
	Spec     json.RawMessage `json:"spec"`
	Files    []File          `json:"files"`
	MaxBytes int64           `json:"max_bytes"`
}

// UnmarshalJSON reads a render, read or predict request strictly, with
// every member it requires, and refuses another op, a spec that is not an
// object, and a max_bytes below 1.
func (r *ProviderRequest) UnmarshalJSON(data []byte) error {
	type plain ProviderRequest
	if err := strict(data, (*plain)(r), "protocol", "op", "spec", "files", "max_bytes"); err != nil {
		return err
	}
	if r.Op != OpRender && r.Op != OpRead && r.Op != OpPredict {
		return fmt.Errorf("the op %s is none of render, read and predict", strconv.Quote(r.Op))
	}
	if _, err := memberNames(r.Spec); err != nil {
		return fmt.Errorf("the spec: %w", err)
	}
	if r.MaxBytes < 1 {
		return fmt.Errorf("max_bytes is %d; errata sends a bound of 1 byte or more", r.MaxBytes)
	}
	return nil
}

// NotLiteralAnnotation is the annotation in which a render reply marks an
// object errata cannot vouch for, such as one a template's random or
// clock function wrote a value of: its metadata.annotations hold it with
// the value "true". errata removes it and reads every value of the object
// as not literal (docs/plugin-protocol.md, render, read and predict).
const NotLiteralAnnotation = "errata/not-literal"

// NotLiteralPathsAnnotation is the annotation in which a render reply of
// protocol 6 marks the values of an object errata cannot vouch for: a JSON
// array of RFC 6901 pointers into the object, as the reply writes it
// without errata's annotations, each naming a value a varying source
// writes. errata removes it and reads a value as not literal where it
// holds one of them (docs/plugin-protocol.md, Protocol 6).
const NotLiteralPathsAnnotation = "errata/not-literal-paths"

// ProviderReply is the files a render, read or predict request found, or
// the error it failed with, or for read and predict the gap: why the live
// system cannot be reached at all, or for predict alone the refusal: each
// object the live system says it would refuse to apply (Refusal). Exactly
// one is set: Files is set, and maybe empty, when the reply holds files.
// A read reply of protocol 4 that holds files may hold Reconcilers beside
// them: the reconciler of each object that one applies (ADR 0034). A read
// reply of protocol 7 that holds files may hold NotLiteral beside them: the
// values of its files it cannot read for sure (ADR 0043).
type ProviderReply struct {
	Files       []File       `json:"files,omitempty"`
	Error       *string      `json:"error,omitempty"`
	Gap         *string      `json:"gap,omitempty"`
	Refused     []Refusal    `json:"refused,omitempty"`
	Reconcilers []Reconciler `json:"reconcilers,omitempty"`
	NotLiteral  []NotLiteral `json:"not_literal,omitempty"`
}

// NotLiteral is what a read reply of protocol 7 says of one file of its
// reply, File, which holds one JSON document: Paths, RFC 6901 pointers
// into it, each naming a value the plugin wrote without reading it for
// sure, such as a field its tool did not give. errata reads a value as not
// literal where it holds one of them (docs/plugin-protocol.md, Protocol 7).
type NotLiteral struct {
	File  string   `json:"file"`
	Paths []string `json:"paths"`
}

// UnmarshalJSON reads an entry of not_literal strictly, with both members.
func (n *NotLiteral) UnmarshalJSON(data []byte) error {
	type plain NotLiteral
	return strict(data, (*plain)(n), "file", "paths")
}

// Reconciler is what a read says of the reconciler that applies the
// objects of one file of its reply, File, such as the Argo CD Application
// that tracks them: its kind, namespace and name, and the facts of the
// reconciler model (docs/plugin-protocol.md, The reconciler of a read
// object). Unread, when set, is why the plugin could not read the
// reconciler the objects name, and the facts are then left out. Sources
// are the repositories it applies; Automated, SelfHeal and Prune whether it
// syncs on its own, repairs a change made by hand and deletes what git no
// longer holds; Sync the objects' own sync status, Synced or OutOfSync;
// Phase the phase of its last operation; AnyRevision whether its
// auto-sync may count that operation as one of any revision, which every
// entry without Unread says (checkEntries); and Interval
// how often it reconciles, in seconds, 0 where the plugin cannot read it.
type Reconciler struct {
	File        string             `json:"file"`
	Kind        string             `json:"kind"`
	Namespace   string             `json:"namespace"`
	Name        string             `json:"name"`
	Unread      string             `json:"unread,omitempty"`
	Sources     []ReconcilerSource `json:"sources,omitempty"`
	Automated   bool               `json:"automated,omitempty"`
	SelfHeal    bool               `json:"self_heal,omitempty"`
	Prune       bool               `json:"prune,omitempty"`
	Sync        string             `json:"sync,omitempty"`
	Phase       string             `json:"phase,omitempty"`
	AnyRevision *bool              `json:"any_revision,omitempty"`
	Interval    int64              `json:"interval,omitempty"`
}

// UnmarshalJSON reads a reconciler strictly, with its file, kind,
// namespace and name.
func (r *Reconciler) UnmarshalJSON(data []byte) error {
	type plain Reconciler
	return strict(data, (*plain)(r), "file", "kind", "namespace", "name")
}

// ReconcilerSource is one repository a reconciler applies, as it names it,
// the revision it applies from there, Operated, the revision its last
// operation ran for, "" when none did, and Compared, the revision it last
// compared the live objects with, "" when it does not say.
type ReconcilerSource struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
	Operated   string `json:"operated,omitempty"`
	Compared   string `json:"compared,omitempty"`
}

// UnmarshalJSON reads a source strictly, with its repository and revision.
func (s *ReconcilerSource) UnmarshalJSON(data []byte) error {
	type plain ReconcilerSource
	return strict(data, (*plain)(s), "repository", "revision")
}

// Refusal is one object of a predict's request that the live system says
// it would refuse to apply: the file it came from and its place there,
// from 1 as a document of the file, its apiVersion, kind, namespace (empty
// for a cluster scoped object) and name, so that errata can tell which
// rules select it, and the system's message.
type Refusal struct {
	File       string `json:"file"`
	Index      int    `json:"index"`
	APIVersion string `json:"api_version"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
	Message    string `json:"message"`
}

// UnmarshalJSON reads a refused object strictly, with every member.
func (r *Refusal) UnmarshalJSON(data []byte) error {
	type plain Refusal
	return strict(data, (*plain)(r), "file", "index", "api_version", "kind", "namespace", "name", "message")
}

// UnmarshalJSON reads a reply that holds exactly one of files, error, gap
// and refused, and reconcilers and not_literal only beside files.
func (r *ProviderReply) UnmarshalJSON(data []byte) error {
	type plain ProviderReply
	if err := strict(data, (*plain)(r)); err != nil {
		return err
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	for _, beside := range []string{"reconcilers", "not_literal"} {
		if m[beside] && !m["files"] {
			return fmt.Errorf("a reply holds %s only beside files", beside)
		}
		delete(m, beside)
	}
	if len(m) != 1 {
		return errors.New("a render, read or predict reply holds exactly one of files, error, gap and refused")
	}
	if m["refused"] && len(r.Refused) == 0 {
		return errors.New("a predict reply's refused names no object")
	}
	return nil
}

// MarshalJSON writes r with its one member, files even when it is empty,
// and reconcilers and not_literal beside files when it holds any.
func (r ProviderReply) MarshalJSON() ([]byte, error) {
	switch {
	case r.Error != nil:
		return json.Marshal(struct {
			Error string `json:"error"`
		}{*r.Error})
	case r.Gap != nil:
		return json.Marshal(struct {
			Gap string `json:"gap"`
		}{*r.Gap})
	case r.Refused != nil:
		return json.Marshal(struct {
			Refused []Refusal `json:"refused"`
		}{r.Refused})
	}
	files := r.Files
	if files == nil {
		files = []File{}
	}
	return json.Marshal(struct {
		Files       []File       `json:"files"`
		Reconcilers []Reconciler `json:"reconcilers,omitempty"`
		NotLiteral  []NotLiteral `json:"not_literal,omitempty"`
	}{files, r.Reconcilers, r.NotLiteral})
}

// OpSpec is the request errata sends a provider plugin of protocol 4 at
// load: the objects live entries ask it to read, each with the reader
// that reads its reply, so the plugin refuses at load what it would not
// read (docs/plugin-protocol.md, Protocol 4).
const OpSpec = "spec"

// SpecRequest sends a provider plugin of protocol 4 that provides read,
// at load, every live entry that names it and reads its own object.
type SpecRequest struct {
	Protocol int         `json:"protocol"`
	Op       string      `json:"op"`
	Entries  []SpecEntry `json:"entries"`
}

// UnmarshalJSON reads a spec request strictly, with every member it
// requires, and refuses another op.
func (r *SpecRequest) UnmarshalJSON(data []byte) error {
	type plain SpecRequest
	if err := strict(data, (*plain)(r), "protocol", "op", "entries"); err != nil {
		return err
	}
	if r.Op != OpSpec {
		return fmt.Errorf("the op %s is not %s", strconv.Quote(r.Op), OpSpec)
	}
	return nil
}

// SpecEntry is one entry of a spec request: Object, the entry's object as
// the config wrote it, which a read request would send as its spec, and
// Reader, the key of the reader that reads the read's reply, such as
// exists or ini.
type SpecEntry struct {
	Reader string          `json:"reader"`
	Object json.RawMessage `json:"object"`
}

// UnmarshalJSON reads an entry of a spec request strictly, with its reader
// and an object that is a JSON object.
func (e *SpecEntry) UnmarshalJSON(data []byte) error {
	type plain SpecEntry
	if err := strict(data, (*plain)(e), "reader", "object"); err != nil {
		return err
	}
	if _, err := memberNames(e.Object); err != nil {
		return fmt.Errorf("the object: %w", err)
	}
	return nil
}

// SpecReply is the result of each entry of a spec request, in order.
type SpecReply struct {
	Specs []SpecResult `json:"specs"`
}

// UnmarshalJSON reads a spec reply strictly, with its results.
func (r *SpecReply) UnmarshalJSON(data []byte) error {
	type plain SpecReply
	return strict(data, (*plain)(r), "specs")
}

// SpecResult is what the plugin says of one entry: Error, why it would not
// read the object under the reader, or Root, the absolute paths the read
// reads as root, [] for none. A result holds exactly one of them, so a
// plugin that says nothing of an entry is never read as one that takes
// it and reads nothing as root.
type SpecResult struct {
	Root  []string `json:"root,omitempty"`
	Error *string  `json:"error,omitempty"`
}

// UnmarshalJSON reads a result that holds exactly one of root and error.
func (s *SpecResult) UnmarshalJSON(data []byte) error {
	type plain SpecResult
	if err := strict(data, (*plain)(s)); err != nil {
		return err
	}
	m, err := members(data)
	if err != nil {
		return err
	}
	if len(m) != 1 || (s.Error == nil && s.Root == nil) {
		return errors.New("a spec result holds exactly one of root and error, and null is neither")
	}
	return nil
}

// MarshalJSON writes s with its one member: error, or root even when it is
// empty.
func (s SpecResult) MarshalJSON() ([]byte, error) {
	if s.Error != nil {
		return json.Marshal(struct {
			Error string `json:"error"`
		}{*s.Error})
	}
	root := s.Root
	if root == nil {
		root = []string{}
	}
	return json.Marshal(struct {
		Root []string `json:"root"`
	}{root})
}
