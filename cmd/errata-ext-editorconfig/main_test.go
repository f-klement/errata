package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags.
var bin []byte

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-editorconfig-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-editorconfig")
	ldflags := "-X github.com/f-klement/errata/internal/ext/editorconfig.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-editorconfig: %v\n%s", err, out)
		os.Exit(1)
	}
	bin, err = os.ReadFile(path)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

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

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "editorconfig", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "editorconfig "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	if _, ok := files["errata.yaml"]; !ok {
		write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	}
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	return root
}

// gitIn runs git with args in root, with no configuration of the system's
// or the user's.
func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	git := exec.CommandContext(t.Context(), "git", args...)
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote.
func check(t *testing.T, root string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
	return code, out.String()
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the setting the nearer
// file gives: it holds when the linter's indentation is that, and fails
// naming the file and line of the pair when it is not. Planted breaks:
// Version left at its default, which the lock's 0.1.0 refused; read
// walking the chain nearest file first, which held the rule on space.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{".editorconfig": rootFile, "src/.editorconfig": "[*.go]\nindent_style = Tab\n", "lint.yaml": "indent: tab\n"}
	code, out := check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["lint.yaml"] = "indent: space\n"
	code, out = check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "src/.editorconfig:2") || !strings.Contains(out, "tab") {
		t.Fatalf("exit %d, want 1 naming src/.editorconfig:2 and tab:\n%s", code, out)
	}
}

// A .editorconfig a sparse checkout leaves out makes the rule unknown,
// with errata's message naming it, since the search cannot show whether
// it sets the key. Planted break: errata's addSearched passing over every
// error of a read, which held the rule on the root's space.
func TestASparseCheckoutsLeftOutFileMakesTheRuleUnknown(t *testing.T) {
	root := repo(t, map[string]string{".editorconfig": rootFile, "src/.editorconfig": "[*.go]\nindent_style = tab\n", "lint.yaml": "indent: space\n"})
	gitIn(t, root, "update-index", "--skip-worktree", "src/.editorconfig")
	if err := os.Remove(filepath.Join(root, "src", ".editorconfig")); err != nil {
		t.Fatal(err)
	}
	code, out := check(t, root)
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
		if code, out := check(t, repo(t, files)); code != cli.ExitOK {
			t.Fatalf("exit %d, want 0:\n%s", code, out)
		}
	}
}

// A file the cores read differently makes the rule unknown, naming the
// file and the line. Planted break: checkDoubleStar passing a ** in a
// name with no /, which held the rule.
func TestAFileTheCoresReadDifferentlyMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{".editorconfig": rootFile, "src/.editorconfig": "[s**.go]\nindent_style = tab\n", "lint.yaml": "indent: space\n"}
	code, out := check(t, repo(t, files))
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
		if err := os.Rename(repo(t, files), root); err != nil {
			t.Fatal(err)
		}
		code, out := check(t, root)
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "holds "+c.b) {
			t.Fatalf("under %s: exit %d, want 1 with the rule unknown naming %s:\n%s", c.dir, code, c.b, out)
		}
	}
}
