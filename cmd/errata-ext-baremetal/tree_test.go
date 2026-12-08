package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin"
)

// update rewrites testdata/beyond-offline.txt from what the plugin links,
// for a person to read in the diff before it is committed.
var update = flag.Bool("update", false, "rewrite testdata/beyond-offline.txt")

// pkg is a package the plugin links, as go list describes it.
type pkg struct {
	ImportPath string
	Standard   bool
	Imports    []string
	SFiles     []string
	CgoFiles   []string
}

// linked are the packages the plugin links on any platform errata ships
// for, each once, by import path, with the imports, assembly files and
// cgo files it has on any of them.
func linked(t *testing.T) []pkg {
	t.Helper()
	seen := map[string]int{}
	var out []pkg
	for _, p := range plugin.Platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-json=ImportPath,Standard,Imports,SFiles,CgoFiles", ".")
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
				out[at].Imports = union(out[at].Imports, k.Imports)
				out[at].SFiles = union(out[at].SFiles, k.SFiles)
				out[at].CgoFiles = union(out[at].CgoFiles, k.CgoFiles)
			} else {
				seen[k.ImportPath] = len(out)
				out = append(out, k)
			}
		}
	}
	return out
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

// offline are the standard packages that open no file by name, start no
// program and use no network: internal/plugin/install's offline set,
// which every plugin held to plugin-is-offline links within, and context
// and path, which this plugin's own package names to bound a run and to
// clean a path as a string. A package joins only after a person has read
// what it can open and written it here.
var offline = map[string]bool{
	"bufio": true, "bytes": true, "cmp": true, "context": true, "encoding": true, "encoding/base64": true,
	"encoding/binary": true, "encoding/csv": true, "encoding/json": true, "encoding/xml": true,
	"errors": true, "fmt": true, "hash/crc32": true, "hash/crc64": true, "io": true, "iter": true,
	"maps": true, "math": true, "math/big": true, "path": true, "reflect": true, "regexp": true,
	"regexp/syntax": true, "runtime": true, "runtime/debug": true, "slices": true, "sort": true,
	"strconv": true, "strings": true, "sync": true, "text/scanner": true, "time": true, "unicode": true,
	"unicode/utf8": true,
}

// beyond are the rows of what the plugin links outside offline: "<package>
// <standard import>" for each import of a linked package outside the
// standard library that offline does not hold, and "<package> assembly" or
// "<package> cgo" for one with such files, which can make a system call no
// import shows. Sorted, each once.
func beyond(pkgs []pkg) []string {
	standard := map[string]bool{}
	for _, p := range pkgs {
		standard[p.ImportPath] = p.Standard
	}
	var rows []string
	for _, p := range pkgs {
		if p.Standard {
			continue
		}
		for _, imp := range p.Imports {
			if standard[imp] && !offline[imp] {
				rows = append(rows, p.ImportPath+" "+imp)
			}
		}
		if len(p.SFiles) > 0 {
			rows = append(rows, p.ImportPath+" assembly")
		}
		if len(p.CgoFiles) > 0 {
			rows = append(rows, p.ImportPath+" cgo")
		}
	}
	slices.Sort(rows)
	return slices.Compact(rows)
}

const beyondFile = "testdata/beyond-offline.txt"

// Every import outside offline of every package the plugin links, on every
// platform errata ships for, is a row of testdata/beyond-offline.txt, and
// every row is such an import. The plugin's read starts ssh, so its own
// package imports os/exec, and it cannot be held to plugin-is-offline:
// depguard's baremetal-reads holds errata's package to an allow list, and
// this test holds what the plugin links, so a new way to open a file,
// start a program or use the network fails here until a person reads it
// and adds its row. Planted breaks, each in internal/ext/baremetal: _
// "net"; the same in a file that builds only on windows; a row removed
// from the file; a stale row added.
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) {
	got := beyond(linked(t))
	if *update {
		header := "# Each import outside the offline set (tree_test.go) of a package errata-ext-baremetal\n# links: <package> <standard import>, or <package> assembly or cgo. A row joins only after a\n# person has read why the package imports it. go test -run\n# TestNoLinkedPackageReachesBeyondTheList -update rewrites it for that reading.\n"
		if err := os.WriteFile(beyondFile, []byte(header+strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(beyondFile)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			want = append(want, line)
		}
	}
	for _, row := range got {
		if !slices.Contains(want, row) {
			t.Errorf("%s is linked and has no row in %s: read why, and add the row", row, beyondFile)
		}
	}
	for _, row := range want {
		if !slices.Contains(got, row) {
			t.Errorf("%s has the row %q, which the plugin no longer links: remove it", beyondFile, row)
		}
	}
}
