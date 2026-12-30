package maven

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// dep is a dependency element of g and a, with the elements of rest.
func dep(g, a, rest string) string {
	return "<dependency><groupId>" + g + "</groupId><artifactId>" + a + "</artifactId>" + rest + "</dependency>"
}

// A dependency with no version takes its managed one: the nearest POM's
// dependencyManagement first, matched by its key once expanded, then the
// BOMs the chain imports, the first that manages it. The value stands
// where the version is written, in a parent or a BOM. The planted breaks:
// the BOMs read before the POMs' own management, and the last BOM read
// first.
func TestManagedVersions(t *testing.T) {
	bom1 := accepttest.File("bom/pom.xml", pomText(`<groupId>g</groupId><artifactId>bom</artifactId><version>3</version><packaging>pom</packaging>
<properties><slf.version>2.0.9</slf.version></properties>
<dependencyManagement><dependencies>
`+dep("org.slf4j", "slf4j-api", "<version>${slf.version}</version>")+`
`+dep("com.google.guava", "guava", "<version>1-from-bom</version>")+`
</dependencies></dependencyManagement>
`))
	bom2 := accepttest.File("bom2/pom.xml", pomText(`<groupId>g</groupId><artifactId>bom2</artifactId><version>1</version><packaging>pom</packaging>
<dependencyManagement><dependencies>
`+dep("org.slf4j", "slf4j-api", "<version>9-second</version>")+`
`+dep("junit", "junit", "<version>4.13.2</version>")+`
</dependencies></dependencyManagement>
`))
	root := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1.0</version><packaging>pom</packaging>
<properties><guava.version>33.0-jre</guava.version><bom.version>3</bom.version></properties>
<dependencyManagement><dependencies>
`+dep("g", "bom", "<version>${bom.version}</version><type>pom</type><scope>import</scope>")+`
`+dep("g", "bom2", "<version>1</version><type>pom</type><scope>import</scope>")+`
`+dep("${project.groupId}.x", "own", "<version>${project.version}</version><scope>test</scope>")+`
`+dep("com.google.guava", "guava", "<version>${guava.version}</version>")+`
</dependencies></dependencyManagement>
`))
	child := accepttest.File("core/pom.xml", pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version></parent>
<artifactId>core</artifactId>
<dependencies>
`+dep("com.google.guava", "guava", "")+`
`+dep("org.slf4j", "slf4j-api", "")+`
`+dep("junit", "junit", "<version>4.12</version>")+`
`+dep("g.x", "own", "")+`
</dependencies>
`))
	files := []string{"pom.xml", "bom/pom.xml", "bom2/pom.xml"}
	for _, c := range []struct{ name, path, want string }{
		{"the POM's own management", "dependencies.dependency[artifactId=guava].version", "33.0-jre@pom.xml:3"},
		{"the first BOM's", "dependencies.dependency[artifactId=slf4j-api].version", "2.0.9@bom/pom.xml:3"},
		{"the dependency's own", "dependencies.dependency[artifactId=junit].version", "4.12.0@core/pom.xml:7"},
		{"an expanded key", "dependencies.dependency[groupId=g.x].version", "1.0.0@core/pom.xml:2"},
		{"a managed scope", "dependencies.dependency[artifactId=own].scope", "test@pom.xml:7"},
		{"every one", "dependencies.dependency.artifactId", "guava@core/pom.xml:5 | slf4j-api@core/pom.xml:6 | junit@core/pom.xml:7 | own@core/pom.xml:8"},
	} {
		check(t, c.name, inContext(c.path, files...), c.want, root, bom1, bom2, child)
	}
	check(t, "the effective management", inContext("dependencyManagement.dependencies.dependency.version", "core/pom.xml", "bom/pom.xml", "bom2/pom.xml"),
		"1.0.0@pom.xml:2 | 33.0-jre@pom.xml:3 | 2.0.9@bom/pom.xml:3 | 4.13.2@bom2/pom.xml:5", root, bom1, bom2, child)
	check(t, "a BOM not sent", inContext("dependencies.dependency[artifactId=slf4j-api].version", "pom.xml"),
		"error: pom.xml: line 5: the BOM g:bom:3 it imports is not among the files errata was sent...", root, child)
	check(t, "a key the POM manages needs no BOM", inContext("dependencies.dependency[artifactId=guava].version", "pom.xml"), "33.0-jre@pom.xml:3", root, child)
}

