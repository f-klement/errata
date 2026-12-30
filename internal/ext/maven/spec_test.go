package maven

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A path names a project field, a property, the modules, or a field of
// the dependencies or the plugins, with brackets that keep some; anything
// else is refused at build, listing the forms. The build writes a path the
// one way it parses, and the context sorted. Planted breaks: a bracket
// whose field a dependency's key lacks taken, and a plugin's scope taken.
func TestPathSyntax(t *testing.T) {
	for spec, want := range map[string]string{
		`{"path": "version"}`:          `{"path":"version"}`,
		`{"path": "parent.version"}`:   `{"path":"parent.version"}`,
		`{"path": "properties.a.b-c"}`: `{"path":"properties.a.b-c"}`,
		`{"path": "modules.module"}`:   `{"path":"modules.module"}`,
		`{"path": "dependencies.dependency[groupId=com.google.guava][artifactId=guava].version", "context": ["b.xml", "a.xml"]}`: `{"path":"dependencies.dependency[groupId=com.google.guava][artifactId=guava].version","context":["a.xml","b.xml"]}`,
		`{"path": "dependencyManagement.dependencies.dependency.scope"}`:                                                         `{"path":"dependencyManagement.dependencies.dependency.scope"}`,
		`{"path": "build.plugins.plugin[artifactId=maven-surefire-plugin].version"}`:                                             `{"path":"build.plugins.plugin[artifactId=maven-surefire-plugin].version"}`,
		`{"path": "build.pluginManagement.plugins.plugin.groupId"}`:                                                              `{"path":"build.pluginManagement.plugins.plugin.groupId"}`,
	} {
		b := ext.Build(t, spec)
		if b.Error != nil || string(b.Spec) != want || !b.Description.NotLiteral {
			t.Errorf("%s: got %s, %v", spec, b.Spec, b.Error)
		}
	}
	for spec, want := range map[string]string{
		`{}`:                                  "path is missing",
		`{"path": "url"}`:                     `path is "url"; name a project field`,
		`{"path": "properties."}`:             `path is "properties."`,
		`{"path": "properties.a b"}`:          "path names the property",
		`{"path": "properties.${a}"}`:         "path names the property",
		`{"path": "dependencies.dependency"}`: `ends in ""; end it in .groupId, .artifactId, .version`,
		`{"path": "dependencies.dependency[version=1].scope"}`:         "holds a bracket that is not [<field>=<value>] with a field of groupId, artifactId, type, classifier, scope",
		`{"path": "dependencies.dependency[artifactId=].version"}`:     "holds a bracket",
		`{"path": "dependencies.dependency[artifactId=a.version"}`:     "holds a bracket",
		`{"path": "dependencies.dependency[artifactId=${a}].version"}`: "holds a bracket",
		`{"path": "build.plugins.plugin[scope=test].version"}`:         "holds a bracket that is not [<field>=<value>] with a field of groupId, artifactId and",
		`{"path": "build.plugins.plugin.scope"}`:                       "end it in .groupId, .artifactId, .version",
		`{"path": "version", "context": [""]}`:                         `context holds ""`,
		`{"path": "version", "key": "a"}`:                              "unknown field",
	} {
		b := ext.Build(t, spec)
		if b.Error == nil || !strings.Contains(*b.Error, want) {
			t.Errorf("%s: got %v, want %q", spec, b.Error, want)
		}
	}
}

