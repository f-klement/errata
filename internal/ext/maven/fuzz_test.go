package maven

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzParent is the parent and BOM every fuzzed POM may name.
var fuzzParent = pomText(`<groupId>g</groupId><artifactId>root</artifactId><version>1</version><packaging>pom</packaging>
<properties><v>${project.version}</v><w>${v}-x</w></properties>
<dependencyManagement><dependencies>` + dep("x", "y", "<version>${w}</version>") + `</dependencies></dependencyManagement>
<build><pluginManagement><plugins>` + plug("p", "<version>${v}</version>") + `</plugins></pluginManagement></build>
<profiles><profile><id>a</id><properties><v>2</v></properties></profile></profiles>
`)

// Whatever a POM holds and whatever path errata sends, the plugin replies
// with a reply errata reads, and every value lies inside a file it was
// sent, on a line from 1 to that file's last as errata counts lines, with
// its text.
func FuzzMaven(f *testing.F) {
	child := pomText(`<parent><groupId>g</groupId><artifactId>root</artifactId><version>1</version></parent><artifactId>c</artifactId>
<dependencies>` + dep("x", "y", "") + `</dependencies>
<build><plugins>` + plug("p", "") + `</plugins></build>
<properties><own>${w}</own></properties>
`)
	f.Add([]byte(child), "dependencies.dependency.version")
	f.Add([]byte(child), "build.plugins.plugin.version")
	f.Add([]byte(child), "properties.own")
	f.Add([]byte(child), "properties.v")
	f.Add([]byte(fuzzParent), "dependencyManagement.dependencies.dependency[artifactId=y].version")
	f.Add([]byte(pomText("<version>${a}${b}\r\n</version><properties><a>${b}</a><b>1</b></properties>")), "version")
	f.Add([]byte("<project>\r<modules><module>a</module></modules></project>"), "modules.module")
	f.Fuzz(func(t *testing.T, data []byte, path string) {
		raw, err := json.Marshal(map[string]any{"path": path, "context": []string{"pom.xml"}})
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "pom.xml", Data: []byte(fuzzParent)}, {Path: "c/pom.xml", Data: data}, {Path: ".mvn/maven.config", Data: []byte("-Dw=z\n")}}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		for _, v := range reply.Values {
			if !inside(v, files) {
				t.Fatalf("the value %s lies outside the files, or lacks its text\n%q", out, data)
			}
		}
	})
}

// inside says whether v has a text and lies on a line of one of files.
func inside(v wire.Value, files []wire.File) bool {
	for _, f := range files {
		if f.Path == v.File {
			return v.Text != nil && v.Line >= 1 && v.Line <= len(lineend.Starts(f.Data))
		}
	}
	return false
}
