package gradle

import (
	"bytes"
	"strings"
	"testing"
)

// The ticket's example: the version a dependency is declared with, read
// as written, from the catalog, and from gradle.properties.
func TestTicketExample(t *testing.T) {
	spec := specOf("dependencies.implementation", "group", "com.google.guava")
	want(t, read(t, spec, files("build.gradle.kts", "dependencies {\n  implementation(\"com.google.guava:guava:33.0.0-jre\")\n  implementation(\"org.x:y:1\")\n}\n")...),
		"build.gradle.kts:2=33.0.0-jre")
	want(t, read(t, spec, files(
		"app/build.gradle.kts", "dependencies {\n  implementation(libs.guava)\n}\n",
		"settings.gradle.kts", "include(\"app\")\n",
		"gradle/libs.versions.toml", "[versions]\nguava = \"33.1\"\n\n[libraries]\nguava = { module = \"com.google.guava:guava\", version.ref = \"guava\" }\n")...),
		"gradle/libs.versions.toml:2=33.1")
	want(t, read(t, spec, files(
		"build.gradle", "dependencies {\n  implementation \"com.google.guava:guava:$guavaVersion\"\n}\n",
		"settings.gradle", "",
		"gradle.properties", "# v\nguavaVersion=32.0\n")...),
		"gradle.properties:2=32.0")
}

// Main answers a describe request on stdout, and a request that is no
// JSON with status 2 and the reason on stderr, as the plugin's main does.
func TestMainAnswersOneRequest(t *testing.T) {
	var out, errs bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1, 3]}`), &out, &errs); code != 0 || !strings.Contains(out.String(), `"name":"gradle"`) {
		t.Errorf("describe: %d %s %s", code, out.String(), errs.String())
	}
	out.Reset()
	if code := Main(strings.NewReader("x"), &out, &errs); code != 2 || !strings.HasPrefix(errs.String(), "errata-ext-gradle: ") {
		t.Errorf("no JSON: %d %s", code, errs.String())
	}
}

// A reference to what the build does not declare is not literal: a
// Gradle property with no root, a catalog alias the catalog lacks.
func TestUndeclaredReferences(t *testing.T) {
	cat := []string{"settings.gradle", "", "gradle/libs.versions.toml", "[versions]\naa = \"1\"\n"}
	want(t, read(t, specOf("version"), files("build.gradle", "version = providers.gradleProperty('v').get()\n", "gradle.properties", "v=1\n")...),
		"build.gradle:1=providers.gradleProperty('v').get() (not literal)")
	want(t, read(t, specOf("dependencies.api"), files(append([]string{"build.gradle", "dependencies {\n  api libs.nope\n}\n"}, cat...)...)...),
		"build.gradle:2=libs.nope (not literal)")
	want(t, read(t, specOf("plugins"), files(append([]string{"build.gradle", "plugins {\n  alias(libs.plugins.nope)\n}\n"}, cat...)...)...),
		"build.gradle:2=libs.plugins.nope (not literal)")
	want(t, read(t, specOf("dependencies.api"), files(append([]string{"build.gradle", "dependencies {\n  api platform(libs.versions.aa)\n  api enforcedPlatform('g:a:1') { x = 1 }\n  api 1\n}\n"}, cat...)...)...),
		"build.gradle:2=platform(libs.versions.aa) (not literal)", "build.gradle:3=1 (not literal)")
}
