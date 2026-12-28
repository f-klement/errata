package rustframework

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

var ext = accepttest.Plugin{Respond: Respond, Protocol: 3}

// shown is a reply as a test compares it: each value as file:line=text,
// with a ~ after the line for one not literal; or the error; or why there
// is no value.
func shown(r wire.ExtractReply) string {
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "no value: " + *r.NoValue
	}
	out := make([]string, len(r.Values))
	for i, v := range r.Values {
		mark := ""
		if v.NotLiteral {
			mark = "~"
		}
		out[i] = v.File + ":" + strconv.Itoa(v.Line) + mark + "=" + *v.Text
	}
	return strings.Join(out, " ")
}

const rocketToml = `[default]
port = 8000
address = "127.0.0.1"
limits = { json = "1 MiB", form = "64 kB" }

[release]
port = 80
limits.json = "5 MiB"

[global]
workers = 4
ident = ["a", "b"]
`

// Rocket merges the selected profile over default, and global over both,
// table by table: the release profile's port and limits.json, default's
// address and limits.form, global's workers, each at the line that sets it;
// the debug profile, which the file does not write, is default's. Planted
// breaks: merged keeping a's leaf over b's; global merged under the
// profile; limits replaced whole by release's.
func TestRocketMergesTheProfiles(t *testing.T) {
	f := accepttest.File("Rocket.toml", rocketToml)
	for _, c := range []struct{ profile, key, want string }{
		{"release", "port", "Rocket.toml:7=80"},
		{"RELEASE", "port", "Rocket.toml:7=80"},
		{"debug", "port", "Rocket.toml:2=8000"},
		{"release", "address", "Rocket.toml:3=127.0.0.1"},
		{"release", "limits.json", "Rocket.toml:8=5 MiB"},
		{"release", "limits.form", "Rocket.toml:4=64 kB"},
		{"debug", "workers", "Rocket.toml:11=4"},
		{"release", "ident", "Rocket.toml:12=a Rocket.toml:12=b"},
		{"default", "port", "Rocket.toml:2=8000"},
		{"release", "tls.certs", `no value: Rocket.toml, its default, "release" and global profiles merged, sets no "tls.certs", so Rocket uses its default or a value from its environment`},
		{"release", "limits", `error: Rocket.toml:8: "limits" selects a table; name a key in it`},
	} {
		got := shown(ext.Extract(t, `{"framework": "rocket", "profile": "`+c.profile+`", "key": "`+c.key+`"}`, f))
		if got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.profile, c.key, got, c.want)
		}
	}
}

// Rocket reads the nearest Rocket.toml from the directory it runs in up to
// the root, and no other. Planted break: nearest walking from the root
// down.
func TestRocketReadsTheNearestFile(t *testing.T) {
	files := []wire.File{accepttest.File("Rocket.toml", "[default]\nport = 1\n"), accepttest.File("app/Rocket.toml", "[default]\nport = 2\n")}
	for dir, want := range map[string]string{"app/src": "app/Rocket.toml:2=2", "app": "app/Rocket.toml:2=2", "other": "Rocket.toml:2=1"} {
		if got := shown(ext.Extract(t, `{"framework": "rocket", "profile": "debug", "key": "port", "dir": "`+dir+`"}`, files...)); got != want {
			t.Errorf("dir %s: got %s, want %s", dir, got, want)
		}
	}
	got := shown(ext.Extract(t, `{"framework": "rocket", "profile": "debug", "key": "port", "dir": "app"}`))
	if !strings.HasPrefix(got, "no value: no Rocket.toml in app or any directory above it") {
		t.Errorf("no file: got %s", got)
	}
}

// A top-level key that is not a table fails Rocket's load, and two tables
// that name one profile in different cases are refused. Planted breaks:
// the shape check dropped; asciiLower left out of the profile's name.
func TestRocketRefusesWhatFigmentCannotRead(t *testing.T) {
	for file, want := range map[string]string{
		"port = 8000\n":                          `error: Rocket.toml:1: "port" is a scalar, and Rocket reads each top-level key`,
		"day = 1979-05-27\n":                     `error: Rocket.toml:1: "day" is a date, which the toml crate hands figment as a table`,
		"[debug]\nport = 1\n[DEBUG]\nport = 2\n": `error: Rocket.toml:1 and Rocket.toml:3 both name the profile "debug"`,
		"[default\n":                             "error: Rocket.toml: ",
	} {
		got := shown(ext.Extract(t, `{"framework": "rocket", "profile": "debug", "key": "port"}`, accepttest.File("Rocket.toml", file)))
		if !strings.HasPrefix(got, want) {
			t.Errorf("%q: got %s, want %s...", file, got, want)
		}
	}
}

const tauriConf = `{
  "$schema": "https://schema.tauri.app/config/2",
  "productName": "app",
  "version": "1.2.3",
  "identifier": "com.example.app",
  "app": {
    "windows": [{"title": "Main", "width": 800}, {"title": "Second"}],
    "security": {"csp": "default-src 'self'", "freezePrototype": true}
  }
}
`

