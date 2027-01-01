package gradle

import "testing"

// root is a settings script, so the directory is the build's root.
var root = []string{"settings.gradle", ""}

// version is the reply to path version over a script and its build.
func version(t *testing.T, script, data string, more ...string) []string {
	t.Helper()
	return read(t, specOf("version"), files(append(append([]string{script, data}, root...), more...)...)...)
}

// property("x"), findProperty, project.x and a Groovy name alone read an
// ext property the script set before gradle.properties (g-ref-order in
// core/gradlescan's oracle corpus); providers.gradleProperty reads the
// root's gradle.properties alone (g-ref-gradle-property-ext). The planted
// breaks: gradle.properties read before ext, and gradleProperty reading
// ext.
func TestPropertyOrder(t *testing.T) {
	props := []string{"gradle.properties", "v=1\n"}
	want(t, version(t, "build.gradle", "ext.v = '2'\nversion = property('v')\n", props...), "build.gradle:2=property('v') (not literal)")
	want(t, version(t, "build.gradle", "ext.v = '2'\nversion = v\n", props...), "build.gradle:1=2")
	want(t, version(t, "build.gradle", "version = findProperty('v')\n", props...), "build.gradle:1=findProperty('v') (not literal)")
	want(t, version(t, "build.gradle", "version = project.v\n", props...), "build.gradle:1=project.v (not literal)")
	want(t, version(t, "build.gradle", "ext.v = '2'\nversion = providers.gradleProperty('v').get()\n", props...), "build.gradle:2=providers.gradleProperty('v').get() (not literal)")
	want(t, version(t, "build.gradle.kts", "extra[\"v\"] = \"2\"\nversion = providers.gradleProperty(\"v\").get()\n", props...), "build.gradle.kts:2=providers.gradleProperty(\"v\").get() (not literal)")
	want(t, version(t, "build.gradle", "version = providers.gradleProperty('v')\n", props...), "build.gradle:1=providers.gradleProperty('v') (not literal)")
	want(t, version(t, "build.gradle", "version = property('w')\n", props...), "build.gradle:1=property('w') (not literal)")
	want(t, version(t, "build.gradle", "w = '3'\nversion = w\n", props...), "build.gradle:2=w (not literal)")
	want(t, version(t, "build.gradle", "ext { v = '4' }\nversion = \"${v}\"\n", props...), "build.gradle:1=4")
	want(t, version(t, "build.gradle", "if (c) { ext.v = '5' }\nversion = v\n", props...), "build.gradle:2=v (not literal)")
	want(t, version(t, "build.gradle", "allprojects { ext.v = '5' }\nversion = v\n", props...), "build.gradle:2=v (not literal)")
	want(t, version(t, "build.gradle", "android { ext.v = '6' }\nversion = v\n", props...), "build.gradle:2=v (not literal)")
}

// The version and the group are Project's own: a name reads what the
// script set, else gradle.properties, which Gradle sets them from; any
// other property of Project is not read, and an ext property the script
// set wins over gradle.properties. The planted breaks: a Project property
// read from gradle.properties, the script's version passed over, and an
// ext property passed over.
func TestProjectProperties(t *testing.T) {
	props := []string{"gradle.properties", "version=1\ngroup=g\nname=n\nv=1\n"}
	desc := func(script string) []string {
		return read(t, specOf("description"), files(append(append([]string{"build.gradle", script}, root...), props...)...)...)
	}
	want(t, desc("version = '2'\ndescription = version\n"), "build.gradle:1=2")
	want(t, desc("description = version\n"), "gradle.properties:1=1")
	want(t, desc("description = \"$group:$name\"\n"), `build.gradle:1="$group:$name" (not literal)`)
	want(t, desc("description = group\n"), "gradle.properties:2=g")
	want(t, desc("ext.v = '2'\ndescription = v\n"), "build.gradle:1=2")
	want(t, desc("description = v\next.v = '2'\n"), "gradle.properties:4=1")
	want(t, read(t, specOf("description"), files(append([]string{"build.gradle", "description = version\n"}, root...)...)...),
		"build.gradle:1=version (not literal)")
	want(t, desc("if (a) { version = '3' }\ndescription = version\n"), "build.gradle:2=version (not literal)")
	// Gradle 9.9.4 printed 1 (#402, fix 6): the java { } set is the
	// extension's, and the name reads gradle.properties.
	java := []string{"build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '9' }\ndescription = sourceCompatibility\n"}
	want(t, read(t, specOf("description"), files(append(append(java, root...), "gradle.properties", "sourceCompatibility=1\n")...)...), "gradle.properties:1=1")
}

