package plugin

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// checkNotLiteral takes not_literal only in a read reply of protocol 7,
// each entry naming a file of the reply once, with paths that each name
// a node of the file's one JSON document, and it costs the reply the
// member and its value. Planted breaks: the protocol not checked, so a
// reply of 6 keeps its marks; a predict taken; a file named twice taken;
// a pointer to no node taken; the cost left at 0.
func TestCheckNotLiteralRefuses(t *testing.T) {
	files := []wire.File{{Path: "a.json", Data: []byte(`{"mode":"","list":[["x"]]}`)}, {Path: "b", Data: []byte("not json")}}
	mark := func(file string, paths ...string) wire.NotLiteral { return wire.NotLiteral{File: file, Paths: paths} }
	for name, c := range map[string]struct {
		protocol int
		op       string
		marks    []wire.NotLiteral
		want     string
	}{
		"protocol 6": {wire.Protocol6, wire.OpRead, []wire.NotLiteral{mark("a.json", "/mode")}, "protocol 6 has no member not_literal"},
		"protocol 4": {wire.Protocol4, wire.OpRead, []wire.NotLiteral{mark("a.json", "/mode")}, "protocol 4 has no member not_literal"},
		"predict":    {wire.Protocol7, wire.OpPredict, []wire.NotLiteral{mark("a.json", "/mode")}, "only a read reply holds not_literal"},
		"no file":    {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("c", "/mode")}, `not_literal 1 names the file "c", which the reply does not hold`},
		"twice":      {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("a.json", "/mode"), mark("a.json", "/list")}, `not_literal 2 names the file "a.json", which an earlier one names`},
		"no path":    {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("a.json")}, `not_literal 1, of the file "a.json", names no path`},
		"no node":    {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("a.json", "/owner")}, `not_literal 1, of the file "a.json": the pointer "/owner" names no node of the document`},
		"no json":    {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("b", "/mode")}, `not_literal 1, of the file "b": the document is no JSON value`},
		"bad tilde":  {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("a.json", "/m~2")}, `holds a ~ followed by neither 0 nor 1`},
		"no slash":   {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("a.json", "mode")}, `does not start with /`},
		"nested":     {wire.Protocol7, wire.OpRead, []wire.NotLiteral{mark("a.json", "/list/0/0", "/list", "")}, ""},
	} {
		_, err := checkNotLiteral(c.protocol, c.op, wire.ProviderReply{Files: files, NotLiteral: c.marks})
		if got := fmt.Sprint(err); c.want == "" && err != nil || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	marks := []wire.NotLiteral{mark("a.json", "/mode")}
	spent, err := checkNotLiteral(wire.Protocol7, wire.OpRead, wire.ProviderReply{Files: files, NotLiteral: marks})
	data, _ := json.Marshal(marks)
	if want := int64(len(`,"not_literal":`) + len(data)); err != nil || spent != want {
		t.Errorf("spent %d, %v; want %d", spent, err, want)
	}
	if spent, err := checkNotLiteral(wire.Protocol4, wire.OpRead, wire.ProviderReply{Files: files}); err != nil || spent != 0 {
		t.Errorf("a reply with no not_literal: %d, %v", spent, err)
	}
}

// A read of protocol 7 hands each file its marks, and a file not_literal
// does not name none; a mark that names no node of its file refuses the
// reply, so the rule is unknown rather than read as literal. Planted
// breaks: ReadFiles dropping the marks; checkNotLiteral not called.
func TestReadFilesCarriesTheMarksOfProtocol7(t *testing.T) {
	set := openSet(t, newRepo(t, nil, "metal7"))
	marked, nothing := `{"mode":"marked"}`, `{"mode":"markednothing"}`
	set.CheckSpecs(t.Context(), []OwnRead{ownRead("metal7", "json", marked), ownRead("metal7", "json", nothing)})
	v := set.Providers(t.Context(), []string{"metal7"})[0].(*Provider)
	files, gap, err := v.ReadFiles(t.Context(), json.RawMessage(marked), 1000)
	if err != nil || gap != "" {
		t.Fatal(err, gap)
	}
	if len(files) != 2 || files[0].Path != "stat.json" || !slices.Equal(files[0].Marks, []string{"/mode"}) || files[1].Marks != nil {
		t.Errorf("files %+v, want stat.json marked at /mode and other.json unmarked", files)
	}
	if _, _, err := v.ReadFiles(t.Context(), json.RawMessage(nothing), 1000); err == nil || !strings.Contains(err.Error(), `the pointer "/owner" names no node of the document`) {
		t.Errorf("a mark of no node: %v", err)
	}
}

// A read of objects refuses not_literal: its objects carry their marks
// in errata/not-literal-paths. Planted break: the check in readObjects
// dropped, so the marks are lost and the objects read as literal.
func TestAReadOfObjectsRefusesNotLiteral(t *testing.T) {
	v := &Provider{p: &Plugin{exe: exe{label: "errata-ext-x"}, desc: wire.DescribeReply{Protocol: wire.Protocol7}}}
	r := wire.ProviderReply{Files: []wire.File{{Path: "v1/ConfigMap/a.json", Data: []byte(`{"kind":"ConfigMap","metadata":{"name":"a"},"data":{"k":""}}`)}}}
	if objs, err := v.readObjects(r); err != nil || len(objs) != 1 {
		t.Fatalf("an unmarked read: %+v, %v", objs, err)
	}
	r.NotLiteral = []wire.NotLiteral{{File: "v1/ConfigMap/a.json", Paths: []string{"/data/k"}}}
	if _, err := v.readObjects(r); err == nil || !strings.Contains(err.Error(), "plugin errata-ext-x marked values not literal in a read of objects") {
		t.Errorf("a marked read of objects: %v", err)
	}
}
