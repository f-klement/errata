package jsonnet

import (
	"errors"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gojsonnet "github.com/google/go-jsonnet"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// names are what a generated path is made of: names that stand as a file
// in one tree and as a directory in another, and the names that move.
var (
	diffNames = []string{"a", "b", "k.libsonnet", "m.jsonnet"}
	diffMoves = []string{".", "..", ""}
)

// diffPath is a path of 1 to max names drawn from diffNames, with moves
// among them when moves is set.
func diffPath(r *rand.Rand, most int, moves bool) string {
	var segs []string
	for range 1 + r.IntN(most) {
		if moves && r.IntN(4) == 0 {
			segs = append(segs, diffMoves[r.IntN(len(diffMoves))])
			continue
		}
		segs = append(segs, diffNames[r.IntN(len(diffNames))])
	}
	return strings.Join(segs, "/")
}

// diffImport is a path an import writes: half the time drawn as
// diffPath draws one, half the time the last names of a file the tree
// holds, after ./, a/../ or ../ at times.
func diffImport(r *rand.Rand, made []string) string {
	if r.IntN(2) == 0 {
		return diffPath(r, 3, true)
	}
	segs := strings.Split(made[r.IntN(len(made))], "/")
	p := strings.Join(segs[r.IntN(len(segs)):], "/")
	return []string{"", "./", "a/../", "../", "b/./"}[r.IntN(5)] + p
}

// diffTree writes a generated repository under root and returns its
// files' paths from the top.
func diffTree(t *testing.T, r *rand.Rand, root string) []string {
	t.Helper()
	var made []string
	for range 4 + r.IntN(8) {
		p := diffPath(r, 3, false)
		if slices.Contains(made, p) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(p))
		// A name already a file cannot hold another, and a directory
		// cannot be written as a file: such a draw is left out.
		if os.MkdirAll(filepath.Dir(full), 0o700) != nil || os.WriteFile(full, []byte(p), 0o600) != nil {
			continue
		}
		made = append(made, p)
	}
	return made
}

// coveringAll records a search that looked at every path up to depth 8,
// as errata's searches look at every path an import could name.
func coveringAll() evaltree.Searched {
	s := evaltree.NewSearched()
	for d := 1; d <= 8; d++ {
		s.Add(strings.TrimSuffix(strings.Repeat("*/", d), "/"))
	}
	return s
}

// diffOutcome is what an import came to: the file found, from the top of
// the repository, or that it failed, or that it found a file outside the
// repository.
type diffOutcome struct {
	found   string
	failed  bool
	outside bool
}

// cliImport is go-jsonnet's own FileImporter's import of p from the file
// from, with the -J directories jpath, all under root.
func cliImport(root, from, p string, jpath []string) diffOutcome {
	abs := make([]string, len(jpath))
	for i, d := range jpath {
		abs[i] = filepath.Join(root, filepath.FromSlash(d))
	}
	fi := &gojsonnet.FileImporter{JPaths: abs}
	_, at, err := fi.Import(filepath.Join(root, filepath.FromSlash(from)), p)
	if err != nil {
		return diffOutcome{failed: true}
	}
	rel, err := filepath.Rel(root, at)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return diffOutcome{outside: true}
	}
	return diffOutcome{found: filepath.ToSlash(rel)}
}