// A dependency no POM manages has no version Maven can build with, which
// is an error naming it; and BOMs that import each other in a circle are
// an error, as Maven makes them one.
func TestManagedVersionMissingOrCircular(t *testing.T) {
	p := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<dependencies>"+dep("x", "y", "")+"</dependencies>\n"))
	check(t, "unmanaged", "dependencies.dependency.version", "error: pom.xml: line 3: the dependency x:y names no version, and no dependencyManagement errata read manages it", p)
	imp := func(a, b string) string {
		return pomText("<groupId>g</groupId><artifactId>" + a + "</artifactId><version>1</version><packaging>pom</packaging>\n<dependencyManagement><dependencies>" + dep("g", b, "<version>1</version><type>pom</type><scope>import</scope>") + "</dependencies></dependencyManagement>\n<dependencies>" + dep("x", "y", "") + "</dependencies>\n")
	}
	check(t, "circular", inContext("dependencies.dependency.version", "b/pom.xml"), "error: b/pom.xml: line 3: the BOM g:a:1 it imports comes back to a/pom.xml...", accepttest.File("a/pom.xml", imp("a", "b")), accepttest.File("b/pom.xml", imp("b", "a")))
}

// A POM's dependency replaces its parent's of the same key whole, field
// by field nothing is kept; dependencies a parent declares are inherited.
func TestDependencyInheritance(t *testing.T) {
	root := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>\n<dependencies>"+dep("x", "y", "<version>1</version><scope>test</scope>")+dep("x", "z", "<version>2</version>")+"</dependencies>\n"))
	child := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>root</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<dependencies>"+dep("x", "y", "<version>5</version>")+"</dependencies>\n"))
	check(t, "versions", inContext("dependencies.dependency.version", "pom.xml"), "5.0.0@c/pom.xml:3 | 2.0.0@pom.xml:3", root, child)
	check(t, "scope", inContext("dependencies.dependency[artifactId=y].scope", "pom.xml"), "none: nothing in the 2 files matches dependencies.dependency[artifactId=y].scope", root, child)
}

// A BOM import whose coordinates errata cannot know, one the machine sets
// or one left out, is an error naming the import, since any POM might be
// the BOM. The planted break: a version the environment sets read as
// written.
func TestBOMImportOfUnknownCoordinates(t *testing.T) {
	bom := func(version string) wire.File {
		return accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<dependencyManagement><dependencies>"+dep("g", "bom", version+"<type>pom</type><scope>import</scope>")+"</dependencies></dependencyManagement>\n<dependencies>"+dep("x", "y", "")+"</dependencies>\n"))
	}
	check(t, "the environment", "dependencies.dependency.version", `error: pom.xml: line 3: the BOM import's version, ${env.V}, is not known before Maven runs...`, bom("<version>${env.V}</version>"))
	check(t, "no version", "dependencies.dependency.version", "error: pom.xml: line 3: the BOM import names no version", bom(""))
}

// bomOf is the POM of the BOM g:a:1 at dir/pom.xml, with body after its
// coordinates.
func bomOf(dir, a, body string) wire.File {
	return accepttest.File(dir+"/pom.xml", pomText("<groupId>g</groupId><artifactId>"+a+"</artifactId><version>1</version><packaging>pom</packaging>\n"+body))
}

// imports is a dependencyManagement that imports the BOMs g:a:1 of each
// of as, in order.
func imports(as ...string) string {
	var b strings.Builder
	for _, a := range as {
		b.WriteString(dep("g", a, "<version>1</version><type>pom</type><scope>import</scope>"))
	}
	return "<dependencyManagement><dependencies>" + b.String() + "</dependencies></dependencyManagement>\n"
}

