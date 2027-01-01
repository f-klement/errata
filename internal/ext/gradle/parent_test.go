package gradle

import (
	"testing"
)

// A value is literal only when every script above the project is on the
// allowlist: a cross project block of any shape, and code errata does not
// read, are off it, so what such a script may set in the project is never
// taken from gradle.properties or the project's own script, and a project
// whose scripts above are on the list keeps its literal. Each case is a
// build Gradle 9.9.4 evaluated with gradle --offline help and an init
// script that prints each project's version and dependencies once it is
// evaluated and once every project is (the #402 review's oracle, in a
// pod); gradle is what it printed for the selected value. The planted
// breaks: the build scripts above not searched for, and a script above
// off the list taken for one on it.
func TestParentScripts(t *testing.T) {
	const settings, props = "include 'app'\n", "x=1\n"
	for _, c := range []struct {
		name, gradle string
		spec         string
		files        []string
		want         string
	}{
		{"A", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "allprojects {\n  ext.x = '9'\n}\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"A2", "9", specOf("version"), []string{"app/build.gradle", "version = property('x')\n",
			"build.gradle", "subprojects {\n  ext.x = '9'\n}\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=property('x') (not literal)"},
		{"A2 template", "g:n:9", specOf("dependencies.implementation"), []string{"app/build.gradle", "dependencies {\n  implementation \"g:n:$x\"\n}\n",
			"build.gradle", "subprojects {\n  ext.x = '9'\n}\n", "settings.gradle", settings, "gradle.properties", props},
			`app/build.gradle:2="g:n:$x" (not literal)`},
		{"B", "g:n:2.0", specOf("dependencies.implementation"), []string{"app/build.gradle", "dependencies {\n  implementation \"g:n:$version\"\n}\n",
			"build.gradle", "subprojects {\n  version = '2.0'\n}\n", "settings.gradle", settings, "gradle.properties", "version=1.0\n"},
			`app/build.gradle:2="g:n:$version" (not literal)`},
		{"E", "9", specOf("version"), []string{"app/build.gradle.kts", "val x: String by project\nversion = x\n",
			"build.gradle.kts", "subprojects {\n  extra[\"x\"] = \"9\"\n}\n", "settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props},
			"app/build.gradle.kts:2=x (not literal)"},
		{"F", "g2-v", specOf("version"), []string{"app/build.gradle", "version = \"${group}-v\"\n",
			"build.gradle", "allprojects {\n  group = 'g2'\n}\n", "settings.gradle", settings, "gradle.properties", "group=g1\n"},
			`app/build.gradle:1="${group}-v" (not literal)`},
		{"G", "3", specOf("version"), []string{"app/build.gradle", "version = '1'\n",
			"build.gradle", "subprojects {\n  afterEvaluate {\n    version = '3'\n  }\n}\n", "settings.gradle", settings},
			"app/build.gradle:1=1 (not literal)"},
		{"C", "1.0", specOf("version"), []string{"app/build.gradle", "version = '1.0'\n",
			"build.gradle", "allprojects {\n  version = '2.0'\n}\n", "settings.gradle", settings},
			"app/build.gradle:1=1.0 (not literal)"},
		{"D", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "ext.x = '2'\n", "settings.gradle", settings, "gradle.properties", props},
			"gradle.properties:1=1"},
		{"H", "a", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"app/gradle.properties", "x=a\n", "settings.gradle", settings, "gradle.properties", "x=b\n"},
			"app/gradle.properties:1=a"},
		{"R", "com.google.guava:guava:32", specOf("dependencies.implementation"), []string{"app/build.gradle", "dependencies {\n  implementation \"com.google.guava:guava:$guavaVersion\"\n}\n",
			"build.gradle", "allprojects {\n  repositories { mavenCentral() }\n}\n", "settings.gradle", settings, "gradle.properties", "guavaVersion=32\n"},
			"app/build.gradle:2=\"com.google.guava:guava:$guavaVersion\" (not literal)"},
		{"configure", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "configure(subprojects) { ext.x = '9' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"project", "g:n:2", specOf("dependencies.implementation"), []string{"app/build.gradle", "dependencies {\n  implementation \"g:n:$version\"\n}\n",
			"build.gradle", "project(':app') { version = '2' }\n", "settings.gradle", settings, "gradle.properties", "version=1\n"},
			`app/build.gradle:2="g:n:$version" (not literal)`},
		{"project set", "g:n:5", specOf("dependencies.implementation"), []string{"app/build.gradle", "dependencies {\n  implementation \"g:n:$version\"\n}\n",
			"build.gradle", "project(':app').version = '5'\n", "settings.gradle", settings, "gradle.properties", "version=1\n"},
			`app/build.gradle:2="g:n:$version" (not literal)`},
		{"settings", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"settings.gradle", settings + "gradle.beforeProject { p -> p.ext.x = '9' }\n", "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"between", "9", specOf("version"), []string{"lib/core/build.gradle", "version = x\n",
			"lib/build.gradle", "subprojects { ext.x = '9' }\n", "settings.gradle", "include 'lib', 'lib:core'\n", "gradle.properties", props},
			"lib/core/build.gradle:1=x (not literal)"},
		{"function", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "def setup(p) { p.ext.x = '9' }\nsubprojects { setup(it) }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"Kotlin late", "3", specOf("version"), []string{"app/build.gradle.kts", "version = \"1\"\n",
			"build.gradle.kts", "subprojects { afterEvaluate { version = \"3\" } }\n", "settings.gradle.kts", "include(\"app\")\n"},
			"app/build.gradle.kts:1=1 (not literal)"},
		{"late other name", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "subprojects { afterEvaluate { ext.y = '3' } }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"other name", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "allprojects { ext.y = '9' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V4 apply from at the top", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "apply from: 'common.gradle'\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V2 applied closure", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "apply from: 'helpers.gradle'\nsubprojects { setup(it) }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V2c ext closure", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "ext.setup = { p -> p.ext.x = '9' }\nsubprojects { setup(it) }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V2d typed method", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "String setup(p) { p.ext.x = '9'; return '' }\nsubprojects { setup(it) }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V2e typed closure", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "Closure cfg = { ext.x = '9' }\nsubprojects cfg\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V2f Kotlin function value", "9", specOf("version"), []string{"app/build.gradle.kts", "val x: String by project\nversion = x\n",
			"build.gradle.kts", "val cfg: Project.() -> Unit = { extra[\"x\"] = \"9\" }\nsubprojects(cfg)\n", "settings.gradle.kts", "include(\"app\")\n", "gradle.properties", props},
			"app/build.gradle.kts:2=x (not literal)"},
		{"V19 project command", "9", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "project ':app', { ext.x = '9' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"V21 withId", "3", specOf("version"), []string{"app/build.gradle", "version = '1'\napply plugin: 'base'\n",
			"build.gradle", "subprojects { plugins.withId('base') { version = '3' } }\n", "settings.gradle", settings},
			"app/build.gradle:1=1 (not literal)"},
		{"V22 withPlugin", "3", specOf("version"), []string{"app/build.gradle", "version = '1'\napply plugin: 'base'\n",
			"build.gradle", "subprojects { pluginManager.withPlugin('base') { version = '3' } }\n", "settings.gradle", settings},
			"app/build.gradle:1=1 (not literal)"},
		{"W19 late closure argument", "3", specOf("version"), []string{"app/build.gradle", "version = '1'\n",
			"build.gradle", "subprojects { afterEvaluate({ version = '3' }) }\n", "settings.gradle", settings},
			"app/build.gradle:1=1 (not literal)"},
		{"V3 evaluationDependsOnChildren", "9", specOf("version"), []string{"app/build.gradle", "version = '1'\n",
			"build.gradle", "evaluationDependsOnChildren()\nsubprojects { version = '9' }\n", "settings.gradle", settings},
			"app/build.gradle:1=1 (not literal)"},
		{"V3b evaluationDependsOn", "9", specOf("version"), []string{"app/build.gradle", "version = '1'\n",
			"build.gradle", "evaluationDependsOn(':app')\nproject(':app').version = '9'\n", "settings.gradle", settings},
			"app/build.gradle:1=1 (not literal)"},
		{"V3c read before", "1", specOf("version"), []string{"app/build.gradle", "version = x\n",
			"build.gradle", "evaluationDependsOnChildren()\nsubprojects { ext.x = '9' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:1=x (not literal)"},
		{"W13 inherited closure called", "9", specOf("version"), []string{"app/build.gradle", "setup(project)\nversion = x\n",
			"build.gradle", "ext.setup = { p -> p.ext.x = '9' }\n", "settings.gradle", settings, "gradle.properties", props},
			"app/build.gradle:2=x (not literal)"},
	} {
		t.Run(c.name, func(t *testing.T) { want(t, read(t, c.spec, files(c.files...)...), c.want) })
	}
}

// A root script on the allowlist reaches no child: Gradle gives each
// project the gradle.properties keys as its own, so a child's name finds
// its own before the root's ext. Each row is a build Gradle 9.9.4
// evaluated in a pod (#402, fix 6), which printed 1 for app's version.
// The planted break: the scripts above read as off the list.
func TestRootExtReachesNoChild(t *testing.T) {
	want(t, read(t, specOf("version"), files("app/build.gradle", "version = x\n", "build.gradle", "ext.x = '9'\n",
		"settings.gradle", "include 'app'\n", "gradle.properties", "x=1\n")...), "gradle.properties:1=1")
	want(t, read(t, specOf("version"), files("app/build.gradle.kts", "val x: String by project\nversion = x\n", "build.gradle.kts", "extra[\"x\"] = \"9\"\n",
		"settings.gradle.kts", "include(\"app\")\n", "gradle.properties", "x=1\n")...), "gradle.properties:1=1")
}
