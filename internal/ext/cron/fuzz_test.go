package cron

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, the line of a job
// whose schedule starts as the value's text does, with its text, its key
// and the request's path.
func FuzzCron(f *testing.F) {
	f.Add([]byte("# c\nMAILTO=x\n*/15 * * * * /usr/bin/backup.sh\n"), false, "backup")
	f.Add([]byte("CRON_TZ=UTC\n@daily root run-parts /etc/cron.daily\n"), true, "")
	f.Add([]byte("0 3 * * * root date +\\%F%in\n0 0 */2 * mon x\n"), true, "date")
	f.Add([]byte("0 0 */2 * * x\n5-7 0 1 * 0-6 y #z \n"), false, "")
	f.Add([]byte("A=\"b\"c\n'N'=v\n0 0 * * * x"), false, "x")
	f.Fuzz(func(t *testing.T, data []byte, system bool, command string) {
		spec := map[string]any{"format": "user"}
		if system {
			spec["format"] = "system"
		}
		if command != "" {
			spec["command"] = command
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f", Data: data})
		starts := lineend.Starts(data)
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
			line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
			first, _, _ := strings.Cut(*v.Text, " ")
			if !strings.HasPrefix(trimBlanks(line), first) {
				t.Fatalf("the value %s is on the line %q, which does not start with its schedule\n%q", accepttest.JSON(v), line, data)
			}
		}
	})
}
