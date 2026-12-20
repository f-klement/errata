package plugintest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin"
)

// update rewrites a plugin's rows from what it links, for a person to read
// in the diff before it is committed. The run that rewrites them fails, so
// only a run without it can pass: test code that sets the flag cannot
// make the check pass without judging.
var update = flag.Bool("update", false, "rewrite testdata/beyond-offline.txt from what the plugin links")

// RowsFile is the file, beside a plugin's main, that holds the reviewed
// rows of what the plugin links beyond the offline set and the baseline.
// A plugin without it has no rows.
const RowsFile = "testdata/beyond-offline.txt"

// header opens the file -update writes.
const header = `# What the plugin links beyond the offline set and the baseline program
# (internal/plugin/plugintest): "<package> <standard import>", "* <standard import>" for any
# package, or "<package> assembly" or "<package> cgo", for an import of a linked package;
# "links <function>" or "links <package>" for a function of a package that can reach out of a
# request, linked beyond what the baseline links. A row joins only after a person has read why.
# go test -run TestNoLinkedPackageReachesBeyondTheList -update rewrites the file for that
# reading.
`

// offline are the standard library packages a package the plugin links
// from outside the standard library may import: none of them opens a file
// by name, starts a program or uses the network. time's LoadLocation reads
// the zone database, but takes no path and refuses one with "..".
// encoding and encoding/base64 convert bytes in memory; cmp compares two
// values; encoding/xml decodes the io.Reader it is given; path cleans,
// joins and matches names as strings and opens nothing, as
// plugin-is-offline in .golangci.yml allows it. A package joins only after
// a person has read what it can open and written its line. A package only
// some plugins link, such as text/scanner or net/netip, is a row of each
// of them instead, so a plugin that never linked it cannot start to
// without one.
var offline = map[string]bool{
	"bufio": true, "bytes": true, "cmp": true, "encoding": true, "encoding/base64": true, "encoding/binary": true,
	"encoding/csv": true, "encoding/json": true, "encoding/xml": true,
	"errors": true, "fmt": true, "hash/crc32": true, "hash/crc64": true, "io": true, "iter": true,
	"maps": true, "math": true, "math/big": true, "path": true, "reflect": true, "regexp": true,
	"regexp/syntax": true, "runtime": true, "runtime/debug": true, "slices": true, "sort": true, "strconv": true,
	"strings": true, "sync": true, "time": true, "unicode": true, "unicode/utf8": true,
}

// reachesOut matches the functions of the packages through which a
// program opens, creates, stats, lists or changes a path, starts a program
// or reaches the network: os and the packages below it, syscall,
// golang.org/x/sys and the runtime's own syscall and poll packages, io/fs,
// io/ioutil, path/filepath, net and crypto/tls. Every function of these is
// held to the baseline's or a row's, since a name list of the ones that
// reach out misses one it does not name, such as syscall.Openat.
var reachesOut = regexp.MustCompile(`^(os[./]|syscall\.|golang\.org/x/sys/|internal/(poll|syscall)[./]|io/(fs|ioutil)\.|path/filepath\.|net[./]|crypto/tls\.|vendor/golang\.org/x/net/)`)

// HoldOffline holds what the plugin, whose main is the package the test
// runs in, links to the rows of its RowsFile, both ways: a row for each
// thing below, and nothing in a row that the plugin does not link.
//
// By import, on every platform errata ships for: every package it links
// from outside the standard library, the modules' it links from elsewhere
// included, imports from the standard library only the packages of
// offline, but for an import a row names, and has no assembly or cgo file,
// either of which can make a system call no import shows, but for one a
// row names. Only the plugin's main may import os besides, for its stdin,
// stdout and exit status. depguard's rules hold errata's own packages to
// allow lists; they read only this repository's files, so this holds the
// modules from elsewhere.
//
// By function: a package may import os and link nothing of it but what
// every program links, as extract/core does for the reads of files the
// built in kinds make, which no plugin calls and the linker leaves out. So
// the executable, built for linux/amd64 with inlining off in errata's
// packages, links no function reachesOut matches that the baseline program
// in this package's testdata does not link, but for those a "links" row
// names, by its full name or its package. The baseline reads stdin, decodes
// JSON, writes stdout and stderr and exits, as every plugin's main does,
// and the same toolchain builds both, so a Go release moves them together.
// Each function the baseline links of those, the plugin links too, which
// keeps the baseline to what every plugin does. The symbols cannot show a
// raw system call: syscall.Syscall and its kin are linked by both, so
// forbidigo's pattern for them in .golangci.yml refuses that call in every
// package, and its pattern ^time\.LoadLocation$ a read of the machine's zone
// files.
//
// A plugin's TestNoLinkedPackageReachesBeyondTheList is a call of it, and
// TestEveryPluginHoldsItselfOffline holds each plugin to having one.
func (p *Plugin) HoldOffline(t *testing.T) {
	t.Helper()
	want := readRows(t)
	got := importRows(linked(t))
	fns, base := p.outward(t), baselineOutward(t)
	if *update {
		kept, missing := admittedImports(want.imports, got)
		links, beyond := admitted(want.links, fns, base)
		writeRows(t, want.preamble, slices.Concat(kept, missing), links, beyond)
		t.Fatalf("rewrote %s; read the diff and run again without -update", RowsFile)
	}
	for _, e := range judge(want, got, fns, base) {
		t.Error(e)
	}
}

