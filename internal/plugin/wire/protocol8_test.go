package wire

import (
	"strings"
	"testing"
)

// A describe reply of protocol 8 may set needs_file, an extractor
// plugin's, and errata refuses it in a reply of an earlier protocol and
// from a plugin without extract. Planted breaks: versionMembers taking
// needs_file in protocol 7; checkNeedsFile's protocol case dropped; its
// extract case dropped; operationMembers taking needs_file without
// extract.
func TestProtocol8AddsNeedsFile(t *testing.T) {
	ok := `{"protocol": 8, "name": "gradle", "version": "0.1.0", "operations": ["extract"], "where": "file", "fields": [], "needs_file": true}`
	var d DescribeReply
	if err := Decode([]byte(ok), &d); err != nil || d.Check() != nil || !d.NeedsFile {
		t.Fatalf("%s: %+v, %v", ok, d, err)
	}
	for raw, want := range map[string]string{
		`{"protocol": 7, "name": "gradle", "version": "0.1.0", "operations": ["extract"], "where": "file", "fields": [], "needs_file": true}`: "protocol 7 has no member needs_file",
		`{"protocol": 8, "name": "kube", "version": "0.1.0", "operations": ["read"], "needs_file": true}`:                                     "for a plugin that provides extract",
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
		{DescribeReply{Protocol: Protocol7, Operations: []string{OpExtract}, Where: WhereFile, NeedsFile: true}, "protocol 7 has no member needs_file"},
		{DescribeReply{Protocol: Protocol8, Operations: []string{OpRead}, NeedsFile: true}, "needs_file is for a plugin that provides extract"},
	} {
		if err := c.d.Check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.d, err, c.want)
		}
	}
}
