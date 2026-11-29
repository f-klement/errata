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
	dir, err := os.MkdirTemp("", "errata-ext-cfn-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-cfn")
	ldflags := "-X github.com/f-klement/errata/internal/ext/cfn.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-cfn: %v\n%s", err, out)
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

// config holds one rule: the stage the stack deploys, its Stage output,
// which a Ref of the Stage parameter gives, is the one the build exports.
const config = `checks:
  - id: stage
    reason: the build runs for the stage the stack deploys
    scope: repo
    extract:
      deployed: {cfn: {files: [template.yaml, deploy/prod.json], output: Stage, key: Value, parameters: [deploy/prod.json]}}
      built: {cfn: {file: buildspec.yml, buildspec: variables, key: STAGE}}
    agree: [deployed, built]
`

const templateYAML = `Parameters:
  Stage:
    Type: String
    Default: dev
Conditions:
  IsProd: !Equals [!Ref Stage, prod]
Resources:
  Bucket:
    Type: AWS::S3::Bucket
    Condition: IsProd
    Properties:
      BucketName: !Sub "${Stage}-logs"
Outputs:
  Stage:
    Value: !Ref Stage
  Arn:
    Value: !GetAtt Bucket.Arn
`

const buildspecYML = "version: 0.2\nenv:\n  variables:\n    STAGE: prod\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the values: the Ref of
// the Stage parameter gives the value the parameter file sets, which
// agrees with the buildspec's, and the rule fails naming the parameter
// file's line when they differ. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; resolveRef ignoring the
// parameter file.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"template.yaml": templateYAML, "buildspec.yml": buildspecYML, "deploy/prod.json": `[{"ParameterKey": "Stage", "ParameterValue": "prod"}]`}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["deploy/prod.json"] = "[\n  {\"ParameterKey\": \"Stage\", \"ParameterValue\": \"staging\"}\n]\n"
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "deploy/prod.json:2") || !strings.Contains(out, "staging") {
		t.Fatalf("exit %d, want 1 naming deploy/prod.json:2 and staging:\n%s", code, out)
	}
}

// ready are the ready-made rules docs/reference.md gives for a template:
// every Ref and GetAtt names a parameter, a resource or a pseudo parameter
// the template has, and every condition named is defined.
const ready = `checks:
  - id: refs
    reason: every Ref and GetAtt names something the template has
    scope: repo
    extract:
      refs: {cfn: {file: template.yaml, names: refs}}
      targets: {cfn: {file: template.yaml, names: targets}}
    allow_empty: [refs]
    assert: subset(refs, targets)
  - id: conditions
    reason: every condition a resource or a function names is defined
    scope: repo
    extract:
      named: {cfn: {file: template.yaml, names: conditions}}
      defined: {cfn: {file: template.yaml, names: defined_conditions}}
    allow_empty: [named, defined]
    assert: subset(named, defined)
`

// The ready-made rules hold on a template whose names all resolve, and
// each fails on a Ref, a GetAtt or a condition the template lacks. A SAM
// template makes resources it does not declare, which skip_not_literal
// leaves out. Planted breaks: targets missing the resources; namedConditions
// reading no resource; name marking an undeclared name literal under a
// transform.
func TestTheReadyMadeRulesHold(t *testing.T) {
	files := map[string]string{"errata.yaml": ready, "template.yaml": templateYAML}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for broken, rule := range map[string]string{
		strings.Replace(templateYAML, "!GetAtt Bucket.Arn", "!GetAtt Buckt.Arn", 1): "refs",
		strings.Replace(templateYAML, "Value: !Ref Stage", "Value: !Ref Stag", 1):   "refs",
		strings.Replace(templateYAML, "Condition: IsProd", "Condition: IsPrd", 1):   "conditions",
	} {
		files["template.yaml"] = broken
		code, out := check(t, repo(t, files))
		if code != cli.ExitErrata || !strings.Contains(out, rule) || !strings.Contains(out, "the expression is false") {
			t.Errorf("exit %d, want the rule %s to fail:\n%s", code, rule, out)
		}
	}
	files["template.yaml"] = "Transform: AWS::Serverless-2016-10-31\nResources:\n  Fn:\n    Type: AWS::Serverless::Function\nOutputs:\n  Role:\n    Value: !GetAtt FnRole.Arn\n"
	if code, out := check(t, repo(t, files)); code != cli.ExitErrata || !strings.Contains(out, "unknown") {
		t.Fatalf("a SAM template's own role: exit %d, want the rule unknown:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(ready, "    allow_empty: [refs]\n", "    allow_empty: [refs]\n    skip_not_literal: [refs]\n", 1)
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: checkKey passing a
// repeated key, which held the rule.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"template.yaml": templateYAML + "Outputs:\n  X:\n    Value: x\n", "buildspec.yml": buildspecYML, "deploy/prod.json": `[{"ParameterKey": "Stage", "ParameterValue": "prod"}]`}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `template.yaml:18: the key \"Outputs\" is repeated`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at template.yaml:18:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "buildspec.yml")
	write(t, outside, buildspecYML, 0o644)
	base := map[string]string{"template.yaml": templateYAML, "deploy/prod.json": `[{"ParameterKey": "Stage", "ParameterValue": "prod"}]`}
	files := map[string]string{"errata.yaml": strings.Replace(config, "file: buildspec.yml", "file: ../buildspec.yml", 1)}
	for k, v := range base {
		files[k] = v
	}
	code, out := check(t, repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, base)
	if err := os.Symlink(outside, filepath.Join(root, "buildspec.yml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "cfn", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "cfn "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	if _, ok := files["errata.yaml"]; !ok {
		write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	}
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Dir = root
		git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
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
