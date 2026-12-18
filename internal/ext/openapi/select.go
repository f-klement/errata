package openapi

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// methods are the keys of a Path Item that hold an operation, in each
// version: Swagger 2.0's seven, OpenAPI 3.0 and 3.1's eight with trace,
// and 3.2's nine with query.
func methods(v version) []string {
	m := []string{"get", "put", "post", "delete", "options", "head", "patch"}
	if v.major >= 3 {
		m = append(m, "trace")
	}
	if v.atLeast3(2) {
		m = append(m, "query")
	}
	return m
}

// selection is one read of a selector through a document.
type selection struct {
	rd    *reader
	out   []wire.Value
	limit int
	// stack holds the Path Items the read is inside, so a callback that
	// leads back to one refuses rather than loops.
	stack map[*node]bool
}

// add adds the value text, at n of f, which the place named by trail
// gives.
func (s *selection) add(f *source, n *node, text string, at *trail) error {
	if len(s.out) == s.limit {
		return fmt.Errorf("%s:%d: the selector selects more than %d values, the limit", f.path, n.line, s.limit)
	}
	key := at.text()
	s.out = append(s.out, wire.Value{Text: &text, File: f.path, Line: n.line, Key: &key})
	return nil
}

// member is the place of the key k of the mapping at p, past its $refs
// where OpenAPI allows one (shapes), and false when p holds no k.
func (s *selection) member(p place, k string) (place, bool, error) {
	v := p.n.member(k)
	if v == nil {
		return p, false, nil
	}
	c, err := s.rd.arrive(s.rd.child(p, k, v))
	return c, true, err
}

// mapping refuses p when it is no mapping, naming what it should be.
func mapping(p place, what string) error {
	if p.n.kind != mappingNode {
		return fmt.Errorf("%s:%d: %s is no mapping", p.f.path, p.n.line, what)
	}
	return nil
}

// str is the text of the string at p, refusing any other scalar: the
// loaders that type OpenAPI's fields refuse a number where a string
// stands, and those that do not read it as text.
func str(p place, what string) (string, error) {
	if !isString(p.n) {
		return "", fmt.Errorf("%s:%d: %s is no string; quote it", p.f.path, p.n.line, what)
	}
	return p.n.text, nil
}

// isString reports whether n is a string, untagged or tagged !!str.
func isString(n *node) bool {
	return n.kind == scalarNode && n.str && !n.odd
}

// notString reports whether n is no string.
func notString(n *node) bool { return !isString(n) }

// pathItems calls each with the place of each Path Item under paths, in
// the file's order, past its $ref, with the place of its key in paths.
func (s *selection) pathItems(root place, each func(key, item place) error) error {
	paths, ok, err := s.member(root, "paths")
	if err != nil || !ok {
		return err
	}
	if err := mapping(paths, "paths"); err != nil {
		return err
	}
	for i, k := range paths.n.keys {
		if strings.HasPrefix(k.text, "x-") {
			continue
		}
		key := place{f: paths.f, n: k, trail: paths.trail.then(step{kind: stepName, name: k.text})}
		if !strings.HasPrefix(k.text, "/") {
			return fmt.Errorf("%s:%d: the path %s starts with no /, which OpenAPI requires of a path", paths.f.path, k.line, strconv.Quote(k.text))
		}
		item, err := s.rd.arrive(s.rd.child(paths, k.text, paths.n.vals[i]))
		if err != nil {
			return err
		}
		if err := each(key, item); err != nil {
			return err
		}
	}
	return nil
}

// paths adds every path the document's paths name, each the key as the
// file writes it, at its line. An extension, a key that starts with x-, is
// no path.
func (s *selection) paths(root place) error {
	return s.pathItems(root, func(key, _ place) error {
		return s.add(key.f, key.n, key.n.text, key.trail)
	})
}

// operations calls each with the place of each operation of the Path
// Item at item, in the file's order: each key that names a method of the
// document's version, and in 3.2 each operation additionalOperations
// holds, where it stands.
func (s *selection) operations(item place, each func(op place) error) error {
	if err := mapping(item, "a Path Item"); err != nil {
		return err
	}
	ms := methods(s.rd.v)
	for _, k := range item.n.keys {
		if k.text == "additionalOperations" && s.rd.v.atLeast3(2) {
			if err := s.additional(item, each); err != nil {
				return err
			}
			continue
		}
		if !slices.Contains(ms, k.text) {
			continue
		}
		op, _, err := s.member(item, k.text)
		if err != nil {
			return err
		}
		if err := each(op); err != nil {
			return err
		}
	}
	return nil
}

