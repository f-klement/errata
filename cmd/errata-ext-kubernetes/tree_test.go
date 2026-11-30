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
// program and use no network: errata-ext-hcl's offline set, and those
// Helm, Kustomize and their dependencies import beside it that compute,
// encode, hash or format. log and log/slog write to the process's stderr
// alone; crypto/rand reads the system's random source and nothing named;
// net/url and net/netip parse and open nothing. A package joins only after
// a person has read what it can open and written it here.
var offline = map[string]bool{
	"bufio": true, "bytes": true, "encoding/binary": true, "encoding/csv": true, "encoding/json": true,
	"errors": true, "fmt": true, "hash/crc32": true, "hash/crc64": true, "io": true, "iter": true,
	"maps": true, "math": true, "math/big": true, "reflect": true, "regexp": true, "regexp/syntax": true,
	"runtime": true, "runtime/debug": true, "slices": true, "sort": true, "strconv": true, "strings": true,
	"sync": true, "time": true, "unicode": true, "unicode/utf8": true,

	"archive/tar": true, "cmp": true, "compress/flate": true, "compress/gzip": true, "compress/zlib": true,
	"container/heap": true, "container/list": true, "context": true, "crypto": true, "crypto/aes": true,
	"crypto/cipher": true, "crypto/dsa": true, "crypto/ecdsa": true, "crypto/ed25519": true,
	"crypto/elliptic": true, "crypto/hmac": true, "crypto/md5": true, "crypto/pbkdf2": true,
	"crypto/rand": true, "crypto/rsa": true, "crypto/sha1": true, "crypto/sha256": true,
	"crypto/sha512": true, "crypto/subtle": true, "crypto/x509/pkix": true, "database/sql/driver": true,
	"embed": true, "encoding": true, "encoding/asn1": true, "encoding/base32": true, "encoding/base64": true,
	"encoding/hex": true, "encoding/pem": true, "encoding/xml": true, "flag": true, "go/ast": true,
	"go/doc": true, "go/token": true, "hash": true, "hash/adler32": true, "hash/fnv": true,
	"hash/maphash": true, "log": true, "log/slog": true, "math/bits": true, "math/rand": true,
	"math/rand/v2": true, "net/netip": true, "net/url": true, "path": true, "sync/atomic": true,
	"text/tabwriter": true, "unicode/utf16": true, "weak": true,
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

// Every import outside offline of every package the plugin links, Helm's,
// Kustomize's and their dependencies' included, on every platform errata
// ships for, is a row of testdata/beyond-offline.txt, and every row is
// such an import: a new way to open a file, start a program or use the
// network fails here until a person reads it and adds its row (ADR 0024).
// depguard's kubernetes-renders holds errata's own package to an allow
// list; it reads only this repository's files, so this test holds the
// modules from elsewhere. Planted breaks, each in internal/ext/kubernetes:
// _ "os/exec"; the same in a file that builds only on windows; an empty
// zz_arm64.s; a row removed from the file; a stale row added.
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) {
	got := beyond(linked(t))
	if *update {
		header := "# Each import outside the offline set (tree_test.go) of a package errata-ext-kubernetes\n# links: <package> <standard import>, or <package> assembly or cgo. A row joins only after a\n# person has read why the package imports it (ADR 0024). go test -run\n# TestNoLinkedPackageReachesBeyondTheList -update rewrites it for that reading.\n"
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

// readOnly are the packages only the plugin's read path links: the cluster
// package and the client-go packages it alone imports, to load a kubeconfig
// and to map a kind from discovery. Helm links client-go's rest and
// dynamic clients already, for lookup, which the render refuses (ADR 0024);
// these it does not.
var readOnly = []string{
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster",
	"k8s.io/client-go/tools/clientcmd",
	"k8s.io/client-go/restmapper",
}

// deps are the packages pkg links on any platform errata ships for.
func deps(t *testing.T, pkg string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, p := range plugin.Platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{.ImportPath}}", pkg)
		list.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		data, err := list.Output()
		if err != nil {
			t.Fatalf("go list %s for %s: %v", pkg, p, err)
		}
		for line := range strings.Lines(string(data)) {
			out[strings.TrimSpace(line)] = true
		}
	}
	return out
}

// The render package links none of the packages only the read path links,
// on any platform, so the render handler cannot reach a cluster or load a
// kubeconfig: the command hands read to kubernetes.Main, and render is
// never handed it (ADR 0025). Each package of readOnly is one the read path
// does link, so the list names what the split keeps apart. Planted breaks,
// each in internal/ext/kubernetes: _ ".../kubernetes/cluster"; _
// "k8s.io/client-go/tools/clientcmd"; the same in a file that builds only
// on windows.
func TestTheRenderLinksNoReadPath(t *testing.T) {
	render := deps(t, "github.com/f-klement/errata/internal/ext/kubernetes")
	read := deps(t, readOnly[0])
	for _, p := range readOnly {
		if !read[p] {
			t.Errorf("the read path no longer links %s: name in readOnly what only it links", p)
		}
		if render[p] {
			t.Errorf("internal/ext/kubernetes links %s, which only the read path may: hand the operation to Main as kubernetes.Online instead", p)
		}
	}
}
