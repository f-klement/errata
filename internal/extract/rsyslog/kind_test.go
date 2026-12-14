package rsyslog

import (
	"reflect"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Place writes the files as core.PlaceFiles does, drops max_bytes and
// writes the parameter in lower case, so two spellings of one place are
// one. Planted break: Place keeping the parameter's case.
func TestPlace(t *testing.T) {
	a := Spec{Where: core.Where{File: "./etc/rsyslog.conf", MaxBytes: 9}, Action: "omfwd", Param: "Target"}
	b := Spec{Where: core.Where{File: "etc/rsyslog.conf"}, Action: "omfwd", Param: "target"}
	if pa, pb := Place(a), Place(b); !reflect.DeepEqual(pa, pb) {
		t.Errorf("one place reads as two: %+v and %+v", pa, pb)
	}
}

// Resolve writes out max_bytes. Planted break: Resolve returning the spec
// as given.
func TestResolve(t *testing.T) {
	if r := Resolve(Spec{Where: core.Where{File: "rsyslog.conf"}, Action: "omfwd", Param: "target"}); r.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Resolve gives %+v", r)
	}
}

// Describe gives flat values for a parameter, an action's record its
// condition and parameters, and an input's or a module's its parameters,
// each perhaps not literal. Planted break: Describe giving an input the
// action's fields.
func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		spec Spec
		want check.Description
	}{
		{Spec{Action: "omfwd", Param: "target"}, check.Description{Label: "rsyslog", NotLiteral: true}},
		{Spec{Action: "omfwd", As: "record"}, check.Description{Label: "rsyslog", Shape: check.ShapeRecord, Fields: []string{"condition", "params"}, NotLiteral: true}},
		{Spec{Input: "imudp", As: "record"}, check.Description{Label: "rsyslog", Shape: check.ShapeRecord, Fields: []string{"params"}, NotLiteral: true}},
		{Spec{Module: "imtcp", As: "record"}, check.Description{Label: "rsyslog", Shape: check.ShapeRecord, Fields: []string{"params"}, NotLiteral: true}},
	} {
		if got := Describe(c.spec); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Describe(%+v) = %+v, want %+v", c.spec, got, c.want)
		}
	}
}

// Build refuses a spec that names no module or two, a module errata does
// not read or of the other kind, a parameter the module's objects do not
// take, both or neither of param and as, and a bad place. Planted break:
// checkParam taking any parameter.
func TestBuildRefuses(t *testing.T) {
	f := core.Where{File: "rsyslog.conf"}
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{Spec{Where: f, Param: "target"}, "rsyslog: set one of action, input and module"},
		{Spec{Where: f, Action: "omfwd", Input: "imudp", Param: "port"}, "rsyslog: set one of action, input and module"},
		{Spec{Where: f, Action: "omelasticsearch", Param: "server"}, `rsyslog: action "omelasticsearch" is not one errata reads; write one of omfile, omfwd, ompipe, omusrmsg`},
		{Spec{Where: f, Input: "omfwd", Param: "port"}, `rsyslog: input "omfwd" is not one errata reads; write one of imtcp, imudp`},
		{Spec{Where: f, Action: "imudp", Param: "port"}, `rsyslog: action "imudp" is not one errata reads`},
		{Spec{Where: f, Action: "omfwd", Param: "tagret"}, `rsyslog: action omfwd takes no parameter "tagret"; it takes `},
		{Spec{Where: f, Action: "omfwd", Param: "type"}, `takes no parameter "type"`},
		{Spec{Where: f, Module: "imudp", Param: "port"}, `rsyslog: module imudp takes no parameter "port"`},
		{Spec{Where: f, Action: "omfwd"}, "rsyslog: write param: for one parameter's values"},
		{Spec{Where: f, Action: "omfwd", Param: "target", As: "record"}, "rsyslog: write param: for one parameter's values"},
		{Spec{Where: f, Action: "omfwd", As: "map"}, `rsyslog: as "map" is not one errata reads`},
		{Spec{Where: core.Where{File: "a", Files: []string{"b"}}, Action: "omfwd", Param: "target"}, "rsyslog: file and files are both set"},
		{Spec{Where: core.Where{Files: []string{}}, Action: "omfwd", Param: "target"}, "rsyslog: files lists no entry"},
		{Spec{Action: "omfwd", Param: "target"}, "rsyslog: "},
	} {
		_, err := Build(c.spec)
		extracttest.WantError(t, err, c.want)
	}
	for _, s := range []Spec{
		{Where: f, Action: "omfwd", Param: "queue.type"},
		{Where: f, Input: "imudp", Param: "ruleset"},
		{Where: f, Module: "imtcp", As: "record"},
	} {
		if _, err := Build(s); err != nil {
			t.Errorf("Build(%+v): %v", s, err)
		}
	}
}
