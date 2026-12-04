package kustomize

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Every image's newTag, and every key of a generator's literals and env
// file, comes back once, with its text, at a line of its file that holds
// it, whatever the entries around it and the blank lines and comments
// between them. A tag YAML 1.1 types as no string, such as y, is refused,
// so none is drawn.
func TestPropertyKustomizeValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "k"), 0o750); err != nil {
		t.Fatal(err)
	}
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "n")
		gap := rapid.SampledFrom([]string{"", "\n", "# c\n", "  # c\n\n"})
		var k, env strings.Builder
		k.WriteString("images:\n")
		tags := map[string]string{}
		for i := range n {
			tag := rapid.StringMatching(`[a-z][a-z0-9.-]{0,8}`).Filter(func(s string) bool { return !yaml11Typed(s) }).Draw(t, "tag")
			tags[fmt.Sprintf("i%d", i)] = tag
			k.WriteString(gap.Draw(t, "gap") + fmt.Sprintf("- name: i%d\n", i) + gap.Draw(t, "gap") + "  newTag: " + tag + "\n")
		}
		k.WriteString("configMapGenerator:\n- name: g\n  envs: [e.env]\n  literals:\n")
		want := map[string]string{}
		for i := range n {
			v := rapid.StringMatching(`[a-z0-9 =]{0,8}`).Draw(t, "literal")
			want[fmt.Sprintf("L%d", i)] = v
			k.WriteString(gap.Draw(t, "gap") + fmt.Sprintf("  - \"L%d=%s\"\n", i, v))
			e := rapid.StringMatching(`[a-z0-9=#]{0,8}`).Draw(t, "env")
			want[fmt.Sprintf("E%d", i)] = e
			env.WriteString(gap.Draw(t, "gap") + fmt.Sprintf(" E%d=%s\n", i, e))
		}
		write(t, root, "k/kustomization.yaml", k.String())
		write(t, root, "k/e.env", env.String())
		for name, tag := range tags {
			check1(t, root, Spec{Read: "images", Name: name, Field: "newTag"}, tag, k.String())
		}
		for key, v := range want {
			body := k.String()
			if key[0] == 'E' {
				body = env.String()
			}
			check1(t, root, Spec{Read: "configMapGenerator", Name: "g", Key: key}, v, body)
		}
	})
}

// write writes body to the file name under root.
func write(t *rapid.T, root, name, body string) {
	if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// check1 reads s in root and fails t unless it returns one value, of text
// want, at a line of body, its file's bytes, that holds it.
func check1(t *rapid.T, root string, s Spec, want, body string) {
	s.File = "k/kustomization.yaml"
	got := extracttest.MustExtract(t, build, s, root)
	if len(got) != 1 || got[0].Text != want {
		t.Fatalf("%+v: got %v, want %q\n%s", s, got, want, body)
	}
	holds(t, got[0], body)
}

// holds fails t unless v is at a line of body that holds its text.
func holds(t *rapid.T, v check.Value, body string) {
	lines := strings.Split(string(lineend.Fold([]byte(body))), "\n")
	extracttest.CheckLine(t, v, lines, []byte(body))
	if !strings.Contains(lines[v.At.Line-1], v.Text) {
		t.Fatalf("%q at line %d, %q\n%s", v.Text, v.At.Line, lines[v.At.Line-1], body)
	}
}
