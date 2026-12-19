package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin"
)

// pkg is a package the plugin links, as go list describes it.
type pkg struct {
	ImportPath string
	Standard   bool
	Imports    []string
	SFiles     []string
	CgoFiles   []string
	Module     *struct {
		Path, Version string
		Main          bool
	}
}

// linked are the packages the plugin in dir links on any platform errata
// ships for, each once, by import path, with the imports, assembly files
// and cgo files it has on any of them: a file of a package may build on
// one platform only, such as x_linux.go or x_arm64.s.
func linked(t *testing.T, dir string) []pkg {
	t.Helper()
	seen := map[string]int{}
	var out []pkg
	for _, p := range plugin.Platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-json=ImportPath,Standard,Imports,SFiles,CgoFiles,Module", ".")
		list.Dir = dir
		list.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		data, err := list.Output()
		if err != nil {
			t.Fatalf("go list for %s: %v", p, err)
		}
		for d := json.NewDecoder(bytes.NewReader(data)); ; {
			var k pkg
			if err := d.Decode(&k); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			if at, ok := seen[k.ImportPath]; ok {
				out[at].merge(k)
			} else {
				seen[k.ImportPath] = len(out)
				out = append(out, k)
			}
		}
	}
	return out
}

// merge adds to p the imports, assembly files and cgo files of o, the
// same package on another platform, that p does not have yet.
func (p *pkg) merge(o pkg) {
	p.Imports = union(p.Imports, o.Imports)
	p.SFiles = union(p.SFiles, o.SFiles)
	p.CgoFiles = union(p.CgoFiles, o.CgoFiles)
}

// union is a with each string of b it does not hold appended.
func union(a, b []string) []string {
	for _, s := range b {
		if !slices.Contains(a, s) {
			a = append(a, s)
		}
	}
	return a
}

// offline are the standard library packages a package the plugin links
// from outside the standard library may import: those it imports today,
// none of which opens a file by name, starts a program or uses the
// network. time's LoadLocation reads the zone database, but takes no
// path and refuses one with "..". text/scanner reads the io.Reader it is
// given and prints an error to os.Stderr only when its caller sets no
// error function. encoding and encoding/base64, which yaml.v3 imports for
// the cfn plugin, convert bytes in memory; cmp, which the dotenv plugin
// imports, compares two values; encoding/xml, which core/xmlparse imports
// for the maven plugin, decodes the io.Reader it is given; net/netip, which
// the firewall plugin imports, parses and prints addresses and prefixes
// from strings and opens no socket and resolves no name. A package joins
// only after a person has read what it can open and written its line.
var offline = map[string]bool{
	"bufio": true, "bytes": true, "cmp": true, "encoding": true, "encoding/base64": true, "encoding/binary": true,
	"encoding/csv": true, "encoding/json": true, "encoding/xml": true,
	"errors": true, "fmt": true, "hash/crc32": true, "hash/crc64": true, "io": true, "iter": true,
	"maps": true, "math": true, "math/big": true, "net/netip": true, "reflect": true, "regexp": true, "regexp/syntax": true,
	"runtime": true, "runtime/debug": true, "slices": true, "sort": true, "strconv": true, "strings": true,
	"sync": true, "text/scanner": true, "time": true, "unicode": true, "unicode/utf8": true,
}

// excused are the imports outside offline a linked package may make, each
// with what it uses: hclsyntax's filepath.Separator shortens a file name
// in a trace that only a debug build of hcl prints, and the cfn,
// python-tool, maven, editorconfig, msbuild, prometheus, firewall and
// make plugins clean, join and match the names of the files a request
// carries with path, which reads a string and opens nothing; so does the
// openapi plugin, joining the path a $ref names to its file's directory. A
// plugin's main may import os besides, for its stdin, stdout and exit
// status (mainOf).
var excused = map[string]string{
	"github.com/hashicorp/hcl/v2/hclsyntax":                 "path/filepath",
	"github.com/f-klement/errata/internal/ext/cfn":          "path",
	"github.com/f-klement/errata/internal/ext/python-tool":  "path",
	"github.com/f-klement/errata/internal/ext/maven":        "path",
	"github.com/f-klement/errata/internal/ext/editorconfig": "path",
	"github.com/f-klement/errata/internal/ext/msbuild":      "path",
	"github.com/f-klement/errata/internal/ext/prometheus":   "path",
	"github.com/f-klement/errata/internal/ext/openapi":      "path",
	"github.com/f-klement/errata/internal/ext/firewall":     "path",
	"github.com/f-klement/errata/internal/ext/makefile":     "path",
	// The bazel plugin (#44), whose package joins an included file's name
	// with path: buildtools' build package cuts a file name with path and
	// path/filepath, and labels a label with path, each reading a string;
	// tables imports os for its JSON parsers alone, which read a file their
	// caller names. Neither build nor the plugin calls them, and
	// cmd/errata-ext-bazel's TestTheExecutableLinksNoReadOfAFile holds the
	// executable to that.
	"github.com/f-klement/errata/internal/ext/bazel": "path",
	"github.com/bazel-contrib/buildtools/v10/build":  "path path/filepath",
	"github.com/bazel-contrib/buildtools/v10/labels": "path",
	"github.com/bazel-contrib/buildtools/v10/tables": "os",
}