// Tauri reads the first of its files, and merges the platform's over it as
// a JSON merge patch: a key the patch sets wins, null removes a key, a
// list is replaced whole. Planted breaks: patched merging lists item by
// item; a null kept as a value.
func TestTauriMergesThePlatformFile(t *testing.T) {
	files := []wire.File{
		accepttest.File("src-tauri/tauri.conf.json", tauriConf),
		accepttest.File("src-tauri/tauri.linux.conf.json", `{"app": {"windows": [{"title": "Linux"}], "security": {"csp": null}}, "identifier": "com.example.linux"}`),
	}
	for _, c := range []struct{ platform, key, want string }{
		{"linux", "identifier", "src-tauri/tauri.linux.conf.json:1=com.example.linux"},
		{"linux", "app.windows.0.title", "src-tauri/tauri.linux.conf.json:1=Linux"},
		{"linux", "app.security.freezePrototype", "src-tauri/tauri.conf.json:8=true"},
		{"windows", "app.windows.0.width", "src-tauri/tauri.conf.json:7=800"},
		{"windows", "version", "src-tauri/tauri.conf.json:4=1.2.3"},
	} {
		got := shown(ext.Extract(t, `{"framework": "tauri", "dir": "src-tauri", "platform": "`+c.platform+`", "key": "`+c.key+`"}`, files...))
		if got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.platform, c.key, got, c.want)
		}
	}
	got := shown(ext.Extract(t, `{"framework": "tauri", "dir": "src-tauri", "platform": "linux", "key": "app.security.csp"}`, files...))
	if !strings.HasPrefix(got, "no value: src-tauri/tauri.conf.json with src-tauri/tauri.linux.conf.json merged over it sets no") {
		t.Errorf("csp removed by null: got %s", got)
	}
	got = shown(ext.Extract(t, `{"framework": "tauri", "dir": "src-tauri", "platform": "linux", "key": "app.windows.1.title"}`, files...))
	if !strings.HasPrefix(got, `no value: "app.windows" holds 1 items`) {
		t.Errorf("the second window, which the patch's list replaces: got %s", got)
	}
	got = shown(ext.Extract(t, `{"framework": "tauri", "dir": "src-tauri", "platform": "windows", "key": "app.windows.1.title"}`, files...))
	if got != "src-tauri/tauri.conf.json:7=Second" {
		t.Errorf("the second window unpatched: got %s", got)
	}
	got = shown(ext.Extract(t, `{"framework": "tauri", "dir": "src-tauri", "key": "identifier"}`, files...))
	if !strings.HasPrefix(got, "error: src-tauri/tauri.linux.conf.json is there") {
		t.Errorf("no platform named: got %s", got)
	}
}

// A version that is no semantic version is a path Tauri reads a
// package.json's version from, so it is not literal; Tauri.toml is read
// in kebab-case, and a camelCase key names its other spelling. Planted
// breaks: markVersion left out; tauriSpelling's hint dropped.
func TestTauriVersionsAndSpellings(t *testing.T) {
	got := shown(ext.Extract(t, `{"framework": "tauri", "key": "version"}`, accepttest.File("tauri.conf.json", `{"version": "../package.json"}`)))
	if got != "tauri.conf.json:1~=../package.json" {
		t.Errorf("a path: got %s", got)
	}
	toml := accepttest.File("Tauri.toml", "product-name = \"app\"\n")
	if got := shown(ext.Extract(t, `{"framework": "tauri", "key": "product-name"}`, toml)); got != "Tauri.toml:1=app" {
		t.Errorf("kebab: got %s", got)
	}
	got = shown(ext.Extract(t, `{"framework": "tauri", "key": "productName"}`, toml))
	if !strings.Contains(got, `Tauri.toml:1 sets "product-name"`) {
		t.Errorf("camel: got %s", got)
	}
}

// Trunk reads the first of its files, or Cargo.toml's metadata, and moves
// clean.dist to dist and serve.address to the end of serve.addresses.
// Planted breaks: the order of trunkFiles turned round; migrateTrunk left
// out.
func TestTrunkFindsItsFileAndMovesSettings(t *testing.T) {
	trunkToml := accepttest.File("web/Trunk.toml", "dist = \"out\"\n[clean]\ndist = \"old\"\n[serve]\nport = 9000\naddress = \"0.0.0.0\"\naddresses = [\"127.0.0.1\"]\n")
	yaml := accepttest.File("web/Trunk.yaml", "serve:\n  port: 1\n")
	cargo := accepttest.File("web/Cargo.toml", "[package]\nname = \"web\"\n[package.metadata.trunk]\nserve = { port = 2 }\n")
	for _, c := range []struct {
		key   string
		files []wire.File
		want  string
	}{
		{"serve.port", []wire.File{trunkToml, yaml, cargo}, "web/Trunk.toml:5=9000"},
		{"serve.port", []wire.File{yaml, cargo}, "web/Trunk.yaml:2=1"},
		{"serve.port", []wire.File{cargo}, "web/Cargo.toml:4=2"},
		{"dist", []wire.File{trunkToml}, "web/Trunk.toml:3=old"},
		{"serve.addresses", []wire.File{trunkToml}, "web/Trunk.toml:7=127.0.0.1 web/Trunk.toml:6=0.0.0.0"},
	} {
		if got := shown(ext.Extract(t, `{"framework": "trunk", "dir": "web", "key": "`+c.key+`"}`, c.files...)); got != c.want {
			t.Errorf("%s: got %s, want %s", c.key, got, c.want)
		}
	}
}

