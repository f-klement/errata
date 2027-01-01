package gradle

import (
	"strings"
	"testing"
)

// The cases of #402's sixth verify pass and of fix 7, each a build
// Gradle 9.9.4 evaluated in a pod (gradle is what it printed for spec,
// empty where it printed none), read as errata reads it. Each literal is
// what Gradle printed; lit says whether the row reads one.
//
// The rows of the verify pass: a name read in ext { } (EXT), where
// Gradle reads the ext object first; a java { } compatibility written
// other than as Gradle prints a JavaVersion (JV, and fix 7's JS, JT and
// JH spellings); a name one of Gradle's own objects holds (N, K1, DEP);
// a name Gradle's objects hold that the script set as ext too, where
// the object wins (EXTBEAN); a capitalized name, which Groovy reads as a
// class (CLS); a settings script above the build's own (NS1), and above
// the build whose buildSrc holds the script (NSBS: Gradle run from the
// top builds no x/buildSrc, run from x it does); and a buildSrc with no build
// script (CLS2, BSEMPTY, BSSET), which Gradle compiles. The controls read
// a literal: the escapes and templates the pass found right (U, S), a
// project's own gradle.properties (P2), properties a root or a settings
// script does not pass down (ROOT, SE1), Kotlin's by project read late
// (KX), an extension, a task or a configuration named like the
// gradle.properties key, which the key wins over (EXTN, TASK, CONF,
// DEPC, K2), an ext the script set, which wins over a task (EXTTASK),
// and a buildSrc script with a settings script of its own below the
// outer build's (BSOWN), which is no nested build.
// GUH and GUH2 read the repository's gradle.properties where Gradle with
// a user home read that home's, which is out of scope; gradle is what
// Gradle printed without one. The costs: EXT5 and EXTB, which Gradle
// reads as errata would, are not literal since ext { } reads no name;
// BSEMPTY, BSSET and CLSL, a lower case class Groovy does not find by
// its name, since any buildSrc directory counts; and JS28, a decimal,
// which the scan does not read as literal.
//
// The planted breaks: ext { } read as the top; capital() false; the
// bean names not looked up, or looked up before version and group; the
// settings above the root not looked at, or the buildSrc root's own
// outer settings counted; buildSrc looked for as a build script; the
// spelling check dropped, its DSL check dropped, and each of its ranges
// widened.
func TestNameReadsVerify6(t *testing.T) {
	checkNameRows(t, []nameRow{
		{"CLS1", "class java.io.File", "description", false, []string{"app/build.gradle", "description = File\n", "gradle.properties", "File=1\n", "settings.gradle", "include 'app'\n"}},
		{"CLS2", "class Foo", "description", false, []string{"app/build.gradle", "description = Foo\n", "buildSrc/src/main/groovy/Foo.groovy", "class Foo {}\n", "gradle.properties", "Foo=1\n", "settings.gradle", "include 'app'\n"}},
		{"DEP1", "org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyConstraintHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$constraints\" }\n", "gradle.properties", "constraints=1\n", "settings.gradle", "include 'app'\n"}},
		{"DEP2", "org.gradle.api.internal.artifacts.dsl.DefaultComponentModuleMetadataHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$modules\" }\n", "gradle.properties", "modules=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXT1", "7", "description", false, []string{"app/build.gradle", "ext.version = '7'\next { y = version }\ndescription = y\n", "gradle.properties", "x=1\nversion=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXT1 ext.y", "7", "ext.y", false, []string{"app/build.gradle", "ext.version = '7'\next { y = version }\ndescription = y\n", "gradle.properties", "x=1\nversion=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXT2", "7", "description", false, []string{"app/build.gradle", "ext {\n  version = '7'\n  y = version\n}\ndescription = y\n", "gradle.properties", "x=1\nversion=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXT3", "g7", "description", false, []string{"app/build.gradle", "ext.group = 'g7'\next { y = group }\ndescription = y\n", "gradle.properties", "x=1\ngroup=g1\n", "settings.gradle", "include 'app'\n"}},
		{"GUH", "1", "version", true, []string{"app/build.gradle", "version = x\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"JV1", "1.8", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '8' }\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"JV2", "1.8", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 8 }\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"JV3", "11", "java.targetCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { targetCompatibility = '1.11' }\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"K1", ":app", "version", false, []string{"app/build.gradle.kts", "val identityPath: Any by project\nversion = identityPath\n", "gradle.properties", "identityPath=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"NS1", "9", "description", false, []string{"app/build.gradle", "description = x\n", "app/gradle.properties", "x=1\n", "app/settings.gradle", "rootProject.name = 'app'\n", "build.gradle", "subprojects { ext.x = '9' }\n", "gradle.properties", "y=0\n", "settings.gradle", "include 'app'\n"}},
		{"N_binding", "groovy.lang.Binding@4a7da66c", "description", false, []string{"app/build.gradle", "description = binding\n", "gradle.properties", "binding=1\n", "settings.gradle", "include 'app'\n"}},
		{"N_identityPath", ":app", "description", false, []string{"app/build.gradle", "description = identityPath\n", "gradle.properties", "identityPath=1\n", "settings.gradle", "include 'app'\n"}},
		{"N_isolated", "DefaultIsolatedProject{project ':app'}", "description", false, []string{"app/build.gradle", "description = isolated\n", "gradle.properties", "isolated=1\n", "settings.gradle", "include 'app'\n"}},
		{"N_owner", "project ':app'", "description", false, []string{"app/build.gradle", "description = owner\n", "gradle.properties", "owner=1\n", "settings.gradle", "include 'app'\n"}},
		{"N_services", "project services", "description", false, []string{"app/build.gradle", "description = services\n", "gradle.properties", "services=1\n", "settings.gradle", "include 'app'\n"}},
		{"S2", "1", "version", true, []string{"app/build.gradle", "version = /$x/\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"S3", "1", "version", true, []string{"app/build.gradle", "version = $/${x}/$\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"S5", "9", "version", true, []string{"app/build.gradle", "version = \"$x\u00e9\"\n", "gradle.properties", "x=1\nx\\u00e9=9\n", "settings.gradle", "include 'app'\n"}},
		{"S6", "9", "version", true, []string{"app/build.gradle", "version = x\u00e9\n", "gradle.properties", "x=1\nx\\u00e9=9\n", "settings.gradle", "include 'app'\n"}},
		{"U1", "1", "version", true, []string{"app/build.gradle", "version = '1'\n// \\u000aversion = '9'\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"U2", "${x}", "version", true, []string{"app/build.gradle", "version = \"\\u0024{x}\"\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"U3", "$x", "version", true, []string{"app/build.gradle", "version = '\\u0024x'\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXT5", "9", "ext.y", false, []string{"app/build.gradle", "ext.x = '9'\next { y = x }\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"GUH2", "2", "description", true, []string{"app/build.gradle", "description = x\n", "app/gradle.properties", "x=2\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"KX2", "9", "version", true, []string{"app/build.gradle.kts", "val x: String by project\nextra[\"x\"] = \"9\"\nversion = x\n", "gradle.properties", "x=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"KX5", "9", "description", true, []string{"app/build.gradle.kts", "val x: String by project\nversion = x\nextra[\"x\"] = \"9\"\ndescription = x\n", "gradle.properties", "x=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"P2", "2", "description", true, []string{"app/build.gradle", "description = x\n", "app/gradle.properties", "x=2\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"ROOT", "1", "description", true, []string{"app/build.gradle", "description = version\n", "build.gradle", "version = '9'\n", "gradle.properties", "version=1\n", "settings.gradle", "include 'app'\n"}},
		{"SE1", "1", "description", true, []string{"app/build.gradle", "description = x\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\next.x = '9'\n"}},
		{"BSEMPTY", "1", "description", false, []string{"app/build.gradle", "description = x\n", "buildSrc/README", "x\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"BSSET", "1", "description", false, []string{"app/build.gradle", "description = x\n", "buildSrc/settings.gradle", "rootProject.name = 'bs'\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"CLSD", "class org.gradle.api.tasks.Delete", "description", false, []string{"app/build.gradle", "description = Delete\n", "gradle.properties", "Delete=1\n", "settings.gradle", "include 'app'\n"}},
		{"CLSI", "class java.lang.Integer", "description", false, []string{"app/build.gradle", "description = Integer\n", "gradle.properties", "Integer=1\n", "settings.gradle", "include 'app'\n"}},
		{"CLSL", "1", "description", false, []string{"app/build.gradle", "description = foo\n", "buildSrc/src/main/groovy/foo.groovy", "class foo {}\n", "gradle.properties", "foo=1\n", "settings.gradle", "include 'app'\n"}},
		{"CLSU", "class Foo", "description", false, []string{"app/build.gradle", "description = Foo\n", "buildSrc/src/main/groovy/Foo.groovy", "class Foo {}\n", "gradle.properties", "Foo=1\n", "settings.gradle", "include 'app'\n"}},
		{"CONF1", "1", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\ndescription = implementation\n", "gradle.properties", "implementation=1\n", "settings.gradle", "include 'app'\n"}},
		{"DEPC", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$testImplementation\" }\n", "gradle.properties", "testImplementation=1\n", "settings.gradle", "include 'app'\n"}},
		{"DEPX", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$x\" }\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXTB", "e", "description", false, []string{"app/build.gradle", "ext.y = 'e'\next { z = y }\ndescription = z\n", "gradle.properties", "y=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXTN1", "1", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\ndescription = java\n", "gradle.properties", "java=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXTN2", "1", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\ndescription = sourceSets\n", "gradle.properties", "sourceSets=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXTN3", "1", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\ndescription = testing\n", "gradle.properties", "testing=1\n", "settings.gradle", "include 'app'\n"}},
		{"JK1", "", "java.sourceCompatibility", false, []string{"app/build.gradle.kts", "plugins { java }\njava { sourceCompatibility = \"17\" }\n", "settings.gradle", "include 'app'\n"}},
		{"JS00", "1.1", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.1' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS01", "1.2", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.2' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS02", "1.5", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.5' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS03", "1.8", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.8' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS04", "1.8", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '8' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS05", "9", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.9' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS06", "9", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '9' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS07", "10", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.10' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS08", "10", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '10' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS09", "11", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '11' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS10", "17", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '17' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS11", "21", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '21' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS12", "25", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '25' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS13", "26", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '26' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS14", "27", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '27' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS15", "30", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '30' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS16", "32", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '99' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS17", "1.8", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.8.0' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS18", "17", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '17.0' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS19", "11", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '11.0.2' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS20", "", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '1.0' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS21", "", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '0' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS22", "1.5", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '5' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS23", "", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '017' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS24", "", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = ' 17' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS25", "", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 'v17' }\n", "settings.gradle", "include 'app'\n"}},
		{"JS26", "1.8", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 8 }\n", "settings.gradle", "include 'app'\n"}},
		{"JS27", "17", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 17 }\n", "settings.gradle", "include 'app'\n"}},
		{"JS28", "1.8", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 1.8 }\n", "settings.gradle", "include 'app'\n"}},
		{"JS29", "10", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 1.10 }\n", "settings.gradle", "include 'app'\n"}},
		{"JS30", "11", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 11.0 }\n", "settings.gradle", "include 'app'\n"}},
		{"JS31", "17", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = \"17\" }\n", "settings.gradle", "include 'app'\n"}},
		{"JS32", "1.8", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = \"1.8\" }\n", "settings.gradle", "include 'app'\n"}},
		{"JT1", "1.8", "java.targetCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { targetCompatibility = '8' }\n", "settings.gradle", "include 'app'\n"}},
		{"JT2", "1.8", "java.targetCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { targetCompatibility = '1.8' }\n", "settings.gradle", "include 'app'\n"}},
		{"JT3", "21", "java.targetCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { targetCompatibility = 21 }\n", "settings.gradle", "include 'app'\n"}},
		{"K2", "1", "version", true, []string{"app/build.gradle.kts", "plugins { java }\nval jar: Any by project\nversion = jar\n", "gradle.properties", "jar=1\n", "settings.gradle", "include 'app'\n"}},
		{"TASK1", "1", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\ndescription = jar\n", "gradle.properties", "jar=1\n", "settings.gradle", "include 'app'\n"}},
		{"TASK2", "1", "description", true, []string{"app/build.gradle", "description = help\n", "gradle.properties", "help=1\n", "settings.gradle", "include 'app'\n"}},
		{"TASK3", "1", "description", true, []string{"app/build.gradle", "description = wrapper\n", "gradle.properties", "wrapper=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXTTASK", "e", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\next.jar = 'e'\next.java = 'j'\ndescription = jar\next.y = java\n", "settings.gradle", "include 'app'\n"}},
		{"EXTTASK ext.y", "j", "ext.y", true, []string{"app/build.gradle", "plugins { id 'java' }\next.jar = 'e'\next.java = 'j'\ndescription = jar\next.y = java\n", "settings.gradle", "include 'app'\n"}},
		{"EXTTASK2", "e", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\next.sourceSets = 'e'\ndescription = sourceSets\next.y = test\n", "gradle.properties", "test=1\n", "settings.gradle", "include 'app'\n"}},
		{"EXTTASK2 ext.y", "1", "ext.y", true, []string{"app/build.gradle", "plugins { id 'java' }\next.sourceSets = 'e'\ndescription = sourceSets\next.y = test\n", "gradle.properties", "test=1\n", "settings.gradle", "include 'app'\n"}},
		{"JH0", "31", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '31' }\n", "settings.gradle", "include 'app'\n"}},
		{"JH1", "32", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '32' }\n", "settings.gradle", "include 'app'\n"}},
		{"JH2", "32", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '33' }\n", "settings.gradle", "include 'app'\n"}},
		{"JH3", "32", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '40' }\n", "settings.gradle", "include 'app'\n"}},
		{"JH4", "32", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = '100' }\n", "settings.gradle", "include 'app'\n"}},
		{"JH5", "31", "java.sourceCompatibility", true, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 31 }\n", "settings.gradle", "include 'app'\n"}},
		{"JH6", "32", "java.sourceCompatibility", false, []string{"app/build.gradle", "plugins { id 'java' }\njava { sourceCompatibility = 33 }\n", "settings.gradle", "include 'app'\n"}},
		{"BSOWN", "2", "version", true, []string{"buildSrc/build.gradle", "version = x\n", "buildSrc/gradle.properties", "x=2\n", "buildSrc/settings.gradle", "rootProject.name = 'bs'\n", "settings.gradle", "include 'app'\n", "gradle.properties", "x=1\n", "app/build.gradle", "description = x\n"}},
		{"BSOWN app", "1", "description", false, []string{"app/build.gradle", "description = x\n", "buildSrc/build.gradle", "version = x\n", "buildSrc/gradle.properties", "x=2\n", "buildSrc/settings.gradle", "rootProject.name = 'bs'\n", "settings.gradle", "include 'app'\n", "gradle.properties", "x=1\n"}},
		{"EXTBEAN", "project services", "description", false, []string{"app/build.gradle", "ext.services = 'e'\ndescription = services\next.owner = 'o'\next.y = owner\n", "settings.gradle", "include 'app'\n"}},
		{"EXTBEAN ext.y", "project ':app'", "ext.y", false, []string{"app/build.gradle", "ext.services = 'e'\ndescription = services\next.owner = 'o'\next.y = owner\n", "settings.gradle", "include 'app'\n"}},
		{"NSBS", "", "version", false, []string{"x/buildSrc/build.gradle", "version = x\n", "x/buildSrc/settings.gradle", "rootProject.name = 'bs'\n", "x/buildSrc/gradle.properties", "x=2\n", "x/settings.gradle", "include 'app'\n", "settings.gradle", "include 'x'\n", "gradle.properties", "x=1\n"}},
	})
}

// nameRow is a build Gradle 9.9.4 evaluated: what it printed for spec,
// empty where it printed none, and whether errata reads a literal there.
type nameRow struct {
	name, gradle, spec string
	lit                bool
	files              []string
}

// checkNameRows fails t for each row whose reading is literal where the
// row says not, or is not the literal Gradle printed where it says so.
func checkNameRows(t *testing.T, rows []nameRow) {
	t.Helper()
	for _, c := range rows {
		got := read(t, specOf(c.spec), files(c.files...)...)
		if len(got) == 0 {
			t.Errorf("%s: no value", c.name)
		}
		for _, cell := range got {
			_, text, _ := strings.Cut(cell, "=")
			switch notLit := strings.HasSuffix(cell, " (not literal)"); {
			case !c.lit && !notLit:
				t.Errorf("%s: %s is literal, Gradle printed %q", c.name, cell, c.gradle)
			case c.lit && (notLit || text != c.gradle):
				t.Errorf("%s: %s, want %q literal", c.name, cell, c.gradle)
			}
		}
	}
}

// The name cases of #402's seventh verify pass and the Groovy keywords of
// fix 8, each with what Gradle 9.9.4 printed for a bare name whose key
// gradle.properties also sets. Not literal: this and super (the
// project), metaClass, the primitive types (Gradle printed int for int),
// ext in dependencies { } (the handler's own extension), and every
// keyword Groovy refuses there (the build failed). Literal, as Gradle
// read gradle.properties: it, delegate, a task, a configuration name,
// ext at the top, ext set by the script and read in dependencies { },
// Kotlin's by project vals, and the contextual words as, in, var,
// record, trait, yield, sealed, permits and non. The planted breaks:
// each of this, super, metaClass, int and if dropped from groovyNames,
// the list not looked up, and ext read in dependencies { }.
func TestNameReadsVerify7(t *testing.T) {
	checkNameRows(t, []nameRow{
		{"K_File", "1", "version", true, []string{"app/build.gradle.kts", "val File: String by project\nversion = File\n", "gradle.properties", "File=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"K_test", "1", "version", true, []string{"app/build.gradle.kts", "plugins { java }\nval test: String by project\nversion = test\n", "gradle.properties", "test=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"WD_ext", "org.gradle.internal.extensibility.DefaultExtraPropertiesExtension", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$ext\" }\n", "gradle.properties", "ext=1\n", "settings.gradle", "include 'app'\n"}},
		{"WD_testImpl", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$testImplementation\" }\n", "gradle.properties", "testImplementation=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_delegate", "1", "description", true, []string{"app/build.gradle", "description = delegate\n", "gradle.properties", "delegate=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_it", "1", "description", true, []string{"app/build.gradle", "description = it\n", "gradle.properties", "it=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_metaClass", "org.codehaus.groovy.runtime.HandleMetaClass@...", "description", false, []string{"app/build.gradle", "description = metaClass\n", "gradle.properties", "metaClass=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_super", "project ':app'", "description", false, []string{"app/build.gradle", "description = super\n", "gradle.properties", "super=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_test", "1", "description", true, []string{"app/build.gradle", "plugins { id 'java' }\ndescription = test\n", "gradle.properties", "test=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_this", "project ':app'", "description", false, []string{"app/build.gradle", "description = this\n", "gradle.properties", "this=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_ext", "1", "version", true, []string{"app/build.gradle.kts", "val ext: String by project\nversion = ext\n", "gradle.properties", "ext=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"W_ext", "1", "description", true, []string{"app/build.gradle", "description = ext\n", "gradle.properties", "ext=1\n", "settings.gradle", "include 'app'\n"}},
		{"W_extdeps2", "9", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\next.x = '9'\ndependencies { implementation \"g:n:$x\" }\n", "gradle.properties", "x=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_abstract", "", "description", false, []string{"app/build.gradle", "description = abstract\n", "gradle.properties", "abstract=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_as", "1", "description", true, []string{"app/build.gradle", "description = as\n", "gradle.properties", "as=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_assert", "", "description", false, []string{"app/build.gradle", "description = assert\n", "gradle.properties", "assert=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_boolean", "boolean", "description", false, []string{"app/build.gradle", "description = boolean\n", "gradle.properties", "boolean=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_break", "", "description", false, []string{"app/build.gradle", "description = break\n", "gradle.properties", "break=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_byte", "byte", "description", false, []string{"app/build.gradle", "description = byte\n", "gradle.properties", "byte=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_case", "", "description", false, []string{"app/build.gradle", "description = case\n", "gradle.properties", "case=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_catch", "", "description", false, []string{"app/build.gradle", "description = catch\n", "gradle.properties", "catch=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_char", "char", "description", false, []string{"app/build.gradle", "description = char\n", "gradle.properties", "char=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_const", "", "description", false, []string{"app/build.gradle", "description = const\n", "gradle.properties", "const=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_continue", "", "description", false, []string{"app/build.gradle", "description = continue\n", "gradle.properties", "continue=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_def", "", "description", false, []string{"app/build.gradle", "description = def\n", "gradle.properties", "def=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_default", "", "description", false, []string{"app/build.gradle", "description = default\n", "gradle.properties", "default=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_delegate", "1", "description", true, []string{"app/build.gradle", "description = delegate\n", "gradle.properties", "delegate=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_double", "double", "description", false, []string{"app/build.gradle", "description = double\n", "gradle.properties", "double=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_else", "", "description", false, []string{"app/build.gradle", "description = else\n", "gradle.properties", "else=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_enum", "", "description", false, []string{"app/build.gradle", "description = enum\n", "gradle.properties", "enum=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_extends", "", "description", false, []string{"app/build.gradle", "description = extends\n", "gradle.properties", "extends=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_final", "", "description", false, []string{"app/build.gradle", "description = final\n", "gradle.properties", "final=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_finally", "", "description", false, []string{"app/build.gradle", "description = finally\n", "gradle.properties", "finally=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_float", "float", "description", false, []string{"app/build.gradle", "description = float\n", "gradle.properties", "float=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_for", "", "description", false, []string{"app/build.gradle", "description = for\n", "gradle.properties", "for=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_goto", "", "description", false, []string{"app/build.gradle", "description = goto\n", "gradle.properties", "goto=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_if", "", "description", false, []string{"app/build.gradle", "description = if\n", "gradle.properties", "if=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_implements", "", "description", false, []string{"app/build.gradle", "description = implements\n", "gradle.properties", "implements=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_import", "", "description", false, []string{"app/build.gradle", "description = import\n", "gradle.properties", "import=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_in", "1", "description", true, []string{"app/build.gradle", "description = in\n", "gradle.properties", "in=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_instanceof", "", "description", false, []string{"app/build.gradle", "description = instanceof\n", "gradle.properties", "instanceof=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_int", "int", "description", false, []string{"app/build.gradle", "description = int\n", "gradle.properties", "int=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_interface", "", "description", false, []string{"app/build.gradle", "description = interface\n", "gradle.properties", "interface=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_it", "1", "description", true, []string{"app/build.gradle", "description = it\n", "gradle.properties", "it=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_long", "long", "description", false, []string{"app/build.gradle", "description = long\n", "gradle.properties", "long=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_metaClass", "org.codehaus.groovy.runtime.HandleMetaClass@...", "description", false, []string{"app/build.gradle", "description = metaClass\n", "gradle.properties", "metaClass=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_native", "", "description", false, []string{"app/build.gradle", "description = native\n", "gradle.properties", "native=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_new", "", "description", false, []string{"app/build.gradle", "description = new\n", "gradle.properties", "new=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_non", "1", "description", true, []string{"app/build.gradle", "description = non\n", "gradle.properties", "non=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_package", "", "description", false, []string{"app/build.gradle", "description = package\n", "gradle.properties", "package=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_permits", "1", "description", true, []string{"app/build.gradle", "description = permits\n", "gradle.properties", "permits=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_private", "", "description", false, []string{"app/build.gradle", "description = private\n", "gradle.properties", "private=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_protected", "", "description", false, []string{"app/build.gradle", "description = protected\n", "gradle.properties", "protected=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_public", "", "description", false, []string{"app/build.gradle", "description = public\n", "gradle.properties", "public=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_record", "1", "description", true, []string{"app/build.gradle", "description = record\n", "gradle.properties", "record=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_return", "", "description", false, []string{"app/build.gradle", "description = return\n", "gradle.properties", "return=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_sealed", "1", "description", true, []string{"app/build.gradle", "description = sealed\n", "gradle.properties", "sealed=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_short", "short", "description", false, []string{"app/build.gradle", "description = short\n", "gradle.properties", "short=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_static", "", "description", false, []string{"app/build.gradle", "description = static\n", "gradle.properties", "static=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_strictfp", "", "description", false, []string{"app/build.gradle", "description = strictfp\n", "gradle.properties", "strictfp=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_super", "project ':app'", "description", false, []string{"app/build.gradle", "description = super\n", "gradle.properties", "super=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_switch", "", "description", false, []string{"app/build.gradle", "description = switch\n", "gradle.properties", "switch=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_synchronized", "", "description", false, []string{"app/build.gradle", "description = synchronized\n", "gradle.properties", "synchronized=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_this", "project ':app'", "description", false, []string{"app/build.gradle", "description = this\n", "gradle.properties", "this=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_threadsafe", "", "description", false, []string{"app/build.gradle", "description = threadsafe\n", "gradle.properties", "threadsafe=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_throw", "", "description", false, []string{"app/build.gradle", "description = throw\n", "gradle.properties", "throw=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_throws", "", "description", false, []string{"app/build.gradle", "description = throws\n", "gradle.properties", "throws=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_trait", "1", "description", true, []string{"app/build.gradle", "description = trait\n", "gradle.properties", "trait=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_transient", "", "description", false, []string{"app/build.gradle", "description = transient\n", "gradle.properties", "transient=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_try", "", "description", false, []string{"app/build.gradle", "description = try\n", "gradle.properties", "try=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_var", "1", "description", true, []string{"app/build.gradle", "description = var\n", "gradle.properties", "var=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_void", "void", "description", false, []string{"app/build.gradle", "description = void\n", "gradle.properties", "void=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_volatile", "", "description", false, []string{"app/build.gradle", "description = volatile\n", "gradle.properties", "volatile=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_while", "", "description", false, []string{"app/build.gradle", "description = while\n", "gradle.properties", "while=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_yield", "1", "description", true, []string{"app/build.gradle", "description = yield\n", "gradle.properties", "yield=1\n", "settings.gradle", "include 'app'\n"}},
	})
}

// The cases of #402's eighth verify pass and of fix 9, each with what
// Gradle 9.9.4 printed. dependencies { } is a Groovy closure, so a name in
// it finds the closure's own properties first (core.go's closureNames,
// and it, the closure's parameter): D and DB read delegate, directive,
// it, maximumNumberOfParameters, owner, parameterTypes, resolveStrategy
// and thisObject as $x and ${x}, and none is literal. The contextual
// words read gradle.properties there (literal). At the top, which is no
// closure, the same names read gradle.properties (T, literal), and so do
// Kotlin's by project vals (K). The planted breaks: depsOwn false, each
// of its three parts dropped, it applied at the top, and closureNames
// emptied.
func TestNameReadsVerify8(t *testing.T) {
	checkNameRows(t, []nameRow{
		{"DB_as", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${as}\" }\n", "gradle.properties", "as=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_delegate", "org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${delegate}\" }\n", "gradle.properties", "delegate=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_directive", "0", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${directive}\" }\n", "gradle.properties", "directive=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_in", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${in}\" }\n", "gradle.properties", "in=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_it", "org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${it}\" }\n", "gradle.properties", "it=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_maximumNumberOfParameters", "1", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${maximumNumberOfParameters}\" }\n", "gradle.properties", "maximumNumberOfParameters=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_owner", "DynamicObject for org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${owner}\" }\n", "gradle.properties", "owner=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_parameterTypes", "[class java.lang.Object]", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${parameterTypes}\" }\n", "gradle.properties", "parameterTypes=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_permits", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${permits}\" }\n", "gradle.properties", "permits=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_record", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${record}\" }\n", "gradle.properties", "record=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_resolveStrategy", "2", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${resolveStrategy}\" }\n", "gradle.properties", "resolveStrategy=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_sealed", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${sealed}\" }\n", "gradle.properties", "sealed=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_thisObject", "project ':app'", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${thisObject}\" }\n", "gradle.properties", "thisObject=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_trait", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${trait}\" }\n", "gradle.properties", "trait=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_var", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${var}\" }\n", "gradle.properties", "var=1\n", "settings.gradle", "include 'app'\n"}},
		{"DB_yield", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:${yield}\" }\n", "gradle.properties", "yield=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_as", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$as\" }\n", "gradle.properties", "as=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_delegate", "org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$delegate\" }\n", "gradle.properties", "delegate=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_directive", "0", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$directive\" }\n", "gradle.properties", "directive=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_in", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$in\" }\n", "gradle.properties", "in=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_it", "org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$it\" }\n", "gradle.properties", "it=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_maximumNumberOfParameters", "1", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$maximumNumberOfParameters\" }\n", "gradle.properties", "maximumNumberOfParameters=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_owner", "DynamicObject for org.gradle.api.internal.artifacts.dsl.dependencies.DefaultDependencyHandler_Decorated", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$owner\" }\n", "gradle.properties", "owner=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_parameterTypes", "[class java.lang.Object]", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$parameterTypes\" }\n", "gradle.properties", "parameterTypes=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_permits", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$permits\" }\n", "gradle.properties", "permits=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_record", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$record\" }\n", "gradle.properties", "record=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_resolveStrategy", "2", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$resolveStrategy\" }\n", "gradle.properties", "resolveStrategy=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_sealed", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$sealed\" }\n", "gradle.properties", "sealed=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_thisObject", "project ':app'", "dependencies.implementation", false, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$thisObject\" }\n", "gradle.properties", "thisObject=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_trait", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$trait\" }\n", "gradle.properties", "trait=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_var", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$var\" }\n", "gradle.properties", "var=1\n", "settings.gradle", "include 'app'\n"}},
		{"D_yield", "1", "dependencies.implementation", true, []string{"app/build.gradle", "plugins { id 'java' }\ndependencies { implementation \"g:n:$yield\" }\n", "gradle.properties", "yield=1\n", "settings.gradle", "include 'app'\n"}},
		{"K_delegate", "1", "version", true, []string{"app/build.gradle.kts", "val `delegate`: String by project\nversion = `delegate`\n", "gradle.properties", "delegate=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"K_it", "1", "version", true, []string{"app/build.gradle.kts", "val `it`: String by project\nversion = `it`\n", "gradle.properties", "it=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"K_record", "1", "version", true, []string{"app/build.gradle.kts", "val `record`: String by project\nversion = `record`\n", "gradle.properties", "record=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"K_var", "1", "version", true, []string{"app/build.gradle.kts", "val `var`: String by project\nversion = `var`\n", "gradle.properties", "var=1\n", "settings.gradle.kts", "include(\"app\")\n"}},
		{"T_directive", "1", "description", true, []string{"app/build.gradle", "description = directive\n", "gradle.properties", "directive=1\n", "settings.gradle", "include 'app'\n"}},
		{"T_resolveStrategy", "1", "description", true, []string{"app/build.gradle", "description = resolveStrategy\n", "gradle.properties", "resolveStrategy=1\n", "settings.gradle", "include 'app'\n"}},
		{"T_thisObject", "1", "description", true, []string{"app/build.gradle", "description = thisObject\n", "gradle.properties", "thisObject=1\n", "settings.gradle", "include 'app'\n"}},
		{"T_parameterTypes", "1", "description", true, []string{"app/build.gradle", "description = parameterTypes\n", "gradle.properties", "parameterTypes=1\n", "settings.gradle", "include 'app'\n"}},
		{"T_maximumNumberOfParameters", "1", "description", true, []string{"app/build.gradle", "description = maximumNumberOfParameters\n", "gradle.properties", "maximumNumberOfParameters=1\n", "settings.gradle", "include 'app'\n"}},
		{"T_it", "1", "description", true, []string{"app/build.gradle", "description = it\n", "gradle.properties", "it=1\n", "settings.gradle", "include 'app'\n"}},
		{"T_delegate", "1", "description", true, []string{"app/build.gradle", "description = delegate\n", "gradle.properties", "delegate=1\n", "settings.gradle", "include 'app'\n"}},
	})
}