// additional calls each with each operation of 3.2's additionalOperations
// of the Path Item at item.
func (s *selection) additional(item place, each func(op place) error) error {
	more, _, err := s.member(item, "additionalOperations")
	if err != nil {
		return err
	}
	if err := mapping(more, "additionalOperations"); err != nil {
		return err
	}
	for _, k := range more.n.keys {
		op, _, err := s.member(more, k.text)
		if err != nil {
			return err
		}
		if err := each(op); err != nil {
			return err
		}
	}
	return nil
}

// operationIDs adds the operationId of every operation: of each path, then
// of each webhook, each operation's before the operations of its
// callbacks.
func (s *selection) operationIDs(root place) error {
	err := s.pathItems(root, func(_, item place) error { return s.itemIDs(item) })
	if err != nil || !s.rd.v.atLeast3(1) {
		return err
	}
	hooks, ok, err := s.member(root, "webhooks")
	if err != nil || !ok {
		return err
	}
	if err := mapping(hooks, "webhooks"); err != nil {
		return err
	}
	for _, k := range hooks.n.keys {
		item, _, err := s.member(hooks, k.text)
		if err != nil {
			return err
		}
		if err := s.itemIDs(item); err != nil {
			return err
		}
	}
	return nil
}

// itemIDs adds the operationId of each operation of the Path Item at item
// and of its callbacks.
func (s *selection) itemIDs(item place) error {
	if s.stack[item.n] {
		return fmt.Errorf("%s:%d: a callback leads back to the Path Item it stands in, so its operations never end", item.f.path, item.n.line)
	}
	s.stack[item.n] = true
	defer delete(s.stack, item.n)
	return s.operations(item, func(op place) error {
		if err := mapping(op, "an operation"); err != nil {
			return err
		}
		id, ok, err := s.member(op, "operationId")
		if err != nil {
			return err
		}
		if ok {
			text, err := str(id, "operationId")
			if err != nil {
				return err
			}
			if err := s.add(id.f, id.n, text, op.trail); err != nil {
				return err
			}
		}
		return s.callbackIDs(op)
	})
}

// callbackIDs adds the operationIds of the callbacks of the operation at
// op: each callback, past its $ref, maps an expression to a Path Item.
func (s *selection) callbackIDs(op place) error {
	if s.rd.v.major < 3 {
		return nil
	}
	cbs, ok, err := s.member(op, "callbacks")
	if err != nil || !ok {
		return err
	}
	if err := mapping(cbs, "callbacks"); err != nil {
		return err
	}
	for _, name := range cbs.n.keys {
		cb, _, err := s.member(cbs, name.text)
		if err != nil {
			return err
		}
		if err := s.callbackItemIDs(cb); err != nil {
			return err
		}
	}
	return nil
}

// callbackItemIDs adds the operationIds of the Path Items of the callback
// at cb, past each one's $ref.
func (s *selection) callbackItemIDs(cb place) error {
	if err := mapping(cb, "a callback"); err != nil {
		return err
	}
	for _, expr := range cb.n.keys {
		if strings.HasPrefix(expr.text, "x-") {
			continue
		}
		item, _, err := s.member(cb, expr.text)
		if err != nil {
			return err
		}
		if err := s.itemIDs(item); err != nil {
			return err
		}
	}
	return nil
}

// serverURLs adds the URL of every server: the document's, then each
// path's and each of its operations', in OpenAPI 3; in Swagger 2.0, each
// scheme with the host and the basePath.
func (s *selection) serverURLs(root place) error {
	if s.rd.v.major == 2 {
		return s.swaggerURLs(root)
	}
	servers, ok, err := s.member(root, "servers")
	if err != nil {
		return err
	}
	if !ok || servers.n.kind == sequenceNode && len(servers.n.vals) == 0 {
		return fmt.Errorf("%s:%d: the document lists no servers, and OpenAPI then serves the API at /, relative to where the document is served, which errata cannot see; list the servers", root.f.path, root.n.line)
	}
	if err := s.serverList(servers); err != nil {
		return err
	}
	return s.pathItems(root, func(_, item place) error {
		if err := s.serversOf(item); err != nil {
			return err
		}
		return s.operations(item, s.serversOf)
	})
}

