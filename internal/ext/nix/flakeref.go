package nix

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The reference checks follow what Nix 2.36.1 refuses in a flake input
// while it reads flake.nix, before it fetches anything: parseFlakeRef in
// flakeref.cc for a url, Input::fromAttrs in fetchers.cc for an input with
// a type, and each scheme's inputFromURL, allowedAttrs and inputFromAttrs
// (github.cc, git.cc, tarball.cc, path.cc, indirect.cc). They take a
// subset of what Nix takes: a reference outside it, such as a url with a
// percent escape, a Mercurial or git+file input, or an attribute such as
// narHash, which Nix checks later, is not literal rather than refused, so
// the kind never reads a value of a flake Nix refuses. The flake-ref cases
// of testdata/oracle.txtar hold each form against nix flake metadata.

var (
	// revHex is a commit hash as the checks take it: 40 hex digits, lower
	// case. Nix also takes upper case and other encodings of a SHA-1 hash.
	revHex = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// refChars are the characters of a branch or tag name the checks take,
	// a subset of git's.
	refChars = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/+-]*$`)
	// segment is an owner, a repository or a URL path segment.
	segment = regexp.MustCompile(`^~?[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	// host is a host name, the form github.cc's hostRegex takes, not empty.
	host = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
	// queryValue is a query value the checks take: no escape, no space.
	queryValue = regexp.MustCompile(`^[A-Za-z0-9._/~-]*$`)
	// dirPath is a subdirectory, as a dir parameter or attribute names one.
	dirPath = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)
	// authority is a user, a host and a port, of a URL that has them;
	// validPort holds the port to 65535.
	authority = regexp.MustCompile(`^([A-Za-z0-9._-]+@)?[A-Za-z0-9][A-Za-z0-9.-]*(:([1-9][0-9]{0,4}))?$`)
	// pathChars is a path a path: reference or a path attribute names, as
	// far as its characters go; localPath holds its components.
	pathChars = regexp.MustCompile(`^/?[A-Za-z0-9._~+-]+(/[A-Za-z0-9._~+-]+)*$`)
)

// unchecked is why a reference outside what the checks take is not
// literal.
func unchecked(what string) string { return what + ", which the kind does not check" }

// legalRef reports whether ref is a branch or tag name git takes: the
// characters refChars allows, no "..", no component that starts with a dot
// or ends with ".lock", and no slash or dot at the end. git takes more.
func legalRef(ref string) bool {
	if !refChars.MatchString(ref) || strings.Contains(ref, "..") || strings.HasSuffix(ref, ".") {
		return false
	}
	for c := range strings.SplitSeq(ref, "/") {
		if c == "" || c[0] == '.' || strings.HasSuffix(c, ".lock") {
			return false
		}
	}
	return true
}

// urlWhy is why Nix may refuse the flake reference url, or "": the short
// form of a flake name, or a URL of a scheme schemes checks.
func urlWhy(url string) string {
	if strings.ContainsAny(url, "#%") {
		return unchecked("the url " + strconv.Quote(url) + " has a fragment or a percent escape")
	}
	head, _, _ := strings.Cut(url, "/")
	if !strings.Contains(url, ":") && flakeID.MatchString(head) {
		return indirectWhy(url, strings.Split(url, "/"), false)
	}
	sch, rest, ok := strings.Cut(url, ":")
	if !ok {
		return unchecked("the url " + strconv.Quote(url) + ", a path")
	}
	check, ok := schemes[sch]
	if !ok {
		return unchecked("the url " + strconv.Quote(url) + " of the scheme " + strconv.Quote(sch))
	}
	path, query, _ := strings.Cut(rest, "?")
	q, why := parseQuery(url, query)
	if why != "" {
		return why
	}
	return check(url, path, q)
}