// Maven builds an imported BOM with its profiles active as the build's
// are, so a BOM's profile that manages a key, or imports a BOM, may change
// what the BOM gives; and a profile of the importer that manages a key a
// BOM supplies replaces the BOM's entry when it is active, since Maven
// puts the profile's in before it imports. Maven 3.9.11 gives 2-profile
// for each with the profile active. The planted breaks: the BOM's
// profiles left out of the version's sureness, and the importer's profile
// matched against its own entries alone.
func TestBOMProfiles(t *testing.T) {
	withProfile := bomOf("bom", "bom", "<dependencyManagement><dependencies>"+dep("x", "lib", "<version>1-plain</version>")+`</dependencies></dependencyManagement>
<profiles><profile><id>p</id><activation><activeByDefault>true</activeByDefault></activation>
<dependencyManagement><dependencies>`+dep("x", "lib", "<version>2-profile</version>")+`</dependencies></dependencyManagement>
</profile></profiles>
`)
	app := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("bom")+"<dependencies>"+dep("x", "lib", "")+"</dependencies>\n"))
	check(t, "a BOM's profile", inContext("dependencies.dependency.version", "bom/pom.xml"), "?1-plain@bom/pom.xml:3", app, withProfile)
	outer := bomOf("outer", "outer", imports("bom"))
	viaOuter := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("outer")+"<dependencies>"+dep("x", "lib", "")+"</dependencies>\n"))
	check(t, "a profile of a BOM a BOM imports", inContext("dependencies.dependency.version", "bom/pom.xml", "outer/pom.xml"), "?1-plain@bom/pom.xml:3", viaOuter, outer, withProfile)
	onlyProfile := bomOf("first", "first", "<profiles><profile><id>q</id><dependencyManagement><dependencies>"+dep("x", "lib", "<version>3-first</version>")+"</dependencies></dependencyManagement></profile></profiles>\n")
	plain := bomOf("bom", "bom", "<dependencyManagement><dependencies>"+dep("x", "lib", "<version>1-bom</version>")+"</dependencies></dependencyManagement>\n")
	twoBOMs := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("first", "bom")+"<dependencies>"+dep("x", "lib", "")+"</dependencies>\n"))
	check(t, "an earlier BOM's profile", inContext("dependencies.dependency.version", "bom/pom.xml", "first/pom.xml"), "?1-bom@bom/pom.xml:3", twoBOMs, onlyProfile, plain)
	consumer := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("bom")+"<profiles><profile><id>p</id><dependencyManagement><dependencies>"+dep("x", "lib", "<version>2-profile</version>")+"</dependencies></dependencyManagement></profile></profiles>\n"))
	check(t, "the importer's profile", inContext("dependencyManagement.dependencies.dependency.version", "bom/pom.xml"), "?1-bom@bom/pom.xml:3", consumer, plain)
	check(t, "the BOM's own list is left as it was", inContext("dependencyManagement.dependencies.dependency.version", "pom.xml"), "1-bom@bom/pom.xml:3", consumer, plain)
	other := accepttest.File("b/pom.xml", pomText("<groupId>g</groupId><artifactId>b</artifactId><version>1</version>\n"+imports("bom")))
	check(t, "another importer in the same request", inContext("dependencyManagement.dependencies.dependency.version", "bom/pom.xml"), "?1-bom@bom/pom.xml:3 | 1-bom@bom/pom.xml:3", consumer, other, plain)
	cond := ` if profile "q" of first/pom.xml is active`
	check(t, "a later BOM's plain entry", inContext("dependencyManagement.dependencies.dependency.version", "bom/pom.xml", "first/pom.xml"), "?3-first@first/pom.xml:3"+cond+" | ?1-bom@bom/pom.xml:3", twoBOMs, onlyProfile, plain)
}

// Each BOM's entries are keyed in the BOM's own model, whose properties
// may differ from its importer's: inner sets lg=x and manages ${lg}:lib,
// outer sets lg=y and imports inner, so the entry is x:lib, and the app's
// later BOM other gives y:lib but not x:lib. Maven 3.9.11 gives x:lib
// 1-inner and y:lib 4-other. The planted break:
// the entry keyed in the importing BOM's model.
func TestABOMEntryIsKeyedInItsOwnModel(t *testing.T) {
	inner := bomOf("inner", "inner", "<properties><lg>x</lg></properties>\n<dependencyManagement><dependencies>"+dep("${lg}", "lib", "<version>1-inner</version>")+"</dependencies></dependencyManagement>\n")
	outer := bomOf("outer", "outer", "<properties><lg>y</lg></properties>\n"+imports("inner"))
	other := bomOf("other", "other", "<dependencyManagement><dependencies>"+dep("x", "lib", "<version>3-other</version>")+dep("y", "lib", "<version>4-other</version>")+"</dependencies></dependencyManagement>\n")
	app := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("outer", "other")+"<dependencies>"+dep("x", "lib", "")+dep("y", "lib", "")+"</dependencies>\n"))
	ctx := func(path string) string { return inContext(path, "inner/pom.xml", "outer/pom.xml", "other/pom.xml") }
	check(t, "the managed list", ctx("dependencyManagement.dependencies.dependency.version"), "1-inner@inner/pom.xml:4 | 4-other@other/pom.xml:3", app, inner, outer, other)
	check(t, "the versions", ctx("dependencies.dependency.version"), "1-inner@inner/pom.xml:4 | 4-other@other/pom.xml:3", app, inner, outer, other)
}

