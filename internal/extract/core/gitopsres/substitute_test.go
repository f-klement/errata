package gitopsres

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// parseYAML is the yaml reader's parser, as the facade hands it in
// core.Parsers.
func parseYAML(data []byte, expanded int) ([]*core.Node, int, error) {
	return yaml.ParseNoted(data, expanded, nil)
}

// kustomization is a Flux Kustomization with spec.postBuild postBuild,
// under apiVersion and kind.
func kustomization(apiVersion, kind, postBuild string) string {
	return "apiVersion: " + apiVersion + "\nkind: " + kind + "\nmetadata: {name: apps}\nspec:\n  path: ./apps\n" + postBuild
}

// A repository substitutes when a file git tracks holds a Flux
// Kustomization whose postBuild sets a variable, in substitute or
// substituteFrom, or substitutes Always, or may: its apiVersion, kind,
// spec or postBuild under a tag errata does not know, or a file that names
// Flux's group and does not parse. A postBuild that sets nothing, a
// Kustomization of kustomize's own group, and a file git does not track
// leave it literal. Planted breaks: the group not checked; substituteFrom
// read as substitute; substituteStrategy ignored; a file that does not
// parse read as none; a computed kind read as its text.
func TestARepositorySubstitutes(t *testing.T) {
	const flux = "kustomize.toolkit.fluxcd.io/v1"
	for _, c := range []struct {
		name string
		file string
		want bool
	}{
		{"substitute", kustomization(flux, "Kustomization", "  postBuild:\n    substitute: {a: b}\n"), true},
		{"substituteFrom", kustomization(flux, "Kustomization", "  postBuild:\n    substituteFrom: [{kind: ConfigMap, name: vars}]\n"), true},
		{"Always", kustomization(flux, "Kustomization", "  postBuild:\n    substituteStrategy: Always\n"), true},
		{"WithVariables and nothing set", kustomization(flux, "Kustomization", "  postBuild:\n    substituteStrategy: WithVariables\n    substitute: {}\n"), false},
		{"no postBuild", kustomization(flux, "Kustomization", ""), false},
		{"kustomize's own Kustomization", kustomization("kustomize.config.k8s.io/v1beta1", "Kustomization", "  postBuild:\n    substitute: {a: b}\n"), false},
		{"another Flux kind", kustomization("kustomize.toolkit.fluxcd.io/v1", "Other", "  postBuild:\n    substitute: {a: b}\n"), false},
		{"a computed kind", kustomization(flux, "!Ref K", "  postBuild:\n    substitute: {a: b}\n"), true},
		{"a computed apiVersion", kustomization("!Ref V", "Kustomization", "  postBuild:\n    substitute: {a: b}\n"), true},
		{"a computed postBuild", kustomization(flux, "Kustomization", "  postBuild: !Ref vars\n"), true},
		{"a computed substitute", kustomization(flux, "Kustomization", "  postBuild:\n    substitute: !Ref vars\n"), true},
		{"a computed spec", "apiVersion: " + flux + "\nkind: Kustomization\nmetadata: {name: apps}\nspec: !Ref spec\n", true},
		{"a computed document", "--- !Include apps.yaml\n# " + flux + "\n", true},
		{"in a List", "apiVersion: v1\nkind: List\nitems:\n- " + strings.ReplaceAll(kustomization(flux, "Kustomization", "  postBuild:\n    substitute: {a: b}\n"), "\n", "\n  "), true},
		{"does not parse", "apiVersion: " + flux + "\nkind: [Kustomization\n", true},
		{"postBuild elsewhere", "kind: ConfigMap\ndata: {postBuild: x}\n", false},
	} {
		root := extracttest.Tracked(t, map[string]string{"clusters/apps.yaml": c.file, "apps/m.yaml": "kind: ConfigMap\n"})
		got, err := Substitutes(t.Context(), root, parseYAML)
		if err != nil || got != c.want {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}

// The scan reads only what git tracks: a Kustomization in a file git does
// not track is none. At a root no repository holds, no file can be ruled
// out, so it substitutes, and so does a file the scan cannot read: a
// directory where git tracks a file, a file the working tree lacks, and
// one over the size a read allows. The scope is the repository, so none
// is an error, which would refuse a rule over a file it never reads. A
// tracked symlink is passed over, here one that leads out of the
// repository to a Kustomization that substitutes. Planted breaks: the
// listing's error read as no Kustomization; a read's error read as none,
// or as the error; the read held to no size; a symlink read.
func TestASubstitutionScanThatCannotRead(t *testing.T) {
	sub := kustomization("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "  postBuild:\n    substitute: {a: b}\n")
	root := extracttest.Tracked(t, map[string]string{"apps/m.yaml": "kind: ConfigMap\n"})
	if err := os.WriteFile(filepath.Join(root, "untracked.yaml"), []byte(sub), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Substitutes(t.Context(), root, parseYAML); got || err != nil {
		t.Errorf("untracked: %v, %v; want false", got, err)
	}
	if got, err := Substitutes(t.Context(), extracttest.Repo(t, map[string]string{"m.yaml": "kind: ConfigMap\n"}), parseYAML); !got || err != nil {
		t.Errorf("no repository: %v, %v; want true", got, err)
	}
	for _, c := range []struct {
		name  string
		after func(file string) error
	}{
		{"a directory", func(file string) error {
			if err := os.Remove(file); err != nil {
				return err
			}
			return os.Mkdir(file, 0o700)
		}},
		{"deleted from the working tree", os.Remove},
		{"over the size a read allows", func(file string) error { return os.Truncate(file, core.DefaultMaxBytes+1) }},
	} {
		root := extracttest.Tracked(t, map[string]string{"apps/m.yaml": "kind: ConfigMap\n", "old/gone.yaml": "kind: ConfigMap\n"})
		if err := c.after(filepath.Join(root, "old", "gone.yaml")); err != nil {
			t.Fatal(err)
		}
		if got, err := Substitutes(t.Context(), root, parseYAML); !got || err != nil {
			t.Errorf("%s: %v, %v; want true", c.name, got, err)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "flux.yaml"), []byte(sub), 0o600); err != nil {
		t.Fatal(err)
	}
	root = extracttest.Repo(t, map[string]string{"apps/m.yaml": "kind: ConfigMap\n"})
	extracttest.Symlink(t, filepath.Join(outside, "flux.yaml"), filepath.Join(root, "clusters", "flux.yaml"))
	gitAdd(t, root)
	if got, err := Substitutes(t.Context(), root, parseYAML); got || err != nil {
		t.Errorf("a tracked symlink: %v, %v; want false", got, err)
	}
}

// gitAdd makes root a git repository that tracks every file under it.
func gitAdd(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// One run scans each root once and keeps each root's answer apart: a root
// that substitutes, then one that does not, then the first again, read
// true, false and true, and a later run scans again. A config that marks
// the repository (check.FluxSubstitutes) makes it substitute with no
// Kustomization to find, and without the mark the scan answers. Planted
// breaks: the run's result keyed by no root; the config's mark ignored.
func TestSubstitutesIsPerRootAndPerRun(t *testing.T) {
	sub := kustomization("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "  postBuild:\n    substitute: {a: b}\n")
	a := extracttest.Tracked(t, map[string]string{"clusters/apps.yaml": sub})
	b := extracttest.Tracked(t, map[string]string{"apps/m.yaml": "kind: ConfigMap\n"})
	run := check.WithRun(t.Context())
	for i, c := range []struct {
		root string
		want bool
	}{{a, true}, {b, false}, {a, true}} {
		if got, err := Substitutes(run, c.root, parseYAML); got != c.want || err != nil {
			t.Errorf("call %d: %v, %v; want %v", i, got, err, c.want)
		}
	}
	if err := os.WriteFile(filepath.Join(b, "apps", "m.yaml"), []byte(sub), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Substitutes(check.WithRun(t.Context()), b, parseYAML); !got || err != nil {
		t.Errorf("a later run: %v, %v; want true", got, err)
	}
	c := extracttest.Tracked(t, map[string]string{"apps/m.yaml": "kind: ConfigMap\n"})
	if got, err := Substitutes(check.WithFluxSubstitutes(t.Context()), c, parseYAML); !got || err != nil {
		t.Errorf("the config's mark: %v, %v; want true", got, err)
	}
	if got, err := Substitutes(t.Context(), c, parseYAML); got || err != nil {
		t.Errorf("no mark: %v, %v; want false", got, err)
	}
}

// A run that ends mid scan is the error, not a file that substitutes:
// the parse of the first Kustomization ends the run, and the read of the
// next file stops on it. Planted break: a run that ended read as
// substituting.
func TestASubstitutionScanStopsWhenTheRunEnds(t *testing.T) {
	plain := kustomization("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "")
	root := extracttest.Tracked(t, map[string]string{"a/flux.yaml": plain, "b/flux.yaml": plain})
	run, end := context.WithCancel(t.Context())
	defer end()
	parse := func(data []byte, expanded int) ([]*core.Node, int, error) {
		end()
		return parseYAML(data, expanded)
	}
	if got, err := Substitutes(run, root, parse); got || err == nil {
		t.Errorf("a run that ended: %v, %v; want the run's error", got, err)
	}
}

// An object whose labels or annotations carry
// kustomize.toolkit.fluxcd.io/substitute: disabled keeps its ${name} as it
// is; any other value, or one the file computes, does not. Every scalar
// of any other object that holds a variable is marked, nested or in a
// list. Planted breaks: the annotations not read; the mark's value not
// compared.
func TestMarkSubstituted(t *testing.T) {
	for _, c := range []struct {
		name, meta, want string
	}{
		{"no mark", "{name: a}", "${a}! x ${b}! ${c}!"},
		{"label", "{name: a, labels: {kustomize.toolkit.fluxcd.io/substitute: disabled}}", "${a} x ${b} ${c}"},
		{"annotation", "{name: a, annotations: {kustomize.toolkit.fluxcd.io/substitute: disabled}}", "${a} x ${b} ${c}"},
		{"enabled", "{name: a, annotations: {kustomize.toolkit.fluxcd.io/substitute: enabled}}", "${a}! x ${b}! ${c}!"},
		{"computed", "{name: a, annotations: {kustomize.toolkit.fluxcd.io/substitute: !Ref off}}", "${a}! x ${b}! ${c}!"},
	} {
		obj := docs(t, "kind: ConfigMap\nmetadata: "+c.meta+"\ndata:\n  a: ${a}\n  x: x\n  l: [\"${b}\", {c: \"${c}\"}]\n")[0]
		MarkSubstituted(obj)
		data := obj.Field["data"]
		var got []string
		for _, n := range []*core.Node{data.Field["a"], data.Field["x"], data.Field["l"].Items[0], data.Field["l"].Items[1].Field["c"]} {
			mark := ""
			if n.NotLiteral {
				mark = "!"
			}
			got = append(got, n.Text+mark)
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s: %q, want %q", c.name, g, c.want)
		}
	}
}
