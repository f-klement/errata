package jsdeps

import (
	"os"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// fixture is the bytes of testdata/name.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// bun.lock gives the version of each entry of packages that installs the
// package, keyed by the name the entry installs under: an alias's key,
// zod-old, installs zod. A git dependency's version is not literal and a
// workspace's entry has none. testdata/bun.lock is what Bun 1.3.4 wrote
// for a project of each (its git dependency's owner renamed); bun pm ls
// --all read zod@3.25.76 and zod-old@3.20.0 from it. Planted break:
// bunEntry matching the entry's key in place of the package it installs.
func TestBunLockGivesEachEntrysVersion(t *testing.T) {
	lock := accepttest.File("bun.lock", string(fixture(t, "bun.lock")))
	same(t, read(t, "zod", lock), "bun.lock:38=3.25.76 [zod]", "bun.lock:40=3.20.0 [zod-old]")
	same(t, read(t, "is-odd", lock), "bun.lock:30=github:example-org/is-odd#a80ee0d ~ [is-odd]")
	same(t, read(t, "x", lock))
	same(t, read(t, "zod-old", lock))
}

// A bun.lock of a lockfileVersion the plugin does not know, one with none,
// and an entry Bun cannot read, are refused, naming the line: one with
// fewer items than its resolution's, an item of another kind, a
// resolution of no form Bun reads, and a workspace the file does not
// declare, each of which Bun 1.3.4 refused (the Bun corpus), and a file
// whose workspaces holds no root workspace, "", which Bun 1.3.4 refused
// as an InvalidWorkspaceObject in a pod. So is a \u
// escape, which Bun keeps as written in a key, and an escaped backslash
// before a u is none: Bun 1.3.4 read "C:\\users". The binary bun.lockb is
// refused, saying how to write the text lockfile. A nested copy's key
// holds its parent, items past those Bun reads are passed over, and
// comments and trailing commas read as Bun reads them. Planted breaks:
// bunVersion passing version 2; the workspace check dropped; uEscape
// taking any backslash before a u; the root workspace check dropped.
func TestBunLockOfAnotherVersionIsUnknown(t *testing.T) {
	for data, want := range map[string]string{
		`{"lockfileVersion": 2, "packages": {}}`:   `error: bun.lock:1: lockfileVersion is "2", a version of bun.lock the plugin does not know; it reads versions 0 and 1`,
		`{"lockfileVersion": "1", "packages": {}}`: `error: bun.lock:1: lockfileVersion is "1", a version of bun.lock the plugin does not know; it reads versions 0 and 1`,
		`{"packages": {}}`:                         "error: bun.lock:1: the file has no lockfileVersion, which every bun.lock has; it reads versions 0 and 1",
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": "zod@1"}}`: `error: bun.lock:1: the entry "zod" is a string, and Bun reads a list whose first item is the package and its version`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod"]}}`: `error: bun.lock:1: the entry "zod" starts with "zod", and Bun reads the package and its version, such as zod@3.25.76`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": [1]}}`:     `error: bun.lock:1: the entry "zod" starts with a number, and Bun reads the package and its version, such as zod@3.25.76`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": []}`:               "error: bun.lock:1: packages is a list, and Bun reads a mapping of each package it installs",
		`[]`: "error: bun.lock:1: the file is a list, and Bun reads a mapping",
		"{\n  // a comment\n  \"lockfileVersion\": 0,\n  \"workspaces\": {\"\": {}},\n  \"packages\": {\n    \"a/zod\": [\"zod@1.0.0\", \"\", {}, \"sha512-x\", \"more\",],\n  },\n}\n": "bun.lock:6=1.0.0 [a/zod]",
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@1.0.0", "", {}]}}`:                                                                                    `error: bun.lock:1: the entry "zod" holds 3 items, and Bun reads 4 for a package resolved to "1.0.0"`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@1.0.0", {}, {}, "x"]}}`:                                                                               `error: bun.lock:1: the entry "zod" holds a mapping as its item 2, and Bun reads a string there`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@github:o/r#a", {}, 1]}}`:                                                                              `error: bun.lock:1: the entry "zod" holds a number as its item 3, and Bun reads a string there`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@npm:x", "", {}, "x"]}}`:                                                                               `error: bun.lock:1: the entry "zod" resolved to "npm:x", which is no version, workspace, link, file, git, GitHub or tarball Bun reads`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@latest", "", {}, "x"]}}`:                                                                              `error: bun.lock:1: the entry "zod" resolved to "latest", which is no version, workspace, link, file, git, GitHub or tarball Bun reads`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@workspace:z"]}}`:                                                                                      `error: bun.lock:1: the entry "zod" is the workspace "z", which the file's workspaces does not declare, and Bun refuses it`,
		`{"lockfileVersion": 1, "workspaces": {"": {}, "z": {"name": "z"}}, "packages": {"zod": ["zod@workspace:z"]}}`:                                                                  "",
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@https://x/z.tgz", {}]}}`:                                                                              "bun.lock:1=https://x/z.tgz ~ [zod]",
		"{\"lockfileVersion\": 1,\n\"workspaces\": {\"\": {}}, \"packages\": {\"\\u007aod\": []}}":                                                                                      `error: bun.lock:2: a \u escape, which Bun keeps as written in a key where JSON reads the character; write the character itself, as Bun writes the file`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}}`:                                                                                                                                "",
		`{"lockfileVersion": 1}`:                          `error: bun.lock:1: the file's workspaces holds no root workspace, a mapping under "", and Bun refuses it (InvalidWorkspaceObject); every bun.lock Bun writes has one`,
		`{"lockfileVersion": 1, "workspaces": {"": 1}}`:   `error: bun.lock:1: the file's workspaces holds no root workspace, a mapping under "", and Bun refuses it (InvalidWorkspaceObject); every bun.lock Bun writes has one`,
		`{"lockfileVersion": 1, "workspaces": {"a": {}}}`: `error: bun.lock:1: the file's workspaces holds no root workspace, a mapping under "", and Bun refuses it (InvalidWorkspaceObject); every bun.lock Bun writes has one`,
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@3.25.76", "", {"bin": "C:\\users"}, "x"]}}`:                          "bun.lock:1=3.25.76 [zod]",
		`{"lockfileVersion": 1, "workspaces": {"": {}}, "packages": {"zod": ["zod@3.25.76", "", {"bin": "a\\\\u"}, "x"]}}`:                             "bun.lock:1=3.25.76 [zod]",
		"{\"lockfileVersion\": 1,\n\"workspaces\": {\"\": {}}, \"packages\": {\"zod\": [\"zod@3.25.76\", \"\", {\"bin\": \"C:\\\\\\u0041\"}, \"x\"]}}": `error: bun.lock:2: a \u escape, which Bun keeps as written in a key where JSON reads the character; write the character itself, as Bun writes the file`,
	} {
		var wants []string
		if want != "" {
			wants = []string{want}
		}
		same(t, read(t, "zod", accepttest.File("bun.lock", data)), wants...)
	}
	same(t, read(t, "zod", accepttest.File("sub/bun.lockb", "\x00\x01")),
		"error: sub/bun.lockb: bun.lockb is Bun's binary lockfile, which errata cannot read; run bun install --save-text-lockfile to write bun.lock, the text lockfile of Bun 1.2 and later, and list that in files")
}

