package maven

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A ${property} takes the value the POM's properties give it, at the line
// that sets it; project.* and pom.* give the project's fields, a parent's
// groupId and version when the POM leaves its own out; and a value
// expanded from several parts stays at its own line. The planted breaks:
// the user property ignored, project.* read as a property, and a single
// expression's place left at the element.
func TestInterpolationOfProperties(t *testing.T) {
	root := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1.0</version><packaging>pom</packaging>
<properties>
  <guava.version>33.0</guava.version>
  <alias>${guava.version}</alias>
  <both>${guava.version}-jre</both>
  <project.version>shadowed</project.version>
</properties>
`))
	child := accepttest.File("core/pom.xml", pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version></parent>
<artifactId>core</artifactId>
<name>${project.artifactId} at ${pom.version}</name>
<description>${project.groupId}</description>
<properties><own>${alias}</own></properties>
`))
	cfg := accepttest.File(".mvn/maven.config", "# the build's own\n-Dalias=from-config\n-T 4\n")
	for _, c := range []struct{ name, path, want string }{
		{"a property", "properties.guava.version", "33.0@pom.xml:4"},
		{"through another", "properties.own", "from-config@.mvn/maven.config:2"},
		{"parts", "properties.both", "33.0-jre@pom.xml:6"},
		{"project fields", "name", "core at 1.0@core/pom.xml:4"},
		{"inherited groupId", "description", "g@core/pom.xml:2"},
	} {
		check(t, c.name, inContext(c.path, "pom.xml"), c.want, root, child, cfg)
	}
	check(t, "without maven.config", inContext("properties.own", "pom.xml"), "33.0@pom.xml:4", root, child)
}

// Maven expands a maven.config value's ${...} against the other -D values
// and the JVM's system properties before it builds the model, and errata
// sees neither: ${java.version} there is the JDK's, never the POM's
// property of that name. So such a value is not literal. Maven 3.9.11
// gives 21.0.13.1 for this POM. The planted break: the value expanded
// against the POM.
func TestInterpolationOfAMavenConfigExpression(t *testing.T) {
	p := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<properties><java.version>17</java.version></properties>\n<description>${foo}</description>\n"))
	check(t, "an expression", "description", "?${foo}@pom.xml:4", p, accepttest.File(".mvn/maven.config", "-Dfoo=${java.version}\n"))
	check(t, "plain", "description", "21@.mvn/maven.config:1", p, accepttest.File(".mvn/maven.config", "-Dfoo=21\n"))
}

// What only the machine running Maven knows is not literal and kept as the
// POM writes it: the environment, settings, the project's directory, the
// build's time, an undefined name, and the CI friendly versions, which
// Maven takes from the command line over the POM's own value. The planted
// break: revision read from the POM's properties.
func TestInterpolationOfWhatErrataCannotKnow(t *testing.T) {
	for _, c := range []struct{ name, version, want string }{
		{"env", "${env.VERSION}", "?${env.VERSION}@pom.xml:4"},
		{"settings", "${settings.localRepository}", "?${settings.localRepository}@pom.xml:4"},
		{"basedir", "${project.basedir}/x", "?${project.basedir}/x@pom.xml:4"},
		{"timestamp", "${maven.build.timestamp}", "?${maven.build.timestamp}@pom.xml:4"},
		{"undefined", "${nothing.sets.this}", "?${nothing.sets.this}@pom.xml:4"},
		{"other field", "${project.build.directory}", "?${project.build.directory}@pom.xml:4"},
		{"revision", "${revision}", "?${revision}@pom.xml:4"},
		{"changelist", "${revision}${changelist}", "?${revision}${changelist}@pom.xml:4"},
		{"empty", "${}${a}", "?${}${a}@pom.xml:4"},
		{"escaped", `\${a}`, `?\${a}@pom.xml:4`},
		{"nested", "${a${a}}", "?${a${a}}@pom.xml:4"},
		{"unclosed", "1.${a", "1.${a@pom.xml:4"},
	} {
		p := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId>\n<properties><revision>1.0</revision><a>1</a></properties>\n<version>"+c.version+"</version>\n"))
		check(t, c.name, "version", c.want, p)
	}
}

// ${revision} with the flatten plugin, the CI friendly form, is not
// literal in the POM that writes it and in every POM that inherits it, and
// the parent is still found by its version as written.
func TestInterpolationOfACIFriendlyVersion(t *testing.T) {
	root := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>${revision}</version><packaging>pom</packaging>
<properties><revision>1.2.0-SNAPSHOT</revision><dep.version>${project.version}</dep.version></properties>
`))
	child := accepttest.File("app/pom.xml", pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>${revision}</version></parent>
<artifactId>app</artifactId>
`))
	check(t, "own", inContext("version", "pom.xml"), "?${revision}@app/pom.xml:2", root, child)
	check(t, "through a property", inContext("properties.dep.version", "pom.xml"), "?${project.version}@pom.xml:3", root, child)
	check(t, "the property itself", inContext("properties.revision", "pom.xml"), "?1.2.0-SNAPSHOT@pom.xml:3", root, child)
}

// Expressions that refer back to themselves are an error, as Maven makes
// them one, naming the cycle; a long chain that ends is read. The planted
// break: the cycle check dropped, which the depth limit then reports.
func TestInterpolationRefusesACycle(t *testing.T) {
	p := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId>
<properties><a>${b}</a><b>x${c}</b><c>${a}</c></properties>
<version>${a}</version>
`))
	check(t, "cycle", "version", "error: pom.xml: ${a} refers back to itself: ${a} to ${b} to ${c} to ${a}", p)
	var props strings.Builder
	for i := range 60 {
		props.WriteString("<p" + itoa(i) + ">${p" + itoa(i+1) + "}</p" + itoa(i) + ">")
	}
	long := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId>\n<properties>"+props.String()+"<p60>end</p60></properties>\n<version>${p00}</version>\n"))
	check(t, "a chain", "version", "end@pom.xml:3", long)
}

// Expansion spends max_bytes: a property that doubles itself ten times
// over is refused, not expanded into memory. The control is the same POM
// at a bound it fits.
func TestInterpolationIsBounded(t *testing.T) {
	var props strings.Builder
	props.WriteString("<p00>xxxxxxxxxxxxxxxx</p00>")
	for i := 1; i <= 16; i++ {
		props.WriteString("<p" + itoa(i) + ">${p" + itoa(i-1) + "}${p" + itoa(i-1) + "}</p" + itoa(i) + ">")
	}
	p := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId>\n<properties>"+props.String()+"</properties>\n<version>${p16}</version>\n"))
	r := ext.Within(1<<16).Extract(t, `{"path": "version"}`, p)
	if r.Error == nil {
		t.Fatalf("a value of 1 MiB at max_bytes 64 KiB: %v", r)
	}
	if r := ext.Within(1<<22).Extract(t, `{"path": "version"}`, p); r.Error != nil || len(*r.Values[0].Text) != 16<<16 {
		t.Errorf("at 4 MiB: %v", r.Error)
	}
}

// itoa is strconv.Itoa, short.
func itoa(i int) string { return string(rune('0'+i/10)) + string(rune('0'+i%10)) }