// serversOf adds the URLs of the servers the mapping at p lists, if it
// lists any.
func (s *selection) serversOf(p place) error {
	if err := mapping(p, "a Path Item or an operation"); err != nil {
		return err
	}
	servers, ok, err := s.member(p, "servers")
	if err != nil || !ok {
		return err
	}
	return s.serverList(servers)
}

// serverList adds the URL of each server of the list at servers.
func (s *selection) serverList(servers place) error {
	if servers.n.kind != sequenceNode {
		return fmt.Errorf("%s:%d: servers is no list", servers.f.path, servers.n.line)
	}
	for i, v := range servers.n.vals {
		server, err := s.rd.arrive(s.rd.item(servers, i, v))
		if err != nil {
			return err
		}
		if err := s.server(server); err != nil {
			return err
		}
	}
	return nil
}

// server adds the URL of the server at p, with each {variable} replaced
// by its default, as a client builds it when it is given no other value.
func (s *selection) server(p place) error {
	if err := mapping(p, "a server"); err != nil {
		return err
	}
	u, ok, err := s.member(p, "url")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s:%d: a server has no url", p.f.path, p.n.line)
	}
	text, err := str(u, "a server's url")
	if err != nil {
		return err
	}
	text, err = s.substitute(p, u, text)
	if err != nil {
		return err
	}
	return s.add(u.f, u.n, text, p.trail)
}

// substitute is url, the url at u of the server at p, with each {name} in
// it replaced by the default of the variable name.
func (s *selection) substitute(p, u place, url string) (string, error) {
	if !strings.ContainsAny(url, "{}") {
		return url, nil
	}
	var b strings.Builder
	rest := url
	for {
		open := strings.IndexAny(rest, "{}")
		if open < 0 {
			b.WriteString(rest)
			return b.String(), nil
		}
		end := strings.IndexByte(rest[open+1:], '}')
		if rest[open] == '}' || end < 0 || strings.IndexByte(rest[open+1:open+1+end], '{') >= 0 {
			return "", fmt.Errorf("%s:%d: the url %s holds a { or a } that opens or closes no variable", u.f.path, u.n.line, strconv.Quote(url))
		}
		value, err := s.variable(p, u, rest[open+1:open+1+end])
		if err != nil {
			return "", err
		}
		b.WriteString(rest[:open] + value)
		rest = rest[open+1+end+1:]
	}
}

// variable is the default of the variable name of the server at p, whose
// url at u names it.
func (s *selection) variable(p, u place, name string) (string, error) {
	v, err := s.variableObject(p, u, name)
	if err != nil {
		return "", err
	}
	d, ok, err := s.member(v, "default")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s:%d: the variable %s has no default, which OpenAPI requires", v.f.path, v.n.line, strconv.Quote(name))
	}
	text, err := str(d, "the default of the variable "+strconv.Quote(name))
	if err != nil {
		return "", err
	}
	return text, s.inEnum(v, d, name)
}

// inEnum refuses the default at d of the variable name at v when the
// variable's enum does not hold it, which OpenAPI requires and the tools
// read apart, and an enum that is no list of strings with at least one.
func (s *selection) inEnum(v, d place, name string) error {
	e, ok, err := s.member(v, "enum")
	if err != nil || !ok {
		return err
	}
	if e.n.kind != sequenceNode || len(e.n.vals) == 0 || slices.ContainsFunc(e.n.vals, notString) {
		return fmt.Errorf("%s:%d: the enum of the variable %s is no list of strings, which OpenAPI requires", e.f.path, e.n.line, strconv.Quote(name))
	}
	if !slices.ContainsFunc(e.n.vals, func(x *node) bool { return isString(x) && x.text == d.n.text }) {
		return fmt.Errorf("%s:%d: the default %s of the variable %s is not in its enum, which OpenAPI requires", d.f.path, d.n.line, strconv.Quote(d.n.text), strconv.Quote(name))
	}
	return nil
}

