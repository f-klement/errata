package encrypted

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzNames are the file names the fuzz target reads its bytes as, one of
// each format, and fuzzReads the reads it asks for.
var (
	fuzzNames = []string{"f.yaml", "f.json", "f.env", "f.ini"}
	fuzzReads = []string{`{"read": "keys"}`, `{"read": "values", "path": "[*]"}`, `{"read": "recipients"}`, `{"read": "lastmodified"}`,
		`{"read": "scope"}`, `{"read": "secret_keys"}`, `{"read": "secret_refs"}`}
)

// Whatever a file holds, in whichever format and for whichever read, the
// plugin replies with a reply errata reads, and every value lies inside
// its file: on a line from 1 to the file's last as errata counts lines.
// A dotenv file's key, read by keys, is the text its line starts with
// before its first =, as sops splits the line. Planted break: readDotenv
// cutting at the last =.
func FuzzEncrypted(f *testing.F) {
	f.Add([]byte(sopsSecret), uint8(0), uint8(0))
	f.Add([]byte(sopsJSON), uint8(1), uint8(1))
	f.Add([]byte(sopsEnv), uint8(2), uint8(0))
	f.Add([]byte(sopsINI), uint8(3), uint8(2))
	f.Add([]byte(sealed), uint8(0), uint8(4))
	f.Add([]byte(deployment), uint8(0), uint8(6))
	f.Add([]byte("A_unencrypted=b_unencrypted=c\r\n"+envMeta), uint8(2), uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, name, read uint8) {
		file := fuzzNames[int(name)%len(fuzzNames)]
		spec := fuzzReads[int(read)%len(fuzzReads)]
		b := buildOne(t, spec)
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: file, Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		last := len(lineend.Starts(data))
		for _, v := range reply.Values {
			if v.File != file || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %s lies outside %s of %d lines\n%q", mustJSON(v), file, last, data)
			}
			if !utf8.ValidString(*v.Text) {
				t.Fatalf("the value %s is not UTF-8", mustJSON(v))
			}
			if file == "f.env" && strings.HasPrefix(spec, `{"read": "keys"`) {
				if line := extracttest.RawLine(data, v.Line); !strings.HasPrefix(line, *v.Key+"=") || strings.Contains(*v.Key, "=") {
					t.Fatalf("the key %q is at line %d, which reads %q\n%q", *v.Key, v.Line, line, data)
				}
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