// Trunk reads proxy as proxies and trunk-version as trunk_version, either
// way round, refuses a file that sets both spellings, names where a moved
// key went, and refuses the proxies while serve.proxy_backend makes one.
// Planted breaks: trunkSpelling's pairs left one way round; the check of
// both spellings dropped; movedBy returning "".
func TestTrunkAliasesAndMoves(t *testing.T) {
	for _, c := range []struct{ file, key, want string }{
		{"[[proxy]]\nbackend = \"http://a\"\n", "proxies.0.backend", "Trunk.toml:2=http://a"},
		{"[[proxies]]\nbackend = \"http://a\"\nno-system-proxy = true\n", "proxy.0.no_system_proxy", "Trunk.toml:3=true"},
		{"trunk_version = \"^0.22\"\n", "trunk-version", "Trunk.toml:1=^0.22"},
		{"trunk_version = \"1\"\ntrunk-version = \"2\"\n", "trunk_version", `error: Trunk.toml:1 and Trunk.toml:2 set "trunk_version" twice, as "trunk_version" and as its alias "trunk-version", and Trunk refuses a field set twice`},
		{"[clean]\ndist = \"x\"\n", "clean.dist", `no value: Trunk moves "clean.dist" to "dist" when it loads Trunk.toml, so its configuration holds no "clean.dist"; read "dist"`},
		{"[serve]\naddress = \"::1\"\n", "serve.address", `no value: Trunk moves "serve.address" to "serve.addresses"`},
		{"[serve]\naddress = \"::1\"\n", "serve.addresses", "Trunk.toml:2=::1"},
		{"[serve]\nproxy_backend = \"http://a\"\n", "proxies.0.backend", "error: Trunk.toml:2 sets serve.proxy_backend"},
		{"[serve]\nproxy_backend = \"http://a\"\nproxy_ws = true\n", "serve.proxy_ws", "error: Trunk.toml:2 sets serve.proxy_backend"},
		{"[serve]\nproxy_ws = true\n", "serve.proxy_ws", "Trunk.toml:2=true"},
		{"[build]\ntarget = \"a.html\"\n", "serve.port", `no value: Trunk.toml sets no "serve.port", so Trunk uses its default or a value from its environment`},
		{"[serve]\nport = 1\n", "serve.port.x", `no value: "serve.port" is a scalar at Trunk.toml:2, which holds no "x"`},
	} {
		got := shown(ext.Extract(t, `{"framework": "trunk", "key": "`+c.key+`"}`, accepttest.File("Trunk.toml", c.file)))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%q %s: got %s, want %s...", c.file, c.key, got, c.want)
		}
	}
}

// Trunk's other files are read in their own format, and the refusals of
// each are the plugin's: a Cargo.toml with no [package], one with no
// metadata, a YAML file of two documents or with a merge key (but not one
// that writes << in a comment, a string or a quoted key), a number
// past a float's range, a
// configuration that is not a table, and no file at all. Planted breaks:
// parseYAML taking the first of several documents; mergeKeyLine finding
// no merge key, or one in a comment; finite passing every
// number; trunkConfig reading the package's table for its metadata's.
func TestTrunkReadsEachFormat(t *testing.T) {
	for _, c := range []struct{ name, file, want string }{
		{"Trunk.json", `{"serve": {"port": 3}}`, "Trunk.json:1=3"},
		{".trunk.yaml", "serve:\n  port: 4\n", ".trunk.yaml:2=4"},
		{"Cargo.toml", "[workspace]\n", "error: Cargo.toml has no [package] table"},
		{"Cargo.toml", "[package]\nname = \"a\"\n", "no value: Cargo.toml has no [package.metadata.trunk], so Trunk uses its defaults"},
		{"Cargo.toml", "[package.metadata]\ntrunk = 1\n", "error: Cargo.toml's [package.metadata.trunk] is a scalar at line 2"},
		{"Trunk.yaml", "a: 1\n---\nb: 2\n", "error: Trunk.yaml: the file holds 2 documents"},
		{"Trunk.yaml", "a: &x {port: 1}\nserve:\n  <<: *x\n", "error: Trunk.yaml: line 3: a merge key <<"},
		{"Trunk.yaml", "a: &x {port: 1}\nb:\n  c: 1\n  <<: *x\nserve: {port: 5}\n", "error: Trunk.yaml: line 4: a merge key <<"},
		{"Trunk.yaml", "# a << b\nserve:\n  port: 5 # x << y\n  \"<<\": z\nname: \"<<\"\n", "Trunk.yaml:3=5"},
		{"Trunk.json", "[1]", "error: Trunk.json is a list at line 1"},
		{"Trunk.json", `{"serve": {"port": 1e400}}`, "error: Trunk.json: line 1: 1e400 is beyond the range of a 64-bit float"},
		{"README.md", "x", "no value: none of Trunk.toml, .trunk.toml, Trunk.yaml, .trunk.yaml, Trunk.json, .trunk.json and Cargo.toml is in the root"},
	} {
		got := shown(ext.Extract(t, `{"framework": "trunk", "key": "serve.port"}`, accepttest.File(c.name, c.file)))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %q: got %s, want %s...", c.name, c.file, got, c.want)
		}
	}
}