// variableObject is the Server Variable Object name of the server at p,
// whose url at u names it, which must be a mapping.
func (s *selection) variableObject(p, u place, name string) (place, error) {
	vars, ok, err := s.member(p, "variables")
	if err != nil {
		return place{}, err
	}
	missing := fmt.Errorf("%s:%d: the url names the variable %s, which the server's variables do not define", u.f.path, u.n.line, strconv.Quote(name))
	if !ok || vars.n.kind != mappingNode {
		return place{}, missing
	}
	v, ok, err := s.member(vars, name)
	if err != nil {
		return place{}, err
	}
	if !ok {
		return place{}, missing
	}
	return v, mapping(v, "the variable "+strconv.Quote(name))
}

// swaggerSchemes are the schemes Swagger 2.0 allows.
var swaggerSchemes = map[string]bool{"http": true, "https": true, "ws": true, "wss": true}

// swaggerURLs adds, for each of the document's schemes, the URL of the
// scheme, the host and the basePath, at the host's line; then the same
// for each operation that lists schemes of its own.
func (s *selection) swaggerURLs(root place) error {
	host, hostText, err := s.swaggerHost(root)
	if err != nil {
		return err
	}
	base, err := s.basePath(root)
	if err != nil {
		return err
	}
	schemes, ok, err := s.member(root, "schemes")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s:%d: the document names no schemes, and Swagger then uses the scheme the document is fetched with, which errata cannot see; list the schemes", root.f.path, root.n.line)
	}
	if err := s.schemeURLs(schemes, host, hostText+base); err != nil {
		return err
	}
	return s.operationSchemeURLs(root, host, hostText+base)
}

// swaggerHost is the host of the Swagger document at root and its text,
// which must name a host and port.
func (s *selection) swaggerHost(root place) (place, string, error) {
	host, ok, err := s.member(root, "host")
	if err != nil {
		return place{}, "", err
	}
	if !ok {
		return place{}, "", fmt.Errorf("%s:%d: the document names no host, and Swagger then serves the API from the host that serves the document, which errata cannot see; name the host", root.f.path, root.n.line)
	}
	hostText, err := str(host, "host")
	if err != nil {
		return place{}, "", err
	}
	if hostText == "" || strings.ContainsAny(hostText, "/?#") {
		return place{}, "", fmt.Errorf("%s:%d: the host %s is no host and port, which Swagger requires", host.f.path, host.n.line, strconv.Quote(hostText))
	}
	return host, hostText, nil
}

// operationSchemeURLs adds, for each operation of the Swagger document at
// root that lists schemes of its own, the URL of each with prefix, the
// host and the basePath, at host's line.
func (s *selection) operationSchemeURLs(root, host place, prefix string) error {
	return s.pathItems(root, func(_, item place) error {
		return s.operations(item, func(op place) error {
			if err := mapping(op, "an operation"); err != nil {
				return err
			}
			own, ok, err := s.member(op, "schemes")
			if err != nil || !ok {
				return err
			}
			return s.schemeURLs(own, host, prefix)
		})
	})
}

// basePath is the document's basePath, which starts with /, or "" when it
// names none.
func (s *selection) basePath(root place) (string, error) {
	bp, ok, err := s.member(root, "basePath")
	if err != nil || !ok {
		return "", err
	}
	text, err := str(bp, "basePath")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(text, "/") {
		return "", fmt.Errorf("%s:%d: the basePath %s starts with no /, which Swagger requires", bp.f.path, bp.n.line, strconv.Quote(text))
	}
	return text, nil
}

// schemeURLs adds scheme://rest for each scheme of the list at schemes,
// at the line of host, the place named by the scheme.
func (s *selection) schemeURLs(schemes, host place, rest string) error {
	if schemes.n.kind != sequenceNode || len(schemes.n.vals) == 0 {
		return fmt.Errorf("%s:%d: schemes is no list of schemes", schemes.f.path, schemes.n.line)
	}
	for i, v := range schemes.n.vals {
		p := s.rd.item(schemes, i, v)
		scheme, err := str(p, "a scheme")
		if err != nil {
			return err
		}
		if !swaggerSchemes[scheme] {
			return fmt.Errorf("%s:%d: the scheme %s is none of http, https, ws and wss, which Swagger allows", p.f.path, p.n.line, strconv.Quote(scheme))
		}
		if err := s.add(host.f, host.n, scheme+"://"+rest, p.trail); err != nil {
			return err
		}
	}
	return nil
}

// errNoDocument is a request whose files hold no OpenAPI document.
var errNoDocument = errors.New("none of the files is an OpenAPI or Swagger document: none holds openapi or swagger at its top")
