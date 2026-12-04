package msbuild

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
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
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "src/t.csproj", Data: project}, {Path: "Directory.Build.props", Data: props}}
		out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, "src/t.csproj") && !strings.HasPrefix(*reply.Error, "Directory.Build.props") {
			t.Fatalf("the error %q names no file\n%q\n%q", *reply.Error, project, props)
		}
		for _, v := range reply.Values {
			inside(t, v, files)
		}
	})
}

// inside fails the test unless v lies on a line of one of files and has
// its text.
func inside(t *testing.T, v wire.Value, files []wire.File) {
	t.Helper()
	for _, f := range files {
		if f.Path == v.File && v.Line >= 1 && v.Line <= len(lineend.Starts(f.Data)) && v.Text != nil {
			return
		}
	}
	out, _ := json.Marshal(v)
	t.Fatalf("the value %s lies outside the files, or lacks its text", out)
}
