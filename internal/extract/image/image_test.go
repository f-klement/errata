package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// call is one build of a fake reader.
type call struct {
	reader, file string
	maxBytes     int64
}

// fakes are three readers, listed out of their Order: dockerish of Order
// 10 takes *.d, both of Order 20 takes *.d and *.y, and last of Order 30
// takes *.y and *.l. Each reads each line IMG=ref of a file as the image
// ref at that line, with the line as its origin, and records each build; a
// file that holds FAIL fails, one that holds NONE is check.NoValue, and
// REPEAT repeats the first value ten times. A file named bad.* is refused
// when the reader is built, and one named more.* is read by a BytesReader
// that says it read 50 bytes, as a reader of a file and its includes does.
func fakes(calls *[]call) Readers {
	ext := func(exts ...string) func(string) bool {
		return func(file string) bool {
			for _, e := range exts {
				if path.Ext(file) == e {
					return true
				}
			}
			return false
		}
	}
	var r Readers
	for _, d := range []struct {
		name  string
		order int
		exts  []string
	}{{"last", 30, []string{".y", ".l"}}, {"dockerish", 10, []string{".d"}}, {"both", 20, []string{".d", ".y"}}} {
		name := d.name
		read := func(file string, maxBytes int64) (check.Extractor, error) {
			if strings.HasPrefix(path.Base(file), "bad.") {
				return nil, fmt.Errorf("%s: %s refused", name, file)
			}
			src, err := core.OneFile{File: file, MaxBytes: maxBytes}.Check(name)
			if err != nil {
				return nil, err
			}
			*calls = append(*calls, call{name, file, maxBytes})
			if strings.HasPrefix(path.Base(file), "more.") {
				return counting{fake{src: src}}, nil
			}
			return fake{src: src}, nil
		}
		r.List = append(r.List, Reader{Name: name, ImageChoice: check.ImageChoice{Order: d.order, Chooses: ext(d.exts...)}, Read: read})
	}
	return r
}

type fake struct{ src core.Source }

// counting is a fake that says it read 50 bytes.
type counting struct{ fake }

func (c counting) ExtractRead(ctx context.Context, root string) ([]check.Value, int64, error) {
	vs, err := c.Extract(ctx, root)
	return vs, 50, err
}

func (f fake) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return f.Extract(ctx, root)
}

func (f fake) Extract(ctx context.Context, root string) ([]check.Value, error) {
	data, err := f.src.Read(ctx, root)
	if err != nil {
		return nil, err
	}
	var out []check.Value
	for i, line := range strings.Split(string(data), "\n") {
		switch line {
		case "FAIL":
			return nil, errors.New(f.src.File + ": it fails")
		case "NONE":
			return nil, &check.NoValue{Reason: "none"}
		case "REPEAT":
			for range 10 {
				out = append(out, out[0])
			}
		}
		if v, ok := strings.CutPrefix(line, "IMG="); ok {
			out = append(out, check.Value{Text: v, At: check.Location{File: f.src.File, Line: i + 1}, Key: "k", HasKey: true, Origin: fmt.Sprintf("line %d", i+1)})
		}
	}
	return out, nil
}

// run builds s with the fakes and extracts it in root, each value as
// text@file:line [origin], and the builds Extract made.
func run(t *testing.T, s Spec, root string) (string, []call, error) {
	t.Helper()
	var calls []call
	x, err := Build(s, fakes(&calls))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	vs, err := x.Extract(t.Context(), root)
	var out []string
	for _, v := range vs {
		if v.HasKey || v.Key != "" {
			t.Errorf("%s:%d keeps its key %q", v.At.File, v.At.Line, v.Key)
		}
		out = append(out, fmt.Sprintf("%s@%s:%d [%s]", v.Text, v.At.File, v.At.Line, v.Origin))
	}
	return strings.Join(out, " "), calls, err
}

