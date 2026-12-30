package maven

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// plug is a plugin element of artifactId a, with the elements of rest.
func plug(a, rest string) string {
	return "<plugin><artifactId>" + a + "</artifactId>" + rest + "</plugin>"
}

// A plugin's version is the nearest POM's that sets one, as Maven merges a
// parent's plugin field by field; one no POM sets comes from
// pluginManagement, nearest first; and one nothing sets is Maven's own
// choice, by its version, so not literal with no text, at the plugin. The
// planted breaks: pluginManagement read before the plugin's own version,
// and the version nothing sets given as literal.
func TestPluginVersions(t *testing.T) {
	root := accepttest.File("pom.xml", pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>
<properties><surefire.version>3.2.5</surefire.version></properties>
<build>
<pluginManagement><plugins>`+plug("maven-surefire-plugin", "<version>${surefire.version}</version>")+plug("maven-jar-plugin", "<version>3.4.1</version>")+`</plugins></pluginManagement>
<plugins>`+plug("maven-compiler-plugin", "<version>3.13.0</version>")+`</plugins>
</build>
`))
	child := accepttest.File("c/pom.xml", pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1</version></parent><artifactId>c</artifactId>
<build><plugins>
`+plug("maven-compiler-plugin", "<configuration/>")+`
`+plug("maven-surefire-plugin", "")+`
`+plug("maven-antrun-plugin", "")+`
<plugin><groupId>org.codehaus.mojo</groupId><artifactId>exec-maven-plugin</artifactId><version>3.5.0</version></plugin>
</plugins>
<pluginManagement><plugins>`+plug("maven-jar-plugin", "<version>3.3.0</version>")+`</plugins></pluginManagement>
</build>
`))
	ctx := func(p string) string { return inContext(p, "pom.xml") }
	for _, c := range []struct{ name, path, want string }{
		{"merged", "build.plugins.plugin[artifactId=maven-compiler-plugin].version", "3.13.0@pom.xml:6"},
		{"managed", "build.plugins.plugin[artifactId=maven-surefire-plugin].version", "3.2.5@pom.xml:3"},
		{"Maven's own", "build.plugins.plugin[artifactId=maven-antrun-plugin].version", "?@c/pom.xml:6"},
		{"a groupId", "build.plugins.plugin[groupId=org.codehaus.mojo].version", "3.5.0@c/pom.xml:7"},
		{"the default groupId", "build.plugins.plugin[artifactId=maven-antrun-plugin].groupId", "org.apache.maven.plugins@c/pom.xml:6"},
		{"managed, nearest", "build.pluginManagement.plugins.plugin[artifactId=maven-jar-plugin].version", "3.3.0@c/pom.xml:9"},
	} {
		check(t, c.name, ctx(c.path), c.want, root, child)
	}
}

// A parent's plugin that sets inherited, on itself or an execution, may
// or may not reach the child, so a path through the child's plugins is
// refused; the POM's own inherited is no question. The planted break: an
// execution's inherited left out of the plugin's.
func TestPluginInheritedIsRefused(t *testing.T) {
	root := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>\n<build><plugins>"+plug("maven-source-plugin", "<version>3</version><inherited>false</inherited>")+"</plugins></build>\n"))
	child := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>root</artifactId><version>1</version></parent><artifactId>c</artifactId>\n"))
	check(t, "inherited", inContext("build.plugins.plugin.version", "pom.xml"), "error: pom.xml: line 3: the plugin org.apache.maven.plugins:maven-source-plugin sets inherited...", root, child)
	check(t, "own", inContext("build.plugins.plugin.version", "c/pom.xml"), "3.0.0@pom.xml:3", root, child)
	execution := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>\n<build><plugins>"+plug("maven-source-plugin", "<version>3</version><executions><execution><id>x</id><inherited>false</inherited></execution></executions>")+"</plugins></build>\n"))
	check(t, "an execution's", inContext("build.plugins.plugin.version", "pom.xml"), "error: pom.xml: line 3: the plugin org.apache.maven.plugins:maven-source-plugin sets inherited...", execution, child)
	managed := func(parentEntry string) []wire.File {
		return []wire.File{
			accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>\n<build><pluginManagement><plugins>"+plug(parentEntry, "<version>3.4.1</version><inherited>false</inherited>")+"</plugins></pluginManagement></build>\n")),
			accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>root</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<build><pluginManagement><plugins>"+plug("maven-compiler-plugin", "<version>3.13.0</version>")+"</plugins></pluginManagement>\n<plugins>"+plug("maven-compiler-plugin", "")+"</plugins></build>\n")),
		}
	}
	const mpath = "build.plugins.plugin[artifactId=maven-compiler-plugin].version"
	check(t, "k7: a parent's managed jar plugin sets inherited", inContext(mpath, "pom.xml"), "3.13.0@c/pom.xml:3", managed("maven-jar-plugin")...)
	check(t, "a parent's managed entry of the key sets inherited", inContext(mpath, "pom.xml"), "error: pom.xml: line 3: the plugin org.apache.maven.plugins:maven-compiler-plugin sets inherited...", managed("maven-compiler-plugin")...)
}

