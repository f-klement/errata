package msbuild

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a project and the props file beside it hold, and whatever
// property or package errata asks for, the plugin replies with a reply
// errata reads, and every value lies inside one of the files, on a line
// from 1 to its last as errata counts lines, with its text. An error names
// a file.
func FuzzMSBuild(f *testing.F) {
	f.Add([]byte(proj(` Sdk="Microsoft.NET.Sdk"`, "<PropertyGroup><V>$(W)</V></PropertyGroup>")), []byte(proj("", "<PropertyGroup><W>1</W></PropertyGroup>")), "property", "V")
	f.Add([]byte(proj("", `<ItemGroup><PackageReference Include="A" Version="1"/></ItemGroup>`)), []byte(proj("", `<ItemGroup><PackageVersion Include="A" Version="2"/></ItemGroup>`)), "package", "A")
	f.Add([]byte(proj("", `<Import Project="Directory.Build.props"/><Choose><When Condition="'$(W)' == '1'"><PropertyGroup><V>x</V></PropertyGroup></When></Choose>`)), []byte(proj("", "<PropertyGroup><W>1</W></PropertyGroup>")), "property", "V")
	f.Add([]byte("<Project>\r\n<PropertyGroup Condition=\"!(1 == 1) or 'a' != 'b'\">\r<V>a<![CDATA[b]]></V></PropertyGroup></Project>"), []byte(""), "property", "V")
	f.Fuzz(func(t *testing.T, project, props []byte, field, name string) {
		raw, err := json.Marshal(map[string]string{field: name})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "src/t.csproj", Data: project}, {Path: "Directory.Build.props", Data: props}}
		reply := ext.Within(1<<20).ExtractBuilt(t, b, files...)
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, "src/t.csproj") && !strings.HasPrefix(*reply.Error, "Directory.Build.props") {
			t.Fatalf("the error %q names no file\n%q\n%q", *reply.Error, project, props)
		}
		for _, v := range reply.Values {
			onALine(t, v)
		}
	})
}

// onALine fails the test unless v lies on a line of its file and not at
// line 0. That the file is one of the request's and has the line, errata's
// acceptance holds (ext).
func onALine(t *testing.T, v wire.Value) {
	t.Helper()
	if v.Line < 1 {
		t.Fatalf("the value %s lies at line 0", accepttest.JSON(v))
	}
}
