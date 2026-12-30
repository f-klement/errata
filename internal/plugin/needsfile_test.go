package plugin

import (
	"slices"
	"strings"
	"testing"
)

// A plugin whose describe reply sets needs_file has an entry that names no
// file refused when the config loads, though its searches would find
// files, where a plugin without it reads what they find (#423). An entry
// that names its file, or its files, is taken. Planted break: where's case
// for needs_file dropped, which took the entry with no file and sent the
// searched g/a.yml as if it were the entry's own.
func TestAPluginThatNeedsAFileRefusesAnEntryWithNone(t *testing.T) {
	root := newRepo(t, map[string]string{"g/a.yml": "a", "e": "e"}, "insister", "delver")
	search := `"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "g/*.yml"}}`
	if err := buildOne(t, root, "insister", `{`+search); err == nil || !strings.Contains(err.Error(), "the entry names neither file: nor files:; write file: for the file the tool reads") {
		t.Errorf("an entry with no file of a plugin that needs one: %v", err)
	}
	if got := sentTo(t, root, "delver", `{`+search); !slices.Equal(got, []string{"g/a.yml=a"}) {
		t.Errorf("a plugin without needs_file: sent %q", got)
	}
	for _, where := range []string{`"file": "e", `, `"files": ["e"], `} {
		if got := sentTo(t, root, "insister", `{`+where+search); !slices.Equal(got, []string{"e=e", "g/a.yml=a"}) {
			t.Errorf("%s: sent %q", where, got)
		}
	}
}
