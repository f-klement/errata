package aspnetcore

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The parts of a connection string the kind names whatever keyword the
// string writes them with, each with its keywords as
// DbConnectionStringBuilder keeps them, in lower case: the keywords and
// synonyms of Microsoft.Data.SqlClient, Npgsql and MySqlConnector.
var namedParts = []namedPart{
	{"host", []string{"host", "server", "data source", "datasource", "address", "addr", "network address"}},
	{"port", []string{"port"}},
	{"database", []string{"database", "initial catalog"}},
	{"user", []string{"user id", "userid", "uid", "user", "username", "user name"}},
}

// namedPart is a part of a connection string the kind names, with the
// keywords that write it.
type namedPart struct {
	name     string
	keywords []string
}

// connection is the parts of the connection string name, the key
// ConnectionStrings:<name>, each a value whose key is the part's name: the
// named parts it holds, or with part the one part, a named one or any
// keyword the string writes. A string DbConnectionStringBuilder refuses is
// refused at its line.
func (r run) connection(name string, part *string) ([]wire.Value, error) {
	s, ok := r.config.by[fold("ConnectionStrings:"+name)]
	if !ok || s.value == nil {
		return nil, nil
	}
	ws, err := connWrites(*s.value)
	if err != nil {
		return nil, fmt.Errorf("%s:%d: the connection string %s: %w", s.file, s.line, name, err)
	}
	var out []wire.Value
	for _, p := range choosePart(ws, part) {
		out = append(out, r.value(s, p.key, p.value, "connection string "+name))
	}
	return out, nil
}

// choosePart is what part selects of the pairs ws writes: every named
// part when part is nil, else the named part of its name, or else the
// keyword of its name, in any case. A named part an empty pair took away
// is not read back from the keyword of its name: Host=a;Server= holds no
// host.
func choosePart(ws []write, part *string) []pair {
	named := splitParts(ws)
	if part == nil {
		return named
	}
	var pairs []pair
	if !slices.ContainsFunc(namedParts, func(np namedPart) bool { return strings.EqualFold(np.name, *part) }) {
		for _, w := range ws {
			pairs = setPair(pairs, w.key, w.value)
		}
	}
	for _, from := range [][]pair{named, pairs} {
		if i := slices.IndexFunc(from, func(p pair) bool { return strings.EqualFold(p.key, *part) }); i >= 0 {
			return from[i : i+1]
		}
	}
	return nil
}

// splitParts is the named parts of the pairs ws writes, each set by the
// last pair that writes one of its keywords, and taken away by an empty
// one, as the three providers' builders set one property for every
// synonym in the string's order: Host=a;Server=b holds the host b. A host
// may carry its port, as SqlClient's tcp:db,1433 and Npgsql's db:5432 do;
// the port written there is the port, and a host that names an instance,
// as db\SQLEXPRESS does, is the host before the \. A host that lists
// several hosts is kept whole.
func splitParts(ws []write) []pair {
	found := map[string]string{}
	for _, w := range ws {
		name, ok := partOf(w.key)
		switch {
		case !ok:
		case w.value == nil:
			delete(found, name)
		default:
			found[name] = *w.value
		}
	}
	if h, ok := found["host"]; ok {
		host, port := hostPort(h)
		found["host"] = host
		if port != "" {
			found["port"] = port
		}
	}
	var out []pair
	for _, np := range namedParts {
		if v, ok := found[np.name]; ok {
			out = append(out, pair{key: np.name, value: v})
		}
	}
	return out
}

// partOf is the named part keyword k sets.
func partOf(k string) (string, bool) {
	for _, np := range namedParts {
		if slices.Contains(np.keywords, k) {
			return np.name, true
		}
	}
	return "", false
}

// hostPort splits a host a connection string writes into the host and the
// port it carries, "" when it carries none: SqlClient's tcp:host,port,
// IPv6's [host]:port and Npgsql's host:port.
func hostPort(h string) (string, string) {
	if len(h) >= 4 && strings.EqualFold(h[:4], "tcp:") {
		h = h[4:]
	}
	switch {
	case strings.Contains(h, ","):
		return commaPort(h)
	case strings.HasPrefix(h, "["):
		if i := strings.Index(h, "]:"); i >= 0 && digits(h[i+2:]) {
			return h[1:i], h[i+2:]
		}
		return h, ""
	case strings.Count(h, ":") == 1:
		host, port, _ := strings.Cut(h, ":")
		if digits(port) {
			return host, port
		}
	}
	return instance(h), ""
}

// commaPort splits SqlClient's host,port; a host that lists several hosts
// apart by commas is kept whole.
func commaPort(h string) (string, string) {
	i := strings.LastIndexByte(h, ',')
	if digits(h[i+1:]) {
		return instance(h[:i]), h[i+1:]
	}
	return h, ""
}

// instance is a host without the instance name after its \.
func instance(h string) string {
	if i := strings.IndexByte(h, '\\'); i > 0 {
		return h[:i]
	}
	return h
}