// A bun.lock workspace that Bun 1.3.4 refuses is refused, naming its
// line, and one it reads is read: each row is a case Bun 1.3.4 read or
// refused in a pod under lockfileVersion 1, as its
// parseIntoBinaryLockfile does. A workspace is a mapping; a name is a
// string, and one other than the root's has one; a version other than the
// root's is a string Bun's semver parser takes; optionalPeers is a list of
// strings, and each dependency section a mapping of strings, none a URL of
// a scheme Bun does not fetch. Each row is refused under lockfileVersion 0
// too: Bun refused the rows of the root there, and those of packages/a for
// the package entry the lock lacks; with the entry, Bun 0 reads a
// non-root dependency section whatever it holds, which the plugin refuses
// on the safe side. A root's version and bin, a repeated workspace name and
// a version Bun's parser takes, which Bun reads, read. Planted breaks: the
// name check dropped; the dependency section check dropped; the semver
// check dropped; the URL check dropped.
func TestABunWorkspaceBunRefusesIsRefused(t *testing.T) {
	lock := func(version, workspaces string) string {
		return "{\n  \"lockfileVersion\": " + version + ",\n  \"workspaces\": " + workspaces + ",\n  \"packages\": {\n    \"zod\": [\"zod@3.25.76\", \"\", {}, \"sha512-x\"],\n  }\n}\n"
	}
	for workspaces, want := range map[string]string{
		`{"": {"name": 1}}`:                                           "the name of the root workspace is a number, and Bun reads a string (InvalidWorkspaceObject)",
		`{"": {"name": null}}`:                                        "the name of the root workspace is null, and Bun reads a string (InvalidWorkspaceObject)",
		`{"": {"dependencies": []}}`:                                  "the dependencies of the root workspace is a list, and Bun reads a mapping of each package to its range (InvalidPackagesTree)",
		`{"": {"dependencies": null}}`:                                "the dependencies of the root workspace is null, and Bun reads a mapping of each package to its range (InvalidPackagesTree)",
		`{"": {"peerDependencies": "x"}}`:                             "the peerDependencies of the root workspace is a string, and Bun reads a mapping of each package to its range (InvalidPackagesTree)",
		`{"": {"devDependencies": {"zod": 1}}}`:                       "a range in the devDependencies of the root workspace is a number, and Bun reads a string (InvalidDependencyVersion)",
		`{"": {"dependencies": {"zod": null}}}`:                       "a range in the dependencies of the root workspace is null, and Bun reads a string (InvalidDependencyVersion)",
		`{"": {"optionalPeers": "x"}}`:                                "the optionalPeers of the root workspace is a string, and Bun reads a list of strings (InvalidPackageInfo)",
		`{"": {"optionalPeers": null}}`:                               "the optionalPeers of the root workspace is null, and Bun reads a list of strings (InvalidPackageInfo)",
		`{"": {"optionalPeers": [1]}}`:                                "an item of the optionalPeers of the root workspace is a number, and Bun reads a string (InvalidPackageInfo)",
		`{"": {}, "packages/a": 1}`:                                   `the workspace "packages/a" is a number, and Bun reads a mapping (InvalidWorkspaceObject)`,
		`{"": {}, "packages/a": {}}`:                                  `the workspace "packages/a" has no name, and Bun reads a string there (InvalidWorkspaceObject)`,
		`{"": {}, "packages/a": {"name": 1}}`:                         `the name of the workspace "packages/a" is a number, and Bun reads a string (InvalidWorkspaceObject)`,
		`{"": {}, "packages/a": {"name": "a", "version": 1}}`:         `the version of the workspace "packages/a" is a number, and Bun reads a string (InvalidWorkspaceObject)`,
		`{"": {}, "packages/a": {"name": "a", "dependencies": []}}`:   `the dependencies of the workspace "packages/a" is a list, and Bun reads a mapping of each package to its range (InvalidPackagesTree)`,
		`{"": {}, "packages/a": {"name": "a", "optionalPeers": "x"}}`: `the optionalPeers of the workspace "packages/a" is a string, and Bun reads a list of strings (InvalidPackageInfo)`,
		`{"": {"dependencies": {"zod": "ftp://x/y.tgz"}}}`:            `the range "ftp://x/y.tgz" in the dependencies of the root workspace is a URL of a scheme Bun does not fetch from or a folder with a colon, and Bun refuses it (InvalidDependencyVersion)`,
	} {
		for _, version := range []string{"0", "1"} {
			same(t, read(t, "zod", accepttest.File("bun.lock", lock(version, workspaces))), "error: bun.lock:3: "+want)
		}
	}
	for _, workspaces := range []string{
		`{"": {"optionalDependencies": {"zod": "^3"}}}`,
		`{"": {"name": "o", "dependencies": {"zod": "^3"}}}`,
		`{"": {"dependencies": {"zod": ""}}}`,
		`{"": {"name": "o", "bin": 1}}`,
		`{"": {"optionalPeers": []}}`,
		`{"": {"version": 1}}`,
		`{"": {"name": ""}}`,
		`{"": {}, "packages/a": {"name": "a"}, "packages/b": {"name": "a"}}`,
		`{"": {}, "packages/a": {"name": "a", "version": "x"}}`,
		`{"": {"dependencies": {"zod": "s3://b/x"}}}`,
		`{"": {}, "packages/a": {"name": "a", "bin": 1}}`,
	} {
		same(t, read(t, "zod", accepttest.File("bun.lock", lock("1", workspaces))), "bun.lock:5=3.25.76 [zod]")
	}
}

