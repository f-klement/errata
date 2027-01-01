package gradle

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

const catalogText = `[versions]
guava = "33.0-jre"
kotlin_gradle = { strictly = "2.2.0" }

[libraries]
guava = { module = "com.google.guava:guava", version.ref = "guava" }
junit = "org.junit:junit:4.13"
lang = { group = "org.apache", name = "commons-lang3", version = "3.14" }
bom = { module = "org.x:bom" }
missing = { module = "org.x:y", version.ref = "none" }

[libraries.rich]
module = "org.x:rich"
version = { prefer = "1.0" }

[plugins]
spotless = "com.diffplug.spotless:6.25.0"
kgp = { id = "org.jetbrains.kotlin.jvm", version.ref = "kotlin_gradle" }
`

// A catalog's versions, libraries and plugins by alias or where, each
// field, with each version where it is written. The planted breaks:
// version.ref not followed, an alias matched as written and not as its
// accessor, and a rich version read as literal.
func TestCatalogFile(t *testing.T) {
	f := files("gradle/libs.versions.toml", catalogText)
	for _, c := range []struct {
		spec string
		want []string
	}{
		{specOf("versions.guava"), []string{"gradle/libs.versions.toml:2=33.0-jre"}},
		{specOf("versions.kotlin-gradle"), []string{"gradle/libs.versions.toml:3={strictly} (not literal)"}},
		{specOf("libraries", "group", "com.google.guava"), []string{"gradle/libs.versions.toml:2=33.0-jre"}},
		{specOf("libraries[*].name", "group", "org.x"), []string{"gradle/libs.versions.toml:9=bom", "gradle/libs.versions.toml:10=y", "gradle/libs.versions.toml:13=rich"}},
		{specOf("libraries"), []string{"gradle/libs.versions.toml:2=33.0-jre", "gradle/libs.versions.toml:7=4.13", "gradle/libs.versions.toml:8=3.14",
			"gradle/libs.versions.toml:10=none (not literal)", "gradle/libs.versions.toml:14={prefer} (not literal)"}},
		{specOf("libraries.lang.name"), []string{"gradle/libs.versions.toml:8=commons-lang3"}},
		{specOf("plugins"), []string{"gradle/libs.versions.toml:17=6.25.0", "gradle/libs.versions.toml:3={strictly} (not literal)"}},
		{specOf("plugins.spotless.id"), []string{"gradle/libs.versions.toml:17=com.diffplug.spotless"}},
		{specOf("plugins", "id", "org.jetbrains.kotlin.jvm"), []string{"gradle/libs.versions.toml:3={strictly} (not literal)"}},
		{specOf("versions.nope"), []string{"no value: nothing in gradle/libs.versions.toml is versions.nope"}},
	} {
		want(t, read(t, c.spec, f...), c.want...)
	}
}

// A catalog TOML or Gradle refuses is refused at its line. The planted
// break: two aliases of one accessor taken.
func TestCatalogRefusals(t *testing.T) {
	for data, msg := range map[string]string{
		"[versions]\na-b = \"1\"\na_b = \"2\"\n":                     `error: c.toml:3: "a-b" and "a_b" are one alias, libs.a.b, which Gradle refuses`,
		"[versions]\na = \"1\"\na = \"2\"\n":                         `error: c.toml: line 3: "a" is already defined`,
		"[versions]\n[versions]\n":                                   `error: c.toml: line 2: "versions" is already defined`,
		"[[versions]]\n":                                             "error: c.toml: line 1: an array of tables, which no table of a version catalog holds",
		"[libraries]\na = { module = \"x:y\" }\na.version = \"1\"\n": `error: c.toml: line 3: "a" is already defined`,
		"[versions\n":                                                "error: c.toml: line 1: ...",
	} {
		want(t, read(t, specOf("versions.a"), files("c.toml", data)...), msg)
	}
	want(t, read(t, specOf("versions.aa"), files("c.toml", "[versions]\naa.b = \"1\"\naa.c = \"2\"\nxx = [1, 2]\n")...),
		"c.toml:2={b, c} (not literal)")
}