// Differential: on 1000 generated repositories, with -J directories that
// are there, missing or files, the importer resolves each import as
// go-jsonnet's own FileImporter does, given searches that cover every
// path: the same file, or a failure where it fails, with ./ and .., a
// trailing /, an empty path, nested directories, a candidate that is a
// directory or runs through a file, and an import from a file found in a
// -J directory. The one difference allowed is errata's refusal of a
// candidate outside the repository, which the FileImporter reads.
// Planted breaks: try passing over a candidate that is a directory; try
// passing over one below a file; try taking the top directory for a
// missing file.
func TestTheImporterResolvesAsGoJsonnetsFileImporter(t *testing.T) {
	r := rand.New(rand.NewPCG(404, 1))
	var agree, refused, chained, found, dirs, through int
	for i := range 1000 {
		root := filepath.Join(t.TempDir(), "repo")
		made := diffTree(t, r, root)
		if len(made) == 0 {
			continue
		}
		var fs []wire.File
		for _, p := range made {
			fs = append(fs, wire.File{Path: p, Data: []byte(p)})
		}
		x, err := sent.Index(fs)
		if err != nil {
			t.Fatal(err)
		}
		var jpath []string
		for range r.IntN(4) {
			d := "."
			if r.IntN(4) > 0 {
				d = diffPath(r, 2, false)
			}
			if !slices.Contains(jpath, d) {
				jpath = append(jpath, d)
			}
		}
		from := made[r.IntN(len(made))]
		for range 3 {
			p := diffImport(r, made)
			if r.IntN(8) == 0 {
				p += "/"
			}
			cli := cliImport(root, from, p, jpath)
			im := newImporter(x, coveringAll(), jpath, made[0], "")
			got, err := im.resolve(from, p)
			var out *sent.Outside
			if err != nil && strings.Contains(err.Error(), "it is a directory") {
				dirs++
			}
			if err != nil && strings.Contains(err.Error(), "runs through the file") {
				through++
			}
			switch {
			case cli.found != "" && err == nil && got == cli.found:
				agree++
				found++
			case (cli.failed || cli.outside) && err != nil:
				agree++
			case errors.As(err, &out) || err != nil && strings.Contains(err.Error(), "outside the repository"):
				refused++
			default:
				t.Fatalf("tree %d %q, -J %q: %s imports %q: go-jsonnet %+v, errata %q, %v", i, made, jpath, from, p, cli, got, err)
			}
			if cli.found == "" {
				break
			}
			from = cli.found
			chained++
		}
	}
	t.Logf("%d imports agree, %d of them on the file found; %d refused outside the repository; %d imported from a file an import found; %d failed on a directory, %d through a file", agree, found, refused, chained, dirs, through)
	if agree < 1200 || found < 300 || chained < 300 || dirs < 20 || through < 20 {
		t.Fatalf("the generator drifted: too few of some shape")
	}
}

// notDirRow is one shape of a searched directory that is no directory: the
// repository's files, those errata sends, the not_dirs its searches
// report, the -J directories and imports of the spec, and one import.
// later says a candidate after the one through the file is sent, where
// errata read a value and jsonnet fails before not_dirs.
type notDirRow struct {
	name           string
	disk, sent     []string
	notDirs        []string
	jpath, imports []string
	from, path     string
	later          bool
}

