package gradle

import "testing"

// Assignments and Groovy's command calls by their path, in blocks and
// dotted, Kotlin's too. The planted breaks: a command call not read, [*]
// not matching a name, and a set under if read as literal.
func TestAssignments(t *testing.T) {
	groovy := "version = '1.0'\ngroup 'g'\nandroid {\n  defaultConfig {\n    minSdkVersion 24\n    versionName = \"1.$x\"\n  }\n}\nandroid.defaultConfig.minSdkVersion = 21\nif (ci) {\n  version = '2.0'\n}\n"
	want(t, read(t, specOf("version"), files("build.gradle", groovy)...), "build.gradle:1=1.0 (not literal)", "build.gradle:11=2.0 (not literal)")
	want(t, read(t, specOf("group"), files("build.gradle", groovy)...), "build.gradle:2=g (not literal)")
	want(t, read(t, specOf("android.defaultConfig.minSdkVersion"), files("build.gradle", groovy)...), "build.gradle:5=24 (not literal)", "build.gradle:9=21 (not literal)")
	want(t, read(t, specOf("android[*].minSdkVersion"), files("build.gradle", groovy)...), "build.gradle:5=24 (not literal)", "build.gradle:9=21 (not literal)")
	want(t, read(t, specOf("android.defaultConfig.versionName"), files("build.gradle", groovy)...), `build.gradle:6="1.$x" (not literal)`)
	want(t, read(t, specOf("android.compileSdk"), files("build.gradle.kts", "android {\n  compileSdk = 35\n}\n")...), "build.gradle.kts:2=35 (not literal)")
	want(t, read(t, specOf("android.x"), files("build.gradle", "android {\n  x(1)\n  x 1, 2\n  x a: 1\n}\n")...),
		"no value: nothing in build.gradle is android.x")
}

// ext and extra are one path, in either DSL.
func TestExt(t *testing.T) {
	want(t, read(t, specOf("ext.kotlinVersion"), files("build.gradle", "ext.kotlinVersion = '2.2.0'\next {\n  kotlinVersion = '2.2.1'\n}\n")...),
		"build.gradle:1=2.2.0", "build.gradle:3=2.2.1")
	want(t, read(t, specOf("extra.v"), files("build.gradle.kts", "extra[\"v\"] = \"1\"\nval v by extra(\"2\")\n")...),
		"build.gradle.kts:1=1", "build.gradle.kts:2=2")
}

// properties.<name> reads the project's gradle.properties, then the root's;
// one between them may be a project's, so its value is not literal; with
// no root only the project's is read. The planted breaks: the root read
// before the project, and a directory between them read as literal.
func TestPropertiesPath(t *testing.T) {
	spec := specOf("properties.v")
	want(t, read(t, spec, files("a/b/build.gradle", "", "a/b/gradle.properties", "v=1\n", "settings.gradle", "", "gradle.properties", "v=3\n")...),
		"a/b/gradle.properties:1=1")
	want(t, read(t, spec, files("a/b/build.gradle", "", "settings.gradle", "", "gradle.properties", "x=0\nv=3\n")...),
		"gradle.properties:2=3")
	want(t, read(t, spec, files("a/b/build.gradle", "", "a/gradle.properties", "v=2\n", "settings.gradle", "", "gradle.properties", "v=3\n")...),
		"a/gradle.properties:1=2 (not literal)")
	want(t, read(t, spec, files("a/build.gradle", "", "gradle.properties", "v=3\n")...),
		"gradle.properties:1=3 (not literal)")
	want(t, read(t, spec, files("build.gradle", "", "gradle.properties", "v=1\nv = 2\n")...), "gradle.properties:2=2")
	want(t, read(t, spec, files("build.gradle", "", "settings.gradle", "")...), "no value: nothing in build.gradle is properties.v")
	want(t, read(t, spec, files("build.gradle", "", "gradle.properties", "v=caf\xe9\n")...),
		`error: gradle.properties: line 1: a byte that is not ASCII, which Gradle may read as ISO 8859-1 or as UTF-8; write the character as a \uXXXX escape`)
	want(t, read(t, spec, files("build.gradle", "", "gradle.properties", "v=\\u12\n")...),
		`error: gradle.properties: line 1: the value: a \u is not followed by four hex digits, which Properties.load refuses`)
}

