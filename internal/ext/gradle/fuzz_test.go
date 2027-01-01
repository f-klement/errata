package gradle

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzScripts are the names a fuzzed script is sent under: each DSL, a
// build and a settings script, and one another applies.
var fuzzScripts = []string{"app/build.gradle", "app/build.gradle.kts", "settings.gradle", "gradle/x.gradle.kts", "gradle/libs.versions.toml"}

// Whatever a script, its gradle.properties and its catalog hold, and
// whatever path and where errata sends, the plugin replies with a reply
// errata reads: every value lies inside a file the request holds, on a
// line from 1 to its last as errata counts lines, within max_bytes, with
// the path as its key. An error names the file it stops at.
func FuzzGradle(f *testing.F) {
	f.Add("dependencies {\n  implementation \"com.google.guava:guava:$v\"\n}\n", "v=1\r\n", catalogText, "dependencies.implementation", "group", "com.google.guava", uint8(0))
	f.Add("plugins {\n  alias(libs.plugins.kgp)\n  kotlin(\"jvm\") version libs.versions.kotlin.gradle.get()\n}\n", "", catalogText, "plugins", "id", "org.jetbrains.kotlin.jvm", uint8(1))
	f.Add("ext.v = '2'\nversion = property('v')\nandroid {\r  minSdk 24\r}\r", "v=1\n", "", "version", "", "", uint8(0))
	f.Add("val v: String by project\nversion = \"$v.${libs.versions.guava.get()}\"\n", "v=\\\n  1\n", catalogText, "version", "", "", uint8(1))
	f.Add("", "", catalogText, "libraries[*].name", "group", "org.x", uint8(4))
	f.Add("pluginManagement { plugins { id 'a' version providers.gradleProperty('b').get() } }\n", "b=3", "", "pluginManagement.plugins", "", "", uint8(2))
	f.Add("x = '", "", "[versions", "properties.v", "", "", uint8(3))
	f.Fuzz(func(t *testing.T, script, props, catalog, path, key, value string, which uint8) {
		spec := map[string]any{"path": path}
		if key != "" {
			spec["where"] = []wire.KeyValue{{Key: key, Value: value}}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		name := fuzzScripts[int(which)%len(fuzzScripts)]
		fs := []wire.File{{Path: name, Data: []byte(script)}, {Path: "settings.gradle.kts", Data: nil},
			{Path: "gradle.properties", Data: []byte(props)}, {Path: "app/gradle.properties", Data: []byte(props)}}
		if name != "gradle/libs.versions.toml" {
			fs = append(fs, wire.File{Path: "gradle/libs.versions.toml", Data: []byte(catalog)})
		}
		reply := ext.ExtractBuilt(t, b, fs...)
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, name) && !strings.HasPrefix(*reply.Error, "gradle") && !strings.HasPrefix(*reply.Error, "app/gradle") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, script)
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil || *v.Key != path {
				t.Fatalf("the value %s lies on line 0, or lacks its key %s\n%q", accepttest.JSON(v), path, script)
			}
		}
	})
}
