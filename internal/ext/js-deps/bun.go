package jsdeps

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/core/npmrange"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// bunVersions are the lockfileVersion values of bun.lock the plugin reads:
// 0, which Bun 1.2 wrote first, and 1, which it writes since. Both key
// packages alike.
var bunVersions = []string{"0", "1"}

// bunLock adds the version of each entry of f's packages, f a bun.lock,
// that installs the package. Each entry is keyed by the name it installs
// under, such as zod, zod-old for an alias or parent/zod for a copy nested
// below another package, and is a list whose first item is the package
// and what Bun resolved it to, zod@3.25.76. A version that is a git
// commit, a URL or a path names no version from the registry and is not
// literal; a package of the repository's own, a workspace's, a link's or
// the root's, has none and is passed over. The value's key is the entry's.
func (r *reading) bunLock(f wire.File) error {
	t, err := jsoncTree(f, r.limit)
	if err != nil {
		return err
	}
	if err := bunHead(f, t); err != nil {
		return err
	}
	r.declared = t.Member("workspaces")
	r.bunV0 = t.Member("lockfileVersion").Text == "0"
	packages := t.Member("packages")
	if packages == nil {
		return nil
	}
	if packages.Shape != core.Mapping {
		return fail(f.Path, packages, "packages is %s, and Bun reads a mapping of each package it installs", kindOf(packages))
	}
	for i, key := range packages.Keys {
		if err := r.bunEntry(f.Path, key, packages.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// bunHead refuses t, the document of f, a bun.lock, where Bun refuses it
// or reads it apart from JSON before its packages: a document that is no
// mapping, a lockfileVersion the plugin does not know (bunVersion), a \u
// escape (uEscape), and workspaces Bun refuses (bunWorkspaces).
func bunHead(f wire.File, t *core.Node) error {
	if t.Shape != core.Mapping {
		return fail(f.Path, t, "the file is %s, and Bun reads a mapping", kindOf(t))
	}
	if err := bunVersion(f.Path, t); err != nil {
		return err
	}
	if at := uEscape(f.Data); at >= 0 {
		return fmt.Errorf("%s:%d: a \\u escape, which Bun keeps as written in a key where JSON reads the character; write the character itself, as Bun writes the file", f.Path, lineend.Line(f.Data, at))
	}
	return bunWorkspaces(f.Path, t)
}

// bunWorkspaces refuses the workspaces of t, a bun.lock's document, where
// Bun 1.3.4's parseIntoBinaryLockfile refuses them: no root workspace, a
// mapping under "", which it refused as an InvalidWorkspaceObject, or a
// workspace it refuses (bunWorkspace).
func bunWorkspaces(file string, t *core.Node) error {
	ws := t.Member("workspaces")
	if root := ws.Member(""); root == nil || root.Shape != core.Mapping {
		return fail(file, t, "the file's workspaces holds no root workspace, a mapping under \"\", and Bun refuses it (InvalidWorkspaceObject); every bun.lock Bun writes has one")
	}
	for i, dir := range ws.Keys {
		if err := bunWorkspace(file, dir, ws.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// bunGroups are the sections of a bun.lock workspace that list its
// dependencies, as Bun's workspace_dependency_groups names them.
var bunGroups = []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"}

// bunWorkspace refuses w, the workspace dir of a bun.lock, where Bun 1.3.4
// refuses it: no mapping, a name that is no string, or none in a workspace
// other than the root, a version in one that is no string or that Bun's
// semver parser refuses, an optionalPeers that is no list of strings, and
// a dependency section that is no mapping of strings Bun parses. Bun
// refused each in a pod under lockfileVersion 1; it reads a root's
// version and bin as it reads them nowhere, whatever they are. Under
// lockfileVersion 0 Bun parses the dependencies of the root alone and
// reads the other workspaces' whatever they are, so the plugin refuses
// those, on the safe side, where Bun reads a lock it wrote no such way.
func bunWorkspace(file, dir string, w *core.Node) error {
	what := "the root workspace"
	if dir != "" {
		what = "the workspace " + core.Quote(dir)
	}
	if w.Shape != core.Mapping {
		return fail(file, w, "%s is %s, and Bun reads a mapping (InvalidWorkspaceObject)", what, kindOf(w))
	}
	err := bunString(file, what, w, "name", dir != "")
	if err == nil && dir != "" {
		err = bunSemver(file, what, w)
	}
	if err != nil {
		return err
	}
	return bunDependencies(file, what, w)
}

// bunSemver refuses the version of w, the workspace what other than the
// root, when it is set and is no string (InvalidWorkspaceObject) or a
// string Bun's Semver.Version.parse refuses (InvalidSemver).
func bunSemver(file, what string, w *core.Node) error {
	if err := bunString(file, what, w, "version", false); err != nil {
		return err
	}
	if v := w.Member("version"); v != nil && !semverValid(v.Text) {
		return fail(file, v, "the version of %s is %s, which Bun's semver parser refuses (InvalidSemver)", what, core.Quote(v.Text))
	}
	return nil
}

// semverValid reports whether Bun 1.3.4's Semver.Version.parse
// (src/semver/Version.zig) takes v as valid, which is all a workspace's
// version needs: the parse stops at a blank or at one of |^#&%!, a
// version may be partial, such as 1 or 1.2, and x, X and * stand for a
// part. It refuses an empty v, a . where no part number is due, as in
// 1.2.3.4 or 1..2, a - or + before a minor version, and any other byte
// but a letter after a minor version, which starts a tag as in 1.0.0rc.1.
// Leading blanks, v and = are skipped, and the parse starts at the first
// byte when they are all there is.
func semverValid(v string) bool {
	if v == "" {
		return false
	}
	i := max(0, strings.IndexFunc(v, func(c rune) bool { return !strings.ContainsRune(" \t\n\r\v\fv=", c) }))
	s := semverParse{}
	for i < len(v) {
		next, done, valid := s.step(v, i)
		if done {
			return valid
		}
		i = next
	}
	return true
}

// semverParse is where Bun's parse of a version is: the part it reads
// next, 0 to 3 for major, minor, patch and past, and whether a part was a
// wildcard.
type semverParse struct {
	part     int
	wildcard bool
}

// step reads the version v from i, as one turn of Bun's loop: the offset
// it reaches, or that the parse is done and whether v is valid.
func (s *semverParse) step(v string, i int) (int, bool, bool) {
	c := v[i]
	switch {
	case strings.IndexByte(" |^#&%!", c) >= 0:
		return i, true, true
	case '0' <= c && c <= '9':
		return s.number(v, i), false, false
	case strings.IndexByte("xX*", c) >= 0:
		return s.wild(v, i), false, false
	case c == '-' || c == '+':
		return i, true, s.part >= 2 || s.wildcard
	}
	return i, true, s.tagStart(c)
}

// number reads the part number at i of v, and the . after it when another
// part is due, and returns the offset past them.
func (s *semverParse) number(v string, i int) int {
	i += semverRun(v[i:], "0123456789")
	s.part = min(s.part+1, 3)
	return dotAfter(v, i, s.part != 3)
}

// wild reads the run of x, X and * at i of v, and the . after it, and
// returns the offset past them. The first wildcard takes a part, unless
// all three are read.
func (s *semverParse) wild(v string, i int) int {
	i = dotAfter(v, i+semverRun(v[i:], "xX*"), true)
	if !s.wildcard && s.part < 3 {
		s.wildcard = true
		s.part++
	}
	return i
}

// tagStart reports whether c, a byte no other case of step reads, starts
// a tag Bun takes, as in 1.0.0rc.1: a letter after a minor version, with
// no wildcard before.
func (s *semverParse) tagStart(c byte) bool {
	letter := 'a' <= c|0x20 && c|0x20 <= 'z'
	return !s.wildcard && s.part >= 2 && letter
}

// dotAfter is i past the . at i of v, when due and v has one there, or i.
func dotAfter(v string, i int, due bool) int {
	if due && i < len(v) && v[i] == '.' {
		return i + 1
	}
	return i
}

// semverRun is the length of the run of bytes of set that s starts with.
func semverRun(s, set string) int {
	n := 0
	for n < len(s) && strings.IndexByte(set, s[n]) >= 0 {
		n++
	}
	return n
}

// bunDependencies refuses w, the workspace what, when its optionalPeers
// is no list of strings, which Bun refuses as an InvalidPackageInfo, or a
// section of bunGroups Bun refuses (bunGroup).
func bunDependencies(file, what string, w *core.Node) error {
	if p := w.Member("optionalPeers"); p != nil {
		if p.Shape != core.Sequence {
			return fail(file, p, "the optionalPeers of %s is %s, and Bun reads a list of strings (InvalidPackageInfo)", what, kindOf(p))
		}
		if n := notString(p.Items); n != nil {
			return fail(file, n, "an item of the optionalPeers of %s is %s, and Bun reads a string (InvalidPackageInfo)", what, kindOf(n))
		}
	}
	for _, g := range bunGroups {
		if err := bunGroup(file, what, g, w.Member(g)); err != nil {
			return err
		}
	}
	return nil
}

// bunGroup refuses d, the section g of the workspace what, when it is set
// and is no mapping, an InvalidPackagesTree to Bun, or holds a range that
// is no string, or one Dependency.parse refuses (bunUnfetchable), each an
// InvalidDependencyVersion.
func bunGroup(file, what, g string, d *core.Node) error {
	if d == nil {
		return nil
	}
	if d.Shape != core.Mapping {
		return fail(file, d, "the %s of %s is %s, and Bun reads a mapping of each package to its range (InvalidPackagesTree)", g, what, kindOf(d))
	}
	for _, n := range d.Vals {
		v, ok := str(n)
		if !ok {
			return fail(file, n, "a range in the %s of %s is %s, and Bun reads a string (InvalidDependencyVersion)", g, what, kindOf(n))
		}
		if bunUnfetchable(v) {
			return fail(file, n, "the range %s in the %s of %s is a URL of a scheme Bun does not fetch from or a folder with a colon, and Bun refuses it (InvalidDependencyVersion)", core.Quote(v), g, what)
		}
	}
	return nil
}

// bunUnfetchable reports whether Bun 1.3.4's Dependency.parse refuses the
// range v (src/install/dependency.zig): a range it takes for a tarball
// (bunTarball) that holds :// and starts with none of http://, https://
// and file:, such as ftp://x/y.tgz; a folder whose range holds a colon
// (bunFolder), such as ./a:b or npm:x@./a; and an alias to a file: range
// that is no tarball, such as npm:x@file:./a. Bun 1.3.4 refused no other
// range tried in a pod.
func bunUnfetchable(v string) bool {
	for _, p := range []string{"http://", "https://", "file:"} {
		if strings.HasPrefix(v, p) {
			return false
		}
	}
	if a := bunAliased(v); strings.Contains(v, ":") && bunFolder(a) || a != v && strings.HasPrefix(a, "file:") && !bunTarballName(a) {
		return true
	}
	return strings.Contains(v, "://") && bunTarball(v)
}

// bunFolder reports whether Tag.infer reads v, a range or an alias's
// range, as a folder: one that starts with ., /, ~/ or a drive letter and
// /, such as C:/x, and does not end in .tgz or .tar.gz. Dependency.parse
// refuses a folder whose whole range holds a colon not file:'s
// ("Unsupported protocol" on Linux), so ./a:b, C:/x and npm:x@./a are
// refused, and so is an alias to a file: folder (bunUnfetchable).
func bunFolder(v string) bool {
	if bunTarballName(v) {
		return false
	}
	drive := len(v) > 2 && v[0]|0x20 >= 'a' && v[0]|0x20 <= 'z' && v[1] == ':' && v[2] == '/'
	return drive || strings.HasPrefix(v, ".") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, "~/")
}

// bunTarballName reports whether v ends as Bun's isTarball asks.
func bunTarballName(v string) bool {
	return strings.HasSuffix(v, ".tgz") || strings.HasSuffix(v, ".tar.gz")
}

// bunOther are the starts of a range that Dependency.Version.Tag.infer
// reads as no tarball whatever follows, of the ranges that hold :// : a
// range of npm's operators, a catalog, a git URL, a link, a workspace, a
// patch and an x range.
var bunOther = []string{"=", ">", "<", "^", "*", "|", "catalog:", "git://", "git+ssh:", "git+file:", "git+http://", "git+https://", "ssh", "link:", "workspace:", "patch:", "x.", "X."}

// bunTarball reports whether Tag.infer reads v, a range that holds ://,
// as a tarball: a range of bunOther is none; an alias npm:name@range is
// what its range is; a range that starts with http is one, unless it is
// a git host's, which the plugin does not tell apart, on the safe side;
// ~ is one only before /; and any other is one when it ends in .tgz or
// .tar.gz.
func bunTarball(v string) bool {
	v = bunAliased(v)
	for _, p := range bunOther {
		if strings.HasPrefix(v, p) {
			return false
		}
	}
	switch {
	case strings.HasPrefix(v, "~") && !strings.HasPrefix(v, "~/"):
		return false
	case strings.HasPrefix(v, "http"):
		return true
	}
	return strings.HasSuffix(v, ".tgz") || strings.HasSuffix(v, ".tar.gz")
}

// bunAliased is the range an alias npm:name@range gives, as Tag.infer
// reads it again, each alias in turn: the text after the first @ past the
// name's leading one. An alias with no range is npm's, as no range of
// bunOther, "=", is.
func bunAliased(v string) string {
	for {
		rest, ok := strings.CutPrefix(v, "npm:")
		if !ok || rest == "" {
			return v
		}
		_, rng, found := strings.Cut(strings.TrimPrefix(rest, "@"), "@")
		if !found {
			return "="
		}
		v = rng
	}
}

// notString is the first node of ns that is no string, nil for none.
func notString(ns []*core.Node) *core.Node {
	for _, n := range ns {
		if _, ok := str(n); !ok {
			return n
		}
	}
	return nil
}

// bunString refuses the member key of w, the workspace what, when it is
// set and is no string, or, when required, is not set: Bun refuses the
// lockfile as an InvalidWorkspaceObject.
func bunString(file, what string, w *core.Node, key string, required bool) error {
	n := w.Member(key)
	if n == nil && !required {
		return nil
	}
	if n == nil {
		return fail(file, w, "%s has no %s, and Bun reads a string there (InvalidWorkspaceObject)", what, key)
	}
	if _, ok := str(n); !ok {
		return fail(file, n, "the %s of %s is %s, and Bun reads a string (InvalidWorkspaceObject)", key, what, kindOf(n))
	}
	return nil
}

// uEscape is the offset of the first \u escape in data, -1 for none: a
// backslash and a u where the backslash is not itself escaped, so the
// path "C:\\users" holds none.
func uEscape(data []byte) int {
	run := 0 // the backslashes just before
	for i, c := range data {
		switch {
		case c == 'u' && run%2 == 1:
			return i - 1
		case c == '\\':
			run++
		default:
			run = 0
		}
	}
	return -1
}

// bunVersion refuses a bun.lock whose lockfileVersion is not one of
// bunVersions, naming it, since a later version may key its packages
// otherwise.
func bunVersion(file string, t *core.Node) error {
	v := t.Member("lockfileVersion")
	if v == nil {
		return fail(file, t, "the file has no lockfileVersion, which every bun.lock has; it reads versions %s", strings.Join(bunVersions, " and "))
	}
	for _, known := range bunVersions {
		if v.Shape == core.Scalar && v.Type == core.TypeNumber && v.Text == known {
			return nil
		}
	}
	return fail(file, v, "lockfileVersion is %s, a version of bun.lock the plugin does not know; it reads versions %s", core.Quote(v.Text), strings.Join(bunVersions, " and "))
}

// bunEntry adds the version of the entry key of a bun.lock's packages,
// n, when it installs the package.
func (r *reading) bunEntry(file, key string, n *core.Node) error {
	first, name, version, err := bunFirst(file, key, n)
	if err == nil {
		err = r.bunReads(file, key, n, first, version)
	}
	if err != nil || name != r.s.name || local(version) {
		return err
	}
	return r.add(found{file: file, line: first.Line, text: version, notLiteral: strings.ContainsAny(version, ":/"), key: key})
}

// bunFirst is the first item of n, the entry key, and the package and
// version it names, or the refusal of an entry that is no list or starts
// with no package and version.
func bunFirst(file, key string, n *core.Node) (*core.Node, string, string, error) {
	if n.Shape != core.Sequence || len(n.Items) == 0 {
		return nil, "", "", fail(file, n, "the entry %s is %s, and Bun reads a list whose first item is the package and its version", core.Quote(key), kindOf(n))
	}
	first := n.Items[0]
	d, ok := str(first)
	name, version := npmrange.SplitAt(d)
	if !ok || name == "" {
		return nil, "", "", fail(file, first, "the entry %s starts with %s, and Bun reads the package and its version, such as zod@3.25.76", core.Quote(key), shownItem(first))
	}
	return first, name, version, nil
}

// bunReads is why Bun refuses the entry key, n, whose package resolved to
// version, nil when it reads it: its shape (bunShape), or a workspace the
// file's workspaces does not declare.
func (r *reading) bunReads(file, key string, n, first *core.Node, version string) error {
	if err := bunShape(version, n, r.bunV0); err != nil {
		return fail(file, n, "the entry %s %s", core.Quote(key), err)
	}
	if dir, ok := strings.CutPrefix(version, "workspace:"); ok && r.declared.Member(dir) == nil {
		return fail(file, first, "the entry %s is the workspace %s, which the file's workspaces does not declare, and Bun refuses it", core.Quote(key), core.Quote(dir))
	}
	return nil
}

// bunShapes are the items an entry of bun.lock's packages holds after its
// first, by what its package resolved to, as Bun's text lockfile writes
// and reads them (bun.lock.zig): a registry, its information and an
// integrity for a version from npm; nothing for a workspace, and its
// information under lockfileVersion 0 (bunItems); the information alone
// for a link, a folder, a tarball and the root; the information and a tag
// for git and GitHub. s is a string and m a mapping.
var bunShapes = []struct{ prefix, items string }{
	{"workspace:", ""},
	{"link:", "m"},
	{"file:", "m"},
	{"root:", "m"},
	{"git+", "ms"},
	{"github:", "ms"},
	{"http://", "m"},
	{"https://", "m"},
}

// bunShape is why Bun refuses the entry n whose package resolved to
// version, nil when it reads it: fewer items than the resolution's, or of
// another kind, or a resolution of no form Bun reads, such as npm:x. Bun
// passes over the items after those it reads. v0 is whether the lock is
// of lockfileVersion 0.
func bunShape(version string, n *core.Node, v0 bool) error {
	items, ok := bunItems(version, v0)
	if !ok {
		return fmt.Errorf("resolved to %s, which is no version, workspace, link, file, git, GitHub or tarball Bun reads", core.Quote(version))
	}
	if len(n.Items) < 1+len(items) {
		return fmt.Errorf("holds %d items, and Bun reads %d for a package resolved to %s", len(n.Items), 1+len(items), core.Quote(version))
	}
	for i, it := range n.Items[1 : 1+len(items)] {
		if want := items[i]; bunKind(it) != want {
			return fmt.Errorf("holds %s as its item %d, and Bun reads %s there", kindOf(it), i+2, map[byte]string{'s': "a string", 'm': "a mapping"}[want])
		}
	}
	return nil
}

// bunItems are the items of bunShapes an entry resolved to version holds
// after its first: a version from npm, which starts with a digit, holds a
// registry, its information and an integrity. Under lockfileVersion 0,
// v0, a workspace's entry holds its information too: Bun 1.3.4 refused
// one with no second item, or with a string, a number, a list or null
// there (InvalidPackageInfo), and read any of them under 1. false for a
// resolution of no form Bun reads.
func bunItems(version string, v0 bool) (string, bool) {
	if v0 && strings.HasPrefix(version, "workspace:") {
		return "m", true
	}
	for _, s := range bunShapes {
		if strings.HasPrefix(version, s.prefix) {
			return s.items, true
		}
	}
	digit := version != "" && '0' <= version[0] && version[0] <= '9'
	return "sms", digit && !strings.Contains(version, ":")
}

// bunKind is n as bunShapes writes an item: s for a string, m for a
// mapping, and 0 for anything else.
func bunKind(n *core.Node) byte {
	if _, ok := str(n); ok {
		return 's'
	}
	if n.Shape == core.Mapping {
		return 'm'
	}
	return 0
}

// shownItem names a first item that is no package and version: the
// string quoted, or what it is.
func shownItem(n *core.Node) string {
	if s, ok := str(n); ok {
		return core.Quote(s)
	}
	return kindOf(n)
}

// local reports whether a resolution is a package of the repository's own,
// which Bun records with no version: a workspace's, a link's or the
// root's.
func local(version string) bool {
	for _, p := range []string{"workspace:", "link:", "root:"} {
		if strings.HasPrefix(version, p) {
			return true
		}
	}
	return false
}

// bunLockb refuses f, Bun's binary lockfile.
func (r *reading) bunLockb(f wire.File) error {
	return fmt.Errorf("%s: bun.lockb is Bun's binary lockfile, which errata cannot read; run bun install --save-text-lockfile to write bun.lock, the text lockfile of Bun 1.2 and later, and list that in files", f.Path)
}
