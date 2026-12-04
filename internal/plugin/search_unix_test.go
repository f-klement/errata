//go:build unix

package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A searched path that is there and that errata cannot read refuses the
// entry, and the plugin does not run: errata never lets it answer from a
// later name when it could not read the tool's first. Each bad path is
// named before pyproject.toml, which is readable: a link out of the
// repository, a directory, a FIFO, and a file errata may not read (not as
// root, who may). A link that leads nowhere is passed over, as the tool
// passes over it. Planted break: a searched path passing over every error
// but a read past max_bytes, which sent pyproject.toml for each.
func TestASearchedPathErrataCannotReadIsRefused(t *testing.T) {
	root := newRepo(t, map[string]string{"pyproject.toml": "p\n"}, "searcher")
	outside := filepath.Join(t.TempDir(), "outside.toml")
	writeFile(t, filepath.Dir(outside), "outside.toml", "o\n")
	if err := os.Symlink(outside, filepath.Join(root, "out.toml")); err != nil {
		t.Fatal(err)
	}
	mkdir(t, filepath.Join(root, "dir.toml"))
	if err := syscall.Mkfifo(filepath.Join(root, "fifo.toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(root, "dangling.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unread.toml"), []byte("u\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"out.toml":  "read out.toml: a symlink leads outside the repository",
		"dir.toml":  "read dir.toml: is a directory",
		"fifo.toml": "read fifo.toml: it is not a regular file",
	}
	if os.Geteuid() != 0 {
		cases["unread.toml"] = "read unread.toml: permission denied"
	}
	for name, want := range cases {
		vals, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "names": ["`+name+`", "pyproject.toml"], "tags": {"dir": "."}}`)
		if err == nil || !strings.Contains(err.Error(), want) || vals != nil {
			t.Errorf("%s: %q, %v; want the refusal %q", name, texts(vals), err, want)
		}
	}
	if got, want := sent(t, root, `{"word": "w", "mode": "search", "names": ["dangling.toml", "pyproject.toml"], "tags": {"dir": "."}}`), "pyproject.toml=p\n"; len(got) != 1 || got[0] != want {
		t.Errorf("dangling.toml: sent %q, want %q", got, want)
	}
}
