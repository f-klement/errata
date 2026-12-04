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
	dir, err := os.MkdirTemp("", "errata-ext-proto-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-proto")
	ldflags := "-X github.com/f-klement/errata/internal/ext/proto.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-proto: %v\n%s", err, out)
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

// config holds one rule: the number the generated Go code gives the field
// id of Order is the number the .proto file declares, a proto entry and a
// regex over the generated file.
const config = `checks:
  - id: order-id
    reason: the generated code numbers Order.id as the schema does
    scope: repo
    extract:
      schema: {proto: {file: api/v1/shop.proto, path: message.Order.field.id}}
      code: {regex: {file: gen/shop.pb.go, pattern: 'protobuf:"bytes,(\d+),opt,name=id'}}
    agree: [schema, code]
`

const shopProto = `syntax = "proto3";

package shop.v1;

message Order {
  reserved 2;
  string id = 1;
  string note = 3;
}
`

const shopPB = "type Order struct {\n\tId string `protobuf:\"bytes,1,opt,name=id,proto3\"`\n}\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the values: the
// schema's number and the generated code's agree when they are one, and
// the rule fails naming the .proto file's line when they are not. Planted
// breaks: Version left at its default, which the lock's 0.1.0 refused;
// line counting line feeds only, which named line 7 for 8.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"api/v1/shop.proto": shopProto, "gen/shop.pb.go": shopPB}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	moved := strings.Replace(shopProto, "id = 1", "id = 4", 1)
	moved = strings.Replace(moved, "package shop.v1;\n", "package shop.v1;\r// a\n", 1)
	code, out = check(t, repo(t, map[string]string{"api/v1/shop.proto": moved, "gen/shop.pb.go": shopPB}))
	if code != cli.ExitErrata || !strings.Contains(out, "api/v1/shop.proto:8") || !strings.Contains(out, `"4"`) {
		t.Fatalf("exit %d, want 1 naming api/v1/shop.proto:8 and 4:\n%s", code, out)
	}
}

// A file that reuses a number it reserves does not compile with protoc,
// so the rule is unknown, naming the line of the field and of the
// reservation. Planted break: check passing a reserved number.
func TestAReservedNumberReusedMakesTheRuleUnknown(t *testing.T) {
	reused := strings.Replace(shopProto, "note = 3", "note = 2", 1)
	code, out := check(t, repo(t, map[string]string{"api/v1/shop.proto": reused, "gen/shop.pb.go": shopPB}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "api/v1/shop.proto:8: the field note takes the number 2, which is reserved on line 6") {
		t.Fatalf("exit %d, want 1 with the rule unknown at api/v1/shop.proto:8:\n%s", code, out)
	}
}

// A value an imported file decides, here a custom option's, is not
// compared as text: the rule is unknown, naming the not literal value,
// and skip_not_literal leaves it out. Planted break: built describing
// NotLiteral false, which made errata refuse the not literal value as a
// reply the protocol forbids.
func TestAValueAnImportDecidesIsNotComparedAsText(t *testing.T) {
	text := `checks:
  - id: package
    reason: the Go package is the one the code lives in
    scope: repo
    extract:
      schema: {proto: {file: api/v1/shop.proto, path: "option[*]"}}
      code: {regex: {file: gen/shop.pb.go, pattern: '^package (\w+)'}}
    agree: [schema, code]
`
	files := map[string]string{"errata.yaml": text, "api/v1/shop.proto": shopProto + "option (my.pkg) = \"shopv1\";\n", "gen/shop.pb.go": "package shopv1\n"}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `extractor "schema" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(text, "    agree:", "    skip_not_literal: [schema]\n    allow_empty: [schema]\n    agree:", 1)
	code, out = check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: parseTree
// ignoring emicklei/proto's error.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	broken := strings.Replace(shopProto, "string note = 3;", "string note = ;", 1)
	code, out := check(t, repo(t, map[string]string{"api/v1/shop.proto": broken, "gen/shop.pb.go": shopPB}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "api/v1/shop.proto:8: emicklei/proto does not parse it") {
		t.Fatalf("exit %d, want 1 with the rule unknown at api/v1/shop.proto:8:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "shop.proto")
	write(t, outside, shopProto, 0o644)
	text := strings.Replace(config, "file: api/v1/shop.proto", "file: ../shop.proto", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "gen/shop.pb.go": shopPB}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"gen/shop.pb.go": shopPB})
	if err := os.MkdirAll(filepath.Join(root, "api", "v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "api", "v1", "shop.proto")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// filesConfig holds one rule over a glob: every schema's go_package is the
// module's path.
const filesConfig = `checks:
  - id: go-package
    reason: every schema names the one Go module path
    scope: repo
    extract:
      schemas: {proto: {files: ["api/*/*.proto"], path: "option[*]"}}
      module: {regex: {file: go.mod, pattern: '(?m)^module (\S+)'}}
    agree: [schemas, module]
`

// A files entry with [*] reads every file its glob matches, in path
// order, and each value carries the path it matched: the rule holds when
// both schemas set the module's path, and fails naming the one that does
// not by its file, its line and its option. Planted break: the plugin
// reading only the first file of the request.
func TestAFilesEntryWithASplatReadsEveryFile(t *testing.T) {
	files := map[string]string{
		"errata.yaml":   filesConfig,
		"go.mod":        "module example.com/shop\n",
		"api/a/a.proto": "syntax = \"proto3\";\noption go_package = \"example.com/shop\";\n",
		"api/b/b.proto": "edition = \"2023\";\n\noption go_package = \"example.com/shop\";\n",
	}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["api/b/b.proto"] = strings.Replace(files["api/b/b.proto"], "shop", "shops", 1)
	code, out := check(t, repo(t, files))
	for _, want := range []string{`"example.com/shops" at api/b/b.proto:3 key "go_package" when "option.go_package"`, `api/a/a.proto:2 key "go_package" when "option.go_package"`} {
		if code != cli.ExitErrata || !strings.Contains(out, want) {
			t.Fatalf("exit %d, want 1 naming %s:\n%s", code, want, out)
		}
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
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "proto", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "proto "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
