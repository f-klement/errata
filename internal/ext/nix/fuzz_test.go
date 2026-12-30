package nix

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its key. A
// literal value's first line of text stands in the file from its line on,
// but where the file holds an escape or a CR, which Nix reads as other
// bytes, or the minus of a negative number.
func FuzzNix(f *testing.F) {
	f.Add([]byte("{\n  inputs.nixpkgs.url = \"github:NixOS/nixpkgs\";\n  outputs = { self, nixpkgs }: { };\n}\n"), "inputs.*.url", false, "flake.nix")
	f.Add([]byte("{ stdenv }:\nlet\n  version = ''\n    1.2.3\n  '';\nin stdenv.mkDerivation { inherit version; }\n"), "version", true, "default.nix")
	f.Add([]byte("rec { a.b = [ 1 \"x\" -2 ]; a = { c = true; }; d = with a; b; }\n"), "a.*", false, "shell.nix")
	f.Add([]byte("{ a = \"\\${x}\"; b = ''''${y}''; } # c\n"), "*", false, "default.nix")
	f.Fuzz(func(t *testing.T, data []byte, path string, let bool, name string) {
		key := "path"
		if let {
			key = "let"
		}
		raw, err := json.Marshal(map[string]string{key: path})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		if name != "flake.nix" {
			name = "default.nix"
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: name, Data: data})
		starts := lineend.Starts(data)
		escapes := strings.ContainsAny(string(data), "\\\r") || strings.Contains(string(data), "''")
		for _, v := range reply.Values {
			if v.Line < 1 || v.Line > len(starts) || v.Key == nil {
				t.Fatalf("the value %s lies on no line of the file, or lacks its key\n%q", accepttest.JSON(v), data)
			}
			first, _, _ := strings.Cut(strings.TrimPrefix(*v.Text, "-"), "\n")
			if !v.NotLiteral && !escapes && !strings.Contains(string(data[starts[v.Line-1]:]), first) {
				t.Fatalf("the value %s stands nowhere from its line on\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