// Two build plugins that are one key only once expanded, such as ${cp}
// and maven-compiler-plugin, both stand in the model Maven interpolates,
// and Maven 3.9.11 builds with the later one, a child's over its
// parent's: probes j8a, j8b and j8c of the review compile with 3.13.0,
// 3.11.0 and 3.11.0. Neither version is literal, and another plugin's
// stays so. Of two pluginManagement entries that meet only once expanded
// Maven manages the plugin with the later one's version too (j8d), so the
// version a build plugin takes from them is not literal; one entry alone
// gives it as literal. A managed entry errata cannot expand may be the
// key, so it refuses: Maven 3.9.11 builds with the child's undefined
// ${nope} 3.11.0 under -Dnope=maven-compiler-plugin (review pass 6, k3
// with ${nope}), not the parent's 3.13.0. The planted breaks: the
// grouping kept to dependencies, the managed version's split left out,
// and the entry errata cannot expand passed over.
func TestPluginsOfOneArtifact(t *testing.T) {
	head := "<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n<properties><cp>maven-compiler-plugin</cp></properties>\n"
	cp := plug("${cp}", "<version>3.11.0</version>")
	mcp := plug("maven-compiler-plugin", "<version>3.13.0</version>")
	jar := plug("maven-jar-plugin", "<version>3.4.1</version>")
	pom := func(plugins string) wire.File {
		return accepttest.File("pom.xml", pomText(head+"<build><plugins>"+plugins+"</plugins></build>\n"))
	}
	const path = "build.plugins.plugin.version"
	check(t, "j8a: ${cp}, then maven-compiler-plugin", path, "?3.11.0@pom.xml:4 | ?3.13.0@pom.xml:4 | 3.4.1@pom.xml:4", pom(cp+mcp+jar))
	check(t, "j8b: maven-compiler-plugin, then ${cp}", path, "?3.13.0@pom.xml:4 | ?3.11.0@pom.xml:4", pom(mcp+cp))
	check(t, "the default groupId written", path, "?3.11.0@pom.xml:4 | ?3.13.0@pom.xml:4", pom(cp+plug("maven-compiler-plugin", "<groupId>org.apache.maven.plugins</groupId><version>3.13.0</version>")))
	check(t, "another groupId", path, "3.11.0@pom.xml:4 | 3.13.0@pom.xml:4", pom(cp+plug("maven-compiler-plugin", "<groupId>x</groupId><version>3.13.0</version>")))
	root := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>par</artifactId><version>1</version><packaging>pom</packaging>\n<build><plugins>"+mcp+"</plugins></build>\n"))
	child := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>par</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<properties><cp>maven-compiler-plugin</cp></properties>\n<build><plugins>"+cp+jar+"</plugins></build>\n"))
	check(t, "j8c: the parent's maven-compiler-plugin, the child's ${cp}", inContext(path, "pom.xml"), "?3.11.0@c/pom.xml:4 | 3.4.1@c/pom.xml:4 | ?3.13.0@pom.xml:3", root, child)
	managed := func(entries string) wire.File {
		return accepttest.File("pom.xml", pomText(head+"<build><pluginManagement><plugins>"+entries+"</plugins></pluginManagement>\n<plugins>"+plug("maven-compiler-plugin", "")+"</plugins></build>\n"))
	}
	const mpath = "build.plugins.plugin[artifactId=maven-compiler-plugin].version"
	check(t, "j8d: managed by ${cp}, then maven-compiler-plugin", mpath, "?3.11.0@pom.xml:4", managed(cp+mcp))
	check(t, "managed by ${cp} alone", mpath, "3.11.0@pom.xml:4", managed(cp))
	proot := accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>par</artifactId><version>1</version><packaging>pom</packaging>\n<build><pluginManagement><plugins>"+mcp+"</plugins></pluginManagement></build>\n"))
	pchild := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>par</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<properties><cp>maven-compiler-plugin</cp></properties>\n<build><pluginManagement><plugins>"+cp+"</plugins></pluginManagement>\n<plugins>"+plug("maven-compiler-plugin", "")+"</plugins></build>\n"))
	check(t, "managed by the child's ${cp} and the parent's maven-compiler-plugin", inContext(mpath, "pom.xml"), "?3.11.0@c/pom.xml:4", proot, pchild)
	nchild := accepttest.File("c/pom.xml", pomText("<parent><groupId>g</groupId><artifactId>par</artifactId><version>1</version></parent><artifactId>c</artifactId>\n<build><pluginManagement><plugins>"+plug("${nope}", "<version>3.11.0</version>")+"</plugins></pluginManagement>\n<plugins>"+plug("maven-compiler-plugin", "")+"</plugins></build>\n"))
	check(t, "managed by the child's undefined ${nope} and the parent's maven-compiler-plugin", inContext(mpath, "pom.xml"), `error: c/pom.xml: line 3: the artifactId of the entry at line 3, "${nope}", is not known before Maven runs, so errata cannot tell which entry it is`, proot, nchild)
}