// A spec is refused for a framework, key, dir, profile or platform the
// kind does not read, each with what to write. Planted breaks: choose
// taking a profile for Tauri; splitKey passing an empty part; cleanDir
// passing "..".
func TestSpecRefusals(t *testing.T) {
	for spec, want := range map[string]string{
		`{"framework": "axum", "key": "port"}`:                               `framework is "axum"; write one of rocket, tauri, trunk`,
		`{"framework": "rocket", "key": "port"}`:                             "profile is required for Rocket",
		`{"framework": "tauri", "key": "port", "profile": "release"}`:        "profile is Rocket's; Tauri has no profiles",
		`{"framework": "trunk", "key": "port", "platform": "linux"}`:         "platform is Tauri's; Trunk reads no platform file",
		`{"framework": "tauri", "key": "port", "platform": "beos"}`:          `platform is "beos"; write one of linux, macos, windows, android, ios`,
		`{"framework": "rocket", "key": "port", "profile": "a b"}`:           `profile is "a b"`,
		`{"framework": "trunk", "key": "a..b"}`:                              `key is "a..b"; write the setting's name`,
		`{"framework": "trunk", "key": "a b"}`:                               `key "a b" holds a blank`,
		`{"framework": "trunk", "key": "x", "dir": "../up"}`:                 `dir is "../up"; write a directory below the root`,
		`{"framework": "trunk"}`:                                             "framework and key are required",
		`{"framework": "trunk", "key": "` + strings.Repeat("a.", 64) + `a"}`: "has 65 parts, more than 64",
		`{"framework": "trunk", "key": "` + strings.Repeat("a", 1025) + `"}`: "key is 1025 bytes, longer than 1024",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// A build writes out every default: dir "." for the root, the profile in
// ASCII lower case, and no platform for an entry that names none; and the
// description searches the framework's names in dir, upward for Rocket
// alone. Planted breaks: written leaving dir empty; describe's Up set for
// every framework.
func TestBuildWritesTheSpecAndItsSearches(t *testing.T) {
	b := ext.Build(t, `{"framework": "rocket", "key": "port", "profile": "RELEASE", "dir": "api/"}`)
	if got := string(b.Spec); got != `{"framework":"rocket","key":"port","dir":"api","profile":"release"}` {
		t.Errorf("rocket's spec: %s", got)
	}
	if s := b.Description.Searches; len(s) != 1 || *s[0].Dir != "api" || !s[0].Up || strings.Join(s[0].Names, " ") != "Rocket.toml" {
		t.Errorf("rocket's searches: %s", accepttest.JSON(s))
	}
	b = ext.Build(t, `{"framework": "tauri", "key": "identifier", "platform": "ios"}`)
	if got := string(b.Spec); got != `{"framework":"tauri","key":"identifier","dir":".","platform":"ios"}` {
		t.Errorf("tauri's spec: %s", got)
	}
	want := "tauri.conf.json tauri.conf.json5 Tauri.toml tauri.ios.conf.json tauri.ios.conf.json5 Tauri.ios.toml"
	if s := b.Description.Searches; len(s) != 1 || *s[0].Dir != "." || s[0].Up || strings.Join(s[0].Names, " ") != want {
		t.Errorf("tauri's searches: %s", accepttest.JSON(s))
	}
	b = ext.Build(t, `{"framework": "tauri", "key": "identifier"}`)
	if n := len(b.Description.Searches[0].Names); n != 18 {
		t.Errorf("tauri with no platform searches %d names, want its 3 and 3 of each of 5 platforms", n)
	}
	b = ext.Build(t, `{"framework": "trunk", "key": "dist"}`)
	if s := b.Description.Searches[0]; s.Up || strings.Join(s.Names, " ") != "Trunk.toml .trunk.toml Trunk.yaml .trunk.yaml Trunk.json .trunk.json Cargo.toml" || b.Description.Label != "rust-framework, trunk" {
		t.Errorf("trunk's description: %s", accepttest.JSON(b.Description))
	}
}

// Tauri reads its files in their order, a platform's file only when the
// entry names that platform, and refuses a key set under both of its
// spellings in the merged configuration; a list's item past its end and
// a key below a scalar have no value. Planted breaks: first taking the last
// name; the check of both spellings dropped, which read productName beside
// the product-name Tauri refuses it with.
func TestTauriFilesAndSpellings(t *testing.T) {
	files := []wire.File{
		accepttest.File("tauri.conf.json", `{"identifier": "json", "app": {"windows": [{"title": "a"}]}}`),
		accepttest.File("Tauri.toml", "identifier = \"toml\"\n"),
		accepttest.File("Tauri.ios.toml", "product-name = \"ios\"\n"),
		accepttest.File("tauri.ios.conf.json5", "{productName: 'five'}"),
	}
	for _, c := range []struct{ platform, key, want string }{
		{"linux", "identifier", "tauri.conf.json:1=json"},
		{"ios", "productName", "tauri.ios.conf.json5:1=five"},
		{"linux", "app.windows.1.title", `no value: "app.windows" holds 1 items at tauri.conf.json:1, and "1" names none of them`},
		{"linux", "identifier.x", `no value: "identifier" is a scalar at tauri.conf.json:1, which holds no "x"`},
		{"linux", "app.windows", `error: tauri.conf.json:1: "app.windows" selects a list that holds a table or a list; name one item, such as app.windows.0`},
	} {
		got := shown(ext.Extract(t, `{"framework": "tauri", "platform": "`+c.platform+`", "key": "`+c.key+`"}`, files...))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %s: got %s, want %s...", c.platform, c.key, got, c.want)
		}
	}
	both := []wire.File{accepttest.File("Tauri.toml", "product-name = \"a\"\n"), accepttest.File("tauri.linux.conf.json", `{"productName": "b"}`)}
	got := shown(ext.Extract(t, `{"framework": "tauri", "platform": "linux", "key": "productName"}`, both...))
	if !strings.HasPrefix(got, `error: tauri.linux.conf.json:1 and Tauri.toml:1 set "productName" under both of its spellings`) {
		t.Errorf("a camelCase key beside its kebab-case: got %s", got)
	}
}

// A version is literal only when it is a semantic version as the semver
// crate reads one; anything else is the path Tauri takes it to be.
// Planted break: semver taking a leading zero.
func TestTauriVersionIsLiteralOnlyAsSemver(t *testing.T) {
	for v, literal := range map[string]bool{"1.2.3": true, "1.2.3-beta.1+b.01": true, "1.0.0-0": true, "01.2.3": false, "1.2": false, "v1.2.3": false, "1.0.0-01": false, "../package.json": false} {
		got := ext.Extract(t, `{"framework": "tauri", "key": "version"}`, accepttest.File("tauri.conf.json", `{"version": "`+v+`"}`))
		if len(got.Values) != 1 || got.Values[0].NotLiteral == literal {
			t.Errorf("%s: got %s, want literal %v", v, shown(got), literal)
		}
	}
}

// Tauri reads a JSON5 Infinity or NaN as a null, so in a platform's file
// one removes the key it patches. Planted break: nonFiniteNull dropped.
func TestTauriReadsInfinityAsNull(t *testing.T) {
	files := []wire.File{
		accepttest.File("tauri.conf.json", `{"identifier": "a", "x": NaN}`),
		accepttest.File("tauri.linux.conf.json", `{"identifier": -Infinity}`),
	}
	if got := shown(ext.Extract(t, `{"framework": "tauri", "platform": "linux", "key": "identifier"}`, files...)); !strings.HasPrefix(got, "no value:") {
		t.Errorf("identifier patched with -Infinity: got %s", got)
	}
	if got := shown(ext.Extract(t, `{"framework": "tauri", "platform": "ios", "key": "x"}`, files...)); got != "tauri.conf.json:1=null" {
		t.Errorf("x of NaN: got %s", got)
	}
}

// figment and Tauri's merge patch get a TOML date from the toml crate as
// a table of one key of its own, so a date that meets a table, either
// over the other, merges with it key by key: Rocket reads limits.json as
// 1 beside the date, and Tauri keeps build.before (the oracle crate, run
// on these trees). The plugin refuses a key at or under the meeting, and
// reads any other: Rocket reads port, unset there, beside a meeting at
// a.b (the verify pass's vr01 and vr06), and Tauri reads identifier. A
// date over a date is the later date. Planted breaks: meets passing every
// pair; merged and patched checking one way round only; a meeting under
// another table or date dropped; lookup reading past a meeting.
func TestADateMergedWithATableIsRefused(t *testing.T) {
	for _, c := range []struct{ file, profile, key, want string }{
		{"[default]\nlimits.json = 1\n[Global]\nlimits = 1979-05-27\n", "debug", "limits.json", "error: Rocket.toml:2 and Rocket.toml:4 merge a date with a table: the toml crate hands a date to serde as a table of a key of its own, so figment merges"},
		{"[default]\nlimits = 1979-05-27\n[release]\nlimits.json = 1\n", "release", "limits.json", "error: Rocket.toml:2 and Rocket.toml:4 merge a date with a table"},
		{"[default]\nlimits = 1979-05-27\n[release]\nlimits.json = 1\n", "release", "limits", "error: Rocket.toml:2 and Rocket.toml:4 merge a date with a table"},
		{"[default]\nd = 1979-05-27\n[release]\nd = 2000-01-01\n", "release", "d", "Rocket.toml:4~=2000-01-01"},
		{"[default]\na.b.c = 1\nport = 1\n[release]\na.b = 1979-05-27\n", "release", "port", "Rocket.toml:3=1"},
		{"[default]\na.b.c = 1\n[release]\na.b = 1979-05-27\n[global]\na.b.d = 2\n", "release", "a.b.d", "error: Rocket.toml:2 and Rocket.toml:4 merge a date with a table"},
		{"[default]\na.b.c = 1\n[release]\na.b = 1979-05-27\n[global]\na.b = 2000-01-01\n", "release", "a.b", "error: Rocket.toml:2 and Rocket.toml:4 merge a date with a table"},
		{"[default]\na.b.c = 1\n[release]\na.b = 1979-05-27\n[global]\na.b = 2\n", "release", "a.b", "Rocket.toml:6=2"},
		{"[default]\na.b.c = 1\n[release]\na.b = 1979-05-27\n", "release", "a", "error: Rocket.toml:4: \"a\" selects a table"},
	} {
		got := shown(ext.Extract(t, `{"framework": "rocket", "profile": "`+c.profile+`", "key": "`+c.key+`"}`, accepttest.File("Rocket.toml", c.file)))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("Rocket %q %s: got %s, want %s...", c.file, c.key, got, c.want)
		}
	}
	for _, c := range []struct{ base, linux, key, want string }{
		{"identifier = \"x\"\n[build]\nbefore = \"a\"\n", "build = 1979-05-27\n", "build.before", "error: t/Tauri.toml:2 and t/Tauri.linux.toml:1 merge a date with a table: the toml crate hands a date to serde as a table of a key of its own, so Tauri merges"},
		{"identifier = \"x\"\nbuild = 1979-05-27\n", "[build]\nbefore = \"a\"\n", "build.before", "error: t/Tauri.toml:2 and t/Tauri.linux.toml:1 merge a date with a table"},
		{"identifier = \"x\"\nbuild = 1979-05-27\n", "[build]\nbefore = \"a\"\n", "identifier", "t/Tauri.toml:1=x"},
		{"identifier = \"x\"\nbuild = 1979-05-27\n", "build = 2000-01-01\n", "build", "t/Tauri.linux.toml:1~=2000-01-01"},
	} {
		files := []wire.File{accepttest.File("t/Tauri.toml", c.base), accepttest.File("t/Tauri.linux.toml", c.linux)}
		got := shown(ext.Extract(t, `{"framework": "tauri", "dir": "t", "platform": "linux", "key": "`+c.key+`"}`, files...))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("Tauri %q under %q: got %s, want %s...", c.base, c.linux, got, c.want)
		}
	}
}