// schemes are the checks of a URL of each scheme the checks take, given
// the URL, its path and its query.
var schemes = map[string]func(url, path string, q map[string]string) string{
	"github":    archiveURLWhy,
	"gitlab":    archiveURLWhy,
	"sourcehut": archiveURLWhy,
	"flake": func(url, path string, q map[string]string) string {
		if strings.HasPrefix(path, "//") {
			return unchecked("the url " + strconv.Quote(url) + " has an authority")
		}
		return cond(noQuery(url, q), indirectWhy(url, nonEmpty(strings.Split(path, "/")), true))
	},
	"git+https": gitURLWhy,
	"git+http":  gitURLWhy,
	"git+ssh":   gitURLWhy,
	"https":     curlURLWhy, "http": curlURLWhy,
	"tarball+https": curlURLWhy, "tarball+http": curlURLWhy,
	"file+https": curlURLWhy, "file+http": curlURLWhy,
	"path": func(url, path string, q map[string]string) string {
		return cond(noQuery(url, q), need(localPath(path), unchecked("the url "+strconv.Quote(url))))
	},
}

// sortedKeys are the names of q in order, so a reason is the same at
// every read.
func sortedKeys(q map[string]string) []string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// noQuery is why the checks do not take url when it has a query q.
func noQuery(url string, q map[string]string) string {
	return need(len(q) == 0, unchecked("the url "+strconv.Quote(url)+" has a query"))
}

// curlURLWhy is why Nix may refuse a tarball or file url, of path and query
// q: a host and a path, and no query.
func curlURLWhy(url, path string, q map[string]string) string {
	return cond(noQuery(url, q), need(remotePath(path), unchecked("the url "+strconv.Quote(url))))
}

