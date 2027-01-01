package gradle

import (
	"slices"
	"strconv"
	"testing"
)

// Rows of verify 1 and fix 2, judged by the allowlist: a plugin outside
// Gradle's core set, by the project's plugins { }, apply plugin: or a
// script above it, a script apply from: applies, and a class or a
// function errata does not read are all statements off the list, so the
// values of the project are not literal. A core plugin in plugins { }
// changes nothing; a core apply plugin:, a cross project block, apply
// false and the like are off the list too, so those controls lose their
// literal (a cost). Each case is a build Gradle 9.9.4 evaluated in a pod,
// with what it printed in gradle. The planted breaks: the core set taken
// for every id, and a script above not checked.
func TestForeignCode(t *testing.T) {
	const settings, props = "include 'app'\n", "x=1\n"
	deps := specOf("dependencies.implementation")
	for _, c := range []struct {
		name, gradle string
		spec         string
		files        []string
		want         string
	}{
		{"V1 parent's cross block", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "subprojects { apply plugin: 'conv' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V1b own plugins", "9", specOf("version"), []string{"app/build.gradle", "plugins { id 'conv' }\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:2=x (not literal)"},
		{"V1c root's own plugin", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "plugins { id 'convroot' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V1d late plugin set", "9", specOf("version"), []string{"app/build.gradle", "version = '1'\n",
			"build.gradle", "subprojects { apply plugin: 'convv' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=1 (not literal)"},
		{"V25 included build", "9", specOf("version"), []string{"app/build.gradle", "plugins { id 'conv' }\nversion = x\n",
			"settings.gradle", "pluginManagement { includeBuild('build-logic') }\n" + settings, "gradle.properties", props},
			"app/build.gradle:2=x (not literal)"},
		{"V2b buildSrc class", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "subprojects { Helpers.setup(it) }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"W1 portal plugin", "1", specOf("version"), []string{"app/build.gradle", "plugins { id 'com.github.ben-manes.versions' version '0.52.0' }\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:2=x (not literal)"},
		{"W12 settings plugin", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"settings.gradle", "plugins { id 'org.gradle.toolchains.foojay-resolver-convention' version '1.0.0' }\n" + settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"W2 core plugin", "1", specOf("version"), []string{"app/build.gradle", "plugins { id 'java' }\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"gradle.properties:1=1"},
		{"W3 core apply", "1", specOf("version"), []string{"app/build.gradle", "apply plugin: 'base'\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:2=x (not literal)"},
		{"W16 core in a cross block", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "plugins { id 'base' }\nsubprojects { apply plugin: 'java' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"W7 apply false", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "plugins { id 'com.github.ben-manes.versions' version '0.52.0' apply false }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"W17 known class", "1", specOf("version"), []string{"app/build.gradle", "plugins { id 'java' }\njava { toolchain { languageVersion = JavaLanguageVersion.of(21) } }\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:3=x (not literal)"},
		{"W15 annotation", "1", specOf("version"), []string{"app/build.gradle.kts", "val x: String by project\n@Suppress(\"UNUSED_VARIABLE\")\nval y = 1\nversion = x\n",
			"settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props},
			"app/build.gradle.kts:4=x (not literal)"},
		{"W4 set after the plugin", "g:n:5", deps, []string{"app/build.gradle", "plugins { id 'conv' }\next.x = '5'\nconfigurations { implementation }\ndependencies {\n  implementation \"g:n:$x\"\n}\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:5=\"g:n:$x\" (not literal)"},
		{"W18 own set beside a plugin", "1", specOf("version"), []string{"app/build.gradle", "plugins { id 'conv' }\nversion = '1'\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:2=1 (not literal)"},
		{"V5 own apply from", "9", specOf("version"), []string{"app/build.gradle", "apply from: 'v.gradle'\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:2=x (not literal)"},
		{"W5 set before apply from", "g:n:9", deps, []string{"app/build.gradle", "ext.x = '5'\napply from: 'v.gradle'\nconfigurations { implementation }\ndependencies {\n  implementation \"g:n:$x\"\n}\n",
			"settings.gradle", settings, "gradle.properties", props},
			`app/build.gradle:5="g:n:$x" (not literal)`},
		{"W6 set after apply from", "g:n:5", deps, []string{"app/build.gradle", "apply from: 'v.gradle'\next.x = '5'\nconfigurations { implementation }\ndependencies {\n  implementation \"g:n:$x\"\n}\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:5=\"g:n:$x\" (not literal)"},
		{"W9 own function", "9", specOf("version"), []string{"app/build.gradle", "def s() { ext.x = '9' }\ns()\nversion = x\n",
			"settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:3=x (not literal)"},
	} {
		t.Run(c.name, func(t *testing.T) { want(t, read(t, c.spec, files(c.files...)...), c.want) })
	}
}

// A plugin outside the core set puts the script off the allowlist, so a
// set it does not reach, android { }, is not literal either: the owner's
// allowlist (2026-12-31) replaces the scope of 2026-12-26, which kept such
// sets literal. The planted break: a script with a statement off the list
// taken for one on it.
func TestForeignCodeScope(t *testing.T) {
	want(t, read(t, specOf("android.compileSdk"), files("app/build.gradle", "plugins { id 'conv' }\nandroid {\n  compileSdk = 34\n}\n",
		"settings.gradle", "include 'app'\n")...), "app/build.gradle:3=34 (not literal)")
}

// The core set is Gradle 9.9.4's, by either name; anything else is not.
func TestCorePlugin(t *testing.T) {
	for id, core := range map[string]bool{
		"java": true, "org.gradle.java": true, "maven-publish": true, "jvm-toolchain-management": true,
		"org.gradle.toolchains.foojay-resolver-convention": false, "kotlin-dsl": false, "conv": false,
		"org.jetbrains.kotlin.jvm": false, "": false,
	} {
		if got := corePlugin(stringTok([]byte(id))); got != core {
			t.Errorf("%q: core %v, want %v", id, got, core)
		}
	}
	if corePlugin(stringTok([]byte("$java"))) {
		t.Error("a template is core")
	}
}

// A build with no settings script has its root in the script's own
// directory, so a buildSrc directory there makes the build's values not
// literal, and without one the read stays literal. The planted break: only
// a rooted build's buildSrc looked for.
func TestBuildSrcUnrooted(t *testing.T) {
	// A root project's own settings script reaches it, and a script above
	// the root reaches none of the build's projects.
	want(t, read(t, specOf("version"), files("build.gradle", "version = x\n", "settings.gradle", "plugins { id 'conv' version '1' }\n", "gradle.properties", "x=1\n")...),
		"build.gradle:1=x (not literal)")
	want(t, read(t, specOf("version"), files("sub/build.gradle", "version = x\n", "sub/settings.gradle", "", "sub/gradle.properties", "x=1\n", "build.gradle", "allprojects { }\n")...),
		"sub/gradle.properties:1=1")
	props := []string{"sub/build.gradle", "version = x\n", "sub/gradle.properties", "x=1\n"}
	want(t, read(t, specOf("version"), files(props...)...), "sub/gradle.properties:1=1")
	want(t, read(t, specOf("version"), files(append(props, "sub/buildSrc/build.gradle.kts", "")...)...), "sub/build.gradle:1=x (not literal)")
}

// Rows of fix 3, judged by the allowlist: every form verify 2 found errata
// reading as literal, apply { }, pluginManager.apply, apply to:, a static
// import of a buildSrc class and a Kotlin function of buildSrc, is a
// statement off the list, and so are the controls fix 3 kept literal, a
// core apply { plugin } and known imports (a cost). Each row is a build
// Gradle 9.9.4 evaluated in a pod, with what it printed in gradle; a row
// whose name ends in n has no buildSrc. The planted break:
// any statement of these shapes taken for one on the list.
func TestForeignCodeForms(t *testing.T) {
	const settings, props, nl = "include 'app'\n", "x=1\n", "app/build.gradle:1=x (not literal)"
	bs := []string{"buildSrc/build.gradle", "plugins { id 'groovy-gradle-plugin' }\n"}
	app := func(script string, more ...string) []string {
		return append([]string{"app/build.gradle", script, "settings.gradle", settings, "gradle.properties", props}, more...)
	}
	root := func(script string, more ...string) []string {
		return append(app("version = x\n", "build.gradle", script), more...)
	}
	for _, c := range []struct {
		name, gradle string
		files        []string
		want         string
	}{
		{"X1 apply { from }", "9", app("apply { from 'v.gradle' }\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"X8 Kotlin apply { from }", "9", []string{"app/build.gradle.kts", "apply { from(\"v.gradle\") }\nval x: String by project\nversion = x\n",
			"settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props}, "app/build.gradle.kts:3=x (not literal)"},
		{"X2 apply { plugin }", "9", root("subprojects { apply { plugin 'conv' } }\n", bs...), nl},
		{"X2n apply { plugin }", "9", root("subprojects { apply { plugin 'conv' } }\n"), nl},
		{"X3 pluginManager.apply 'conv'", "9", app("pluginManager.apply 'conv'\nversion = x\n", bs...), "app/build.gradle:2=x (not literal)"},
		{"X3n pluginManager.apply 'conv'", "9", app("pluginManager.apply 'conv'\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"X4 plugins.apply 'conv'", "9", root("subprojects { plugins.apply 'conv' }\n", bs...), nl},
		{"X4n plugins.apply 'conv'", "9", root("subprojects { plugins.apply 'conv' }\n"), nl},
		{"X5 static import", "9", root("import static Helpers.setup\n\nsubprojects { setup(it) }\n", bs...), nl},
		{"X5n static import", "9", root("import static Helpers.setup\n\nsubprojects { setup(it) }\n"), nl},
		{"X5b static import *", "9", root("import static Helpers.*\n\nsubprojects { setup(it) }\n", bs...), nl},
		{"X5bn static import *", "9", root("import static Helpers.*\n\nsubprojects { setup(it) }\n"), nl},
		{"X5c own static import", "9", app("import static Helpers.*\n\nsetup(project)\nversion = x\n", bs...), "app/build.gradle:4=x (not literal)"},
		{"X5cn own static import", "9", app("import static Helpers.*\n\nsetup(project)\nversion = x\n"), "app/build.gradle:4=x (not literal)"},
		{"X6 Kotlin buildSrc function", "9", []string{"app/build.gradle", "version = x\n", "build.gradle.kts", "subprojects { setupX() }\n",
			"settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props, "buildSrc/build.gradle.kts", "plugins { `kotlin-dsl` }\nrepositories { mavenCentral() }\n"}, nl},
		{"X7 settings apply from", "9", []string{"app/build.gradle", "version = x\n", "settings.gradle", settings + "apply from: 'common.settings.gradle'\n",
			"gradle.properties", props}, nl},
		{"X9 apply plugin to", "9", root("apply plugin: 'conv', to: project(':app')\n", bs...), nl},
		{"X9b apply to:, plugin:", "9", root("apply to: project(':app'), plugin: 'conv'\n"), nl},
		{"X9c core apply to:, plugin:", "1", root("project.apply to: project(':app'), plugin: 'java'\n"), "app/build.gradle:1=x (not literal)"},
		{"X11 allprojects apply from", "9", root("allprojects { apply from: rootProject.file('v.gradle') }\n"), nl},
		{"X10 apply { plugin 'java' }", "1", app("apply { plugin 'java' }\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"C1 core command form", "1", app("pluginManager.apply 'java'\nplugins.apply 'base'\nversion = x\n"), "app/build.gradle:3=x (not literal)"},
		{"C2 known imports", "1", app("import java.util.Properties\nimport org.gradle.api.JavaVersion\nimport static java.lang.Math.max\n\nversion = x\n"), "app/build.gradle:5=x (not literal)"},
		{"C3 Kotlin scope apply", "1", []string{"app/build.gradle.kts", "val x: String by project\nval s = StringBuilder().apply { append(\"a\") }\nversion = x\n",
			"settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props}, "app/build.gradle.kts:3=x (not literal)"},
		{"B1 buildSrc below the root", "1", app("version = x\n", "app/buildSrc/build.gradle", "plugins { id 'groovy-gradle-plugin' }\n"), "gradle.properties:1=1"},
	} {
		t.Run(c.name, func(t *testing.T) { want(t, read(t, specOf("version"), files(c.files...)...), c.want) })
	}
}

// A settings script off the allowlist may make libs another catalog, so a
// catalog library is then read as written: a script it applies, an import,
// and a script that does not lex. Beside a settings script on the list
// the catalog's version is read. The planted breaks: the settings scripts
// not checked, and a script that does not lex taken for one on the list.
func TestCatalogBesideSettingsCode(t *testing.T) {
	cat := []string{"gradle/libs.versions.toml", "[versions]\nguava = \"33.0\"\n[libraries]\nguava = { module = \"com.google.guava:guava\", version.ref = \"guava\" }\n"}
	build := []string{"app/build.gradle", "dependencies {\n  implementation libs.guava\n}\n"}
	for settings, got := range map[string]string{
		"include 'app'\n": "gradle/libs.versions.toml:2=33.0",
		"apply from: 'cat.gradle'\ninclude 'app'\n": "app/build.gradle:2=libs.guava (not literal)",
		"import acme.Cat\ninclude 'app'\n":          "app/build.gradle:2=libs.guava (not literal)",
		"include 'app'\nx = 'unclosed\n":            "app/build.gradle:2=libs.guava (not literal)",
	} {
		fs := append(append(slices.Clone(build), "settings.gradle", settings), cat...)
		want(t, read(t, specOf("dependencies.implementation"), files(fs...)...), got)
	}
}

// A script below the root's buildSrc is of buildSrc's build, which the
// outer gradle.properties does not reach; a directory whose name only
// starts with buildSrc is a project of the outer build, which it does.
// The planted breaks: a script below buildSrc read with the outer root,
// and any directory that starts with buildSrc taken for it.
func TestBuildSrcRoot(t *testing.T) {
	outer := []string{"settings.gradle", "include 'buildSrcX'\n", "gradle.properties", "x=1\n"}
	want(t, read(t, specOf("version"), files(append([]string{"buildSrc/sub/build.gradle", "version = x\n"}, outer...)...)...),
		"buildSrc/sub/build.gradle:1=x (not literal)")
	want(t, read(t, specOf("version"), files(append([]string{"buildSrcX/build.gradle", "version = x\n"}, outer...)...)...),
		"gradle.properties:1=1")
}

// Rows of fix 4, judged by the allowlist: apply { } on a closure's
// parameter, apply given a map, the project's own ext sets that are no
// plain assignment, a classpath jar, an apply false request and a
// settings plugin are all statements off the list, so every value verify 3
// found wrong is not literal; so are its controls with such a statement
// (a cost). A script of buildSrc is of its own build, whose root is
// buildSrc (BS2, literal). Each row is a build Gradle 9.9.4 evaluated in
// a pod, with what it printed in gradle. The planted breaks: a statement
// off the list taken for one on it, and buildSrc read with the outer root.
func TestForeignCodeVerify3(t *testing.T) {
	const settings, props, nl = "include 'app'\n", "x=1\n", "app/build.gradle:1=x (not literal)"
	kts := func(script string, more ...string) []string {
		return append([]string{"app/build.gradle.kts", script, "settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props}, more...)
	}
	app := func(script string, more ...string) []string {
		return append([]string{"app/build.gradle", script, "settings.gradle", settings, "gradle.properties", props}, more...)
	}
	root := func(script string) []string { return app("version = x\n", "build.gradle", script) }
	byProject := "val x: String by project\nversion = x\n"
	cat := []string{"gradle/libs.versions.toml", "[versions]\nguava = \"33.0\"\n[libraries]\nguava = { module = \"com.google.guava:guava\", version.ref = \"guava\" }\n"}
	catApp := "plugins { id 'java' }\ndependencies { implementation libs.guava }\n"
	catSettings := "pluginManagement { includeBuild 'build-logic' }\nplugins { id 'conv-cat' }\nrootProject.name = 'CAT1'\ninclude 'app'\n"
	bsOuter := []string{"settings.gradle", settings, "gradle.properties", props}
	ktRoot := "plugins { id(\"conv\") apply false }\nproject(\":app\") { setupX() }\n"
	ktSettings := "pluginManagement { includeBuild(\"build-logic\") }\ninclude(\"app\", \"app2\")\n"
	for _, c := range []struct {
		name, gradle, spec string
		files              []string
		want               string
	}{
		{"A10 it.apply { plugin }", "9", "version", root("subprojects { it.apply { plugin 'conv' } }\n"), nl},
		{"A10b p.apply { plugin }", "9", "version", root("subprojects { p -> p.apply { plugin 'conv' } }\n"), nl},
		{"A10c it.apply { from }", "9", "version", root("subprojects { it.apply { from rootProject.file('v.gradle') } }\n"), nl},
		{"A6 Kotlin apply(mapOf(from))", "9", "version", kts("apply(mapOf(\"from\" to \"v.gradle\"))\n" + byProject), "app/build.gradle.kts:3=x (not literal)"},
		{"A6b Kotlin apply(mapOf(plugin))", "9", "version", kts("apply(mapOf(\"plugin\" to \"conv\"))\n" + byProject), "app/build.gradle.kts:3=x (not literal)"},
		{"A7 apply([plugin])", "9", "version", app("apply([plugin: 'conv'])\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"A7b apply([from])", "9", "version", app("apply([from: 'v.gradle'])\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"A7c apply(m)", "9", "version", app("def m = [plugin: 'conv']\napply(m)\nversion = x\n"), "app/build.gradle:3=x (not literal)"},
		{"A7k apply(plugin: 'java')", "1", "version", app("apply(plugin: 'java')\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8d setProperty", "9", "version", app("setProperty('x', '9')\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8m project.setProperty", "9", "version", app("project.setProperty('x', '9')\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8g extraProperties.set", "9", "version", app("extensions.extraProperties.set('x', '9')\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8j Kotlin extraProperties[]", "9", "version", kts("extensions.extraProperties[\"x\"] = \"9\"\n" + byProject), "app/build.gradle.kts:3=x (not literal)"},
		{"B8l Kotlin the<ExtraPropertiesExtension>()", "9", "version", kts("the<ExtraPropertiesExtension>()[\"x\"] = \"9\"\n" + byProject), "app/build.gradle.kts:3=x (not literal)"},
		{"B8a buildscript ext", "9", "version", app("buildscript { ext.x = '9' }\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8e x =", "9", "version", app("x = '9'\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8n ext.set", "9", "version", app("ext.set('x', '9')\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"B8o ext[]", "9", "version", app("ext['x'] = '9'\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"I4 app, apply false and a cross block", "9", "version", []string{"app/build.gradle", "version = x\n", "build.gradle.kts", ktRoot,
			"settings.gradle.kts", ktSettings, "gradle.properties", props}, nl},
		{"I4 app2, its own call", "9", "version", []string{"app2/build.gradle.kts", "setupX()\n" + byProject, "build.gradle.kts", ktRoot,
			"settings.gradle.kts", ktSettings, "gradle.properties", props}, "app2/build.gradle.kts:3=x (not literal)"},
		{"I6 buildscript classpath", "9", "version", []string{"app/build.gradle", "version = x\n", "build.gradle.kts",
			"buildscript { dependencies { classpath(files(\"lib/build/libs/lib.jar\")) } }\nproject(\":app\") { setupX() }\n",
			"settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props}, nl},
		{"G1 Groovy apply false", "1", "version", []string{"app/build.gradle", "version = x\n", "build.gradle", "plugins { id 'conv' apply false }\n",
			"settings.gradle", "pluginManagement { includeBuild 'build-logic' }\n" + settings, "gradle.properties", props}, "app/build.gradle:1=x (not literal)"},
		{"CAT1 settings plugin adds to libs", "99.0", "dependencies.implementation", append([]string{"app/build.gradle", catApp, "settings.gradle", catSettings}, cat...),
			"app/build.gradle:2=libs.guava (not literal)"},
		{"CAT3 settings plugin swaps libs", "99.0", "dependencies.implementation", append([]string{"app/build.gradle", catApp, "settings.gradle", catSettings}, cat...),
			"app/build.gradle:2=libs.guava (not literal)"},
		{"BS1 buildSrc, outer property", "null", "version", append([]string{"buildSrc/build.gradle", "version = findProperty('x')\n"}, bsOuter...),
			"buildSrc/build.gradle:1=findProperty('x') (not literal)"},
		{"BS2 buildSrc, its own property", "2", "version", append([]string{"buildSrc/build.gradle", "version = x\n", "buildSrc/gradle.properties", "x=2\n"}, bsOuter...),
			"buildSrc/gradle.properties:1=2"},
	} {
		t.Run(c.name, func(t *testing.T) { want(t, read(t, specOf(c.spec), files(c.files...)...), c.want) })
	}
}

// Rows of fix 5, judged by the allowlist: every reach of the ext object
// but ext.x = v and ext { }, every bean setter, and every classpath jar is
// a statement off the list, so each value verify 4 found wrong is not
// literal, and so are its controls that read ext otherwise (a cost). S8,
// a task's setDescription, stays the cost it was. Each row is a build
// Gradle 9.9.4 evaluated in a pod, with what it printed in gradle. The
// planted break: a statement off the list taken for one on it.
func TestForeignCodeVerify4(t *testing.T) {
	const props = "x=1\n"
	app := func(script string, more ...string) []string {
		return append([]string{"app/build.gradle", script, "settings.gradle", "include 'app'\n", "gradle.properties", props}, more...)
	}
	kts := func(script string, more ...string) []string {
		return append([]string{"app/build.gradle.kts", script, "settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props}, more...)
	}
	by := "val x: String by project\nversion = x\n"
	gl := func(n int) string { return "app/build.gradle:" + strconv.Itoa(n) + "=x (not literal)" }
	kl := func(n int) string { return "app/build.gradle.kts:" + strconv.Itoa(n) + "=x (not literal)" }
	lit := "gradle.properties:1=1"
	ktApp := "setupX()\n" + by
	inc := "pluginManagement { includeBuild 'build-logic' }\n"
	for _, c := range []struct {
		name, gradle, spec string
		files              []string
		want               string
	}{
		{"E4 getByName('ext').set", "9", "version", app("extensions.getByName('ext').set('x', '9')\nversion = x\n"), gl(2)},
		{"E4b getByName('ext').x", "9", "version", app("extensions.getByName('ext').x = '9'\nversion = x\n"), gl(2)},
		{"E9 getExtensions()", "9", "version", app("project.getExtensions().getByName('ext').set('x', '9')\nversion = x\n"), gl(2)},
		{"E5 ext.with", "9", "version", app("ext.with { x = '9' }\nversion = x\n"), gl(2)},
		{"E7 Kotlin extra.apply", "9", "version", kts("extra.apply { set(\"x\", \"9\") }\n" + by), kl(3)},
		{"E8 ext.properties is a copy", "1", "version", app("ext.properties.put('x', '9')\nversion = x\n"), "app/build.gradle:2=x (not literal)"},
		{"N1 def e = ext", "9", "version", app("def e = ext\ne.x = '9'\nversion = x\n"), gl(3)},
		{"N2 ext.tap", "9", "version", app("ext.tap { x = '9' }\nversion = x\n"), gl(2)},
		{"N3 Kotlin extra.also", "9", "version", kts("extra.also { it[\"x\"] = \"9\" }\n" + by), kl(3)},
		{"N4 Kotlin val e = extra", "9", "version", kts("val e = extra\ne[\"x\"] = \"9\"\n" + by), kl(4)},
		{"N5 Kotlin findByType", "9", "version", kts("extensions.findByType(ExtraPropertiesExtension::class.java)!!.set(\"x\", \"9\")\n" + by), kl(3)},
		{"N6 findByName('ext')", "9", "version", app("extensions.findByName('ext').x = '9'\nversion = x\n"), gl(2)},
		{"N9 [ext].each", "9", "version", app("[ext].each { it.x = '9' }\nversion = x\n"), gl(2)},
		{"N10 Kotlin with(extra)", "9", "version", kts("with(extra) { set(\"x\", \"9\") }\n" + by), kl(3)},
		{"N7 named sets of other names", "1", "version", app("ext['y'] = '9'\next.z = '8'\nversion = x\n"), "app/build.gradle:3=x (not literal)"},
		{"N8 Kotlin val y by extra(9)", "1", "version", kts("val y by extra(\"9\")\n" + by), lit},
		{"V3 setVersion", "9", "version", app("version = '1'\nsetVersion('9')\n"), "app/build.gradle:1=1 (not literal)"},
		{"V10 project.setVersion", "9", "version", app("version = '1'\nproject.setVersion('9')\n"), "app/build.gradle:1=1 (not literal)"},
		{"V11 Kotlin setVersion", "9", "version", kts("version = \"1\"\nsetVersion(\"9\")\n"), "app/build.gradle.kts:1=1 (not literal)"},
		{"S2 setGroup", "g9", "group", app("group = 'g1'\nsetGroup('g9')\n"), "app/build.gradle:1=g1 (not literal)"},
		{"S3 setDescription", "d9", "description", app("description = 'd1'\nsetDescription('d9')\n"), "app/build.gradle:1=d1 (not literal)"},
		{"S4 Kotlin project.setGroup", "g9", "group", kts("group = \"g1\"\nproject.setGroup(\"g9\")\n"), "app/build.gradle.kts:1=g1 (not literal)"},
		{"S7 setStatus", "milestone", "status", app("status = 'release'\nsetStatus('milestone')\n"), "app/build.gradle:1=release (not literal)"},
		{"S8 a task's setDescription", "d1", "description", app("description = 'd1'\ntasks.register('t') { setDescription('task') }\n"), "app/build.gradle:1=d1 (not literal)"},
		{"S5 parent's late it.setVersion", "9", "version", app("version = x\n", "build.gradle", "subprojects { afterEvaluate { it.setVersion('9') } }\n"), "app/build.gradle:1=x (not literal)"},
		{"M1 Groovy root apply false, Kotlin app", "9", "version", []string{"app/build.gradle.kts", ktApp, "build.gradle", "plugins { id 'conv' apply false }\n",
			"settings.gradle", inc + "include 'app'\n", "gradle.properties", props}, kl(3)},
		{"M3 Groovy settings apply false, Kotlin app", "9", "version", []string{"app/build.gradle.kts", ktApp,
			"settings.gradle", inc + "plugins { id 'conv' apply false }\ninclude 'app'\n", "gradle.properties", props}, kl(3)},
		{"M7 Groovy settings apply false, Kotlin root, Groovy app", "9", "version", []string{"app/build.gradle", "version = x\n", "build.gradle.kts", "project(\":app\") { setupX() }\n",
			"settings.gradle", inc + "plugins { id 'conv' apply false }\ninclude 'app'\n", "gradle.properties", props}, gl(1)},
		{"M2 Groovy root classpath, Kotlin app", "9", "version", []string{"app/build.gradle.kts", ktApp, "build.gradle", "buildscript { dependencies { classpath files('lib/build/libs/lib.jar') } }\n",
			"settings.gradle", "include 'app'\n", "gradle.properties", props}, kl(3)},
		{"M5 Groovy settings classpath, Kotlin app", "9", "version", []string{"app/build.gradle.kts", ktApp,
			"settings.gradle", "buildscript { dependencies { classpath files('lib/build/libs/lib.jar') } }\ninclude 'app'\n", "gradle.properties", props}, kl(3)},
		{"M6 all Groovy, a classpath jar", "1", "version", app("version = x\n", "build.gradle", "buildscript { dependencies { classpath files('lib/build/libs/lib.jar') } }\n"), "app/build.gradle:1=x (not literal)"},
	} {
		t.Run(c.name, func(t *testing.T) { want(t, read(t, specOf(c.spec), files(c.files...)...), c.want) })
	}
}