// Dependencies by configuration and where, each field, each notation.
// The planted breaks: where on name not checked, a rich version read as
// the notation's, and a notation errata cannot read dropped where a where
// cannot tell it apart.
func TestDependencies(t *testing.T) {
	groovy := "dependencies {\n" +
		"  implementation 'com.google.guava:guava:33.0-jre'\n" +
		"  api group: 'org.a', name: 'b', version: '2'\n" +
		"  testImplementation 'org.a:c'\n" +
		"  implementation('org.a:d:1') {\n    version { strictly '1.0' }\n  }\n" +
		"  implementation platform('org.a:bom:3@pom')\n" +
		"  constraints {\n    api 'org.a:e:4'\n  }\n" +
		"  implementation \"org.a:f:${v}\"\n" +
		"  implementation project(':x')\n" +
		"}\n"
	f := files("build.gradle", groovy)
	want(t, read(t, specOf("dependencies[*]", "group", "org.a"), f...),
		"build.gradle:3=2 (not literal)", "build.gradle:5='org.a:d:1' (not literal)", "build.gradle:8=3 (not literal)", "build.gradle:12=\"org.a:f:${v}\" (not literal)", "build.gradle:13=project(':x') (not literal)")
	want(t, read(t, specOf("dependencies.implementation.name", "group", "org.a"), f...),
		"build.gradle:5=d (not literal)", "build.gradle:8=bom (not literal)", "build.gradle:12=f (not literal)", "build.gradle:13=project(':x') (not literal)")
	want(t, read(t, specOf("dependencies.testImplementation.group"), f...), "build.gradle:4=org.a (not literal)")
	want(t, read(t, specOf("dependencies.testImplementation"), f...), "no value: nothing in build.gradle is dependencies.testImplementation")
	want(t, read(t, specOf("dependencies.constraints.api"), f...), "build.gradle:10=4 (not literal)")
	want(t, read(t, specOf("dependencies.implementation", "group", "com.google.guava", "name", "guava"), f...),
		"build.gradle:2=33.0-jre (not literal)", "build.gradle:13=project(':x') (not literal)")
	want(t, read(t, specOf("dependencies.implementation", "group", "com.google.guava", "name", "failureaccess"), f...),
		"build.gradle:13=project(':x') (not literal)")
	want(t, read(t, specOf("dependencies.api", "group", "org.x"), files("build.gradle.kts",
		"dependencies {\n  api(\"$g:b:1\")\n  api(\"org.x:${n}:2\")\n  api(\"org.x:b:${n}.1\")\n}\nsubprojects {\n  dependencies {\n    api(\"org.x:z:9\")\n  }\n}\n")...),
		`build.gradle.kts:2="$g:b:1" (not literal)`, `build.gradle.kts:3="org.x:${n}:2" (not literal)`, `build.gradle.kts:4="org.x:b:${n}.1" (not literal)`)
	want(t, read(t, specOf("subprojects.dependencies.api"), files("build.gradle.kts",
		"subprojects {\n  dependencies {\n    api(\"org.x:z:9\")\n  }\n}\n")...), "build.gradle.kts:3=9 (not literal)")
}

// Plugin requests by id, in each form, and in a settings script; a
// request outside Gradle's core set puts the script off the allowlist, so
// its values are not literal. The planted breaks: kotlin("x") not read as
// org.jetbrains.kotlin.x, and the catalog read in a settings script.
func TestPlugins(t *testing.T) {
	kts := "plugins {\n  `java-library`\n  kotlin(\"jvm\") version \"2.2.0\"\n  id(\"org.x\") version \"1.0\" apply false\n  alias(libs.plugins.spotless)\n  id(\"org.y\") version libs.versions.yv.get()\n  id(\"org.z\") version v\n}\n"
	f := files("build.gradle.kts", kts, "settings.gradle.kts", "",
		"gradle/libs.versions.toml", "[versions]\nyv = \"5\"\n[plugins]\nspotless = { id = \"com.diffplug.spotless\", version = \"6.25.0\" }\n")
	want(t, read(t, specOf("plugins"), f...), "build.gradle.kts:3=2.2.0 (not literal)", "build.gradle.kts:4=1.0 (not literal)", "gradle/libs.versions.toml:4=6.25.0 (not literal)", "build.gradle.kts:6=libs.versions.yv.get() (not literal)", "build.gradle.kts:7=v (not literal)")
	want(t, read(t, specOf("plugins", "id", "org.jetbrains.kotlin.jvm"), f...), "build.gradle.kts:3=2.2.0 (not literal)")
	want(t, read(t, specOf("plugins", "id", "com.diffplug.spotless"), f...), "gradle/libs.versions.toml:4=6.25.0 (not literal)")
	want(t, read(t, specOf("plugins.id"), f...), "build.gradle.kts:2=java-library (not literal)", "build.gradle.kts:3=org.jetbrains.kotlin.jvm (not literal)", "build.gradle.kts:4=org.x (not literal)", "gradle/libs.versions.toml:4=com.diffplug.spotless (not literal)", "build.gradle.kts:6=org.y (not literal)", "build.gradle.kts:7=org.z (not literal)")
	settings := "pluginManagement {\n  plugins {\n    id 'a' version '1'\n    id 'b' version providers.gradleProperty('bv').get()\n    id 'c' version libs.versions.cv.get()\n  }\n}\n"
	want(t, read(t, specOf("pluginManagement.plugins"), files("settings.gradle", settings, "gradle.properties", "bv=2\n",
		"gradle/libs.versions.toml", "[versions]\ncv = \"3\"\n")...),
		"settings.gradle:3=1 (not literal)", "settings.gradle:4=providers.gradleProperty('bv').get() (not literal)", "settings.gradle:5=libs.versions.cv.get() (not literal)")
	want(t, read(t, specOf("plugins.id"), files("build.gradle", "plugins {\n  id 'java'\n  id('org.gradle.application')\n}\n")...),
		"build.gradle:2=java", "build.gradle:3=org.gradle.application")
	want(t, read(t, specOf("plugins", "id", "x"), files("build.gradle", "plugins {\n  alias(libs.plugins.x)\n}\n")...),
		"build.gradle:2=libs.plugins.x (not literal)")
}