// A version of a workspace other than the root that Bun 1.3.4's semver
// parser refuses is refused under both lockfileVersions, as Bun refused
// each in a pod (InvalidSemver), and one it takes reads. The lock lists
// the package entry Bun 0 needs for the workspace, with its {}, which
// Bun 0 refused without. Planted break: the semver check dropped.
func TestABunWorkspaceVersionBunRefusesIsRefused(t *testing.T) {
	lock := func(lockfileVersion, version string) string {
		return "{\n  \"lockfileVersion\": " + lockfileVersion + ",\n  \"workspaces\": {\"\": {}, \"packages/a\": {\"name\": \"a\", \"version\": " + version + "}},\n  \"packages\": {\n    \"a\": [\"a@workspace:packages/a\", {}],\n    \"zod\": [\"zod@3.25.76\", \"\", {}, \"sha512-x\"],\n  }\n}\n"
	}
	for _, lockfileVersion := range []string{"0", "1"} {
		for _, v := range []string{`"abc"`, `""`, `"1.2.3.4"`, `"latest"`, `"~1"`, `">1"`} {
			same(t, read(t, "zod", accepttest.File("bun.lock", lock(lockfileVersion, v))),
				`error: bun.lock:3: the version of the workspace "packages/a" is `+v+`, which Bun's semver parser refuses (InvalidSemver)`)
		}
		for _, v := range []string{`"x"`, `"1"`, `"1.2"`, `"v1.2.3"`, `"^1.2.3"`, `"*"`, `"1.x"`, `"01.2.3"`, `"=1.2.3"`, `"1.2.3-beta"`} {
			same(t, read(t, "zod", accepttest.File("bun.lock", lock(lockfileVersion, v))), "bun.lock:6=3.25.76 [zod]")
		}
	}
}