// An empty <classifier/> is a key of its own in dependencyManagement too:
// a dependency with one takes the managed entry with one, not the entry
// without. The planted break: the empty classifier dropped from the
// expanded key.
func TestAnEmptyClassifierIsManagedOnItsOwn(t *testing.T) {
	p := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<dependencyManagement><dependencies>"+dep("x", "y", "<version>1</version>")+dep("x", "y", "<version>2</version><classifier/>")+"</dependencies></dependencyManagement>\n<dependencies>"+dep("x", "y", "<classifier/>")+"</dependencies>\n"))
	check(t, "managed", "dependencies.dependency.version", "2.0.0@pom.xml:3", p)
}

// A profile that imports a BOM may add managed entries errata cannot list,
// so the managed list is refused, and it may replace an import of the
// same BOM by another version, so a version a BOM gives is not literal.
// Maven gives 2 here with the profile active. A bracket on a field such a
// profile may change cannot tell which entry the path means, and is
// refused. The planted breaks: the profile's import let through, left out
// of the version's sureness, and the bracket compared as sure.
func TestProfileImportingABOM(t *testing.T) {
	bom1 := accepttest.File("one/pom.xml", pomText("<groupId>g</groupId><artifactId>bom</artifactId><version>1</version><packaging>pom</packaging>\n<dependencyManagement><dependencies>"+dep("x", "lib", "<version>1</version><scope>test</scope>")+"</dependencies></dependencyManagement>\n"))
	bom2 := accepttest.File("two/pom.xml", pomText("<groupId>g</groupId><artifactId>bom</artifactId><version>2</version><packaging>pom</packaging>\n<dependencyManagement><dependencies>"+dep("x", "lib", "<version>2</version>")+"</dependencies></dependencyManagement>\n"))
	app := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("bom")+"<dependencies>"+dep("x", "lib", "")+"</dependencies>\n<profiles><profile><id>p</id>\n<dependencyManagement><dependencies>"+dep("g", "bom", "<version>2</version><type>pom</type><scope>import</scope>")+"</dependencies></dependencyManagement></profile></profiles>\n"))
	ctx := func(path string) string { return inContext(path, "one/pom.xml", "two/pom.xml") }
	check(t, "the managed list", ctx("dependencyManagement.dependencies.dependency.version"), `error: pom.xml: line 5: the profile "p" imports a BOM, and errata cannot list what it adds...`, app, bom1, bom2)
	check(t, "a version", ctx("dependencies.dependency.version"), "?1@one/pom.xml:3", app, bom1, bom2)
	check(t, "a bracket", ctx("dependencies.dependency[scope=test].artifactId"), "error: one/pom.xml: line 3: the scope of the entry at line 4, \"test\", is not known before Maven runs...", app, bom1, bom2)
}

// Maven's management key tells an empty <classifier/> from none, so a
// child's dependency with an empty one does not replace its parent's
// without: Maven 3.9.11 keeps both in the effective POM, and builds with
// the higher version of the two, so neither is literal. The planted
// break: the two keys made one, so the child's replaces the parent's.
func TestEmptyClassifierIsAKeyOfItsOwn(t *testing.T) {
	root := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>par</artifactId><version>1</version><packaging>pom</packaging>\n<dependencies>"+dep("x", "y", "<version>1-parent</version>")+"</dependencies>\n"))
	child := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>par</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<dependencies>"+dep("x", "y", "<version>2-child</version><classifier></classifier>")+"</dependencies>\n"))
	check(t, "both", inContext("dependencies.dependency.version", "pom.xml"), "?2-child@c/pom.xml:3 | ?1-parent@pom.xml:3", root, child)
}