// A reply holds at most wire.MaxValues values, and their text at most the
// request's max_bytes, or it is an error naming where it passed the
// bound. The planted breaks: each bound not checked.
func TestBounds(t *testing.T) {
	o := &out{s: spec{path: "version"}, maxBytes: 1 << 20, values: make([]wire.Value, wire.MaxValues)}
	if err := o.add(val{s: "1", file: "build.gradle", line: 7}, true); err == nil ||
		err.Error() != "build.gradle:7: the files hold more than "+strconv.Itoa(wire.MaxValues)+" values, the limit; narrow path or where" {
		t.Errorf("a value past the limit: %v", err)
	}
	if err := (&out{s: spec{path: "version"}, maxBytes: 1 << 20, values: make([]wire.Value, wire.MaxValues-1)}).add(val{s: "1"}, true); err != nil {
		t.Errorf("the last value: %v", err)
	}
	want(t, cells(ext.Within(25).Extract(t, specOf("version"), files("build.gradle", "version = '123456'\nversion = '123456'\n")...)),
		"error: build.gradle:2: the values' text passes the request's max_bytes, the most errata takes of a reply's values in all; narrow path or where, or raise max_bytes")
	want(t, cells(ext.Within(26).Extract(t, specOf("version"), files("build.gradle", "version = '123456'\nversion = '123456'\n")...)),
		"build.gradle:1=123456", "build.gradle:2=123456")
	where := specOf("dependencies.api", "group", "g")
	data := files("build.gradle", "dependencies {\n  api 'g:a:1'\n}\n")
	want(t, cells(ext.Within(int64(1+len("dependencies.api")+len(`group = "g"`))).Extract(t, where, data...)), "build.gradle:2=1")
	want(t, cells(ext.Within(int64(len("dependencies.api")+len(`group = "g"`))).Extract(t, where, data...)), "error: build.gradle:2: ...")
	if r := ext.Extract(t, specOf("version")); r.Values == nil || len(r.Values) != 0 {
		t.Errorf("no files: %+v", r)
	}
}

// An alias Gradle 9.9.4 refuses is refused at its line, and one it takes
// is read. Each row is what Gradle did with a catalog of that one alias,
// run in a pod: it failed to configure (refused) or configured. The
// planted breaks: each of aliasRefusal's cases dropped, and each widened
// to every table.
func TestCatalogAliases(t *testing.T) {
	value := map[string]string{"versions": `"1"`, "libraries": `"a:b:2"`, "plugins": `"a.b:1"`}
	refused := map[string][]string{
		"versions":  {"x", "Guava", "class", "class-x", "x-class"},
		"libraries": {"x", "Guava", "bundles-foo", "versions-foo", "versions_foo", "versions", "bundles", "plugins-foo", "extensions", "convention", "class", "class-x", "x-class"},
		"plugins":   {"x", "Guava", "extensions", "convention", "class", "class-x", "x-class"},
	}
	taken := map[string][]string{
		"versions":  {"xx", "aB", "a1", "a_b", "a-", "classic", "a-myclass", "bundles-foo", "versions-foo", "plugins-foo", "extensions", "convention", "extensions-x", "convention-x"},
		"libraries": {"xx", "aB", "a1", "a_b", "a-", "a--b", "extensions-x", "convention-x", "classic", "myclass", "a-classic", "aClass"},
		"plugins":   {"xx", "aB", "a1", "a_b", "a-", "a-classic", "bundles-foo", "versions-foo", "plugins-foo", "extensions-x", "convention-x"},
	}
	for table, aliases := range refused {
		for _, a := range aliases {
			got := read(t, specOf(table+"[*]"), files("c.toml", "["+table+"]\n"+a+" = "+value[table]+"\n")...)
			if len(got) != 1 || !strings.HasPrefix(got[0], "error: c.toml:2: the "+table+" alias "+strconv.Quote(a)+" ") {
				t.Errorf("%s %s: got %q, want a refusal", table, a, got)
			}
		}
	}
	for table, aliases := range taken {
		for _, a := range aliases {
			if got := read(t, specOf(table+"[*]"), files("c.toml", "["+table+"]\n"+a+" = "+value[table]+"\n")...); len(got) != 1 || strings.HasPrefix(got[0], "error") {
				t.Errorf("%s %s: got %q, want a value", table, a, got)
			}
		}
	}
	want(t, read(t, specOf("libraries[*]"), files("c.toml", "[libraries]\nversions-foo = \"a:b:2\"\n")...),
		`error: c.toml:2: the libraries alias "versions-foo" starts with versions, which Gradle refuses`)
	want(t, read(t, specOf("versions[*]"), files("c.toml", "[versions]\nGuava = \"1\"\n")...),
		`error: c.toml:2: the versions alias "Guava" does not match [a-z]([a-zA-Z0-9_.\-])+, which Gradle refuses`)
}
