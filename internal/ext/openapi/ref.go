package openapi

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// version is the OpenAPI version a document declares: 2.0 for Swagger,
// and 3.0, 3.1 or 3.2.
type version struct {
	major, minor int
}

// atLeast3 reports whether v is OpenAPI 3.minor or later.
func (v version) atLeast3(minor int) bool {
	return v.major > 3 || v.major == 3 && v.minor >= minor
}

// source is one file of the request, parsed.
type source struct {
	path string
	root *node
}

// role is what the place a node stands in makes of it, as far as a $ref
// is concerned. OpenAPI's tools agree on a $ref where the specification
// allows a Reference Object, a Path Item's $ref or a schema's $ref, and
// read one apart elsewhere: a resolver that follows every $ref in the file
// also follows one inside an example or an extension, which a reader of
// the specification's types keeps as data. So a $ref the walk meets where
// the two kinds of tool read it apart makes the rule unknown.
type role struct {
	data     bool // below example, default, enum, const, an extension, an Example's value or a Link's Any
	names    bool // a mapping whose keys are names, such as properties or responses
	extNames bool // a mapping of names whose x- keys are extensions, such as paths
	examples bool // a 3.x examples mapping, whose members are Example Objects or $refs
	example  bool // an Example Object, whose value is data
	idBase   bool // below a schema's $id, against which a 3.1 $ref resolves
	at       kind // the OpenAPI object it is, where its position says (shapes)
}

// dataKeys are the keys whose value is data to every type that has them:
// a schema's example, default, enum and const, a parameter's or a media
// type's example, and a server variable's default and enum.
var dataKeys = map[string]bool{"example": true, "default": true, "enum": true, "const": true}

// nameKeys are the keys whose value is a mapping of names to objects, of
// a schema, the components, a Swagger document, an operation, a response,
// a media type, a server or an OAuth flow. A name is no keyword, so a
// property called default is a schema, and a $ref among the names is read
// as a name by one tool and followed by another.
var nameKeys = map[string]bool{
	"paths": true, "properties": true, "patternProperties": true, "definitions": true, "$defs": true,
	"dependentSchemas": true, "responses": true, "callbacks": true, "webhooks": true, "headers": true,
	"links": true, "content": true, "encoding": true, "variables": true, "mapping": true, "scopes": true,
	"securityDefinitions": true, "schemas": true, "parameters": true, "requestBodies": true,
	"securitySchemes": true, "pathItems": true, "mediaTypes": true, "additionalOperations": true,
}

// place is a node the walk reached: its file, its role, and the steps
// that reached it in the document as its tools read it, past every $ref.
type place struct {
	f     *source
	n     *node
	r     role
	trail *trail
}

// trail is the steps from a document's top to a place, last first.
type trail struct {
	up   *trail
	last step
}

// then is t one step further down.
func (t *trail) then(st step) *trail { return &trail{up: t, last: st} }

