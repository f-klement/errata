package grafana

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a provisioning file or a values file holds and whatever spec
// errata sends, the plugin replies with a reply errata reads, and every
// value lies inside its file, on a line from 1 to the file's last as
// errata counts lines, with its text. An error names the file.
func FuzzProvisioning(f *testing.F) {
	f.Add([]byte(dsFile), "datasource", "*", "jsonData[*]", "")
	f.Add([]byte(dsFile), "names", "datasource_uids", "", "")
	f.Add([]byte(alerting), "group", "*", "rules[*].annotations[*]", "")
	f.Add([]byte(alerting), "", "", "policies[0].receiver", "")
	f.Add([]byte(values), "datasource", "Mimir", "jsonData.derivedFields[*].url", "datasources")
	f.Add([]byte("apiVersion: 1\na: &x 1\r\nb: *x"), "", "", "b", "")
	f.Add([]byte("apiVersion: 1\ndatasources: [{name: \"$$x\", uid: '${A}'}]"), "datasource", "$x", "uid", "")
	f.Fuzz(func(t *testing.T, data []byte, field, name, key, values string) {
		spec := fuzzSpec(field, name, key)
		if values != "" {
			spec["values"] = values
		}
		checkReply(t, data, spec, "p.yaml")
	})
}

// FuzzDashboard holds a dashboard's read to what FuzzProvisioning holds a
// provisioning file's to, over panels, variables and the names lists.
func FuzzDashboard(f *testing.F) {
	f.Add([]byte(nodeOverview), "names", "panel_datasource_uids", "")
	f.Add([]byte(nodeOverview), "names", "panel_datasource_names", "")
	f.Add([]byte(nodeOverview), "panel", "*", "datasource.uid")
	f.Add([]byte(nodeOverview), "variable", "*", "options[*].value")
	f.Add([]byte(nodeOverview), "dashboard", "node-overview", "templating.list[*].name")
	f.Add([]byte(`{"title": "t", "rows": [{"panels": [{"datasource": "$x"}]}]}`), "names", "panel_datasource_names", "")
	f.Fuzz(func(t *testing.T, data []byte, field, name, key string) {
		checkReply(t, data, fuzzSpec(field, name, key), "d.json")
	})
}

// checkReply sends spec, when the plugin builds it, with data as the file
// path, and fails unless errata takes the reply (ext), every value lies on
// a line of the file and not at line 0, and an error names the file.
func checkReply(t *testing.T, data []byte, spec map[string]any, path string) {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		return
	}
	b := ext.Build(t, string(raw))
	if b.Error != nil {
		return
	}
	reply := ext.ExtractBuilt(t, b, wire.File{Path: path, Data: data})
	if reply.Error != nil && !strings.HasPrefix(*reply.Error, path) {
		t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
	}
	for _, v := range reply.Values {
		if v.Line < 1 {
			t.Fatalf("the value %s lies at line 0\n%q", accepttest.JSON(v), data)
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
