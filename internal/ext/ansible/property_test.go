package ansible

import (
	"bytes"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// checkInside fails the test unless each value of reply lies on a line
// of a file of files, the file as a whole (line 0) excluded, with lines
// counted as errata numbers them: at \n, \r\n and a lone \r.
func checkInside(t tb, reply wire.ExtractReply, files []wire.File) {
	t.Helper()
	for _, v := range reply.Values {
		data := bytes.ReplaceAll(bytes.ReplaceAll(accepttest.Data(files, v), []byte("\r\n"), []byte("\n")), []byte("\r"), []byte("\n"))
		lines := bytes.Count(data, []byte("\n"))
		if len(data) > 0 && data[len(data)-1] != '\n' {
			lines++
		}
		if v.Line < 1 || v.Line > lines {
			t.Fatalf("the value %s lies at %s:%d, outside its %d lines", accepttest.JSON(v), v.File, v.Line, lines)
		}
	}
}

// drawnINI and drawnVar are lines the property draws inventories from.
var (
	drawnINI = []string{"", "# c", "[web]", "[web:vars]", "[prod:children]", "web", "h1", "h1:22 v=1", "h[1:3] v='a'", "v=2", "ansible_group_priority=3", "[db]", "h2 v=\"{{ x }}\""}
	drawnVar = []string{"", "# c", "v: 1", "v: '{{ x }}'", "w: yes", "v: !unsafe u", "---"}
)

// Every value lies inside its file, whatever inventory and vars files
// stand around it: INI or YAML, ranges, ports, group_vars and host_vars.
// Planted break: groupHosts answering the line before the host's.
func TestPropertyEveryValueLiesInsideItsFile(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		for range rapid.IntRange(1, 12).Draw(t, "lines") {
			b.WriteString(rapid.SampledFrom(drawnINI).Draw(t, "line") + "\n")
		}
		files := []wire.File{accepttest.File("inv/hosts", b.String())}
		if rapid.Bool().Draw(t, "yaml") {
			files[0] = accepttest.File("inv/hosts.yml", "all:\n  vars:\n    v: 0\n  children:\n    web:\n      hosts:\n        h1:\n          v: 1\n        h[2:3]:\n")
		}
		for _, p := range []string{"inv/group_vars/all.yml", "inv/group_vars/web", "inv/host_vars/h1.yaml"} {
			if !rapid.Bool().Draw(t, "has "+p) {
				continue
			}
			var v strings.Builder
			for range rapid.IntRange(0, 4).Draw(t, "vars") {
				v.WriteString(rapid.SampledFrom(drawnVar).Draw(t, "var") + "\n")
			}
			files = append(files, accepttest.File(p, v.String()))
		}
		spec := rapid.SampledFrom([]string{`{"host":"h1","variable":"v"}`, `{"group":"all","variable":"v"}`, `{"group":"web","hosts":true}`, `{"group":"ungrouped","hosts":true}`}).Draw(t, "spec")
		checkInside(t, ext.Extract(t, spec, files...), files)
	})
}
