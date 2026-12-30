package ansible

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzRead reads spec over an inventory, a group_vars file and a
// host_vars file, and checks each value errata takes (ext) lies inside
// its file.
func fuzzRead(t *testing.T, spec string, inv, gv, hv []byte) {
	t.Helper()
	b := ext.Build(t, spec)
	if b.Error != nil {
		return
	}
	files := []wire.File{{Path: "inv/hosts", Data: inv}, {Path: "inv/group_vars/all.yml", Data: gv}, {Path: "inv/host_vars/h1", Data: hv}}
	checkInside(t, ext.ExtractBuilt(t, b, files...), files)
}

func FuzzInventory(f *testing.F) {
	maxHosts = 2000
	f.Add([]byte("[web]\nh[1:3]:22 v=1\n[web:vars]\nv='{{ x }}'\n[prod:children]\nweb\n"), []byte("v: 2\n"), []byte("v: !unsafe x\n"), "h1", "v", false)
	f.Add([]byte("all:\n  children:\n    web:\n      hosts:\n        h1:\n          v: [1]\n      vars: {ansible_group_priority: 2}\n"), []byte("---\n"), []byte(""), "web", "v", false)
	f.Add([]byte("h1\n[g]\nh1\n"), []byte("- a\n"), []byte("$ANSIBLE_VAULT;1.1;AES256\n"), "ungrouped", "", true)
	f.Add([]byte(`{"web": {"hosts": {"h1": {"v": 1e3}}}}`), []byte(`{"v": NaN, "w": "a\/b"}`), []byte(`{"v": -0, "w": {"__ansible_unsafe": "u"}}`), "h1", "v", false)
	f.Fuzz(func(t *testing.T, inv, gv, hv []byte, name, variable string, hosts bool) {
		for _, raw := range []map[string]any{{"host": name, "variable": variable}, {"group": name, "variable": variable}, {"group": name, "hosts": hosts}} {
			spec, _ := json.Marshal(raw)
			fuzzRead(t, string(spec), inv, gv, hv)
		}
	})
}

func FuzzRequirements(f *testing.F) {
	f.Add([]byte("collections:\n  - a.b\n  - {name: c.d, version: 1.0}\nroles:\n  - src: git+https://x/y.git,v1\n  - z,v2,named\n"), "y", "src")
	f.Add([]byte("- role: old\n  version: 1\n- include: x.yml\n"), "old", "version")
	f.Fuzz(func(t *testing.T, data []byte, name, key string) {
		for _, raw := range []map[string]any{{"role": name, "key": key}, {"collection": name, "key": key}} {
			spec, _ := json.Marshal(raw)
			b := ext.Build(t, string(spec))
			if b.Error != nil {
				continue
			}
			files := []wire.File{{Path: "requirements.yml", Data: data}}
			checkInside(t, ext.ExtractBuilt(t, b, files...), files)
		}
	})
}

// FuzzAnsibleCfg reads any ansible.cfg: a setting or a fault names a line
// of the file, and never both.
func FuzzAnsibleCfg(f *testing.F) {
	f.Add([]byte("[defaults] # tuned\nprecedence = all_inventory\n"))
	f.Add([]byte("[DEFAULT]\nprecedence = x\n[defaults]\nforks = 5\n\n  [inventory]\n;c\nenable_plugins: ini ; c\n"))
	f.Add([]byte("forks\n[a]\n[a]\n\x1c[b]\xff\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		line, key, fault := cfgSetting(data)
		lines := bytes.Count(data, []byte("\n")) + 1
		switch {
		case key != "" && fault != "":
			t.Fatalf("%q: both the setting %s and the fault %s", data, key, fault)
		case (key != "" || fault != "") && (line < 1 || line > lines):
			t.Fatalf("%q: line %d of %d", data, line, lines)
		}
	})
}