// judge is what is wrong with the plugin against want, its rows: got are
// its import rows, fns the functions reachesOut matches that it links, and
// base those the baseline links.
func judge(want rows, got []string, fns, base map[string]bool) []string {
	var errs []string
	for _, s := range slices.Sorted(maps.Keys(base)) {
		if !fns[s] {
			errs = append(errs, fmt.Sprintf("the baseline program links %s, which the plugin does not; keep the baseline to what every plugin does", s))
		}
	}
	kept, missing := admittedImports(want.imports, got)
	for _, row := range missing {
		errs = append(errs, fmt.Sprintf("%s is linked and has no row in %s: read why, and add the row", row, RowsFile))
	}
	for _, row := range want.imports {
		if !slices.Contains(kept, row) {
			errs = append(errs, fmt.Sprintf("%s has the row %q, which the plugin no longer links: remove it", RowsFile, row))
		}
	}
	links, beyond := admitted(want.links, fns, base)
	for _, s := range beyond {
		errs = append(errs, fmt.Sprintf("the plugin links %s, which the baseline program does not and no links row of %s admits: a function of a package that can reach out of the request", s, RowsFile))
	}
	for _, row := range want.links {
		if !slices.Contains(links, row) {
			errs = append(errs, fmt.Sprintf("%s has the row %q, which admits no function the plugin links beyond the baseline: remove it", RowsFile, "links "+row))
		}
	}
	return errs
}

// rows are the rows of a RowsFile: the import rows, what each links row
// names, and the comments above the first row, which -update keeps.
type rows struct {
	imports, links []string
	preamble       string
}

// readRows reads RowsFile; a plugin without it has no rows.
func readRows(t *testing.T) rows {
	t.Helper()
	data, err := os.ReadFile(RowsFile)
	if errors.Is(err, os.ErrNotExist) {
		return rows{}
	}
	if err != nil {
		t.Fatal(err)
	}
	return parseRows(string(data))
}

// parseRows reads the rows of text, leaving out blank lines and comments.
func parseRows(text string) rows {
	var r rows
	for raw := range strings.Lines(text) {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			if r.imports == nil && r.links == nil {
				r.preamble += raw
			}
		case strings.HasPrefix(line, "links "):
			r.links = append(r.links, strings.TrimSpace(strings.TrimPrefix(line, "links ")))
		default:
			r.imports = append(r.imports, line)
		}
	}
	return r
}