// meets keeps a meeting that a table or a date patches, as Tauri's merge
// patch keeps the date's own key, and lets anything else replace it; a
// null removes it. Planted breaks: a meeting replaced by a table over it;
// a scalar over a meeting kept as the meeting.
func TestTauriPatchesAMeeting(t *testing.T) {
	m := &node{shape: meeting, file: "a", line: 1}
	date := &node{shape: scalar, file: "b", line: 2, n: &core.Node{Shape: core.Scalar, Form: core.FormDateTime, Text: "1979-05-27"}}
	one := &node{shape: scalar, file: "b", line: 2, n: &core.Node{Shape: core.Scalar, Type: core.TypeNumber, Text: "1"}}
	if got := patched(m, newTable("b", 2)); got != m {
		t.Errorf("a table over a meeting: got %v", got.shape)
	}
	if got := patched(m, date); got != m {
		t.Errorf("a date over a meeting: got %v", got.shape)
	}
	if got := patched(m, one); got != one {
		t.Errorf("a scalar over a meeting: got %v", got.shape)
	}
	if got := merged(one, m); got != m {
		t.Errorf("a meeting over a scalar: got %v", got.shape)
	}
}

// Trunk refuses a whole file whose setting holds a value its model does
// not read (trunk 0.22.3 in a pod: the verify pass's 56 cases and the fix
// round's 186, ~/.cache/errata-wave/i82f2-pod), whatever key the rule
// reads, and so does the plugin. TOML and JSON hold each type strictly;
// YAML reads a string setting from any scalar but not inside serde's
// flatten buffer (the top-level dist and trunk_version, a hook's
// overrides), and an empty value as an empty table or list. Planted
// breaks: each kind's check passing everything; the flatten buffer read
// as lenient; YAML read as strict; the port's range or YAML's spellings
// dropped; the required check off; the alias check off; an empty YAML
// value refused; a requirement's numbers not held to a u64.
func TestTrunkRefusesWhatItsModelCannotRead(t *testing.T) {
	for _, c := range []struct{ name, file, key, want string }{
		{"Trunk.yaml", "build:\n  release: yes\n", "build.release", `error: Trunk.yaml:2: "build.release" is "yes", and Trunk reads it as a boolean, so it refuses the file`},
		{"Trunk.yaml", "build:\n  release: True\n", "build.release", "Trunk.yaml:2=True"},
		{"Trunk.toml", "[build]\nrelease = \"true\"\n[serve]\nport = 1\n", "serve.port", `error: Trunk.toml:2: "build.release" is "true"`},
		{"Trunk.toml", "[clean]\ncargo = [true]\n", "clean.cargo", `error: Trunk.toml:2: "clean.cargo" is a list`},
		{"Trunk.json", `{"serve": {"open": null}}`, "serve.open", `error: Trunk.json:1: "serve.open" is "null"`},
		{"Trunk.toml", "[[proxy]]\nbackend = \"http://a\"\nws = 1\n", "proxy.0.backend", `error: Trunk.toml:3: "proxy.0.ws" is "1"`},
		{"Trunk.toml", "[serve]\naddresses = \"x\"\naddress = \"0.0.0.0\"\n", "serve.addresses", `error: Trunk.toml:2: "serve.addresses" is "x", and Trunk reads it as a list, so it refuses the file`},
		{"Trunk.toml", "[serve]\nport = \"8080\"\n", "serve.port", `error: Trunk.toml:2: "serve.port" is "8080", and Trunk reads it as a port number from 0 to 65535`},
		{"Trunk.json", `{"serve": {"port": "8080"}}`, "serve.port", `error: Trunk.json:1: "serve.port" is "8080"`},
		{"Trunk.yaml", "serve:\n  port: \"8080\"\n", "serve.port", `error: Trunk.yaml:2: "serve.port" is "8080"`},
		{"Trunk.json", `{"serve": {"port": 8080.0}}`, "serve.port", `error: Trunk.json:1: "serve.port" is "8080.0"`},
		{"Trunk.json", `{"serve": {"port": 65535}}`, "serve.port", "Trunk.json:1=65535"},
		{"Trunk.json", `{"serve": {"port": 65536}}`, "serve.port", `error: Trunk.json:1: "serve.port" is "65536"`},
		{"Trunk.toml", "[serve]\nport = -1\n", "serve.port", `error: Trunk.toml:2: "serve.port" is "-1"`},
		{"Trunk.toml", "[serve]\nport = 0x1F90\n", "serve.port", "Trunk.toml:2=0x1F90"},
		{"Trunk.toml", "[serve]\nport = 0x10000\n", "serve.port", `error: Trunk.toml:2: "serve.port" is "0x10000"`},
		{"Trunk.yaml", "serve:\n  port: 0x1F90\n", "serve.port", "Trunk.yaml:2~=0x1F90"},
		{"Trunk.yaml", "serve:\n  port: 0o17\n", "serve.port", "Trunk.yaml:2~=0o17"},
		{"Trunk.yaml", "serve:\n  port: 0x10000\n", "serve.port", `error: Trunk.yaml:2: "serve.port" is "0x10000"`},
		{"Trunk.yaml", "serve:\n  port: 1_000\n", "serve.port", `error: Trunk.yaml:2: "serve.port" is "1_000"`},
		{"Trunk.yaml", "serve:\n  port: 8080\n", "serve.port", "Trunk.yaml:2=8080"},
		{"Trunk.toml", "[build]\ndist = 1\n", "build.target", `error: Trunk.toml:2: "build.dist" is "1", and Trunk reads it as a string`},
		{"Trunk.toml", "[build]\ndist = 1979-05-27\n", "build.dist", `error: Trunk.toml:2: "build.dist" is "1979-05-27"`},
		{"Trunk.yaml", "build:\n  dist: 5\n", "build.dist", "Trunk.yaml:2=5"},
		{"Trunk.yaml", "build:\n  dist: ~\n", "build.dist", "Trunk.yaml:2=~"},
		{"Trunk.yaml", "dist: 5\n", "dist", `error: Trunk.yaml:1: "dist" is "5", and Trunk reads it as a string`},
		{"Trunk.yaml", "dist: yes\n", "dist", "Trunk.yaml:1=yes"},
		{"Trunk.yaml", "trunk_version: 1\n", "trunk_version", `error: Trunk.yaml:1: "trunk_version" is "1", and Trunk reads it as a semver requirement`},
		{"Trunk.yaml", "hooks:\n  - stage: build\n    command: 5\n", "hooks.0.command", "Trunk.yaml:3=5"},
		{"Trunk.yaml", "hooks:\n  - stage: build\n    command: x\n    linux:\n      command: 5\n", "hooks.0.command", `error: Trunk.yaml:5: "hooks.0.linux.command" is "5"`},
		{"Trunk.yaml", "build:\n  features: 5\n", "build.features", `error: Trunk.yaml:2: "build.features" is "5", and Trunk reads it as a string or a list of strings`},
		{"Trunk.yaml", "build:\n  features: [5]\n", "build.features", "Trunk.yaml:2=5"},
		{"Trunk.toml", "[build]\nfeatures = \"a,b\"\n", "build.features", "Trunk.toml:2=a,b"},
		{"Trunk.toml", "[build]\nfeatures = [1]\n", "build.features", `error: Trunk.toml:2: "build.features.0" is "1"`},
		{"Trunk.toml", "[serve]\naliases = \"x\"\n", "serve.port", `error: Trunk.toml:2: "serve.aliases" is "x", and Trunk reads it as a list`},
		{"Trunk.toml", "[serve]\nheaders = [\"x\"]\n", "serve.port", `error: Trunk.toml:2: "serve.headers" is a list, and Trunk reads it as a table of strings`},
		{"Trunk.toml", "[serve.headers]\nx = 1\n", "serve.port", `error: Trunk.toml:2: "serve.headers.x" is "1"`},
		{"Trunk.toml", "build = 1\n", "serve.port", `error: Trunk.toml:1: "build" is "1", and Trunk reads it as a table`},
		{"Trunk.toml", "[build]\nminify = \"sometimes\"\n", "serve.port", `error: Trunk.toml:2: "build.minify" is "sometimes", and Trunk reads it as one of never, on_release, always`},
		{"Trunk.toml", "[build]\nminify = \"on_release\"\n", "build.minify", "Trunk.toml:2=on_release"},
		{"Trunk.toml", "[serve]\naddresses = [\"fe80::1%eth0\"]\n", "serve.port", `error: Trunk.toml:2: "serve.addresses.0" is "fe80::1%eth0", and Trunk reads it as an IP address`},
		{"Trunk.toml", "[serve]\naddresses = [\"01.2.3.4\"]\n", "serve.port", `error: Trunk.toml:2: "serve.addresses.0" is "01.2.3.4"`},
		{"Trunk.toml", "[serve]\naddresses = [\"::ffff:1.2.3.4\", \"1.2.3.4\"]\n", "serve.addresses", "Trunk.toml:2=::ffff:1.2.3.4 Trunk.toml:2=1.2.3.4"},
		{"Trunk.toml", "[[proxies]]\nbackend = \"not a uri\"\n", "serve.port", `error: Trunk.toml:2: "proxies.0.backend" is "not a uri", and Trunk reads it as a URI`},
		{"Trunk.toml", "[[proxies]]\nbackend = \"\"\n", "serve.port", `error: Trunk.toml:2: "proxies.0.backend" is ""`},
		{"Trunk.toml", "[[proxies]]\nbackend = \"localhost:8080\"\n", "proxies.0.backend", "Trunk.toml:2~=localhost:8080"},
		{"Trunk.toml", "[[proxies]]\nbackend = \"https://a.b:443/x\"\n", "proxies.0.backend", "Trunk.toml:2=https://a.b:443/x"},
		{"Trunk.toml", "[[proxies]]\nrewrite = \"/x\"\n", "serve.port", `error: Trunk.toml:1: "proxies.0" sets no "backend", which Trunk's model requires, so it refuses the file`},
		{"Trunk.toml", "trunk_version = \">=1, <2\"\n", "trunk_version", "Trunk.toml:1~=>=1, <2"},
		{"Trunk.toml", "trunk_version = \"^0.22\"\n", "trunk_version", "Trunk.toml:1=^0.22"},
		{"Trunk.toml", "trunk_version = 1\n", "serve.port", `error: Trunk.toml:1: "trunk_version" is "1"`},
		{"Trunk.toml", "trunk_version = \"99999999999999999999\"\n", "trunk_version", `error: Trunk.toml:1: "trunk_version" is "99999999999999999999", and Trunk reads it as a semver requirement`},
		{"Trunk.toml", "trunk_version = \"1.2.99999999999999999999\"\n", "trunk_version", `error: Trunk.toml:1: "trunk_version" is "1.2.99999999999999999999"`},
		{"Trunk.json", `{"proxy": [{"backend": "http://a/"}], "proxies": [{"backend": "http://b/"}]}`, "serve.port", `error: Trunk.json:1 and Trunk.json:1 set "proxies" twice, as "proxies" and as its alias "proxy"`},
		{"Trunk.yaml", "serve:\n  aliases:\nbuild:\n", "serve.aliases", ""},
		{"Trunk.yaml", "{\"serve\": }\n", "serve.port", `no value: Trunk.yaml sets no "serve.port"`},
		{"Trunk.yaml", "serve: ~\n", "serve.port", `error: Trunk.yaml:1: "serve" is "~", and Trunk reads it as a table`},
		{"Trunk.yaml", "proxies:\n  - backend:\n", "serve.port", `error: Trunk.yaml:2: "proxies.0.backend" is ""`},
		{"Trunk.yaml", "proxies:\n  - backend: ~\n", "proxies.0.backend", "Trunk.yaml:2~=~"},
		{"Trunk.yaml", "serve:\n  addresses: [~]\n", "serve.port", `error: Trunk.yaml:2: "serve.addresses.0" is "~"`},
		{"Trunk.yaml", "build:\n  features:\n", "serve.port", `error: Trunk.yaml:2: "build.features" is ""`},
		{"Trunk.toml", "[unknown]\nx = 1\n[serve]\nport = 2\n", "serve.port", "Trunk.toml:4=2"},
	} {
		got := shown(ext.Extract(t, `{"framework": "trunk", "key": "`+c.key+`"}`, accepttest.File(c.name, c.file)))
		if !strings.HasPrefix(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%s %q: got %s, want %s...", c.name, c.file, got, c.want)
		}
	}
}