// semverValid takes what Bun 1.3.4's Semver.Version.parse takes, read
// from its source and each row run in a pod: it stops at a blank or one
// of |^#&%!, takes a partial version and a wildcard part, and refuses a
// stray dot, a tag before a minor version and a byte that is no letter
// after one. Planted breaks: step taking a . as a letter; the leading
// skip dropped.
func TestSemverValidIsBuns(t *testing.T) {
	for v, want := range map[string]bool{
		"": false, "abc": false, "1.2.3.4": false, "latest": false, "~1": false, ">1": false, "a.b.c": false, "-1": false,
		".": false, "1..2": false, "v": false, "=": false, "1a": false, "1-x": false, "1.2.3\tx": false,
		"x": true, "1": true, "1.2": true, "v1.2.3": true, "^1.2.3": true, "*": true, "1.x": true, "01.2.3": true,
		"=1.2.3": true, "1.2.3-beta": true, " ": true, "1.2a": true, "x-1": true, "1.2.3 x": true, "1.x.x.x": true,
		"\t1": true, "x.1": true, "1.2-": true, "*.*": true, "1.2.3+b": true, "=v1": true, "1|x": true, "1.2.3.": false, "vv1": true,
	} {
		if got := semverValid(v); got != want {
			t.Errorf("%q: got %v, Bun's parser says %v", v, got, want)
		}
	}
}

