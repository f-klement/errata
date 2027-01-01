package gradle

import (
	"slices"
	"testing"
)

// Each spec the kind refuses, by its message. The planted breaks: where
// taken on an assignment's path, and a where key a dependency has no
// field of taken.
func TestSpecRefusals(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                            "path is required: what to read, such as dependencies.implementation with where: {group: com.google.guava}",
		`{"path": ""}`:                  "path is empty; write the path to read, such as dependencies.implementation or version",
		`{"path": "a..b"}`:              `path "a..b": column 3: a name is letters, digits, _ and -; write ["..."] for a key that holds another character`,
		`{"path": "android[0]"}`:        `path "android[0]" holds an index, and nothing Gradle declares is a list`,
		specOf("version", "group", "g"): `where names "group", and path "version" reads no dependency, library or plugin, which alone take where`,
		specOf("dependencies.api", "version", "1"):             `where names "version"; path "dependencies.api" takes where on group and name`,
		specOf("dependencies.api", "id", "x"):                  `where names "id"; path "dependencies.api" takes where on group and name`,
		specOf("plugins", "group", "g"):                        `where names "group"; path "plugins" takes where on id`,
		specOf("dependencies.api", "group", "a", "group", "b"): `where names "group" twice`,
	} {
		if got := ext.Refusal(t, spec); got != want {
			t.Errorf("%s: %q\nwant %q", spec, got, want)
		}
	}
}

// A path a script reads and a catalog does not, or the reverse, builds;
// each kind of file refuses the other's at extract.
func TestSpecBuildsForEitherFile(t *testing.T) {
	want(t, read(t, specOf("versions.guava"), files("build.gradle", "versions.guava = '1'\n")...), "build.gradle:1=1 (not literal)")
	want(t, read(t, specOf("version"), files("gradle/libs.versions.toml", "[versions]\na = \"1\"\n")...),
		"error: gradle/libs.versions.toml: in a version catalog the path is versions.<alias>, libraries or plugins, each with [*] or an alias after it")
	want(t, read(t, specOf("libraries", "group", "g"), files("build.gradle", "")...),
		`error: build.gradle: where names "group", and path "libraries" reads no dependency, library or plugin, which alone take where`)
	want(t, read(t, specOf("version"), files("pom.xml", "")...),
		"error: pom.xml: gradle reads a build or settings script, .gradle or .gradle.kts, or a version catalog, .toml")
}

// The selector each path makes, in a script and in a catalog. The planted
// breaks: extra not read as ext, and a dependency's field taken as a
// configuration.
func TestClassify(t *testing.T) {
	for _, c := range []struct {
		path    string
		catalog bool
		kind    selKind
		steps   int
		name    string
		field   string
	}{
		{"dependencies.implementation", false, selDependencies, 1, "implementation", "version"},
		{"dependencies[*].group", false, selDependencies, 1, "*", "group"},
		{"buildscript.dependencies.classpath.name", false, selDependencies, 2, "classpath", "name"},
		{"dependencies.constraints.api", false, selDependencies, 2, "api", "version"},
		{"dependencies", false, selAssign, 1, "", ""},
		{"plugins", false, selPlugins, 1, "", "version"},
		{"pluginManagement.plugins.id", false, selPlugins, 2, "", "id"},
		{"properties.kotlinVersion", false, selProperty, 0, "kotlinVersion", ""},
		{"properties.a.b", false, selAssign, 3, "", ""},
		{"extra.x", false, selAssign, 2, "", ""},
		{"versions.guava", true, selVersions, 0, "guava", ""},
		{"libraries", true, selLibraries, 0, "*", "version"},
		{"libraries.guava.group", true, selLibraries, 0, "guava", "group"},
		{"libraries.version", true, selLibraries, 0, "version", "version"},
		{"plugins[*].id", true, selCatalogPlugins, 0, "*", "id"},
	} {
		s, err := parseSpec([]byte(`{"path": "` + c.path + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		sel, err := s.classify(c.catalog)
		name := "*"
		if sel.name != nil {
			name = *sel.name
		}
		if c.name == "" {
			name = ""
		}
		if err != nil || sel.kind != c.kind || len(sel.path) != c.steps || name != c.name || sel.field != c.field {
			t.Errorf("%s: %+v %v", c.path, sel, err)
		}
		if c.path == "extra.x" && sel.path[0].Name != "ext" {
			t.Errorf("extra.x reads %v", sel.path)
		}
	}
	for _, p := range []string{"libraries.a.b.c", "versions", "versions.a.b", "android.x"} {
		s, _ := parseSpec([]byte(`{"path": "` + p + `"}`))
		if _, err := s.classify(true); err == nil {
			t.Errorf("%s: a catalog path", p)
		}
	}
}

// A build writes the spec back with where only when it names a key, and
// describes the searches of the settings scripts, gradle.properties, the
// catalog and the build scripts from the script up, and of buildSrc as a
// directory.
func TestBuildAndDescribe(t *testing.T) {
	b := ext.Build(t, specOf("plugins", "id", "x"))
	if string(b.Spec) != `{"path":"plugins","where":[{"key":"id","value":"x"}]}` {
		t.Errorf("spec %s", b.Spec)
	}
	if b = ext.Build(t, specOf("version")); string(b.Spec) != `{"path":"version"}` {
		t.Errorf("spec %s", b.Spec)
	}
	d := b.Description
	if !d.NotLiteral || len(d.Searches) != 1 || !d.Searches[0].Up || d.Searches[0].Dir != nil ||
		!slices.Equal(d.Searches[0].Names, []string{"settings.gradle", "settings.gradle.kts", "gradle.properties", "gradle/libs.versions.toml", "build.gradle", "build.gradle.kts"}) ||
		!slices.Equal(d.Searches[0].Dirs, []string{"buildSrc"}) {
		t.Errorf("description %+v", d)
	}
	if got := ext.Describe(t); got.Where != "file" || len(got.Fields) != 2 {
		t.Errorf("describe %+v", got)
	}
}
