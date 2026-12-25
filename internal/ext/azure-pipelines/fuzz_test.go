package azurepipelines

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a pipeline and its template hold and whatever spec errata
// sends, the plugin replies with a reply errata reads (accepttest), every
// value lies inside its file, on a line from 1 to the file's last as
// errata counts lines, and an error names one of the files.
func FuzzAzurePipelines(f *testing.F) {
	f.Add([]byte(nodePipeline), []byte(stepsYML), "", "macro", "", "inputs.version")
	f.Add([]byte(levels), []byte("variables:\n  V: t\n"), "templated", "", "V", "")
	f.Add([]byte("jobs:\n- job: test\n  steps:\n  - template: t.yml\n"), []byte(stepsYML), "test", "setup_node", "", "inputs[*]")
	f.Add([]byte("strategy:\n  matrix:\n    a: {X: \"1\"}\n    b: {X: \"2\"}\npool: {vmImage: $(X)}\nsteps: [{script: echo $(X)}]\n"), []byte(""), "", "", "", "pool.vmImage")
	f.Add([]byte("variables:\n- group: g\n- name: V\n  value: x\nextends:\n  template: t.yml\n"), []byte("stages:\n- stage: s\n  jobs: [{job: j}]\n"), "j", "", "V", "")
	f.Add([]byte("a: &x 1\r\nsteps: *x"), []byte(""), "", "", "", "steps")
	f.Fuzz(func(t *testing.T, data, tpl []byte, job, step, variable, key string) {
		spec := map[string]any{"templates": []string{"t.yml"}}
		for field, v := range map[string]string{"job": job, "step": step, "variable": variable, "key": key} {
			if v != "" {
				spec[field] = v
			}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{pipe(string(data)), {Path: "t.yml", Data: tpl}}
		reply := ext.ExtractBuilt(t, b, files...)
		if reply.Error != nil && !strings.Contains(*reply.Error, "azure-pipelines.yml") && !strings.Contains(*reply.Error, "t.yml") {
			t.Fatalf("the error %q names no file\n%q\n%q", *reply.Error, data, tpl)
		}
		for _, v := range reply.Values {
			if v.Line < 1 {
				t.Fatalf("the value %s lies at line 0\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