// Two dependencies of one artifact under keys Maven does not merge, such
// as <classifier/> and none, stand side by side in the effective POM, and
// Maven 3.9.11 builds with the higher version whatever their order, their
// side or their file (probes f1, f4 and f8 of the review). Neither is
// literal, nor is any whose key errata cannot expand beside one it might
// be, compared as deep as both keys are known: a groupId errata does not
// know may be any, but not under another artifactId. Another artifact
// stays literal, and under dependencyManagement the two keys stay apart.
// The planted breaks: the grouping left out, or run under
// dependencyManagement too; artifacts.shared's count of the keys as deep
// as the item's, and its count of the keys known less deep, each taken
// away; an unknown groupId, and an unknown artifactId, counted as known.
func TestDeclarationsOfOneArtifact(t *testing.T) {
	pom := func(deps string) wire.File {
		return accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<dependencies>"+deps+"</dependencies>\n"))
	}
	junit := func(v, rest string) string { return dep("junit", "junit", "<version>"+v+"</version>"+rest) }
	other := dep("x", "lib", "<version>7</version>")
	const path = "dependencies.dependency.version"
	check(t, "f1: plain, then <classifier/>", path, "?4.13.2@pom.xml:3 | ?4.12@pom.xml:3 | 7.0.0@pom.xml:3", pom(junit("4.13.2", "")+junit("4.12", "<classifier/>")+other))
	check(t, "f8: <classifier/>, then plain", path, "?4.12@pom.xml:3 | ?4.13.2@pom.xml:3", pom(junit("4.12", "<classifier/>")+junit("4.13.2", "")))
	check(t, "a classifier not known", path, "?4.13.2@pom.xml:3 | ?4.12@pom.xml:3 | 7.0.0@pom.xml:3", pom(junit("4.13.2", "")+junit("4.12", "<classifier>${env.C}</classifier>")+other))
	check(t, "two classifiers not known", path, "?4.13.2@pom.xml:3 | ?4.12@pom.xml:3 | 7.0.0@pom.xml:3", pom(junit("4.13.2", "<type>${env.T}</type>")+junit("4.12", "<classifier>${env.C}</classifier>")+other))
	check(t, "a groupId not known", path, "?4.13.2@pom.xml:3 | ?5@pom.xml:3 | 7.0.0@pom.xml:3", pom(dep("${env.G}", "junit", "<version>4.13.2</version>")+dep("org.junit", "junit", "<version>5</version>")+other))
	check(t, "an artifactId not known", path, "?4.13.2@pom.xml:3 | ?7@pom.xml:3", pom(dep("junit", "${env.A}", "<version>4.13.2</version>")+other))
	check(t, "one, an artifactId not known", path, "4.13.2@pom.xml:3", pom(dep("junit", "${env.A}", "<version>4.13.2</version>")))
	check(t, "managed", "dependencyManagement.dependencies.dependency.version", "4.13.2@pom.xml:3 | 4.12.0@pom.xml:3", accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<dependencyManagement><dependencies>"+junit("4.13.2", "")+junit("4.12", "<classifier/>")+"</dependencies></dependencyManagement>\n")))
	check(t, "managed, a classifier not known", "dependencyManagement.dependencies.dependency.version", "4.13.2@pom.xml:3 | 4.12.0@pom.xml:3", accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<dependencyManagement><dependencies>"+junit("4.13.2", "")+junit("4.12", "<classifier>${env.C}</classifier>")+"</dependencies></dependencyManagement>\n")))
	root := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>par</artifactId><version>1</version><packaging>pom</packaging>\n<dependencies>"+junit("4.13.2", "")+"</dependencies>\n"))
	child := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>par</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<dependencies>"+junit("4.12", "<classifier/>")+other+"</dependencies>\n"))
	check(t, "f4: the parent's plain, the child's <classifier/>", inContext(path, "pom.xml"), "?4.12@c/pom.xml:3 | 7.0.0@c/pom.xml:3 | ?4.13.2@pom.xml:3", root, child)
}

// BOMs that each import the next two form a diamond, which a search that
// goes down every path reads as many times as Fibonacci's numbers: 40 of
// them never end. Each BOM is searched once per lookup, and listed once,
// so both answer well inside the plugin's deadline, which a search of
// every path runs past. The planted breaks: the lookup's set of searched
// BOMs, and each BOM's list worked out once, each taken away.
func TestADiamondOfBOMsIsReadOnce(t *testing.T) {
	const n = 40
	var files []wire.File
	var ctx []string
	for i := range n {
		var next []string
		for _, j := range []int{i + 1, i + 2} {
			if j < n {
				next = append(next, fmt.Sprintf("b%d", j))
			}
		}
		body := imports(next...)
		if i == n-1 {
			body = "<dependencyManagement><dependencies>" + dep("x", "lib", "<version>1</version>") + "</dependencies></dependencyManagement>\n"
		}
		files = append(files, bomOf(fmt.Sprintf("b%d", i), fmt.Sprintf("b%d", i), body))
		ctx = append(ctx, fmt.Sprintf("b%d/pom.xml", i))
	}
	files = append(files, accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>app</artifactId><version>1</version>\n"+imports("b0")+"<dependencies>"+dep("x", "nothing-manages", "")+dep("x", "lib", "")+"</dependencies>\n")))
	check(t, "a key no BOM manages", inContext("dependencies.dependency[artifactId=nothing-manages].version", ctx...), "error: pom.xml: line 4: the dependency x:nothing-manages names no version...", files...)
	check(t, "a key the last manages", inContext("dependencies.dependency[artifactId=lib].version", ctx...), fmt.Sprintf("1.0.0@b%d/pom.xml:3", n-1), files...)
	check(t, "the list", inContext("dependencyManagement.dependencies.dependency.version", ctx...), fmt.Sprintf("1.0.0@b%d/pom.xml:3", n-1), files...)
}
