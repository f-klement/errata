package wire

import (
	"strings"
	"testing"
)

// A describe reply of protocol 5 is protocol 4's with rendered, which an
// extractor plugin whose where is files sets, and errata refuses it in a
// reply of an earlier protocol, from a plugin without extract or whose
// where is file, and beside a field named render, which is errata's key
// then. Planted breaks: versionMembers taking rendered in protocol 4;
// checkRendered's protocol case dropped; its extract case dropped; its
// where case dropped; its field case dropped; versionMembers without the
// case of protocol 5, which refused the reply.
func TestProtocol5AddsRendered(t *testing.T) {
	ok := `{"protocol": 5, "name": "istio", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": [{"name": "dir", "type": "string"}], "rendered": true}`
	var d DescribeReply
	if err := Decode([]byte(ok), &d); err != nil || d.Check() != nil || !d.Rendered || !d.Provides(OpExtract) {
		t.Fatalf("%s: %+v, %v", ok, d, err)
	}
	plain := `{"protocol": 5, "name": "csv", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": [{"name": "render", "type": "string"}]}`
	d = DescribeReply{}
	if err := Decode([]byte(plain), &d); err != nil || d.Check() != nil || d.Rendered {
		t.Fatalf("protocol 5 without rendered: %+v, %v", d, err)
	}
	for raw, want := range map[string]string{
		`{"protocol": 4, "name": "istio", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": [], "rendered": true}`: "protocol 4 has no member rendered",
		`{"protocol": 1, "name": "istio", "version": "0.1.0", "where": "files", "fields": [], "rendered": true}`:                            "protocol 1 has no member rendered",
		`{"protocol": 5, "name": "kube", "version": "0.1.0", "operations": ["render"], "rendered": true}`:                                   "for a plugin that provides extract",
	} {
		var d DescribeReply
		if err := Decode([]byte(raw), &d); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
	for _, c := range []struct {
		d    DescribeReply
		want string
	}{
		{DescribeReply{Protocol: Protocol4, Operations: []string{OpExtract}, Where: WhereFiles, Rendered: true}, "protocol 4 has no member rendered"},
		{DescribeReply{Protocol: Protocol5, Operations: []string{OpRender}, Rendered: true}, "for a plugin that provides extract"},
		{DescribeReply{Protocol: Protocol5, Operations: []string{OpExtract}, Where: WhereFile, Rendered: true}, "whose where is files"},
		{DescribeReply{Protocol: Protocol5, Operations: []string{OpExtract}, Where: WhereFiles, Fields: []Field{{Name: "render", Type: TypeString}}, Rendered: true}, "the field render is errata's"},
	} {
		if err := c.d.Check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.d, err, c.want)
		}
	}
}