// digits reports whether s is ASCII digits, one at least.
func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// readLaunch is what s's launch selects of the profiles of f: the URLs a
// profile's application listens on, their ports, or the variables it sets;
// of the profile s names, or of every profile, each value's condition
// naming its profile.
func (s spec) readLaunch(f wire.File) ([]wire.Value, error) {
	if path.Base(f.Path) != launchFileName {
		return nil, fmt.Errorf("%s: launch reads a launchSettings.json, and the entry's file is none", f.Path)
	}
	ps, err := s.launchProfiles(f)
	if err != nil {
		return nil, err
	}
	var out []wire.Value
	for _, p := range ps {
		if p.broken != "" {
			return nil, fmt.Errorf("%s:%d: dotnet run cannot apply the profile %s: %s", f.Path, p.line, strconv.Quote(p.name), p.broken)
		}
		vs, err := launchValues(f.Path, p, *s.launch)
		if err != nil {
			return nil, err
		}
		if len(out)+len(vs) > wire.MaxValues {
			return nil, fmt.Errorf("%s:%d: the profiles hold more than %d values, the limit; name a profile", f.Path, p.line, wire.MaxValues)
		}
		out = append(out, vs...)
	}
	return out, nil
}

// launchProfiles are the profiles of f that s reads: the one it names, or
// every one.
func (s spec) launchProfiles(f wire.File) ([]profile, error) {
	ps, err := readProfiles(f)
	if err != nil || s.profile == nil {
		return ps, err
	}
	p, err := find(f.Path, ps, *s.profile)
	return []profile{p}, err
}

// launchValues are the values of one profile that launch selects.
func launchValues(file string, p profile, launch string) ([]wire.Value, error) {
	cond := "profile " + p.name
	val := func(key, text string, line int, notLiteral bool) wire.Value {
		return wire.Value{Text: &text, File: file, Line: line, Key: &key, NotLiteral: notLiteral, Condition: &cond}
	}
	var out []wire.Value
	if launch == launchVariables {
		for _, v := range p.vars {
			out = append(out, val(v.name, v.value, v.line, expands(v.value)))
		}
		return out, nil
	}
	urls, line, notLiteral := p.urls(file)
	for _, u := range urls {
		if launch == launchURLs {
			out = append(out, val("url", u, line, notLiteral))
			continue
		}
		port, err := urlPort(u)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, line, err)
		}
		out = append(out, val("port", port, line, notLiteral))
	}
	return out, nil
}

// urls are the URLs the application of p listens on, as Kestrel splits
// the key urls at ;, an empty one left out: the key of the variables
// dotnet run starts it with, laid as the host lays them, so that DOTNET_URLS
// over ASPNETCORE_URLS, URLS over both and any of them in any case set it;
// with the line that sets it and whether the key is not literal, as when
// a %NAME% is expanded into it or the profile's commandLineArgs, which may
// pass --urls, pass arguments.
func (p profile) urls(file string) ([]string, int, bool) {
	vars := hostLayers(file, p)
	s, ok := merge(vars.aspnet, vars.dotnet, vars.all).by[fold("urls")]
	if !ok {
		return nil, 0, false
	}
	var out []string
	for _, u := range strings.Split(*s.value, ";") {
		if u != "" {
			out = append(out, u)
		}
	}
	return out, s.line, s.why != "" || p.args != nil && strings.TrimSpace(p.args.text) != ""
}

// urlPort is the port of a URL Kestrel binds, as BindingAddress.Parse reads
// it: the digits after the host's last :, past an IPv6 host's ], or 80 for
// http and 443 for https without one.
func urlPort(u string) (string, error) {
	scheme, rest, ok := strings.Cut(u, "://")
	if !ok {
		return "", fmt.Errorf("the URL %s has no scheme, and Kestrel binds none", strconv.Quote(u))
	}
	host, _, _ := strings.Cut(rest, "/")
	if i := strings.LastIndexByte(host, ']'); i >= 0 {
		host = host[i+1:]
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		if !digits(host[i+1:]) || len(host[i+1:]) > 5 {
			return "", fmt.Errorf("the URL %s has no port Kestrel reads", strconv.Quote(u))
		}
		return host[i+1:], nil
	}
	switch strings.ToLower(scheme) {
	case "http":
		return "80", nil
	case "https":
		return "443", nil
	}
	return "", fmt.Errorf("the URL %s names no port, and its scheme has none Kestrel takes for it", strconv.Quote(u))
}

// find is the profile named name, in any case, as dotnet run finds it,
// refused when two profiles take the name or none does.
func find(file string, ps []profile, name string) (profile, error) {
	var found []profile
	for _, p := range ps {
		if fold(p.name) == fold(name) {
			found = append(found, p)
		}
	}
	switch {
	case len(found) == 0:
		return profile{}, fmt.Errorf("%s holds no launch profile %s, and dotnet run starts the application without one", file, strconv.Quote(name))
	case len(found) > 1:
		return profile{}, fmt.Errorf("%s:%d: two launch profiles are named %s in some case, and dotnet run applies neither (\"several launch profiles with case-sensitive names\")", file, found[1].line, strconv.Quote(name))
	}
	return found[0], nil
}