// steps are t's steps from the top.
func (t *trail) steps() []step {
	var out []step
	for ; t != nil; t = t.up {
		out = append(out, t.last)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// text is t as a path.
func (t *trail) text() string { return pathText(t.steps()) }

// reader reads one document and the files its $refs name.
type reader struct {
	files  map[string]*source
	v      version
	visits int64
}

// errBudget is the walk passing the visits max_bytes allows.
var errBudget = errors.New("the walk visits more nodes than max_bytes allows, one for every 4 bytes; raise max_bytes, or narrow the path")

// visit counts one node the walk visits, and stops it past the budget.
// Without $refs and aliases the walk visits each node at most once; with
// them it may visit one node once for each way to reach it, which the
// budget bounds.
func (rd *reader) visit() error {
	if rd.visits--; rd.visits < 0 {
		return errBudget
	}
	return nil
}

// child is the place of v, the value of the key k of the mapping at p.
func (rd *reader) child(p place, k string, v *node) place {
	r := rd.childRole(p.r, k, v)
	if !r.data {
		r.at = rd.childKind(p.r.at, k)
	}
	return place{f: p.f, n: v, r: r, trail: p.trail.then(step{kind: stepName, name: k})}
}

// childRole is the role of v, the value of the key k of a mapping whose
// role is r.
func (rd *reader) childRole(r role, k string, v *node) role {
	switch {
	case r.data:
		return role{data: true}
	case r.names:
		return role{data: r.extNames && strings.HasPrefix(k, "x-"), idBase: r.idBase}
	case rd.dataKey(r, k, v):
		return role{data: true}
	}
	return typedRole(r, k)
}

// dataKey reports whether the key k, with the value v, of a mapping whose
// role is r holds data: an example, a default, an enum, a const, an
// extension, an Example's value and 3.2 dataValue, a Link's parameters
// and requestBody, which OpenAPI types Any, Swagger's examples and a 3.1
// schema's list of examples.
func (rd *reader) dataKey(r role, k string, v *node) bool {
	return dataKeys[k] || strings.HasPrefix(k, "x-") || anyKey(r, k) ||
		k == "examples" && (rd.v.major == 2 || v.kind != mappingNode)
}

// anyKey reports whether the key k of a mapping whose role is r is a
// field OpenAPI types Any: an Example's value and 3.2 dataValue, and a
// Link's parameters and requestBody.
func anyKey(r role, k string) bool {
	return r.example && (k == "value" || k == "dataValue") ||
		r.at == kindLink && (k == "parameters" || k == "requestBody")
}

// typedRole is the role of the value of the key k, which holds no data,
// of a mapping whose role is r.
func typedRole(r role, k string) role {
	switch {
	case k == "examples":
		return role{examples: true, idBase: r.idBase}
	case r.examples:
		return role{example: true, idBase: r.idBase}
	case nameKeys[k]:
		return role{names: true, extNames: k == "paths" || k == "responses", idBase: r.idBase}
	}
	return role{idBase: r.idBase}
}

// item is the place of v, element i of the list at p.
func (rd *reader) item(p place, i int, v *node) place {
	r := role{data: p.r.data, idBase: p.r.idBase}
	if !r.data {
		r.at = rd.itemKind(p.r.at)
	}
	return place{f: p.f, n: v, r: r, trail: p.trail.then(step{kind: stepIndex, index: i})}
}

// arrive is p as the document's tools read it: past each $ref, as long as
// the node is one, at the node the $ref names, in the file that holds it.
// A $ref the tools read apart, one that names no file of the request or
// nothing in it, and a loop of $refs refuse.
func (rd *reader) arrive(p place) (place, error) {
	seen := map[*node]bool{}
	for {
		if err := rd.visit(); err != nil {
			return p, err
		}
		ref := p.n.member("$ref")
		if p.n.kind != mappingNode || ref == nil {
			break
		}
		if seen[p.n] {
			return p, rd.fail(p.f, ref, "is one of $refs that lead back to it, which name no value")
		}
		seen[p.n] = true
		next, err := rd.pass(p, ref)
		if err != nil {
			return p, err
		}
		p = next
	}
	if rd.opensID(p) {
		p.r.idBase = true
	}
	return p, nil
}

// pass is p past its $ref ref: at the node ref names, in the file that
// holds it, below a 3.1 $id if p is or the way to the node passes one.
func (rd *reader) pass(p place, ref *node) (place, error) {
	if err := rd.mayFollow(p, ref); err != nil {
		return p, err
	}
	f, n, idBase, err := rd.follow(p.f, ref)
	if err != nil {
		return p, err
	}
	p.f, p.n, p.r.idBase = f, n, p.r.idBase || idBase
	return p, nil
}

// opensID reports whether the node at p is a schema with a 3.1 $id: one
// that holds $id and stands in no data and among no names.
func (rd *reader) opensID(p place) bool {
	return !p.r.data && !p.r.names && rd.hasID(p.n)
}

// hasID reports whether n is a mapping that holds a 3.1 schema's $id.
func (rd *reader) hasID(n *node) bool {
	return n.kind == mappingNode && rd.v.atLeast3(1) && n.member("$id") != nil
}

// mayFollow refuses the $ref ref of the mapping at p where the tools read
// it apart: in data, where OpenAPI's types allow no $ref (shapes), among
// names, below a 3.1 schema's $id, and beside
// other keys, which OpenAPI 3.0 and Swagger ignore, 3.1 lets a schema
// apply beside the $ref and a Reference Object's summary and description
// override, and every version leaves undefined for a Path Item.
func (rd *reader) mayFollow(p place, ref *node) error {
	switch {
	case p.r.data:
		return rd.fail(p.f, ref, "stands in data, an example, a default, an enum, a const or an extension, which a resolver of every $ref follows and a reader of OpenAPI's types keeps as it is")
	case rd.noRef(p.r.at):
		return rd.fail(p.f, ref, "stands where OpenAPI allows no $ref, which a resolver of every $ref follows and a reader of OpenAPI's types refuses")
	case p.r.names:
		return rd.fail(p.f, ref, "stands among names, such as properties or responses, where a resolver of every $ref follows it and a reader of OpenAPI's types reads a name")
	case p.r.idBase:
		return rd.fail(p.f, ref, "stands below a schema's $id, which OpenAPI 3.1 resolves it against and the plugin does not")
	case len(p.n.keys) > 1:
		other := p.n.keys[0].text
		if other == "$ref" {
			other = p.n.keys[1].text
		}
		return rd.fail(p.f, ref, "stands beside the key %s, which the versions and tools read apart: ignored, applied beside the $ref, or undefined; move it into what the $ref names", strconv.Quote(other))
	}
	return nil
}

// fail is an error at the $ref ref of from.
func (rd *reader) fail(from *source, ref *node, format string, args ...any) error {
	return fmt.Errorf("%s:%d: the $ref %s %s", from.path, ref.line, strconv.Quote(ref.text), fmt.Sprintf(format, args...))
}

// failWith is the error err at the $ref ref of from, which err follows
// whole, such as a *sent.Outside.
func (rd *reader) failWith(from *source, ref *node, err error) error {
	return fmt.Errorf("%s:%d: the $ref %s: %w", from.path, ref.line, strconv.Quote(ref.text), err)
}

// follow is the file and the node the $ref ref of from names, and whether
// the way to it in its file passes a 3.1 schema's $id. ref is a URI
// reference, resolved against from's path as RFC 3986 resolves a relative
// one, and its fragment a JSON Pointer (RFC 6901), percent-decoded first
// as a URI's fragment is.
func (rd *reader) follow(from *source, ref *node) (*source, *node, bool, error) {
	if !isString(ref) {
		return nil, nil, false, fmt.Errorf("%s:%d: a $ref is no string, which it must be to name a value", from.path, ref.line)
	}
	if ref.text == "" {
		return nil, nil, false, rd.fail(from, ref, "is empty, which one tool reads as the whole file and another as no $ref at all; name what it stands for")
	}
	if remote(ref.text) {
		return nil, nil, false, rd.fail(from, ref, "is remote; the plugin reads no network, so it cannot say what it names")
	}
	target, fragment, hasFragment := strings.Cut(ref.text, "#")
	to, err := rd.target(from, ref, target)
	if err != nil {
		return nil, nil, false, err
	}
	if !hasFragment {
		return to, to.root, false, nil
	}
	pointer, ok := unescape(fragment)
	if !ok {
		return nil, nil, false, rd.fail(from, ref, "holds a %% that starts no escape of two hex digits")
	}
	n, idBase, err := rd.point(to, pointer)
	if err != nil {
		return nil, nil, false, rd.fail(from, ref, "%s", err)
	}
	return to, n, idBase, nil
}

// remote reports whether ref is a URI with a scheme, such as https:, or a
// network path that starts with //: RFC 3986's scheme is a letter, then
// letters, digits, +, - and ., before a : that comes before any /, ? or #.
func remote(ref string) bool {
	return strings.HasPrefix(ref, "//") || hasScheme(ref)
}

// schemeLetters and schemeTail are the characters of RFC 3986's scheme:
// letters first, then letters and schemeTail.
const (
	schemeLetters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	schemeTail    = "0123456789+-."
)

// hasScheme reports whether ref starts with a scheme and its :.
func hasScheme(ref string) bool {
	for i, c := range ref {
		if c == ':' {
			return i > 0
		}
		if !strings.ContainsRune(schemeLetters, c) && (i == 0 || !strings.ContainsRune(schemeTail, c)) {
			return false
		}
	}
	return false
}

// target is the file the part of a $ref before its # names: from itself
// when the part is empty, and otherwise the path it names relative to
// from's directory, which must be a file of the request inside the
// repository.
func (rd *reader) target(from *source, ref *node, target string) (*source, error) {
	if target == "" {
		return from, nil
	}
	if strings.ContainsAny(target, `?\`) {
		return nil, rd.fail(from, ref, `holds a ? or a \, which tools read apart as a query, a path separator or a character`)
	}
	name, ok := unescape(target)
	if !ok {
		return nil, rd.fail(from, ref, "holds a %% that starts no escape of two hex digits")
	}
	joined, err := joinRef(from.path, name)
	switch {
	case strings.HasPrefix(name, "/"): // outside, and refused before the checks below
		return nil, rd.failWith(from, ref, err)
	case namesDirectory(name):
		return nil, rd.fail(from, ref, "names a directory, since its last segment is empty, . or .., and a loader cannot open one as a file")
	case selfBased(from):
		return nil, rd.fail(from, ref, "names another file, which OpenAPI 3.2 resolves against the document's $self, set in %s, and the plugin does not", from.path)
	case err != nil:
		return nil, rd.failWith(from, ref, err)
	}
	f, ok := rd.files[joined]
	if !ok {
		return nil, rd.fail(from, ref, "names %s; add it to files", &sent.NotSent{Name: joined})
	}
	return f, nil
}

// joinRef is the clean name the path name, a relative path a $ref names,
// leads to from the directory of the file from, or a *sent.Outside error
// when it leaves the repository: RFC 3986's resolution of a relative path
// against a base path, which drops each . and takes each .. back one name,
// as a file system does, and as sent.Name joins a path.
func joinRef(from, name string) (string, error) {
	return sent.Name(path.Dir(from), name)
}

// namesDirectory reports whether the relative path name ends in a
// segment that is empty, . or .., which RFC 3986 resolves to a path that
// ends with / and so names a directory.
func namesDirectory(name string) bool {
	last := name[strings.LastIndex(name, "/")+1:]
	return last == "" || last == "." || last == ".."
}

// selfBased reports whether f is an OpenAPI 3.2 document that sets
// $self, the URI a $ref of it to another file resolves against.
func selfBased(f *source) bool {
	if f.root.kind != mappingNode || f.root.member("$self") == nil || f.root.member("openapi") == nil {
		return false
	}
	v, err := documentVersion(f)
	return err == nil && v.atLeast3(2)
}

// unescape is s with each %XX read as the byte it stands for, and false
// when a % starts no such escape.
func unescape(s string) (string, bool) {
	if !strings.Contains(s, "%") {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
		if err != nil {
			return "", false
		}
		b.WriteByte(byte(v))
		i += 2
	}
	return b.String(), true
}

// point is the node the JSON Pointer pointer names in f, and whether the
// way to it passes a 3.1 schema's $id. A pointer that is not empty starts
// with /; a fragment that does not, such as #Pet, names a 3.1 anchor,
// which the plugin does not resolve. A token is a key of a mapping, ~1 in
// it a / and ~0 a ~, or the index of a list's element in decimal without
// a leading 0. The way may not pass another $ref, which some tools follow
// on the way and others do not.
func (rd *reader) point(f *source, pointer string) (*node, bool, error) {
	if pointer == "" {
		return f.root, false, nil
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, false, errors.New("names an anchor, which the plugin does not resolve; write a JSON Pointer that starts with #/")
	}
	n, idBase := f.root, false
	for tok := range strings.SplitSeq(pointer[1:], "/") {
		if err := rd.visit(); err != nil {
			return nil, false, err
		}
		if n.kind == mappingNode && n.member("$ref") != nil {
			return nil, false, fmt.Errorf("passes the $ref at %s:%d on its way, which some tools follow there and others do not", f.path, n.member("$ref").line)
		}
		idBase = idBase || rd.hasID(n)
		next, err := pointStep(n, tok)
		if err != nil {
			return nil, false, fmt.Errorf("%w in %s", err, f.path)
		}
		n = next
	}
	return n, idBase, nil
}

// pointStep is the node the token tok names in n.
func pointStep(n *node, tok string) (*node, error) {
	key, ok := unescapePointer(tok)
	if !ok {
		return nil, fmt.Errorf("holds the token %s, in which a ~ starts no ~0 or ~1", strconv.Quote(tok))
	}
	switch n.kind {
	case mappingNode:
		if v := n.member(key); v != nil {
			return v, nil
		}
	case sequenceNode:
		if i, ok := pointerIndex(key); ok && i < len(n.vals) {
			return n.vals[i], nil
		}
	case scalarNode: // a token names nothing in a scalar
	}
	return nil, fmt.Errorf("names nothing: no %s at line %d", strconv.Quote(key), n.line)
}

// unescapePointer is a JSON Pointer's token with ~1 read as / and ~0 as ~,
// and false when a ~ is followed by neither.
func unescapePointer(tok string) (string, bool) {
	if !strings.Contains(tok, "~") {
		return tok, true
	}
	var b strings.Builder
	for i := 0; i < len(tok); i++ {
		switch {
		case tok[i] != '~':
			b.WriteByte(tok[i])
		case i+1 < len(tok) && tok[i+1] == '0':
			b.WriteByte('~')
			i++
		case i+1 < len(tok) && tok[i+1] == '1':
			b.WriteByte('/')
			i++
		default:
			return "", false
		}
	}
	return b.String(), true
}

// pointerIndex is a token read as a list's index: 0, or digits that do not
// start with 0, as RFC 6901 writes one.
func pointerIndex(tok string) (int, bool) {
	if tok == "" || len(tok) > 9 || len(tok) > 1 && tok[0] == '0' || strings.Trim(tok, "0123456789") != "" {
		return 0, false
	}
	i, _ := strconv.Atoi(tok)
	return i, true
}