// Where a name reaches the project: at the top and in dependencies { },
// and nowhere in another block, ext { } too, whose object may hold the
// name. Kotlin
// reads a name alone only as a by project delegate. A script off the
// allowlist reads no name. The planted breaks: a name in a block read as
// the project's, a name in dependencies { } not read, and a Kotlin name
// read without its delegate.
func TestScopes(t *testing.T) {
	props := append(append([]string{}, root...), "gradle.properties", "v=1\n")
	for _, c := range []struct{ script, data, path, want string }{
		{"build.gradle", "dependencies {\n  api \"g:a:$v\"\n}\n", "dependencies.api", "gradle.properties:1=1"},
		{"build.gradle", "ext {\n  y = v\n}\n", "ext.y", "build.gradle:2=v (not literal)"},
		{"build.gradle", "plugins { id 'java' }\njava {\n  sourceCompatibility = v\n}\n", "java.sourceCompatibility", "build.gradle:3=v (not literal)"},
		{"build.gradle", "dependencies {\n  api \"g:a:${ext.v}\"\n}\n", "dependencies.api", `build.gradle:2="g:a:${ext.v}" (not literal)`},
		{"build.gradle", "android {\n  x = v\n}\n", "android.x", "build.gradle:2=v (not literal)"},
		{"build.gradle.kts", "version = v\n", "version", "build.gradle.kts:1=v (not literal)"},
		{"build.gradle.kts", "val v: String by project\nversion = v\n", "version", "gradle.properties:1=1"},
		{"build.gradle.kts", "val v by project\ndependencies {\n  api(\"g:a:$v\")\n}\n", "dependencies.api", "gradle.properties:1=1"},
		{"build.gradle.kts", "dependencies {\n  api(\"g:a:$v\")\n}\n", "dependencies.api", `build.gradle.kts:2="g:a:$v" (not literal)`},
		{"build.gradle.kts", "android {\n  val v: String by project\n}\nversion = v\n", "version", "build.gradle.kts:4=v (not literal)"},
	} {
		want(t, read(t, specOf(c.path), files(append([]string{c.script, c.data}, props...)...)...), c.want)
	}
}

// rootProject.ext reads this script's ext only in the root's script.
func TestRootExt(t *testing.T) {
	want(t, version(t, "build.gradle", "ext.v = '1'\nversion = rootProject.ext.v\n"), "build.gradle:2=rootProject.ext.v (not literal)")
	want(t, version(t, "app/build.gradle", "ext.v = '1'\nversion = rootProject.ext.v\n"), "app/build.gradle:2=rootProject.ext.v (not literal)")
}