// A file Maven would not read, or would read otherwise than errata reads
// XML, is an error naming the file and the line: no XML, a root other than
// project, an element written twice where Maven reads one, two
// dependencies or properties of one key, an element with a namespace
// prefix, text where Maven reads elements and a parent with no version.
// The planted break: a second version element read as the first.
func TestPOMRefusals(t *testing.T) {
	for body, want := range map[string]string{
		"<project>": "pom.xml: the file ends before <project>",
		"<pom/>":    "pom.xml: the root element is <pom>, and a POM's is <project>",
		pomText("<version>1</version>\n<version>2</version>\n"):                                                        "pom.xml: line 3: <version> is written twice in <project>, at lines 2 and 3",
		pomText("<dependencies>" + dep("a", "b", "") + "\n" + dep("a", "b", "<type>jar</type>") + "</dependencies>\n"): "pom.xml: line 3: the dependency a:b:jar is declared twice, at lines 2 and 3",
		pomText("<properties><a>1</a>\n<a>2</a></properties>\n"):                                                       "pom.xml: line 3: the property a is set twice, at lines 2 and 3",
		pomText("<m:version xmlns:m='http://maven.apache.org/POM/4.0.0'>1</m:version>\n"):                              "pom.xml: line 2: an element with a namespace prefix",
		"<project xmlns:é='urn:x'>\n<é:version>6.6.6</é:version>\n</project>\n":                                        "pom.xml: line 2: an element with a namespace prefix",
		pomText("<version><a/></version>\n"):                                                                           "pom.xml: line 2: <version> holds an element, where Maven reads text",
		pomText("<parent><groupId>g</groupId><artifactId>a</artifactId></parent>\n"):                                   "pom.xml: line 2: <parent> names no groupId, artifactId or version",
		pomText("<dependencies><dependency><groupId>g</groupId></dependency></dependencies>\n"):                        "pom.xml: line 2: <dependency> names no artifactId",
		pomText("<profiles><profile><id>a</id></profile>\n<profile><id>a</id></profile></profiles>\n"):                 `pom.xml: line 3: the profile "a" is declared twice`,
	} {
		check(t, body, "artifactId", "error: "+want+"...", accepttest.File("pom.xml", body))
	}
	check(t, "context not sent", `{"path": "version", "context": ["x.xml"]}`, `error: context names "x.xml", which is none of the entry's files...`, accepttest.File("pom.xml", pomText("")))
}

// A field a POM leaves out is its default where Maven has one: packaging
// jar, at the project element, and a parent's relativePath ../pom.xml, at
// the parent element; one with none gives no value.
func TestFieldDefaults(t *testing.T) {
	p := accepttest.File("pom.xml", pomText("<parent><groupId>g</groupId><artifactId>r</artifactId><version>1</version><relativePath/></parent>\n<artifactId>a</artifactId>\n"))
	check(t, "packaging", "packaging", "jar@pom.xml:1", p)
	check(t, "empty relativePath", "parent.relativePath", "@pom.xml:2", p)
	q := accepttest.File("pom.xml", pomText("<parent><groupId>g</groupId><artifactId>r</artifactId><version>1</version></parent>\n<artifactId>a</artifactId>\n"))
	check(t, "default relativePath", "parent.relativePath", "../pom.xml@pom.xml:2", q)
	check(t, "parent groupId", "parent.groupId", "g@pom.xml:2", q)
	check(t, "name", "name", "none: nothing in pom.xml matches name", q)
}

// maven.config's -D arguments are user properties, outranking the POMs';
// its other arguments set none; and a property set in a form errata does
// not read is refused rather than read wrongly. Two maven.config files
// that both apply to a POM are refused, since which one Maven reads
// depends on where it runs. The planted breaks: -Dname without a value read
// as empty, and ap/.mvn/maven.config applied to app/pom.xml.
func TestMavenConfig(t *testing.T) {
	p := accepttest.File("app/pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId>\n<properties><x>pom</x></properties>\n<version>${x}</version>\n"))
	for cfg, want := range map[string]string{
		"-Dx=1\n":                  "1.0.0@.mvn/maven.config:1",
		"-Dx\n":                    "true@.mvn/maven.config:1",
		"--batch-mode\n-Dy=2\n":    "pom@app/pom.xml:3",
		"# -Dx=no\n\n-Dx=a\n-Dx=b": "b@.mvn/maven.config:4",
		"-D x=1\n":                 `error: .mvn/maven.config: line 1: "-D x=1" sets a property in a form errata does not read...`,
		" -Dx=1\n":                 `error: .mvn/maven.config: line 1: " -Dx=1" sets a property in a form errata does not read...`,
		"--define=x=1\n":           `error: .mvn/maven.config: line 1: "--define=x=1" sets a property...`,
		"-Dx=\"1\"\n":              `error: .mvn/maven.config: line 1: "-Dx=\"1\"" sets a property...`,
	} {
		check(t, cfg, "version", want, p, accepttest.File(".mvn/maven.config", cfg))
	}
	check(t, "below", "version", "pom@app/pom.xml:3", p, accepttest.File("lib/.mvn/maven.config", "-Dx=1\n"))
	check(t, "a sibling whose name it starts", "version", "pom@app/pom.xml:3", p, accepttest.File("ap/.mvn/maven.config", "-Dx=1\n"))
	check(t, "two", "version", "error: app/pom.xml: both .mvn/maven.config and app/.mvn/maven.config apply to it...", p, accepttest.File(".mvn/maven.config", "-Dx=1\n"), accepttest.File("app/.mvn/maven.config", "-Dx=2\n"))
}