// A null in a setting Trunk reads as optional leaves it unset, as a
// missing key does: k09's proxy_ws, k10's proxy_backend, which then makes
// no entry of proxies, and k11's address and k12's clean.dist, which
// Trunk's migration then moves nothing from (trunk 0.22.3, the verify
// pass's pod). Planted breaks: trunkChecked keeping an optional null;
// migrateTrunk reading the root as the file wrote it.
func TestTrunkReadsAnOptionalNullAsUnset(t *testing.T) {
	for _, c := range []struct{ file, key, want string }{
		{`{"serve": {"proxy_ws": null}}`, "serve.proxy_ws", `no value: Trunk.json sets no "serve.proxy_ws"`},
		{`{"serve": {"proxy_backend": null}, "proxies": [{"backend": "http://a/"}]}`, "proxies.0.backend", "Trunk.json:1=http://a/"},
		{`{"serve": {"address": null, "addresses": ["127.0.0.1"]}}`, "serve.addresses", "Trunk.json:1=127.0.0.1"},
		{`{"clean": {"dist": null}, "dist": "top"}`, "dist", "Trunk.json:1=top"},
		{`{"dist": null}`, "dist", `no value: Trunk.json sets no "dist"`},
		{`{"tools": {"sass": null}}`, "tools.sass", `no value: Trunk.json sets no "tools.sass"`},
		{`{"hooks": [{"stage": "build", "command": "x", "linux": null}]}`, "hooks.0.linux.command", `no value: Trunk.json sets no "hooks.0.linux.command"`},
	} {
		got := shown(ext.Extract(t, `{"framework": "trunk", "key": "`+c.key+`"}`, accepttest.File("Trunk.json", c.file)))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %s: got %s, want %s...", c.file, c.key, got, c.want)
		}
	}
}

