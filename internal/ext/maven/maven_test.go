package maven

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// tb is what the helpers need of a test, so a property test's *rapid.T
// can call them too.
type tb interface {
	Helper()
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

// got is what reading path from files gives, as one string: each value as
// text@file:line, with a ? before one not literal and " if <condition>"
// after one with a condition, joined by " | "; or "error: <message>", or
// "none: <reason>".
func got(t tb, path string, files ...wire.File) string {
	t.Helper()
	return gotSpec(t, `{"path": `+strconv.Quote(path)+`}`, files...)
}

// gotSpec is got for a whole spec.
func gotSpec(t tb, spec string, files ...wire.File) string {
	t.Helper()
	r := ext.Within(1<<20).Extract(t, spec, files...)
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "none: " + *r.NoValue
	}
	return shown(r.Values)
}

// shown writes values as got does.
func shown(values []wire.Value) string {
	var parts []string
	for _, v := range values {
		s := *v.Text + "@" + v.File + ":" + strconv.Itoa(v.Line)
		if v.NotLiteral {
			s = "?" + s
		}
		if v.Condition != nil {
			s += " if " + *v.Condition
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " | ")
}

// pomText is a POM file's text: a project element around body.
func pomText(body string) string {
	return "<project xmlns=\"http://maven.apache.org/POM/4.0.0\">\n" + body + "</project>\n"
}

// inContext is the spec of path with context, the files read only as
// the others' parents and BOMs.
func inContext(path string, context ...string) string {
	c, _ := json.Marshal(context)
	return `{"path": ` + strconv.Quote(path) + `, "context": ` + string(c) + `}`
}

// check fails t unless what reading path, or a spec when it is a JSON
// object, from files gives is want, or starts with it when want ends in
// "...".
func check(t *testing.T, name, path, want string, files ...wire.File) {
	t.Helper()
	spec := path
	if !strings.HasPrefix(path, "{") {
		spec = `{"path": ` + strconv.Quote(path) + `}`
	}
	g := gotSpec(t, spec, files...)
	prefix, isPrefix := strings.CutSuffix(want, "...")
	if g != want && (!isPrefix || !strings.HasPrefix(g, prefix)) {
		t.Errorf("%s: %s gives\n  %s\nwant\n  %s", name, path, g, want)
	}
}

// A version of one or two numbers is written out to three (writtenOut),
// the project's, its parent's, a dependency's and a plugin's, since Maven
// compares 1.2 as 1.2.0 (ComparableVersion of Maven 3.9.16). A version of
// three numbers, one with a qualifier, a range and a property stay as
// written. Planted breaks: writtenOut adding one zero only; values
// writing out a property; values leaving parent.version out.
func TestAShortVersionIsWrittenOut(t *testing.T) {
	f := func(version, rest string) wire.File {
		return accepttest.File("pom.xml", pomText("<parent><groupId>g</groupId><artifactId>p</artifactId><version>3</version><relativePath/></parent>\n<artifactId>a</artifactId><version>"+version+"</version>\n<properties><version>17</version></properties>\n"+rest))
	}
	for version, want := range map[string]string{"1.2": "1.2.0", "2": "2.0.0", "1.2.3": "1.2.3", "33.0-jre": "33.0-jre", "1.2.0.1": "1.2.0.1"} {
		check(t, version, "version", want+"@pom.xml:3", f(version, ""))
	}
	check(t, "the parent's", "parent.version", "3.0.0@pom.xml:2", f("1", ""))
	check(t, "a property", "properties.version", "17@pom.xml:4", f("1", ""))
	own := func(rest string) wire.File {
		return accepttest.File("pom.xml", pomText("<groupId>g</groupId><artifactId>a</artifactId><version>1</version>\n"+rest))
	}
	deps := "<dependencies>" + dep("x", "a", "<version>4.12</version>") + dep("x", "b", "<version>[1.0,2.0)</version>") + "</dependencies>\n"
	check(t, "dependencies", "dependencies.dependency.version", "4.12.0@pom.xml:3 | [1.0,2.0)@pom.xml:3", own(deps))
	plugins := "<build><plugins><plugin><artifactId>m</artifactId><version>3.1</version></plugin></plugins></build>\n"
	check(t, "a plugin", "build.plugins.plugin.version", "3.1.0@pom.xml:3", own(plugins))
}
