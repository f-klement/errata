package psd1

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever path errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file, as
// accepttest checks: on a line from 1 to the file's last, with its key. A
// literal value whose text is letters, points and blanks alone stands in
// the file in some case, since no escape the reader decodes writes such
// text from other characters but `u{}. Planted break: a value's line
// counted one short.
func FuzzPsd1(f *testing.F) {
	f.Add([]byte("@{\n  ModuleVersion = '1.2.3'\n  RequiredModules = @('A', @{ModuleName = 'B'; ModuleVersion = '2.0'})\n}\n"), "ModuleVersion", false)
	f.Add([]byte("@{ RequiredModules = 'A', @{ModuleName = 'B'; RequiredVersion = '1.0'} }"), "RequiredModules", true)
	f.Add([]byte("@{ a = @\"\r\nx`t$y\r\n\"@; b = 0x10kb, -1.5e3, $true }"), "[*]", false)
	f.Add([]byte("<# c #>\n@{ 'k' = @(@('a'), ,'b'\n'c'); K2 = ‘x’ } # t"), "k[*]", false)
	f.Fuzz(func(t *testing.T, data []byte, path string, module bool) {
		spec := map[string]any{"path": path}
		if module {
			spec["as"] = "module"
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f.psd1", Data: data})
		lower := strings.ToLower(string(data))
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
			if v.Text == nil || v.NotLiteral || *v.Text == "" || strings.Contains(lower, "`u") ||
				strings.ContainsFunc(*v.Text, func(r rune) bool { return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '.' && r != ' ' }) {
				continue
			}
			if !strings.Contains(lower, strings.ToLower(*v.Text)) {
				t.Fatalf("the value %s is not in the file\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