// nonEmpty is segs without its empty strings, as Nix splits a URL's path.
func nonEmpty(segs []string) []string {
	out := segs[:0:0]
	for _, s := range segs {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// parseQuery is the query of url as a map, or why it is outside what the
// checks take: each parameter once, a name and a value of plain
// characters.
func parseQuery(url, query string) (map[string]string, string) {
	q := map[string]string{}
	if query == "" {
		return q, ""
	}
	for p := range strings.SplitSeq(query, "&") {
		k, v, ok := strings.Cut(p, "=")
		if _, dup := q[k]; !ok || dup || k == "" || !queryValue.MatchString(k) || !queryValue.MatchString(v) {
			return nil, unchecked("the query of the url " + strconv.Quote(url))
		}
		q[k] = v
	}
	return q, ""
}

// remotePath reports whether path is "//", an authority and a path of
// plain segments, as a URL with a host writes it.
func remotePath(path string) bool {
	rest, ok := strings.CutPrefix(path, "//")
	if !ok {
		return false
	}
	auth, p, _ := strings.Cut(rest, "/")
	if m := authority.FindStringSubmatch(auth); m == nil || !validPort(m[3]) {
		return false
	}
	for s := range strings.SplitSeq(p, "/") {
		if s != "" && !segment.MatchString(s) {
			return false
		}
	}
	return true
}

// validPort reports whether port, digits with no leading zero or none at
// all, is a port Nix takes: 65535 at most. Past it Nix refuses a typed git
// input, and reads a git+https url as a path, not as a URL.
func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return port == "" || err == nil && n <= 65535
}

// localPath reports whether p is a path the checks take for a path input:
// plain characters, and no component . or .. but a leading ./ before more.
// Nix reads ".", "./." and "a/.." as the flake itself, and refuses that, and
// ".." as the directory above the flake's, which pure evaluation forbids.
func localPath(p string) bool {
	if !pathChars.MatchString(p) {
		return false
	}
	for i, c := range strings.Split(p, "/") {
		if c == ".." || c == "." && (i > 0 || p == ".") {
			return false
		}
	}
	return true
}

// indirectWhy is why Nix may refuse the indirect reference url, whose
// path is segs: a flake name, then a branch or tag name, a commit hash, or
// both.
func indirectWhy(url string, segs []string, scheme bool) string {
	if len(segs) == 0 || !flakeID.MatchString(segs[0]) {
		return "the url " + strconv.Quote(url) + " names no flake, which Nix refuses"
	}
	return need(indirectRest(segs[1:], scheme),
		unchecked("the url "+strconv.Quote(url)+", a flake name with a branch, a tag or a commit outside what it takes"))
}

// indirectRest reports whether the checks take segs after a flake name: a
// commit hash or a branch or tag name, or the two, in that order. The
// short form without flake: takes a name only where the grammar of
// parseFlakeIdRef does, which leaves one that starts with an underscore
// to be read as a path.
func indirectRest(segs []string, scheme bool) bool {
	ref := func(s string) bool { return legalRef(s) && !strings.Contains(s, "/") && (scheme || s[0] != '_') }
	switch len(segs) {
	case 0:
		return true
	case 1:
		return revHex.MatchString(segs[0]) || ref(segs[0])
	case 2:
		return ref(segs[0]) && revHex.MatchString(segs[1])
	}
	return false
}

// archiveURLWhy is why Nix may refuse the github, gitlab or sourcehut
// url, of path and query q: an owner and a repository, then a commit hash
// or a branch or tag name, and only the parameters rev, ref, host and dir.
func archiveURLWhy(url, path string, q map[string]string) string {
	if strings.HasPrefix(path, "/") {
		return unchecked("the url " + strconv.Quote(url) + " has an authority or an absolute path")
	}
	segs := nonEmpty(strings.Split(path, "/"))
	attrs := map[string]string{}
	switch {
	case len(segs) < 2:
		return "the url " + strconv.Quote(url) + " lacks an owner or a repository, which Nix refuses"
	case len(segs) == 3 && revHex.MatchString(segs[2]):
		attrs["rev"] = segs[2]
	case len(segs) > 3:
		attrs["ref"] = strings.Join(segs[2:], "/")
	case len(segs) == 3:
		attrs["ref"] = segs[2]
	}
	if why := archiveQuery(url, q, attrs); why != "" {
		return why
	}
	attrs["owner"], attrs["repo"] = segs[0], segs[1]
	return archiveWhy(attrs)
}

// archiveQuery adds the parameters q of the github, gitlab or sourcehut
// url to attrs, or is why Nix may refuse them: a ref or a rev the path
// names already, or a parameter other than ref, rev, host and dir. It
// reads them in the order of their names, so the reason is the same at
// every read.
func archiveQuery(url string, q, attrs map[string]string) string {
	for _, k := range sortedKeys(q) {
		if why := archiveParam(url, k, attrs); why != "" {
			return why
		}
		attrs[k] = q[k]
	}
	return ""
}

// archiveParam is why Nix may refuse the parameter k of the github, gitlab
// or sourcehut url, attrs holding what its path and the parameters before
// it named.
func archiveParam(url, k string, attrs map[string]string) string {
	_, dup := attrs[k]
	switch {
	case (k == "rev" || k == "ref") && dup:
		return "the url " + strconv.Quote(url) + " names " + k + " twice, which Nix refuses"
	case k == "narHash":
		return unchecked("the url " + strconv.Quote(url) + " has narHash")
	case k != "rev" && k != "ref" && k != "host" && k != "dir":
		return fmt.Sprintf("the url %s has the parameter %s, which Nix refuses", strconv.Quote(url), quoteName(k))
	}
	return ""
}

// archiveWhy is why Nix may refuse a github, gitlab or sourcehut input of
// attrs: an owner and a repository, a branch or tag name or a commit hash
// but not both, a host and a subdirectory.
func archiveWhy(attrs map[string]string) string {
	if !segment.MatchString(attrs["owner"]) || !segment.MatchString(attrs["repo"]) {
		return unchecked("the owner or repository " + strconv.Quote(attrs["owner"]+"/"+attrs["repo"]))
	}
	return cond(refRevWhy(attrs, true), hostDirWhy(attrs))
}

// refRevWhy is why Nix may refuse the ref and rev of attrs; both says Nix
// refuses an input with the two.
func refRevWhy(attrs map[string]string, both bool) string {
	ref, hasRef := attrs["ref"]
	rev, hasRev := attrs["rev"]
	switch {
	case both && hasRef && hasRev:
		return "it names both a branch or tag and a commit, which Nix refuses"
	case hasRef && !legalRef(ref):
		return unchecked("the branch or tag name " + strconv.Quote(ref))
	case hasRev && !revHex.MatchString(rev):
		return unchecked("the commit hash " + strconv.Quote(rev))
	}
	return ""
}

// hostDirWhy is why Nix may refuse the host and dir of attrs.
func hostDirWhy(attrs map[string]string) string {
	if h, ok := attrs["host"]; ok && !host.MatchString(h) {
		return unchecked("the host " + strconv.Quote(h))
	}
	if d, ok := attrs["dir"]; ok && !dirPath.MatchString(d) {
		return unchecked("the subdirectory " + strconv.Quote(d))
	}
	return ""
}

// gitURLWhy is why Nix may refuse the git url, of path and query q: a
// host and a path, and only the parameters ref, rev and dir.
func gitURLWhy(url, path string, q map[string]string) string {
	if !remotePath(path) {
		return unchecked("the url " + strconv.Quote(url))
	}
	for _, k := range sortedKeys(q) {
		if k != "ref" && k != "rev" && k != "dir" {
			return unchecked("the url " + strconv.Quote(url) + " has the parameter " + quoteName(k))
		}
	}
	return cond(refRevWhy(q, false), hostDirWhy(q))
}

// attrKind is the kind of value an input's attribute holds.
type attrKind byte

const (
	kString attrKind = iota + 1
	kBool
	kInt
)

// typeSpec is what the checks take of an input of one type: the
// attributes and the kind of each, the required ones, and the further
// attributes Nix takes that the checks do not.
type typeSpec struct {
	attrs    map[string]attrKind
	required []string
	more     []string
	// check is why Nix may refuse an input of the type whose string
	// attributes are attrs, all of the right kind and the required ones
	// present.
	check func(attrs map[string]string) string
}

// archiveType is the spec of a github, gitlab or sourcehut input, and
// curlType that of a tarball or a file input.
var (
	archiveType = typeSpec{
		attrs: map[string]attrKind{"owner": kString, "repo": kString, "ref": kString, "rev": kString, "host": kString,
			"dir": kString, "lastModified": kInt},
		required: []string{"owner", "repo"},
		more:     []string{"narHash", "treeHash"},
		check:    archiveWhy,
	}
	curlType = typeSpec{
		attrs:    map[string]attrKind{"url": kString, "dir": kString, "lastModified": kInt, "revCount": kInt},
		required: []string{"url"},
		more:     []string{"narHash", "name", "unpack", "rev"},
		check: func(attrs map[string]string) string {
			return cond(httpWhy(attrs["url"]), hostDirWhy(attrs))
		},
	}
)

// typeAttrs are the specs of the types of input the checks take.
var typeAttrs = map[string]typeSpec{
	"github":    archiveType,
	"gitlab":    archiveType,
	"sourcehut": archiveType,
	"git": {
		attrs: map[string]attrKind{"url": kString, "ref": kString, "rev": kString, "dir": kString, "shallow": kBool,
			"submodules": kBool, "lfs": kBool, "allRefs": kBool, "exportIgnore": kBool, "lastModified": kInt, "revCount": kInt},
		required: []string{"url"},
		more:     []string{"narHash", "name", "dirtyRev", "dirtyShortRev", "verifyCommit", "keytype", "publicKey", "publicKeys"},
		check: func(attrs map[string]string) string {
			return cond(gitTypedURLWhy(attrs["url"]), cond(refRevWhy(attrs, false), hostDirWhy(attrs)))
		},
	},
	"tarball": curlType,
	"file":    curlType,
	"path": {
		attrs:    map[string]attrKind{"path": kString, "dir": kString, "lastModified": kInt, "revCount": kInt},
		required: []string{"path"},
		more:     []string{"rev", "narHash"},
		check: func(attrs map[string]string) string {
			return cond(need(localPath(attrs["path"]), unchecked("the path "+strconv.Quote(attrs["path"]))), hostDirWhy(attrs))
		},
	},
	"indirect": {
		attrs:    map[string]attrKind{"id": kString, "ref": kString, "rev": kString, "dir": kString},
		required: []string{"id"},
		more:     []string{"narHash"},
		check: func(attrs map[string]string) string {
			return cond(need(flakeID.MatchString(attrs["id"]), "the id "+strconv.Quote(attrs["id"])+" names no flake, which Nix refuses"),
				cond(refRevWhy(attrs, false), hostDirWhy(attrs)))
		},
	},
}

// kindOf is the kind of e as written, or 0 for none of string, boolean and
// integer.
func kindOf(e *node, b *binder) attrKind {
	switch {
	case trivialString(e):
		return kString
	case trivialBool(e, b):
		return kBool
	case e.kind == nInt:
		return kInt
	}
	return 0
}

// typedWhy is why Nix may refuse the input s, which names a type: an
// attribute of its type, each of its kind, the required ones present, and
// the checks of its type.
func typedWhy(s *attrSet, b *binder) string {
	if !trivialString(s.defs["type"].e) {
		return "its type is no string as written, which Nix refuses"
	}
	t, _ := s.defs["type"].e.literal()
	spec, ok := typeAttrs[t]
	if !ok {
		return unchecked("the type " + strconv.Quote(t))
	}
	attrs, why := typedAttrs(s, b, t, spec)
	if why != "" {
		return why
	}
	for _, n := range spec.required {
		if s.defs[n] == nil {
			return fmt.Sprintf("it lacks the attribute %s, which a %s input requires", n, t)
		}
	}
	return spec.check(attrs)
}

// typedAttrs are the string attributes of the input s of type t, or why
// Nix may refuse its attributes: one its type does not take, or one not of
// its kind.
func typedAttrs(s *attrSet, b *binder, t string, spec typeSpec) (map[string]string, string) {
	attrs := map[string]string{}
	for _, n := range s.names {
		if inputOwn[n] {
			continue
		}
		if why := typedAttrWhy(n, s.defs[n].e, b, t, spec); why != "" {
			return nil, why
		}
		attrs[n], _ = s.defs[n].e.literal()
	}
	return attrs, ""
}

// inputOwn are the attributes of an input that are not its reference's.
var inputOwn = map[string]bool{"type": true, "flake": true, "inputs": true, "follows": true}

// typedAttrWhy is why Nix may refuse the attribute n, of value e, of an
// input of type t: one its type does not take, or one not of its kind.
func typedAttrWhy(n string, e *node, b *binder, t string, spec typeSpec) string {
	want, ok := spec.attrs[n]
	switch {
	case !ok && slices.Contains(spec.more, n):
		return unchecked(fmt.Sprintf("the attribute %s of a %s input", quoteName(n), t))
	case !ok:
		return fmt.Sprintf("the attribute %s, which Nix does not take for a %s input", quoteName(n), t)
	case kindOf(e, b) != want:
		return fmt.Sprintf("the attribute %s is not of the kind a %s input takes, which Nix refuses", quoteName(n), t)
	}
	return ""
}

// gitTypedURLWhy is why Nix may refuse the url of a git input: the checks
// take a URL of the schemes https, http and ssh, with git+ before them or
// not, and no query.
func gitTypedURLWhy(url string) string {
	sch, rest, ok := strings.Cut(url, ":")
	sch = strings.TrimPrefix(sch, "git+")
	if !ok || (sch != "https" && sch != "http" && sch != "ssh") || strings.ContainsAny(rest, "?#%") || !remotePath(rest) {
		return unchecked("the url " + strconv.Quote(url))
	}
	return ""
}

// httpWhy is why Nix may refuse the url of a tarball or a file input: the
// checks take an https or http URL with no query.
func httpWhy(url string) string {
	sch, rest, ok := strings.Cut(url, ":")
	if !ok || (sch != "https" && sch != "http") || strings.ContainsAny(rest, "?#%") || !remotePath(rest) {
		return unchecked("the url " + strconv.Quote(url))
	}
	return ""
}

// followsWhy is why Nix may refuse follows: input names joined by "/",
// each a flake name, the first one of roots, the flake's inputs. Nix
// skips an empty name, which the checks do not take. A name after the
// first is an input of a flake Nix fetches, which the checks cannot see.
// A first name that itself follows another, true in roots, is outside
// what the checks take: such a chain may come back to where it started,
// a cycle Nix refuses, as in a.follows = "b" with b.follows = "a", or
// a.follows = "a".
func followsWhy(follows string, roots map[string]bool) string {
	for n := range strings.SplitSeq(follows, "/") {
		if n == "" {
			return unchecked("follows " + strconv.Quote(follows) + " with an empty name")
		}
		if !flakeID.MatchString(n) {
			return "follows " + strconv.Quote(follows) + " is no path of input names, which Nix refuses"
		}
	}
	first, _, _ := strings.Cut(follows, "/")
	chained, ok := roots[first]
	switch {
	case !ok:
		return "follows " + strconv.Quote(follows) + " names no input of the flake, which Nix refuses"
	case chained:
		return unchecked("follows " + strconv.Quote(follows) + ", whose input " + quoteName(first) + " follows another")
	}
	return ""
}
