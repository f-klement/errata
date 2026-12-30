package jvm

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds, under whichever name a tool looks for, and
// whatever tool, key and selection errata sends, the plugin replies with
// a reply errata reads, and every value lies inside its file: errata's
// acceptance refuses a value on a line its file does not have. An error
// names a file.
func FuzzJVM(f *testing.F) {
	f.Add([]byte("k=1\n#---\nspring.config.activate.on-profile=a & !b\nk=${x:2}\n"), "spring", "k", "", "application.properties")
	f.Add([]byte("k: on\n---\nspring:\n  config.activate.on-profile: [a, b]\nl: [1, 0x1F]\n"), "spring", "l", "", "application.yml")
	f.Add([]byte("spring.profiles.group.a=b\nspring.profiles.active=a\n"), "spring", "spring.profiles.active", "", "application.properties")
	f.Add([]byte("<configuration><property name='P' value='${Q:-x}'/><root level='${P}'><appender-ref ref='F'/></root></configuration>"), "logback", "ROOT", "level", "logback.xml")
	f.Add([]byte("<Configuration><Appenders><File name='F' fileName='$${a}'/></Appenders><Loggers><Root><AppenderRef ref='F'/></Root></Loggers></Configuration>"), "log4j2", "F", "file", "log4j2.xml")
	f.Add([]byte("rootLogger = INFO, A\nappender.a.type = File\nappender.a.name = A\nappender.a.fileName = x\n"), "log4j2", "ROOT", "appenders", "log4j2.properties")
	f.Add([]byte("Configuration:\n  Loggers:\n    Logger:\n      - name: a\n        level: warn\n"), "log4j2", "a", "level", "log4j2.yaml")
	f.Add([]byte("spring.profiles.active=\xa5"), "spring", "k", "", "application.properties") // a name no profile has, refused at its line
	f.Fuzz(func(t *testing.T, data []byte, tool, key, sel, name string) {
		spec := map[string]any{"tool": tool, "key": key, "dir": "."}
		if sel != "" {
			spec["select"] = sel
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := jvmPlugin.Build(t, string(raw))
		if b.Error != nil || wire.CheckPath(name) != nil || !utf8.ValidString(name) {
			return
		}
		reply := jvmPlugin.ExtractBuilt(t, b, wire.File{Path: name, Data: data})
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, name+":") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