// writeRows rewrites RowsFile with preamble, or header where it is empty,
// the import rows, the links rows that still admit a function, and a row
// for each function beyond them; with no row at all it removes the file.
func writeRows(t *testing.T, preamble string, imports, links, beyond []string) {
	t.Helper()
	all := slices.Clone(imports)
	for _, l := range slices.Concat(links, beyond) {
		all = append(all, "links "+l)
	}
	if len(all) == 0 {
		if err := os.Remove(RowsFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(RowsFile), 0o755); err != nil { //nolint:gosec // testdata of the checkout, as git makes it
		t.Fatal(err)
	}
	if preamble == "" {
		preamble = header
	}
	if err := os.WriteFile(RowsFile, []byte(preamble+strings.Join(all, "\n")+"\n"), 0o644); err != nil { //nolint:gosec // a tracked file, as git checks one out
		t.Fatal(err)
	}
}

// admittedImports sorts got, the import rows of what the plugin links:
// kept are the rows of want that admit one of them, and missing those no
// row admits. A row "* <standard import>" admits that import by any
// package, for a plugin whose modules import a package of the standard
// library that offline does not hold from many places.
func admittedImports(want, got []string) (kept, missing []string) {
	used := map[string]bool{}
	for _, row := range got {
		_, imp, _ := strings.Cut(row, " ")
		switch {
		case slices.Contains(want, row):
			used[row] = true
		case slices.Contains(want, "* "+imp):
			used["* "+imp] = true
		default:
			missing = append(missing, row)
		}
	}
	for _, row := range want {
		if used[row] {
			kept = append(kept, row)
		}
	}
	return kept, missing
}

// admitted sorts the functions of fns that base does not hold: links are
// the rows of names that admit one of them, and beyond the functions no
// row admits.
func admitted(names []string, fns, base map[string]bool) (links, beyond []string) {
	used := map[string]bool{}
	for _, s := range slices.Sorted(maps.Keys(fns)) {
		if base[s] {
			continue
		}
		at := slices.IndexFunc(names, func(n string) bool { return n == s || n == packageOf(s) })
		if at < 0 {
			beyond = append(beyond, s)
			continue
		}
		used[names[at]] = true
	}
	for _, n := range names {
		if used[n] {
			links = append(links, n)
		}
	}
	return links, beyond
}

// packageOf is the import path of the package of the function sym, as go
// tool nm names it: the text before the first dot after the last slash,
// once a type argument in brackets, which may hold slashes and dots, is
// cut off.
func packageOf(sym string) string {
	sym, _, _ = strings.Cut(sym, "[")
	slash := strings.LastIndex(sym, "/")
	dot := strings.Index(sym[slash+1:], ".")
	if dot < 0 {
		return sym
	}
	return sym[:slash+1+dot]
}

// pkg is a package the plugin links, as go list describes it.
type pkg struct {
	ImportPath string
	Name       string
	Standard   bool
	Imports    []string
	SFiles     []string
	CgoFiles   []string
}

// linked are the packages the plugin in the current directory links on any
// platform errata ships for, each once, by import path, with the imports,
// assembly files and cgo files it has on any of them: a file of a package
// may build on one platform only, such as x_linux.go or x_arm64.s.
func linked(t *testing.T) []pkg {
	t.Helper()
	seen := map[string]int{}
	var out []pkg
	for _, p := range plugin.Platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-json=ImportPath,Name,Standard,Imports,SFiles,CgoFiles", ".")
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

// importRows are the import rows of what pkgs link beyond offline:
// "<package> <standard import>" for each import of a package outside the
// standard library that offline does not hold, but os imported by the
// main, and "<package> assembly" or "<package> cgo" for one with such
// files. Sorted, each once.
func importRows(pkgs []pkg) []string {
	standard := map[string]bool{}
	for _, p := range pkgs {
		standard[p.ImportPath] = p.Standard
	}
	var out []string
	for _, p := range pkgs {
		if p.Standard {
			continue
		}
		for _, imp := range p.Imports {
			if standard[imp] && !offline[imp] && (imp != "os" || p.Name != "main") {
				out = append(out, p.ImportPath+" "+imp)
			}
		}
		if len(p.SFiles) > 0 {
			out = append(out, p.ImportPath+" assembly")
		}
		if len(p.CgoFiles) > 0 {
			out = append(out, p.ImportPath+" cgo")
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// outward are the functions reachesOut matches of the plugin, built from
// the current directory as called builds it. It finds main.main and the
// plugin's Main among them first, so a list that read nothing passes no
// executable.
func (p *Plugin) outward(t *testing.T) map[string]bool {
	t.Helper()
	fns := called(t, filepath.Join(t.TempDir(), "plugin"), ".")
	holds(t, "the plugin", fns, "main.main", p.versioned()+".Main")
	return outwardOf(fns)
}

// baselineOutward are the functions reachesOut matches of the baseline
// program, after main.main and encoding/json.Unmarshal are found among its
// functions.
func baselineOutward(t *testing.T) map[string]bool {
	t.Helper()
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no source file for the baseline's directory")
	}
	fns := called(t, filepath.Join(t.TempDir(), "baseline"), filepath.Join(filepath.Dir(self), "testdata", "baseline"))
	holds(t, "the baseline", fns, "main.main", "encoding/json.Unmarshal")
	return outwardOf(fns)
}

// called builds the package pkg into path with inlining off in errata's
// packages and lists the functions the executable holds: each function of
// the standard library that errata's code calls is one of them, even one a
// release build inlines, as it inlines core's call of syscall.Openat into
// a call of syscall.openat, which the plugin links anyway to open nothing
// but its standard streams. The standard library is built as the release
// builds it, from the build cache. The build is for linux/amd64 on every
// machine, so the plugin and the baseline are compared on the same target
// wherever the test runs.
func called(t *testing.T, path, pkg string) []string {
	t.Helper()
	b := exec.CommandContext(t.Context(), "go", "build", "-gcflags=github.com/f-klement/errata/...=-l", "-o", path, pkg)
	b.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	if out, err := b.CombinedOutput(); err != nil {
		t.Fatalf("building %s: %v\n%s", pkg, err, out)
	}
	out, err := exec.CommandContext(context.Background(), "go", "tool", "nm", path).Output()
	if err != nil {
		t.Fatalf("go tool nm: %v", err)
	}
	return textSymbols(string(out))
}

// textSymbols are the functions of nm, go tool nm's listing: the names of
// its symbols of type T or t.
func textSymbols(nm string) []string {
	var fns []string
	for line := range strings.Lines(nm) {
		if f := strings.Fields(line); len(f) >= 3 && (f[1] == "T" || f[1] == "t") {
			fns = append(fns, f[2])
		}
	}
	return fns
}

// outwardOf is the set of fns that reachesOut matches.
func outwardOf(fns []string) map[string]bool {
	set := map[string]bool{}
	for _, s := range fns {
		if reachesOut.MatchString(s) {
			set[s] = true
		}
	}
	return set
}

// holds fails the test unless fns, the functions of the executable what
// names, holds each of names.
func holds(t *testing.T, what string, fns []string, names ...string) {
	t.Helper()
	for _, name := range names {
		if !slices.Contains(fns, name) {
			t.Fatalf("go tool nm lists no %s among the %d functions of %s", name, len(fns), what)
		}
	}
}