// A platform's file whose root is no table replaces the configuration,
// and the message says so rather than quote an empty key. Planted break:
// scalarText quoting the empty key.
func TestTauriScalarPlatformFileIsNamed(t *testing.T) {
	files := []wire.File{accepttest.File("tauri.conf.json", `{"identifier": "a"}`), accepttest.File("tauri.linux.conf.json", `"just a string"`)}
	got := shown(ext.Extract(t, `{"framework": "tauri", "platform": "linux", "key": "identifier"}`, files...))
	if !strings.HasPrefix(got, `no value: the configuration is a scalar at tauri.linux.conf.json:1, which holds no "identifier"`) {
		t.Errorf("got %s", got)
	}
}

// isIP takes the addresses trunk 0.22.3 loaded in a pod and refuses those
// it refused (~/.cache/errata-wave/i82f2-pod, cases i00 to i23): Go's
// netip and Rust's IpAddr agree on all of them but the zone. Planted
// break: the zone check dropped.
func TestTrunkAddressesAsBothParsersReadThem(t *testing.T) {
	loads := []string{"::ffff:1.2.3.4", "1::", "::", "ABCD::1", "1:2:3:4:5:6:1.2.3.4", "::1.2.3.4", "1:2:3:4:5:6:7::", "::2:3:4:5:6:7:8", "0:0:0:0:0:0:0:1", "0000:0:0:0:0:0:0:1", "255.255.255.255", "::FFFF:1.2.3.4", "1:2:3:4:5::1.2.3.4"}
	refuses := []string{"fe80::1%eth0", "01.2.3.4", "1.2.3", "::ffff:01.2.3.4", "1:2:3:4:5:6:7:8:9", "1::2::3", "00000::1", "256.1.1.1", "1.2.3.4 ", " 1.2.3.4", "1.2.3.04"}
	for _, a := range loads {
		if !isIP(a) {
			t.Errorf("%q: Trunk loads it and isIP refuses it", a)
		}
	}
	for _, a := range refuses {
		if isIP(a) {
			t.Errorf("%q: Trunk refuses it and isIP takes it", a)
		}
	}
}

