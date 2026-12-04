package editorconfig

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever the files hold and whatever path and key errata sends, the
// plugin replies with a reply errata reads, and a value lies inside a file
// of the request: on a line from 1 to the file's last as errata counts
// lines, a pair whose value as the reader reads it, trimmed and lowered
// for a key the specification defines, is the value's text. The pair's
// key is the value's, or, for a value the cores derive, one of the keys of
// indentation; no value is marked not literal.
func FuzzEditorconfig(f *testing.F) {
	f.Add([]byte("root = true\n[*]\nk = v\n"), []byte("[*.go]\nk = W\n"), "src/a.go", "k")
	f.Add([]byte("root = true\n[*]\nindent_style = tab\ntab_width = 4\n"), []byte(""), "src/a.go", "indent_size")
	f.Add([]byte("root = true\n[{a,b}/**.{go,c}]\nIndent_Size = 4\n"), []byte("[{1..3}.go]\ntab_width = 2"), "a/x.go", "tab_width")
	f.Add([]byte("ROOT=TRUE\r\n[src/[!x]*]\r\nk=unset\r\n"), []byte("[a.go]\nk = 1\n"), "src/a.go", "K")
	f.Fuzz(func(t *testing.T, root, sub []byte, path, key string) {
		dir := "src"
		b := buildOne(t, specOf(path, key))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: ".editorconfig", Data: root}, {Path: dir + "/.editorconfig", Data: sub}}
		out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		var s spec
		if err := json.Unmarshal(b.Spec, &struct {
			Path *string `json:"path"`
			Key  *string `json:"key"`
		}{&s.path, &s.key}); err != nil {
			t.Fatal(err)
		}
		for _, v := range reply.Values {
			checkValueOnItsLine(t, v, files, s.key)
		}
	})
}

// checkValueOnItsLine fails the test unless v is a pair of key, or of a
// key of indentation the cores derive key from, on a line of one of files.
func checkValueOnItsLine(t *testing.T, v wire.Value, files []wire.File, key string) {
	t.Helper()
	var data []byte
	found := false
	for _, f := range files {
		if f.Path == v.File {
			data, found = f.Data, true
		}
	}
	starts := lineend.Starts(data)
	if !found || v.Line < 1 || v.Line > len(starts) || v.Text == nil || v.Key == nil || *v.Key != key {
		t.Fatalf("the value %+v lies outside the files, or lacks its text or key", v)
	}
	line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
	k, val, _ := strings.Cut(line, "=")
	k, val = strings.ToLower(strings.Trim(k, " \t\ufeff")), strings.Trim(strings.TrimSuffix(strings.TrimSuffix(val, "\n"), "\r"), " \t")
	if lowered[k] {
		val = strings.ToLower(val)
	}
	keyOK := !v.NotLiteral && relevant(key)[k]
	if !keyOK || val != *v.Text {
		t.Fatalf("the value %q of %s is at %s:%d, the line %q", *v.Text, key, v.File, v.Line, line)
	}
}