// bunUnfetchable refuses what Bun 1.3.4's Dependency.parse refuses of a
// range with ://: one Tag.infer takes for a tarball whose scheme is not
// http, https or file, an alias's range included; read from its source,
// each row run in a pod. Planted breaks: bunAliased returning the alias
// whole; bunTarball passing over a range of http.
func TestBunUnfetchableIsDependencyParses(t *testing.T) {
	for v, want := range map[string]bool{
		"ftp://x/y.tgz": true, "httpx://x/y": true, "httpx://x/y.tgz": true, "npm:x@ftp://a/y.tgz": true, "npm:x@https://a/y.tgz": true,
		"s3://b/x.tgz": true, "git+httpx://a/b.tgz": true, "~/a://b.tgz": true, "1://x.tgz": true, "foo://x.tar.gz": true,
		"npm:@s/x@ftp://a.tgz": true, "npm:x@npm:y@ftp://a.tgz": true, "npm:x@httpx://a/y": true, "npm:@s/x@httpx://a/y": true,
		"npm:x@~/a://b.tgz": true, "npm:x@^1://a.tgz": false, "npm:x@ftp://a/y": false, "npm:x@~a://b.tgz": false,
		"https://x/y.tgz": false, "http://x/y": false, "file://a/b.tgz": false, "s3://b/x": false, "ssh://x/y.tgz": false,
		"x.y://z.tgz": false, "~a://b.tgz": false, "git://x/y.tgz": false, "git+https://x/y.tgz": false, "npm:x": false,
		"npm:x@": false, "npm:ftp://a.tgz": false, "^1://x.tgz": false, "ftp.tgz": false,
		"C:/x": true, "f:/x": true, "./a:b": true, "/a:b": true, "~/a:b": true, "../x:y": true, ".a:b": true, "a://b": true, "x://y.tar": true,
		"npm:x@./a": true, "npm:x@/a": true, "npm:x@~/a": true, "npm:x@C:/a": true, "npm:@s/x@./a": true, "npm:x@../a:b": true, "npm:x@file:./a": true,
		"c:\\x": false, "Z:/b.tgz": false, "a:\\b.tar.gz": false, "/a:b.tgz": false, "./a:b.tgz": false, "a:b": false, "./ab": false, "/ab": false,
		"file:./a:b": false, "~/x": false, "npm:x@./a.tgz": false, "npm:x@1.0.0": false,
	} {
		if got := bunUnfetchable(v); got != want {
			t.Errorf("%q: got %v, Bun refuses it: %v", v, got, want)
		}
	}
}

// Under lockfileVersion 0 a workspace's entry in packages holds its
// information, a mapping, after its first item, and under 1 it holds
// nothing Bun reads: Bun 1.3.4 refused each v0 row in a pod
// (InvalidPackageInfo) and read every row under 1. Planted break:
// bunItems giving a workspace no information under version 0.
func TestABunWorkspaceEntryOfVersion0HoldsItsInformation(t *testing.T) {
	lock := func(version, entry string) string {
		return "{\n  \"lockfileVersion\": " + version + ",\n  \"workspaces\": {\"\": {}, \"packages/a\": {\"name\": \"a\"}},\n  \"packages\": {\n    \"a\": " + entry + ",\n    \"zod\": [\"zod@3.25.76\", \"\", {}, \"sha512-x\"],\n  }\n}\n"
	}
	refused := map[string]string{
		`["a@workspace:packages/a"]`:       `holds 1 items, and Bun reads 2 for a package resolved to "workspace:packages/a"`,
		`["a@workspace:packages/a", "x"]`:  "holds a string as its item 2, and Bun reads a mapping there",
		`["a@workspace:packages/a", 1]`:    "holds a number as its item 2, and Bun reads a mapping there",
		`["a@workspace:packages/a", []]`:   "holds a list as its item 2, and Bun reads a mapping there",
		`["a@workspace:packages/a", null]`: "holds null as its item 2, and Bun reads a mapping there",
	}
	for entry, why := range refused {
		same(t, read(t, "zod", accepttest.File("bun.lock", lock("0", entry))), `error: bun.lock:5: the entry "a" `+why)
		same(t, read(t, "zod", accepttest.File("bun.lock", lock("1", entry))), "bun.lock:6=3.25.76 [zod]")
	}
	for _, entry := range []string{`["a@workspace:packages/a", {}]`, `["a@workspace:packages/a", {"bin": "x"}]`} {
		for _, version := range []string{"0", "1"} {
			same(t, read(t, "zod", accepttest.File("bun.lock", lock(version, entry))), "bun.lock:6=3.25.76 [zod]")
		}
	}
}