// notDirRows are the shapes: a -J entry that is a file, one below a file,
// and an import path through a file, beside the importing file or in a -J
// directory, each with and without a later candidate.
var notDirRows = []notDirRow{
	{name: "a -J entry that is a file", disk: []string{"env/main.jsonnet", "lib"}, sent: []string{"env/main.jsonnet"},
		notDirs: []string{"lib"}, jpath: []string{"lib"}, from: "env/main.jsonnet", path: "k.libsonnet"},
	{name: "a -J entry that is a file, with a later candidate", disk: []string{"env/main.jsonnet", "lib", "vendor/k.libsonnet"},
		sent: []string{"env/main.jsonnet", "vendor/k.libsonnet"}, notDirs: []string{"lib"}, jpath: []string{"vendor", "lib"},
		from: "env/main.jsonnet", path: "k.libsonnet", later: true},
	{name: "a -J entry below a file", disk: []string{"env/main.jsonnet", "lib"}, sent: []string{"env/main.jsonnet"},
		notDirs: []string{"lib"}, jpath: []string{"lib/sub"}, from: "env/main.jsonnet", path: "k.libsonnet"},
	{name: "a -J entry below a file, with a later candidate", disk: []string{"env/main.jsonnet", "lib", "vendor/k.libsonnet"},
		sent: []string{"env/main.jsonnet", "vendor/k.libsonnet"}, notDirs: []string{"lib"}, jpath: []string{"vendor", "lib/sub"},
		from: "env/main.jsonnet", path: "k.libsonnet", later: true},
	{name: "an import path through a file", disk: []string{"env/main.jsonnet", "env/a"}, sent: []string{"env/main.jsonnet"},
		notDirs: []string{"env/a"}, imports: []string{"env/a/*.libsonnet"}, from: "env/main.jsonnet", path: "a/k.libsonnet"},
	{name: "an import path through a file, with a later candidate", disk: []string{"env/main.jsonnet", "env/a", "vendor/a/k.libsonnet"},
		sent: []string{"env/main.jsonnet", "vendor/a/k.libsonnet"}, notDirs: []string{"env/a"}, jpath: []string{"vendor"},
		imports: []string{"env/a/*.libsonnet", "vendor/a/*.libsonnet"}, from: "env/main.jsonnet", path: "a/k.libsonnet", later: true},
	{name: "an import path through a file in a -J directory", disk: []string{"env/main.jsonnet", "lib/a"}, sent: []string{"env/main.jsonnet"},
		notDirs: []string{"lib/a"}, jpath: []string{"lib"}, imports: []string{"env/a/*.libsonnet", "lib/a/*.libsonnet"},
		from: "env/main.jsonnet", path: "a/k.libsonnet"},
	{name: "an import path through a file in a -J directory, with a later candidate", disk: []string{"env/main.jsonnet", "lib/a", "vendor/a/k.libsonnet"},
		sent: []string{"env/main.jsonnet", "vendor/a/k.libsonnet"}, notDirs: []string{"lib/a"}, jpath: []string{"vendor", "lib"},
		imports: []string{"env/a/*.libsonnet", "lib/a/*.libsonnet", "vendor/a/*.libsonnet"}, from: "env/main.jsonnet", path: "a/k.libsonnet", later: true},
}

// Differential, a row per shape: a searched directory that is a regular
// file errata never sent, which its searches report in not_dirs, fails
// the import as go-jsonnet's own FileImporter fails it, with and without
// a later candidate the FileImporter never reaches. Each row with a later
// candidate is shown to be one: without not_dirs errata reads that
// candidate's file. Planted breaks: notAFile not asking NotDir, which read
// vendor's k; sent.Request leaving not_dirs out.
func TestASearchedDirectoryThatIsAFileFailsAsGoJsonnetsFileImporter(t *testing.T) {
	for _, row := range notDirRows {
		root := filepath.Join(t.TempDir(), "repo")
		var fs []wire.File
		for _, p := range row.disk {
			full := filepath.Join(root, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(row.sent, p) {
				fs = append(fs, wire.File{Path: p, Data: []byte("{}\n")})
			}
		}
		cli := cliImport(root, row.from, row.path, row.jpath)
		if !cli.failed {
			t.Fatalf("%s: go-jsonnet %+v, and the row means it to fail", row.name, cli)
		}
		s := spec{jpath: row.jpath, imports: row.imports}
		resolve := func(notDirs []string) (string, error) {
			x, err := sent.Request(wire.ExtractRequest{Protocol: wire.Protocol7, Files: fs, NotDirs: notDirs})
			if err != nil {
				t.Fatal(err)
			}
			return newImporter(x, s.searched(path.Dir(row.from)), row.jpath, row.from, "").resolve(row.from, row.path)
		}
		got, err := resolve(row.notDirs)
		if err == nil || !strings.Contains(err.Error(), "which is no directory, and jsonnet fails on such a path") {
			t.Errorf("%s: errata %q, %v; go-jsonnet fails", row.name, got, err)
		}
		if got, err := resolve(nil); row.later && err != nil {
			t.Errorf("%s: without not_dirs errata %q, %v; the row's later candidate should be read", row.name, got, err)
		}
	}
}
