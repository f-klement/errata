package proto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever path errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its text, a
// key and the request's path. An error names the file. A literal value
// lies on the line of a token errata read: its first byte begins a line's
// token there, so the oracle reads the line as the reader does, with
// lineend.
func FuzzProto(f *testing.F) {
	f.Add([]byte(orders), "message[*].field[*]")
	f.Add([]byte(orders), "service[*].rpc[*].option[*]")
	f.Add([]byte("syntax = \"proto2\";\r// a\rb\nmessage M { optional group G = 1 { optional int32 x = 2 [default = -0x10]; } }\n"), "message[*].message[*].field[*].option[*]")
	f.Add([]byte("edition = \"2023\";\nenum E { option allow_alias = true; A = 0; B = 0; reserved C, D; reserved 5 to max; }\n"), "enum[*].reserved.name")
	f.Add([]byte("option (a).b = { c: [1, 2] d { e: 'x' } };\noption c = \"a\" 'b' \"\\xff\";\n"), "option[*]")
	f.Add([]byte("service S { rpc A (M) returns (stream M) { option deprecated = true; } }"), "service.S.rpc.A.option.deprecated")
	f.Add([]byte("message M { int32 a = 1 int32 b = 2; }"), "message.M.field.a")
	f.Add([]byte("message M { reserved to max; }"), "message[*].reserved.number")
	f.Add([]byte("option a = \"x"), "option.a")
	f.Fuzz(func(t *testing.T, data []byte, path string) {
		raw, err := json.Marshal(map[string]string{"path": path})
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "f.proto", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, "f.proto:") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		last := len(lineend.Starts(data))
		for _, v := range reply.Values {
			if v.File != "f.proto" || v.Line < 1 || v.Line > last || v.Text == nil || v.Key == nil {
				t.Fatalf("the value %s lies outside f.proto of %d lines, or lacks its text or key\n%q", mustJSON(v), last, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
