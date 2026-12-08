package prometheus

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a configuration or a rule file holds and whatever spec errata
// sends, the prometheus plugin replies with a reply errata reads, and
// every value lies inside its file, on a line from 1 to the file's last
// as errata counts lines, with its text. An error names the file.
func FuzzPrometheus(f *testing.F) {
	f.Add([]byte(promYML), "job", "*", "static_configs[*].targets[*]")
	f.Add([]byte(promYML), "job", "node", "scrape_timeout")
	f.Add([]byte(promYML), "names", "unmatched_rule_files", "")
	f.Add([]byte(rulesYML), "alert", "*", "annotations[*]")
	f.Add([]byte(rulesYML), "group", "*", "interval")
	f.Add([]byte(prometheusRule), "names", "alerts", "")
	f.Add([]byte("a: &x 1\r\nb: *x"), "", "", "b")
	f.Add([]byte("a: [1,\r 2]"), "", "", "a[*]")
	f.Fuzz(func(t *testing.T, data []byte, field, name, key string) {
		checkReply(t, prom, data, fuzzSpec(field, name, key))
	})
}

// FuzzAlertmanager holds the alertmanager plugin to what FuzzPrometheus
// holds the prometheus plugin to, over a route's label set too.
func FuzzAlertmanager(f *testing.F) {
	f.Add([]byte(amYML), "route", "severity=critical", "receiver")
	f.Add([]byte(amYML), "route", "team=db", "group_by[*]")
	f.Add([]byte(amYML), "receiver", "*", "slack_configs[*].channel")
	f.Add([]byte(amYML), "names", "route_receivers", "")
	f.Add([]byte("route: {receiver: x, routes: [{matchers: ['a=~\"b|c\"'], receiver: y}]}"), "route", "a=c", "receiver")
	f.Fuzz(func(t *testing.T, data []byte, field, name, key string) {
		spec := fuzzSpec(field, name, key)
		if field == "route" {
			label, value, _ := strings.Cut(name, "=")
			spec = map[string]any{"route": []wire.KeyValue{{Key: label, Value: value}}, "key": key}
		}
		checkReply(t, am, data, spec)
	})
}

// checkReply sends spec, when k builds it, with data as the file t.yml,
// and fails unless errata reads the reply, every value lies inside the
// file with its text, and an error names the file.
func checkReply(t *testing.T, k kind, data []byte, spec map[string]any) {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		return
	}
	b := buildOne(t, k, string(raw))
	if b.Error != nil {
		return
	}
	out := respond(t, k, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "t.yml", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the reply %s: %v", out, err)
	}
	if reply.Error != nil && !strings.HasPrefix(*reply.Error, "t.yml") {
		t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
	}
	last := len(lineend.Starts(data))
	for _, v := range reply.Values {
		if v.File != "t.yml" || v.Line < 1 || v.Line > last || v.Text == nil {
			t.Fatalf("the value %s lies outside t.yml of %d lines, or lacks its text\n%q", mustJSON(v), last, data)
		}
	}
}

// fuzzSpec is the spec of a field of name and a key.
func fuzzSpec(field, name, key string) map[string]any {
	spec := map[string]any{}
	if field != "" {
		spec[field] = name
	}
	if key != "" || len(spec) == 0 {
		spec["key"] = key
	}
	return spec
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
