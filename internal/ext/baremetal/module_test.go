package baremetal

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Every module listed in subjects states every fact of its subject: no
// string of it is empty and no function or list nil, so a new subject
// that leaves one out fails here rather than read as another subject's
// default; its sudo is one of the ways, and a way of a tool read exactly
// where its kind is a tool read's. A module of oneValueTool that lacks a
// fact panics at init instead (TestAOneValueReadNamesEveryFactItLacks).
// Planted breaks: a module's exists left out; a new one value subject with
// no path, what, reader or argv; a new one value subject whose sudo is
// sudoNever.
func TestEveryModuleStatesEveryFact(t *testing.T) {
	for _, m := range subjects {
		v := reflect.ValueOf(*m)
		for i := range v.NumField() {
			if v.Field(i).IsZero() && v.Field(i).Kind() != reflect.Slice || v.Field(i).Kind() == reflect.Slice && v.Field(i).IsNil() {
				t.Errorf("the module of %s states no %s", m.key, v.Type().Field(i).Name)
			}
		}
		if !slices.Contains([]sudoWay{sudoNever, sudoCat, sudoTool, sudoOrSelf, sudoNoRoot}, m.sudo) {
			t.Errorf("the module of %s runs as root in way %d, none of the ways", m.key, m.sudo)
		}
		if tool := m.kind(Spec{}) == kindTool; tool != slices.Contains([]sudoWay{sudoTool, sudoOrSelf, sudoNoRoot}, m.sudo) {
			t.Errorf("the module of %s is a tool read %v, and runs as root in way %d", m.key, tool, m.sudo)
		}
		for _, mod := range m.modifiers {
			if mod.key == "" || mod.set == nil || mod.what == "" {
				t.Errorf("a modifier of %s states no key, set or what: %+v", m.key, mod)
			}
		}
	}
}

// A one value read names each fact it leaves zero, and a whole one none,
// since the module oneValueTool builds of it hides them from
// TestEveryModuleStatesEveryFact. Planted break: argv left out of lacks.
func TestAOneValueReadNamesEveryFactItLacks(t *testing.T) {
	whole := func() oneValueRead {
		return oneValueRead{
			value: "v", field: func(Spec) string { return "" },
			tool: tool{key: "k", argv: []string{"a"}, check: alone(run.sshdReply)},
			path: "/p", what: "w", reader: "r",
		}
	}
	if l := whole().lacks(); l != nil {
		t.Errorf("a whole one value read lacks %v", l)
	}
	for name, drop := range map[string]func(*oneValueRead){
		"value":  func(r *oneValueRead) { r.value = "" },
		"field":  func(r *oneValueRead) { r.field = nil },
		"key":    func(r *oneValueRead) { r.tool.key = "" },
		"argv":   func(r *oneValueRead) { r.tool.argv = nil },
		"check":  func(r *oneValueRead) { r.tool.check = nil },
		"path":   func(r *oneValueRead) { r.path = "" },
		"what":   func(r *oneValueRead) { r.what = "" },
		"reader": func(r *oneValueRead) { r.reader = "" },
	} {
		r := whole()
		drop(&r)
		if l := r.lacks(); !slices.Equal(l, []string{name}) {
			t.Errorf("a one value read without %s lacks %v", name, l)
		}
	}
	r := whole()
	r.reader, r.exists = "", zpoolExists
	if l := r.lacks(); l != nil {
		t.Errorf("a one value read with exists of its own and no reader lacks %v", l)
	}
	defer func() {
		if p := recover(); p != `the one value read of "k" states no path, what` {
			t.Errorf("oneValueTool of a read without path and what: %v", p)
		}
	}()
	r = whole()
	r.path, r.what = "", ""
	oneValueTool(r)
}

// Each key of a spec's object is host, sudo, the key of exactly one
// module, or a modifier of exactly one, and a module's set is true of an
// object that writes its key alone and of no other: so no key reaches
// Spec without the module that reads it, and no module reads another's
// key. Planted break: zpool's set reading Zfs.
func TestEveryKeyOfASpecHasOneModule(t *testing.T) {
	owners := map[string]int{"host": 1, "sudo": 1}
	for _, m := range subjects {
		owners[m.key]++
		for _, mod := range m.modifiers {
			owners[mod.key]++
		}
	}
	st := reflect.TypeFor[Spec]()
	for i := range st.NumField() {
		f := st.Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if key == "" {
			continue
		}
		if owners[key] != 1 {
			t.Errorf("the key %s of Spec belongs to %d of host, sudo, the modules and their modifiers, not one", key, owners[key])
		}
		var s Spec
		fv := reflect.ValueOf(&s).Elem().Field(i)
		switch fv.Interface().(type) {
		case string:
			fv.SetString("x")
		case bool:
			fv.SetBool(true)
		case json.RawMessage:
			fv.SetBytes([]byte("{}"))
		case []string:
			fv.Set(reflect.ValueOf([]string{}))
		}
		for _, m := range subjects {
			if m.set(s) != (m.key == key) {
				t.Errorf("an object of %s alone reads as naming %s: %v", key, m.key, m.set(s))
			}
		}
	}
}

// The refusal of an object that names no subject or two lists every one,
// each key with what it takes, the last after and, in the order of
// subjects.
func TestTheRefusalOfNoSubjectListsEveryOne(t *testing.T) {
	_, err := ParseSpec([]byte(`{"host":"nas1"}`))
	want := "the object names exactly one of file, an absolute path, stat, an absolute path asked after and not read, glob, an absolute pattern, sysctl, a key such as vm.swappiness, kernel, cmdline, modules, mounts or listening, unit, a systemd unit with its properties, package, a package's name, nftables, a table as {family: inet, table: crowdsec}, sshd, effective, audit, rules, zfs, a property as {dataset: rpool/ROOT/debian, property: readonly}, zpool, status, ethtool, an interface and its features as {iface: enp1s0, features: [large-receive-offload]}, journal, boots, needrestart, services, systemd, manager, fail2ban, a jail as {jail: sshd}, or properties of its action as {jail: sshd, action: nftables, properties: [actionban]}, and ufw, status"
	if err == nil || err.Error() != want {
		t.Errorf("ParseSpec of no subject: %v, want %s", err, want)
	}
}

// isHostTool reports whether s names a tool read of hoststate.go, which
// the fuzz oracle tells apart.
func (s Spec) isHostTool() bool {
	return slices.Contains([]*module{&journalModule, &needrestartModule, &systemdModule, &ethtoolModule}, s.module())
}
