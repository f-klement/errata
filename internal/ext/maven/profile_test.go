package maven

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whether a profile is active depends on the machine, the command line and
// the settings, so a value a profile can change is not literal and stays
// as written, and a value only a profile sets comes with the profile as
// its condition, and so is an expression that reads such a property. The
// planted breaks: the POM's own property kept literal beside a profile's,
// a profile's dependency left out, and the expression of a property a
// profile sets read as the POM's.
func TestProfiles(t *testing.T) {
	p := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId><version>1</version><name>${jdk}</name>
<properties><jdk>17</jdk><plain>x</plain></properties>
<dependencies>`+dep("x", "y", "<version>1</version>")+`</dependencies>
<build><plugins><plugin><artifactId>maven-compiler-plugin</artifactId><version>3.13.0</version></plugin></plugins></build>
<modules><module>core</module></modules>
<profiles><profile><id>old</id>
  <properties><jdk>8</jdk></properties>
  <dependencies>`+dep("x", "y", "<version>2</version>")+dep("x", "z", "<version>3</version>")+`</dependencies>
  <build><plugins><plugin><artifactId>maven-compiler-plugin</artifactId><version>3.1</version></plugin></plugins></build>
  <modules><module>legacy</module></modules>
</profile></profiles>
`))
	cond := ` if profile "old" of pom.xml is active`
	for _, c := range []struct{ name, path, want string }{
		{"a property", "properties.jdk", "?17@pom.xml:3 | ?8@pom.xml:8" + cond},
		{"one no profile sets", "properties.plain", "x@pom.xml:3"},
		{"an expression of a property a profile sets", "name", "?${jdk}@pom.xml:2"},
		{"a dependency", "dependencies.dependency.version", "?1@pom.xml:4 | ?3@pom.xml:9" + cond},
		{"a plugin", "build.plugins.plugin.version", "?3.13.0@pom.xml:5"},
		{"a module", "modules.module", "core@pom.xml:6 | ?legacy@pom.xml:11" + cond},
	} {
		check(t, c.name, c.path, c.want, p)
	}
}

// A profile in a parent that sets a property the child sets too cannot
// change the child's, which outranks the parent's whole model; one that
// manages a dependency's key makes its managed version not literal.
func TestProfilesInAParent(t *testing.T) {
	root := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>
<dependencyManagement><dependencies>`+dep("x", "y", "<version>1</version>")+`</dependencies></dependencyManagement>
<profiles><profile><id>p</id><properties><v>parent</v></properties>
<dependencyManagement><dependencies>`+dep("x", "y", "<version>2</version>")+`</dependencies></dependencyManagement>
</profile></profiles>
`))
	child := accepttest.File("c/pom.xml", pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1</version></parent><artifactId>c</artifactId>
<properties><v>child</v></properties>
<dependencies>`+dep("x", "y", "")+`</dependencies>
`))
	check(t, "property", inContext("properties.v", "pom.xml"), "child@c/pom.xml:3", root, child)
	check(t, "managed", inContext("dependencies.dependency.version", "pom.xml"), "?1@pom.xml:3", root, child)
}

// A profile's entry matches the POM's by the key once both are expanded:
// `${jg}:junit` and `junit:junit` are one artifact, and Maven 3.9.11
// resolves the profile's 4.13.2 either way round. Maven merges a profile
// on the keys as written, so it keeps both entries, and builds with the
// higher version of the two: here the profile's, and the POM's when it is
// the higher (probes p1 and p2 of the review). In a list of dependencies
// <classifier/> and none are one artifact too, on either side, and so is
// a classifier that expands to nothing; under dependencyManagement they
// are two keys, and the POM's stays literal. A plugin's key takes Maven's own groupId when it has none. A
// profile's key errata cannot expand might be any entry's, and is
// refused; an entry of the POM's whose key errata cannot expand might be
// the profile's, and is not literal. Two profiles that add one new key
// are both listed. The planted breaks: the keys compared as written, for
// a dependency and for a plugin; a key that does not expand passed over,
// on either side; an empty classifier kept, or dropped under management;
// the classifier compared as written; a plugin's key expanded as a
// dependency's; and touch handed the entries earlier profiles added.
func TestAProfileMatchesByTheExpandedKey(t *testing.T) {
	pom := func(own, ownRest, profiled, profiledRest string) wire.File {
		return accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId><version>1</version>
<properties><jg>junit</jg><cp>maven-compiler-plugin</cp></properties>
<dependencies>`+dep(own, "junit", "<version>4.12</version>"+ownRest)+`</dependencies>
<build><plugins>`+plug("${cp}", "<version>3.13.0</version>")+`</plugins></build>
<profiles><profile><id>p</id><activation><activeByDefault>true</activeByDefault></activation>
<dependencies>`+dep(profiled, "junit", "<version>4.13.2</version>"+profiledRest)+`</dependencies>
<build><plugins>`+plug("maven-compiler-plugin", "<version>3.1</version>")+`</plugins></build>
</profile></profiles>
`))
	}
	check(t, "the project's key an expression", "dependencies.dependency.version", "?4.12@pom.xml:4", pom("${jg}", "", "junit", ""))
	check(t, "the profile's key an expression", "dependencies.dependency.version", "?4.12@pom.xml:4", pom("junit", "", "${jg}", ""))
	check(t, "a plugin", "build.plugins.plugin.version", "?3.13.0@pom.xml:5", pom("junit", "", "junit", ""))
	check(t, "the project's key not known", "dependencies.dependency.version", "?4.12@pom.xml:4", pom("junit", "<type>${env.T}</type>", "junit", ""))
	check(t, "a profile's key not known", "dependencies.dependency.version", `error: pom.xml: line 7: the groupId of the entry at line 7, "${env.G}", is not known before Maven runs...`, pom("junit", "", "${env.G}", ""))
	check(t, "an empty classifier, the project's", "dependencies.dependency.version", "?4.12@pom.xml:4", pom("junit", "<classifier/>", "junit", ""))
	check(t, "an empty classifier, the profile's", "dependencies.dependency.version", "?4.12@pom.xml:4", pom("junit", "", "junit", "<classifier/>"))
	check(t, "an empty classifier, managed", "dependencyManagement.dependencies.dependency.version", `4.12.0@pom.xml:3 | ?4.13.2@pom.xml:5 if profile "p" of pom.xml is active`, accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId><version>1</version>
<dependencyManagement><dependencies>`+dep("junit", "junit", "<version>4.12</version><classifier/>")+`</dependencies></dependencyManagement>
<profiles><profile><id>p</id><activation><activeByDefault>true</activeByDefault></activation>
<dependencyManagement><dependencies>`+dep("junit", "junit", "<version>4.13.2</version>")+`</dependencies></dependencyManagement>
</profile></profiles>
`)))
	check(t, "a classifier that expands to nothing", "dependencies.dependency.version", "?4.12@pom.xml:4", accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId><version>1</version>
<properties><e></e></properties>
<dependencies>`+dep("junit", "junit", "<version>4.12</version><classifier>${e}</classifier>")+`</dependencies>
<profiles><profile><id>p</id><activation><activeByDefault>true</activeByDefault></activation>
<dependencies>`+dep("junit", "junit", "<version>4.13.2</version>")+`</dependencies>
</profile></profiles>
`)))
	check(t, "a plugin's groupId as written", "build.plugins.plugin.version", "?3.13.0@pom.xml:4", accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId><version>1</version>
<properties><cp>maven-compiler-plugin</cp></properties>
<build><plugins><plugin><groupId>org.apache.maven.plugins</groupId><artifactId>${cp}</artifactId><version>3.13.0</version></plugin></plugins></build>
<profiles><profile><id>p</id><activation><activeByDefault>true</activeByDefault></activation>
<build><plugins>`+plug("maven-compiler-plugin", "<version>3.1</version>")+`</plugins></build>
</profile></profiles>
`)))
	check(t, "two profiles add one key", "dependencies.dependency.version", `?1@pom.xml:3 if profile "p" of pom.xml is active | ?2@pom.xml:4 if profile "q" of pom.xml is active`, accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>a</artifactId><version>1</version>
<profiles><profile><id>p</id><dependencies>`+dep("x", "lib", "<version>1</version>")+`</dependencies></profile>
<profile><id>q</id><dependencies>`+dep("x", "lib", "<version>2</version>")+`</dependencies></profile></profiles>
`)))
}
