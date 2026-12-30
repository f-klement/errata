package maven

import (
	"fmt"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

var sprintf = fmt.Sprintf

// parentPOM is a parent at the top, named g:root:1.0.
var parentPOM = accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1.0</version><packaging>pom</packaging>
<description>the root</description>
<properties><lib.version>2.0</lib.version></properties>
`))

// childOf is a child POM at core/pom.xml whose parent element is parent.
func childOf(parent string) string {
	return pomText(parent + "\n<artifactId>core</artifactId>\n<properties><v>${lib.version}</v></properties>\n")
}

// A parent is found at relativePath, ../pom.xml when it is left out, or a
// directory's pom.xml, and gives the child what it leaves out. The
// planted break: the default relativePath dropped.
func TestChainFindsTheParent(t *testing.T) {
	ref := `<parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version>%s</parent>`
	for _, c := range []struct{ name, rel string }{
		{"the default", ""},
		{"a file", "<relativePath>../pom.xml</relativePath>"},
		{"a directory", "<relativePath>..</relativePath>"},
	} {
		child := accepttest.File("core/pom.xml", childOf(sprintf(ref, c.rel)))
		check(t, c.name, inContext("properties.v", "pom.xml"), "2.0@pom.xml:4", parentPOM, child)
		check(t, c.name, inContext("description", "pom.xml"), "the root@pom.xml:3", parentPOM, child)
		check(t, c.name, inContext("version", "pom.xml"), "1.0.0@core/pom.xml:2", parentPOM, child)
	}
}

// A parent Maven would read from a repository is unknown, and the error
// names its coordinates, but only for a lookup that needs it: the child's
// own artifactId still reads. Each case is one way Maven goes past the
// files: an empty relativePath, a path outside the repository, a file not
// sent, other coordinates at the path, and a version range. The planted
// break: a parent at the path read whatever its coordinates.
func TestChainStopsAtAParentErrataCannotRead(t *testing.T) {
	for _, c := range []struct{ name, parent, want string }{
		{"empty", `<relativePath/>`, "error: core/pom.xml: the parent g:root:1.0 has an empty relativePath, so Maven reads it from a repository..."},
		{"outside", `<relativePath>../../pom.xml</relativePath>`, `error: core/pom.xml: the parent g:root:1.0: the path "../../pom.xml" names a file outside the repository...`},
		{"not sent", `<relativePath>../base/pom.xml</relativePath>`, "error: core/pom.xml: the parent g:root:1.0, at base/pom.xml, which the entry does not send..."},
	} {
		child := accepttest.File("core/pom.xml", childOf(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version>`+c.parent+`</parent>`))
		check(t, c.name, inContext("properties.v", "pom.xml"), c.want, parentPOM, child)
		check(t, c.name, inContext("artifactId", "pom.xml"), "core@core/pom.xml:3", parentPOM, child)
	}
	other := accepttest.File("core/pom.xml", childOf(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>0.9</version></parent>`))
	check(t, "other version", inContext("properties.v", "pom.xml"), "error: core/pom.xml: the parent element names g:root:0.9, and pom.xml at its relativePath is g:root:1.0...", parentPOM, other)
	ranged := accepttest.File("core/pom.xml", childOf(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>[1.0,2.0)</version></parent>`))
	check(t, "range", inContext("properties.v", "pom.xml"), "error: core/pom.xml: the parent g:root:[1.0,2.0) names a version range...", parentPOM, ranged)
	jar := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>root</artifactId><version>1.0</version>\n"))
	child := accepttest.File("core/pom.xml", childOf(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version></parent>`))
	check(t, "packaging", inContext("properties.v", "pom.xml"), "error: core/pom.xml: its parent pom.xml has packaging jar, and Maven takes only pom for a parent", jar, child)
}

// Parents that come back around are an error, as they are to Maven.
func TestChainRefusesACycle(t *testing.T) {
	a := accepttest.File("a/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>b</artifactId><version>1</version><relativePath>../b</relativePath></parent>\n<artifactId>a</artifactId><packaging>pom</packaging>\n"))
	b := accepttest.File("b/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>a</artifactId><version>1</version><relativePath>../a</relativePath></parent>\n<artifactId>b</artifactId><packaging>pom</packaging>\n"))
	check(t, "cycle", "description", "error: a/pom.xml: its parents come back to it through b/pom.xml...", a, b)
}

// A child's property, and one of its profile's, outranks its parent's,
// in a path and in an expression, and a value a parent writes with
// ${project.*} is the child's own field. The planted breaks: the farthest
// POM's property winning, in a path and in an expression.
func TestChainChildOutranksParent(t *testing.T) {
	root := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1.0</version><packaging>pom</packaging>
<properties><x>parent</x><name.of>${project.artifactId}</name.of></properties>
`))
	child := accepttest.File("core/pom.xml", pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1.0</version></parent>
<artifactId>core</artifactId>
<properties><x>child</x></properties>
<name>${name.of}</name><description>${x}</description>
`))
	check(t, "own", inContext("properties.x", "pom.xml"), "child@core/pom.xml:4", root, child)
	check(t, "an expression", inContext("description", "pom.xml"), "child@core/pom.xml:4", root, child)
	check(t, "a parent's expression", inContext("name", "pom.xml"), "core@core/pom.xml:3", root, child)
}