// beyondOffline are the plugins this test does not hold, each with the
// test that holds it instead: errata-ext-kubernetes links Helm and
// Kustomize, which open files, start programs and use the network, so its
// own test holds each such import to a reviewed list (ADR 0024);
// errata-ext-baremetal starts ssh for its read, so it imports os/exec, and
// its own test holds what it links to a list the same way; and
// errata-ext-jsonl reads with errata's own JSON reader through
// extract/core, which holds the reads of files a built in reader makes,
// so its own test holds every function the executable links to what a
// baseline program links. errata-ext-istio reads manifests through
// extract/core and core/workload, and its own test holds it the same way;
// errata-ext-encrypted reads with errata's own YAML and JSON readers and
// core/workload through extract/core, and is held the same way too.
// errata-ext-taskrunner reads a Taskfile with errata's own YAML reader
// through extract/core, and is held the same way.
var beyondOffline = map[string]string{
	"errata-ext-kubernetes": "cmd/errata-ext-kubernetes's TestNoLinkedPackageReachesBeyondTheList",
	"errata-ext-baremetal":  "cmd/errata-ext-baremetal's TestNoLinkedPackageReachesBeyondTheList",
	"errata-ext-jsonl":      "cmd/errata-ext-jsonl's TestTheExecutableLinksNothingThatReachesOut",
	"errata-ext-istio":      "cmd/errata-ext-istio's TestTheExecutableLinksNothingThatReachesOut",
	"errata-ext-encrypted":  "cmd/errata-ext-encrypted's TestTheExecutableLinksNothingThatReachesOut",
	"errata-ext-taskrunner": "cmd/errata-ext-taskrunner's TestTheExecutableLinksNothingThatReachesOut",
}

// mainOf is the import path of the main of the plugin in dir, a
// cmd/errata-ext-* directory.
func mainOf(dir string) string { return "github.com/f-klement/errata/cmd/" + filepath.Base(dir) }

// allowed reports whether p, which the plugin whose main is main links,
// may import imp from the standard library. An excuse may name several
// imports, separated by spaces.
func allowed(main, p, imp string) bool {
	return offline[imp] || slices.Contains(strings.Fields(excused[p]), imp) || imp == "os" && p == main
}

// Only the plugin's own main may import os, and no package below it or
// beside it: the main's path is matched whole. Planted break: allowed
// taking any package whose path starts with the main's.
func TestOnlyThePluginsMainMayImportOs(t *testing.T) {
	main := mainOf(filepath.Join("..", "cmd", "errata-ext-proto"))
	for p, want := range map[string]bool{
		"github.com/f-klement/errata/cmd/errata-ext-proto":   true,
		"github.com/f-klement/errata/cmd/errata-ext-proto/x": false,
		"github.com/f-klement/errata/cmd/errata-ext-protox":  false,
		"github.com/f-klement/errata/cmd/errata-ext-hcl":     false,
		"github.com/f-klement/errata/internal/ext/proto":     false,
	} {
		if got := allowed(main, p, "os"); got != want {
			t.Errorf("%s importing os: allowed is %v, want %v", p, got, want)
		}
	}
}

// Every package a plugin links from outside the standard library, the
// modules' it links from elsewhere included, imports from the standard
// library only the packages of offline, but for those allowed excuses,
// and has no assembly or cgo file, either of which could make a system
// call no import shows. depguard's plugin-is-offline holds errata's own
// packages of the plugins to an allow list; it reads only this
// repository's files, so this test holds the modules the plugins link
// from elsewhere to another, on every platform errata ships for, for each
// cmd/errata-ext-*. Planted breaks, each in internal/ext/hcl unless named:
// _ "text/template"; the same in a file that builds only on linux, or
// only on windows; an empty .s file, and an empty zz_arm64.s, which builds
// only on arm64; hclsyntax's excuse removed; text/scanner, which
// emicklei/proto imports for internal/ext/proto, removed from offline;
// encoding/base64, which yaml.v3 imports for internal/ext/cfn, removed
// from offline; cmp, which internal/ext/dotenv imports, removed from
// offline; the excuse of path for internal/ext/cfn removed, and the same
// for internal/ext/python-tool; the skip of kubernetes removed.
func TestNoLinkedPackageCanOpenAFileOrTheNetwork(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "..", "..", "cmd", "errata-ext-*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cmd/errata-ext-* found three directories up: %v", err)
	}
	for _, dir := range dirs {
		if _, ok := beyondOffline[filepath.Base(dir)]; ok {
			continue
		}
		t.Run(strings.TrimPrefix(filepath.Base(dir), "errata-ext-"), func(t *testing.T) { checkOffline(t, dir) })
	}
}

// checkOffline holds every package the plugin in dir links from outside
// the standard library to the standard packages allowed.
func checkOffline(t *testing.T, dir string) {
	t.Helper()
	pkgs, main := linked(t, dir), mainOf(dir)
	standard := map[string]bool{}
	for _, p := range pkgs {
		standard[p.ImportPath] = p.Standard
	}
	for _, p := range pkgs {
		if p.Standard {
			continue
		}
		if len(p.SFiles)+len(p.CgoFiles) > 0 {
			t.Errorf("%s has assembly or cgo files, %q and %q, which can make a system call no import shows", p.ImportPath, p.SFiles, p.CgoFiles)
		}
		for _, imp := range p.Imports {
			if standard[imp] && !allowed(main, p.ImportPath, imp) {
				t.Errorf("%s imports %s, which is not among the standard packages that cannot open a file, start a program or use the network", p.ImportPath, imp)
			}
		}
	}
}