// What the plugin reads as literal, trunk 0.22.3 read as written in a pod
// (cases s00 to s21 and u00 to u19): each requirement semverReq takes and
// each URI uriLiteral takes loaded. And isURI refuses the two URIs Trunk
// refused, an empty one and one holding a space. Planted breaks:
// semverReq taking a v or a list; uriLiteral taking a bare authority;
// isURI taking a space.
func TestTrunkLiteralSpellingsAreTrunks(t *testing.T) {
	for _, r := range []string{"1", "^1.2", "^1.2.3", "*", "=1.2.3", "~1", "^0.22", ">=0.22.0", "~1.2.3", "<2"} {
		if !semverReq.MatchString(r) {
			t.Errorf("requirement %q: Trunk loads it and the plugin marks it not literal", r)
		}
	}
	for _, r := range []string{"", "v1", "1.2.3.4", "01.2", ">=1, <2", "1.2.3-alpha"} {
		if semverReq.MatchString(r) {
			t.Errorf("requirement %q is literal, outside the plain forms", r)
		}
	}
	for _, u := range []string{"/foo", "http://a", "https://a.b-c.d:443/x/y_z.~-", "http://a/%zz", "http://a:99999/"} {
		if !uriLiteral.MatchString(u) || !isURI(u) {
			t.Errorf("URI %q: Trunk loads it and the plugin does not read it as written", u)
		}
	}
	for _, u := range []string{"", "http://a b"} {
		if isURI(u) {
			t.Errorf("URI %q: Trunk refuses it and isURI takes it", u)
		}
	}
	if uriLiteral.MatchString("localhost:8080") {
		t.Errorf("localhost:8080 is literal, outside the plain forms")
	}
}