// git runs git in dir with no user or system config.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// Every reader a file's name chooses reads it, by Order whatever the order
// Readers lists them in, each value with its reader before its origin; a
// reader readers: gives a file reads it alone; a reader's check.NoValue
// adds nothing. Each reader is built with the bytes the files before left,
// a file charged once whatever the readers. Planted breaks: only the first
// reader asked; the readers asked in the list's order; readers: not
// restricting the file; the NoValue passed on; a file charged once for
// each reader; the key kept.
func TestExtract(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"a.d":   "IMG=nginx\n",
		"b.y":   "x\nIMG=redis:7\n",
		"c.y":   "IMG=only-both\n",
		"n.l":   "NONE\n",
		"o.l":   "IMG=last\n",
		"skip":  "IMG=x\n",
		"x/z.d": "IMG=b\nIMG=c\n",
	})
	got, calls, err := run(t, Spec{Files: []string{"a.d", "b.y", "c.y", "n.l", "x/z.d", "o.l"}, Readers: map[string]string{"c.y": "both", "./x/z.d": "last"}, MaxBytes: 1000}, root)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"nginx@a.d:1 [dockerish line 1]", "nginx@a.d:1 [both line 1]",
		"redis:7@b.y:2 [both line 2]", "redis:7@b.y:2 [last line 2]",
		"only-both@c.y:1 [both line 1]",
		"b@x/z.d:1 [last line 1]", "c@x/z.d:2 [last line 2]",
		"last@o.l:1 [last line 1]",
	}, " ")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	wantCalls := []call{{"dockerish", "a.d", 1000}, {"both", "a.d", 1000}, {"both", "b.y", 990}, {"last", "b.y", 990},
		{"both", "c.y", 976}, {"last", "n.l", 962}, {"last", "x/z.d", 957}, {"last", "o.l", 945}}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("calls %v\nwant  %v", calls, wantCalls)
	}
}

// What makes one file unknown makes the extractor unknown: a file no
// reader's name takes and readers: gives none, a file that is not there, a
// reader that refuses the file and a reader's error. Planted breaks: a
// file no reader reads passed over; a reader's build error passed over.
func TestExtractRefuses(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"run": "IMG=a\n", "fail.d": "FAIL\n", "bad.d": "IMG=a\n"})
	_, _, err := run(t, Spec{Files: []string{"run"}}, root)
	extracttest.WantError(t, err, `image: no reader reads "run": its name is none the readers' are; give it one under readers:, one of dockerish, both, last`)
	_, _, err = run(t, Spec{Files: []string{"gone.d"}}, root)
	extracttest.WantError(t, err, "read gone.d:")
	_, _, err = run(t, Spec{Files: []string{"fail.d"}}, root)
	extracttest.WantError(t, err, "fail.d: it fails")
	_, _, err = run(t, Spec{Files: []string{"bad.d"}}, root)
	extracttest.WantError(t, err, "image: dockerish: bad.d refused")
}

// Build refuses a spec with no files, a path outside the repository, a
// readers: entry for a file files does not list, and a reader that is
// none of the readers, listing them by Order. Planted breaks: each check
// dropped; the readers listed in the list's order.
func TestBuildRefuses(t *testing.T) {
	var calls []call
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{}, "image: files is required"},
		{Spec{Files: []string{"../x.d"}}, "image: "},
		{Spec{Files: []string{"/etc/x.d"}}, "image: "},
		{Spec{Files: []string{"a.d"}, Readers: map[string]string{"b.d": "both"}}, `image: readers names "b.d", which files does not list`},
		{Spec{Files: []string{"a.d"}, Readers: map[string]string{"./a.d": "yaml"}}, `image: readers gives "./a.d" the reader "yaml"; write one of dockerish, both, last`},
		{Spec{Files: []string{"a.d"}, MaxBytes: -1}, "image: "},
	} {
		_, err := Build(c.s, fakes(&calls))
		extracttest.WantError(t, err, c.want)
	}
	if len(calls) != 0 {
		t.Errorf("Build built readers: %v", calls)
	}
}

// A glob matches the files git tracks, in git's order; one that matches
// none adds no value, an empty list and no error. A file two entries name
// is read once, by the reader one of them gives it, and two readers for it
// refuse it. Planted breaks: the dedupe dropped; the given reader of the
// second entry passed over; the conflict let through.
func TestGlob(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"a.d": "IMG=a\n", "b.d": "IMG=b\n", "c.d": "IMG=c\n"})
	git(t, root, "init", "-q")
	git(t, root, "add", "a.d", "c.d")
	got, _, err := run(t, Spec{Files: []string{"*.d", "c.d"}, Readers: map[string]string{"c.d": "both"}}, root)
	if err != nil {
		t.Fatal(err)
	}
	if want := "a@a.d:1 [dockerish line 1] a@a.d:1 [both line 1] c@c.d:1 [both line 1]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	got, _, err = run(t, Spec{Files: []string{"*.y"}}, root)
	if err != nil || got != "" {
		t.Errorf("a glob that matches none: %q, %v", got, err)
	}
	_, _, err = run(t, Spec{Files: []string{"*.d", "c.d"}, Readers: map[string]string{"*.d": "last", "c.d": "both"}}, root)
	extracttest.WantError(t, err, `image: files entries "*.d" and "c.d" both name "c.d", and readers: gives them last and both; give the file one reader`)
}

