package cron

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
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
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "f", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		starts := lineend.Starts(data)
		for _, v := range reply.Values {
			if v.File != "f" || v.Line < 1 || v.Line > len(starts) || v.Text == nil || v.Key == nil {
				t.Fatalf("the value %s lies outside f of %d lines, or lacks its text or key\n%q", mustJSON(v), len(starts), data)
			}
			line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
			first, _, _ := strings.Cut(*v.Text, " ")
			if !strings.HasPrefix(trimBlanks(line), first) {
				t.Fatalf("the value %s is on the line %q, which does not start with its schedule\n%q", mustJSON(v), line, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