// The catalog's versions, from the root's catalog alone, and never when
// a settings script may declare libs otherwise, nor in a template as a
// provider. The planted breaks: the guard of settings that names
// versionCatalogs, and a provider in a template read as its value.
func TestCatalogReferences(t *testing.T) {
	cat := []string{"gradle/libs.versions.toml", "[versions]\nkotlin-gradle = \"2.2\"\n"}
	want(t, version(t, "app/build.gradle.kts", "version = libs.versions.kotlin.gradle.get()\n", cat...), "app/build.gradle.kts:1=libs.versions.kotlin.gradle.get() (not literal)")
	want(t, version(t, "build.gradle", "version = \"${libs.versions.kotlin.gradle.get()}\"\n", cat...), "build.gradle:1=\"${libs.versions.kotlin.gradle.get()}\" (not literal)")
	want(t, version(t, "build.gradle", "version = \"${libs.versions.kotlin.gradle}\"\n", cat...), `build.gradle:1="${libs.versions.kotlin.gradle}" (not literal)`)
	want(t, version(t, "build.gradle", "version = libs.versions.nope.get()\n", cat...), "build.gradle:1=libs.versions.nope.get() (not literal)")
	want(t, read(t, specOf("version"), files("build.gradle", "version = libs.versions.kotlin.gradle.get()\n", "settings.gradle", "dependencyResolutionManagement { versionCatalogs { create('libs') { from(files('x.toml')) } } }\n", cat[0], cat[1])...),
		"build.gradle:1=libs.versions.kotlin.gradle.get() (not literal)")
	want(t, read(t, specOf("version"), files("app/build.gradle", "version = libs.versions.kotlin.gradle.get()\n", "app/"+cat[0], cat[1])...),
		"app/build.gradle:1=libs.versions.kotlin.gradle.get() (not literal)")
	want(t, version(t, "build.gradle", "version = libs.versions.aa.get()\n", cat[0], "[versions]\naa = 1\nbb = { strictly = \"[1,2)\", prefer = \"1.5\" }\n"),
		"build.gradle:1=libs.versions.aa.get() (not literal)")
	want(t, version(t, "build.gradle", "version = libs.versions.bb.get()\n", cat[0], "[versions]\nbb = { strictly = \"[1,2)\", prefer = \"1.5\" }\n"),
		"build.gradle:1=libs.versions.bb.get() (not literal)")
	want(t, read(t, specOf("dependencies.implementation"), files("build.gradle", "dependencies { implementation libs.a }\n", "settings.gradle", "", cat[0], "[versions\n")...),
		"error: gradle/libs.versions.toml: line 1: ...")
}

// A settings script and a script another applies read no project
// property, and a settings script no catalog; both read a Gradle property.
// The planted break: an applied script read as its directory's project.
func TestOtherScripts(t *testing.T) {
	props := []string{"gradle.properties", "v=1\n"}
	want(t, read(t, specOf("rootProject.name"), files(append([]string{"settings.gradle", "rootProject.name = v\n"}, props...)...)...), "settings.gradle:1=v (not literal)")
	want(t, read(t, specOf("x"), files(append([]string{"gradle/deps.gradle", "ext.v = '2'\nx = v\ny = property('v')\nx = providers.gradleProperty('v').get()\n", "settings.gradle", ""}, props...)...)...),
		"gradle/deps.gradle:2=v (not literal)", "gradle/deps.gradle:4=providers.gradleProperty('v').get() (not literal)")
	want(t, read(t, specOf("y"), files(append([]string{"gradle/deps.gradle", "def w = '3'\ny = w\n", "settings.gradle", ""}, props...)...)...), "gradle/deps.gradle:2=w (not literal)")
	want(t, read(t, specOf("rootProject.name"), files(append([]string{"settings.gradle.kts", "val v: String by project\nrootProject.name = v\n"}, props...)...)...),
		"settings.gradle.kts:2=v (not literal)")
	want(t, read(t, specOf("rootProject.name"), files("settings.gradle", "rootProject.name = 'r'\n", "build.gradle", "allprojects { }\n")...),
		"settings.gradle:1=r")
}

// A script Gradle does not compile is refused at its line.
func TestScriptRefusals(t *testing.T) {
	want(t, read(t, specOf("version"), files("build.gradle", "android {\n")...),
		"error: build.gradle: line 1: a { is not closed: errata looked for its } to the end of the file")
	want(t, version(t, "build.gradle", "version = v\n", "gradle.properties", "v=\\u1\n"),
		`error: gradle.properties: line 1: the value: a \u is not followed by four hex digits, which Properties.load refuses`)
}
