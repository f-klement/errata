package codeowners

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever the file holds and whatever path errata sends, the plugin
// replies with a reply errata reads, and each value lies inside the file:
// on a line from 1 to its last as errata counts lines, whose text as the
// file wrote it holds the owner; on GitHub the owner is a word of the
// line. No value is marked not literal, and only GitLab's values have a
// key, the section, which a header of the file names. Planted break:
// values putting each owner a line below its rule, which the seed of the
// documentation's example fails.
func FuzzCodeowners(f *testing.F) {
	f.Add([]byte("* @a\n[S][2] @d\n*.go\n^[T]\n!x\ndocs/ @b c@d.io @@developer\n"), "docs/a.go", true, false)
	f.Add([]byte("*       @global-owner1 @global-owner2\n*.js    @js-owner #This is an inline comment.\n/apps/github\n"), "apps/github/a.js", false, false)
	f.Add([]byte("[A]b.txt @x\n\\#x\\ y @g/s.git a.@b\r\n[a]\n/x/** @y\n"), "x/y", true, true)
	f.Add([]byte("!docs/ @b\n[Ss]rc/ @c\n*.d @a\n"), "conf.d/x", false, false)
	f.Fuzz(func(t *testing.T, data []byte, path string, onGitLab, required bool) {
		forge := github
		if onGitLab {
			forge = gitlab
		}
		raw, _ := json.Marshal(map[string]any{"path": path, "forge": forge.name, "required": required})
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: forge.locations[0], Data: data}}
		out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		for _, v := range reply.Values {
			checkOwnerOnItsLine(t, v, files[0], onGitLab)
		}
	})
}

// checkOwnerOnItsLine fails the test unless v is an owner written on its
// line of f, a word of it on GitHub, with a key on GitLab alone, which a
// header of f names in some case.
func checkOwnerOnItsLine(t *testing.T, v wire.Value, f wire.File, onGitLab bool) {
	t.Helper()
	starts := lineend.Starts(f.Data)
	if v.File != f.Path || v.Line < 1 || v.Line > len(starts) || v.Text == nil || *v.Text == "" || v.NotLiteral || v.Data != nil {
		t.Fatalf("the value %+v lies outside %s, or lacks its text", v, f.Path)
	}
	line := extracttest.RawLine(f.Data, v.Line)
	text := *v.Text
	if !onGitLab {
		if v.Key != nil || !strings.Contains(" "+strings.ReplaceAll(line, "\t", " ")+" ", " "+text+" ") {
			t.Fatalf("the owner %q is no word of %s:%d, %q, or has a key", text, v.File, v.Line, line)
		}
		return
	}
	// An address may start after a character that is no blank, as
	// EMAIL_REGEXP takes a.@b's a.@b, so GitLab's owner is held to the line
	// and not to its words.
	if !strings.Contains(line, text) {
		t.Fatalf("the owner %q is not on %s:%d, %q", text, v.File, v.Line, line)
	}
	if v.Key != nil && !strings.Contains(strings.ToLower(string(f.Data)), "["+strings.ToLower(*v.Key)+"]") {
		t.Fatalf("the section %q of %q is named by no header of the file", *v.Key, text)
	}
}
