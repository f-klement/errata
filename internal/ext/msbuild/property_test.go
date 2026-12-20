package msbuild

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Every value lies inside its file, on the line errata counts for where
// its value starts, whatever the files hold: a Directory.Build.props and a
// project that set the same properties and reference packages, with
// values as elements and as attributes, written across lines, with LF and
// CRLF line ends and blank lines and comments between. The oracle counts
// the line of the offset each last definition was written at with
// lineend, as every built in reader counts lines; the project's value
// wins over the props file's.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		props, project := &gen{t: t, path: "Directory.Build.props"}, &gen{t: t, path: "src/a.csproj"}
		want := map[string]string{}
		props.write("<Project>" + props.end())
		project.write(`<Project Sdk="Microsoft.NET.Sdk">` + project.end())
		for _, g := range []*gen{props, project} {
			for range rapid.IntRange(0, 4).Draw(t, "groups") {
				g.group(want)
			}
			g.write("</Project>" + g.end())
		}
		files := []wire.File{accepttest.File(props.path, props.b.String()), accepttest.File(project.path, project.b.String()), empty("Directory.Packages.props"), empty("Directory.Build.targets")}
		for _, name := range []string{"P0", "P1", "P2"} {
			check(t, prop(t, name, files...), want["p:"+name], files)
		}
		for _, name := range []string{"K0", "K1", "K2"} {
			check(t, pkg(t, name, files...), want["k:"+name], files)
		}
	})
}

// check fails unless got is the one value want, on a line of its file,
// or none when want is "".
func check(t *rapid.T, got wire.ExtractReply, want string, files []wire.File) {
	g := shown(got)
	if want == "" {
		if len(got.Values) > 0 {
			t.Fatalf("got %q, want no value or, as the SDK may set it, an error\n%s", g, dump(files))
		}
		return
	}
	if len(g) != 1 || g[0] != want {
		t.Fatalf("got %q, want %q\n%s", g, want, dump(files))
	}
	v := got.Values[0]
	for _, f := range files {
		if f.Path == v.File && v.Line < 1 {
			t.Fatalf("the value %q is at %s:%d, the file as a whole\n%s", *v.Text, v.File, v.Line, dump(files))
		}
	}
}

// dump shows files for a failure.
func dump(files []wire.File) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.Path + ":\n" + strconv.Quote(string(f.Data)) + "\n")
	}
	return b.String()
}

// gen writes one file and records the values it expects of it.
type gen struct {
	t    *rapid.T
	path string
	b    strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, after a blank line or a comment or not.
func (g *gen) end() string {
	e := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "end")
	return rapid.SampledFrom([]string{"", e, "<!-- c -->" + e}).Draw(g.t, "gap") + e
}

// line is the line the next byte written lies on.
func (g *gen) line() int {
	return lineend.Line([]byte(g.b.String()), g.b.Len())
}

// group writes a PropertyGroup or an ItemGroup of package references.
func (g *gen) group(want map[string]string) {
	if rapid.Bool().Draw(g.t, "items") {
		g.write("<ItemGroup>" + g.end())
		for range rapid.IntRange(1, 3).Draw(g.t, "refs") {
			g.reference(want)
		}
		g.write("</ItemGroup>" + g.end())
		return
	}
	g.write("<PropertyGroup>" + g.end())
	for range rapid.IntRange(1, 3).Draw(g.t, "props") {
		name := "P" + strconv.Itoa(rapid.IntRange(0, 2).Draw(g.t, "prop"))
		value := rapid.StringMatching(`[a-z0-9.]{1,8}`).Draw(g.t, "value")
		want["p:"+name] = g.path + ":" + strconv.Itoa(g.line()) + "=" + value + " key " + name + " when project src/a.csproj"
		g.write("<" + name + ">" + value + "</" + name + ">" + g.end())
	}
	g.write("</PropertyGroup>" + g.end())
}

// reference writes a PackageReference of a package not referenced yet, if
// the one drawn is not, its version as an attribute on the
// element's line or a line of its own, or as an element.
func (g *gen) reference(want map[string]string) {
	name := "K" + strconv.Itoa(rapid.IntRange(0, 2).Draw(g.t, "pkg"))
	if _, ok := want["k:"+name]; ok {
		return
	}
	version := rapid.StringMatching(`[0-9]{1,2}\.[0-9]{1,2}`).Draw(g.t, "version")
	g.write(`<PackageReference Include="` + name + `"`)
	var line int
	switch rapid.IntRange(0, 2).Draw(g.t, "form") {
	case 0:
		line = g.line()
		g.write(` Version="` + version + `" />` + g.end())
	case 1:
		g.write(rapid.SampledFrom([]string{"\n", "\r\n", "\n\r\n"}).Draw(g.t, "inside"))
		line = g.line()
		g.write(`  Version="` + version + `" />` + g.end())
	default:
		g.write(">" + g.end())
		line = g.line()
		g.write("<Version>" + version + "</Version>" + g.end() + "</PackageReference>" + g.end())
	}
	want["k:"+name] = g.path + ":" + strconv.Itoa(line) + "=" + version + " key " + name + " when project src/a.csproj"
}
