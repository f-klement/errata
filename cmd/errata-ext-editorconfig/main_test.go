package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "editorconfig", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the indentation EditorConfig gives the Go files
// of src is the one the linter's config names.
const config = `checks:
  - id: go-indent
    reason: the editor and the linter indent Go alike
    scope: repo
    extract:
      editor:
        editorconfig: {path: src/main.go, key: indent_style}
      linter: {yaml: {file: lint.yaml, path: indent}}
    agree: [editor, linter]
`

const rootFile = "root = true\n\n[*]\nindent_style = space\nindent_size = 2\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the setting the nearer
// file gives: it holds when the linter's indentation is that, and fails
// naming the file and line of the pair when it is not. Planted breaks:
// Version left at its default, which the lock's 0.1.0 refused; read
// walking the chain nearest file first, which held the rule on space.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{".editorconfig": rootFile, "src/.editorconfig": "[*.go]\nindent_style = Tab\n", "lint.yaml": "indent: tab\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["lint.yaml"] = "indent: space\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "src/.editorconfig:2") || !strings.Contains(out, "tab") {
		t.Fatalf("exit %d, want 1 naming src/.editorconfig:2 and tab:\n%s", code, out)
	}
}

// A .editorconfig a sparse checkout leaves out makes the rule unknown,
// with errata's message naming it, since the search cannot show whether
// it sets the key. Planted break: errata's addSearched passing over every
// error of a read, which held the rule on the root's space.
func TestASparseCheckoutsLeftOutFileMakesTheRuleUnknown(t *testing.T) {
	root := plug.Repo(t, map[string]string{".editorconfig": rootFile, "src/.editorconfig": "[*.go]\nindent_style = tab\n", "lint.yaml": "indent: space\n"})
	plugintest.Git(t, root, "update-index", "--skip-worktree", "src/.editorconfig")
	if err := os.Remove(filepath.Join(root, "src", ".editorconfig")); err != nil {
		t.Fatal(err)
	}
	code, out := plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `git marks "src/.editorconfig" skip-worktree`) {
		t.Fatalf("exit %d, want 1 with the rule unknown naming src/.editorconfig:\n%s", code, out)
	}
}

// A tracked .EditorConfig is no file the cores read on a file system that
// keeps case: the search, which looks for .editorconfig, does not find it,
// and the plugin passes over it when the entry lists it. Planted break:
// chain reading a path in any case, which failed the rule on the
// .EditorConfig's tab.
func TestAnEditorConfigInAnotherCaseIsNotRead(t *testing.T) {
	listed := strings.Replace(config, "editorconfig: {path:", "editorconfig: {files: [src/.EditorConfig], path:", 1)
	for _, text := range []string{config, listed} {
		files := map[string]string{"errata.yaml": text, ".editorconfig": rootFile, "src/.EditorConfig": "[*.go]\nindent_style = tab\n", "lint.yaml": "indent: space\n"}
		if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
			t.Fatalf("exit %d, want 0:\n%s", code, out)
		}
	}
}

// A file the cores read differently makes the rule unknown, naming the
// file and the line. Planted break: checkDoubleStar passing a ** in a
// name with no /, which held the rule.
func TestAFileTheCoresReadDifferentlyMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{".editorconfig": rootFile, "src/.editorconfig": "[s**.go]\nindent_style = tab\n", "lint.yaml": "indent: space\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "src/.editorconfig:1: the section [s**.go]") {
		t.Fatalf("exit %d, want 1 with the rule unknown at src/.editorconfig:1:\n%s", code, out)
	}
}

// A checkout under a directory whose name holds a glob byte makes the rule
// unknown, naming the byte: core-py builds a section's glob from the
// absolute path, and under {a,b} or [x] gives space where the plugin, which
// sees only paths inside the repository, gives tab. The plugin's search
// goes through errata's, which refuses that root. Planted break: errata's
// checkRoot passing every root, which failed the rule on tab.
func TestACheckoutUnderAGlobByteMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{".editorconfig": rootFile + "\n[src/*.go]\nindent_style = tab\n", "lint.yaml": "indent: space\n"}
	for _, c := range []struct{ dir, b string }{{"{a,b}", "`{`"}, {"[x]", "`[`"}} {
		root := filepath.Join(t.TempDir(), c.dir, "repo")
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(plug.Repo(t, files), root); err != nil {
			t.Fatal(err)
		}
		code, out := plug.Check(t, root)
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "holds "+c.b) {
			t.Fatalf("under %s: exit %d, want 1 with the rule unknown naming %s:\n%s", c.dir, code, c.b, out)
		}
	}
}