// The files hold at most max_bytes in all, and the references too, and at
// most core.MaxValues references; a reader built after the budget is spent
// gets 1, not the 0 that is its default. A reader that reads other files
// too is charged what it read, once. Planted breaks: each bound dropped;
// the bound on references taken as >=; the 1 dropped; a BytesReader's
// bytes not charged.
func TestBounds(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"a.d": "IMG=a\n", "b.d": "IMG=b\n", "e.l": "", "r.l": "IMG=" + strings.Repeat("x", 20) + "\nREPEAT\n"})
	_, _, err := run(t, Spec{Files: []string{"a.d", "b.d"}, MaxBytes: 8}, root)
	extracttest.WantError(t, err, "read b.d: the file is 6 bytes, over the limit of 2 bytes")
	extracttest.WantError(t, err, "the files image reads hold at most max_bytes, 8, in all")
	if !errors.Is(err, core.ErrTooLarge) {
		t.Errorf("%v is not core.ErrTooLarge", err)
	}
	_, calls, err := run(t, Spec{Files: []string{"a.d", "e.l"}, MaxBytes: 6}, root)
	if err != nil || len(calls) != 3 || calls[2].maxBytes != 1 {
		t.Errorf("an empty file after the budget is spent: %v, %v; want its reader built with 1", calls, err)
	}
	if _, _, err := run(t, Spec{Files: []string{"r.l"}, MaxBytes: 220}, root); err != nil {
		t.Errorf("references of exactly max_bytes: %v", err)
	}
	_, _, err = run(t, Spec{Files: []string{"r.l"}, MaxBytes: 219}, root)
	extracttest.WantError(t, err, "image: the image references hold more than 219 bytes in all")
	more := extracttest.Repo(t, map[string]string{"more.l": "IMG=a\n", "a.d": "IMG=a\n"})
	if _, _, err := run(t, Spec{Files: []string{"more.l", "a.d"}, MaxBytes: 56}, more); err != nil {
		t.Errorf("a reader that read 50 bytes, then a file of 6, under 56: %v", err)
	}
	_, _, err = run(t, Spec{Files: []string{"more.l", "a.d"}, MaxBytes: 55}, more)
	extracttest.WantError(t, err, "read a.d: the file is 6 bytes, over the limit of 5 bytes")
	many := strings.Repeat("IMG=a\n", core.MaxValues+1)
	_, _, err = run(t, Spec{Files: []string{"m.l"}}, extracttest.Repo(t, map[string]string{"m.l": many}))
	extracttest.WantError(t, err, fmt.Sprintf("image: the files name more than %d image references, the limit", core.MaxValues))
}

// Place cleans each file and each readers: entry, sorts the files and
// leaves max_bytes out; Resolve writes max_bytes out and copies the files
// and the readers; Describe says some values are not literal. Planted
// breaks: the readers left out of Place; the sort dropped; Resolve sharing
// the spec's map.
func TestPlaceResolveDescribe(t *testing.T) {
	a := Spec{Files: []string{"./b.d", "a.d"}, Readers: map[string]string{"./b.d": "both"}, MaxBytes: 5}
	b := Spec{Files: []string{"a.d", "b.d"}, Readers: map[string]string{"b.d": "both"}}
	if !reflect.DeepEqual(Place(a), Place(b)) {
		t.Errorf("one place: %+v and %+v", Place(a), Place(b))
	}
	if c := (Spec{Files: []string{"a.d", "b.d"}}); reflect.DeepEqual(Place(a), Place(c)) {
		t.Errorf("another reader reads as one place: %+v", c)
	}
	r := Resolve(b)
	if r.MaxBytes != core.DefaultMaxBytes || Resolve(a).MaxBytes != 5 {
		t.Errorf("max_bytes %d and %d, want the default and 5", r.MaxBytes, Resolve(a).MaxBytes)
	}
	r.Files[0], r.Readers["b.d"] = "x", "last"
	if b.Files[0] != "a.d" || b.Readers["b.d"] != "both" {
		t.Errorf("Resolve shares the spec's files or readers: %+v", b)
	}
	if got := Resolve(Spec{Files: []string{"a"}}); got.Readers != nil {
		t.Errorf("Resolve made readers %v from none", got.Readers)
	}
	if d := Describe(b); !d.NotLiteral || d.Label != "image" || b.Bound() != 0 || a.Bound() != 5 {
		t.Errorf("Describe %+v, bounds %d and %d", d, b.Bound(), a.Bound())
	}
}

// Choose lists every reader a cleaned name chooses, by Order. Planted
// break: the name not cleaned.
func TestChoose(t *testing.T) {
	var calls []call
	r := fakes(&calls)
	for file, want := range map[string]string{"a.d": "dockerish both", "./x/../b.y": "both last", "c.l": "last", "d": ""} {
		if got := strings.Join(r.Choose(file), " "); got != want {
			t.Errorf("%s: %q, want %q", file, got, want)
		}
	}
}
