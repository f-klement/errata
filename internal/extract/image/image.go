// Package image is the image extractor: every container image reference
// the files a rule lists name, each read by every reader its name chooses,
// each value naming its reader and where in the file it holds. It asks every
// kind that declares itself an image reader (check.ImageChoice), which the
// facade hands it, since no reader imports another. image lists the files a
// glob names from git's index (core.Files.List), running nothing. A value
// is the reference as the file writes it: agree's compare: image and the
// assert helper image_ref() read it into its parts.
package image

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec returns every image reference the files Files lists name, each file
// read by each reader its name chooses, or by the one Readers gives its
// entry. An entry with *, ? or [ is a glob, matched against the files git
// tracks as core.Files matches it; one that matches none adds no value.
// Any other entry names one file, which must exist. MaxBytes is the most
// bytes the files hold in all.
type Spec struct {
	Files    []string          `json:"files"`
	Readers  map[string]string `json:"readers,omitempty"`
	MaxBytes int64             `json:"max_bytes,omitempty"`
}

// Reader is one reader image asks: Name is the kind's key, which a rule
// writes for it under readers:, ImageChoice is what the kind declares, and
// Read is the kind's ImageRead (check.ExtractorKind), which builds its
// extractor of every reference in file, reading at most maxBytes.
type Reader struct {
	Name string
	check.ImageChoice
	Read func(file string, maxBytes int64) (check.Extractor, error)
}

// Readers are the readers image asks, in any order, since each carries its
// Order.
type Readers struct {
	List []Reader
}

// Choose is every reader a file's name chooses, by their Order: each whose
// Chooses takes the name, cleaned and with slashes.
func (r Readers) Choose(file string) []string {
	p := path.Clean(filepath.ToSlash(file))
	var out []string
	for _, c := range r.byOrder() {
		if c.Chooses(p) {
			out = append(out, c.Name)
		}
	}
	return out
}

// byOrder is the readers, lowest Order first.
func (r Readers) byOrder() []Reader {
	return slices.SortedStableFunc(slices.Values(r.List), func(a, b Reader) int { return cmp.Compare(a.Order, b.Order) })
}

// find is the reader named name, nil for none.
func (r Readers) find(name string) *Reader {
	i := slices.IndexFunc(r.List, func(c Reader) bool { return c.Name == name })
	if i < 0 {
		return nil
	}
	return &r.List[i]
}

// names are the readers' names by their Order, as a message lists them.
func (r Readers) names() string {
	sorted := r.byOrder()
	out := make([]string, len(sorted))
	for i, c := range sorted {
		out[i] = c.Name
	}
	return strings.Join(out, ", ")
}

// kindKey is the kind's key.
const kindKey = "image"

// Kind is the image kind, which a rule writes under the key image.
var Kind = core.Kind[Spec]{Key: kindKey, Place: Place, Resolve: Resolve, Describe: Describe}

// Bound is the max_bytes s sets, 0 for the default (core.Bounded).
func (s Spec) Bound() int64 { return s.MaxBytes }

// Describe is what the kind's extractor returns: flat values, some not
// literal, since a reference may name a build argument, a variable or a
// template's tag.
func Describe(Spec) check.Description {
	return check.Description{Label: kindKey, NotLiteral: true}
}

// Place is s with only what decides where it reads: each file cleaned, the
// files in order, since the same files in another order read the same
// references, each readers: entry under its cleaned file, and max_bytes
// left out.
func Place(s Spec) Spec {
	p := Spec{}
	for _, f := range s.Files {
		p.Files = append(p.Files, path.Clean(filepath.ToSlash(f)))
	}
	slices.Sort(p.Files)
	// A spec with no readers has an empty map, which JSON leaves out as it
	// leaves out none.
	p.Readers = map[string]string{}
	for f, r := range s.Readers {
		p.Readers[path.Clean(filepath.ToSlash(f))] = r
	}
	return p
}

// Resolve is s with its max_bytes written out and its files and readers
// copied, so a change to one does not reach s.
func Resolve(s Spec) Spec {
	s.Files = slices.Clone(s.Files)
	if s.Readers != nil {
		r := make(map[string]string, len(s.Readers))
		for k, v := range s.Readers {
			r[k] = v
		}
		s.Readers = r
	}
	s.MaxBytes = core.MaxBytes(s.MaxBytes)
	return s
}

// Build checks s and returns its extractor.
func Build(s Spec, r Readers) (check.Extractor, error) {
	if len(s.Files) == 0 {
		return nil, errors.New("image: files is required: list the files that name images, such as Dockerfile, deploy/*.yaml or charts/api/values.yaml")
	}
	src, err := core.CheckSource(kindKey, ".", s.MaxBytes)
	if err != nil {
		return nil, err
	}
	files, err := core.CheckFiles(kindKey, s.Files, s.MaxBytes)
	if err != nil {
		return nil, err
	}
	x := extractor{limit: src.Limit, readers: r, files: files, by: make([]string, len(files.Entries))}
	if err := x.give(s.Readers); err != nil {
		return nil, err
	}
	return x, nil
}

// give gives each entry the reader readers: names for it, and refuses a
// file the entries do not list or a reader that is none of x's.
func (x extractor) give(readers map[string]string) error {
	for f, reader := range readers {
		i := slices.IndexFunc(x.files.Entries, func(e core.FileEntry) bool { return e.Clean == path.Clean(filepath.ToSlash(f)) })
		if i < 0 {
			return fmt.Errorf("image: readers names %s, which files does not list", core.Quote(f))
		}
		if x.readers.find(reader) == nil {
			return fmt.Errorf("image: readers gives %s the reader %s; write one of %s", core.Quote(f), core.Quote(reader), x.readers.names())
		}
		x.by[i] = reader
	}
	return nil
}

// extractor is a built image extractor.
type extractor struct {
	limit int64
	// files are the entries of files:, and by the reader readers: gives
	// each, by its index, "" for none.
	files   core.Files
	by      []string
	readers Readers
}

// target is a file to read and the readers that read it, in order.
type target struct {
	file    string
	readers []string
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads each file the entries name, in their order, a glob's in
// git's order, with each of its readers, and returns the references, each
// with its reader and the part of the file it holds for as its origin.
func (x extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	targets, err := x.targets(ctx, root)
	if err != nil {
		return nil, err
	}
	g := gathered{out: []check.Value{}}
	left := x.limit // the bytes the files read may still hold
	for _, t := range targets {
		read, err := x.readAll(ctx, root, t, left, &g)
		if err != nil {
			return nil, err
		}
		left -= read
	}
	return g.out, nil
}

// readAll reads the file of t with each of its readers, within left bytes,
// keeps their references in g, and returns the bytes to charge: the file's
// size, or more where a reader read other files too, once whatever the
// readers.
func (x extractor) readAll(ctx context.Context, root string, t target, left int64, g *gathered) (int64, error) {
	_, read, err := core.Source{File: t.file, Limit: left}.Head(ctx, root, 0)
	if errors.Is(err, core.ErrTooLarge) {
		return 0, fmt.Errorf("image: %w; the files image reads hold at most max_bytes, %d, in all", err, x.limit)
	}
	if err != nil {
		return 0, err
	}
	for _, reader := range t.readers {
		vs, n, err := x.read(ctx, root, t.file, reader, left)
		if err != nil {
			return 0, err
		}
		if err := x.keep(g, vs, reader); err != nil {
			return 0, err
		}
		read = max(read, n)
	}
	return read, nil
}

// gathered is the values Extract has kept so far, and the bytes they hold.
type gathered struct {
	out  []check.Value
	held int64
}

// keep adds the values reader gave to g, within the limits on values, each
// with no key and reader at the start of its origin.
func (x extractor) keep(g *gathered, vs []check.Value, reader string) error {
	for _, v := range vs {
		if len(g.out) == core.MaxValues {
			return fmt.Errorf("image: the files name more than %d image references, the limit", core.MaxValues)
		}
		if g.held += int64(len(v.Text)); g.held > x.limit {
			return fmt.Errorf("image: the image references hold more than %d bytes in all, the extractor's max_bytes; set max_bytes: higher", x.limit)
		}
		v.Key, v.HasKey = "", false
		v.Origin = strings.TrimSpace(reader + " " + v.Origin)
		g.out = append(g.out, v)
	}
	return nil
}

// read is the references reader gives in file, none for a check.NoValue: a
// file that names no image adds nothing; and the bytes it read, for a
// reader that reads more files than the one, as compose reads a project's
// overrides and includes (BytesReader), else 0. maxBytes is at least 1,
// since a reader's 0 is the default of 32 MiB.
func (x extractor) read(ctx context.Context, root, file, reader string, maxBytes int64) ([]check.Value, int64, error) {
	r, err := x.readers.find(reader).Read(file, max(maxBytes, 1))
	if err != nil {
		return nil, 0, fmt.Errorf("image: %w", err)
	}
	var vs []check.Value
	var read int64
	if br, ok := r.(BytesReader); ok {
		vs, read, err = br.ExtractRead(ctx, root)
	} else {
		vs, err = r.Extract(ctx, root)
	}
	var none *check.NoValue
	if errors.As(err, &none) {
		return nil, read, nil
	}
	return vs, read, err
}

// BytesReader is an extractor that reads more files than the one it is
// built for and says how many bytes they hold, which image charges to its
// max_bytes: compose, with a project's other files.
type BytesReader interface {
	ExtractRead(ctx context.Context, root string) ([]check.Value, int64, error)
}

// targets lists the files the entries name, each once, in the entries'
// order: a file, or the files git tracks that a glob matches, in git's
// order (core.Files). A file takes the reader one entry that names it
// gives, whichever entry comes first, and two readers refuse it; a file no
// entry gives one is read by every reader its name chooses, and one whose
// name chooses none is refused.
func (x extractor) targets(ctx context.Context, root string) ([]target, error) {
	named, err := x.files.List(ctx, root)
	if err != nil {
		return nil, err
	}
	out := make([]target, 0, len(named))
	for _, n := range named {
		reader, err := x.given(n)
		if err != nil {
			return nil, err
		}
		t := target{file: n.File, readers: []string{reader}}
		if reader == "" {
			t.readers = x.readers.Choose(n.File)
		}
		if len(t.readers) == 0 {
			return nil, fmt.Errorf("image: no reader reads %s: its name is none the readers' are; give it one under readers:, one of %s", core.Quote(n.File), x.readers.names())
		}
		out = append(out, t)
	}
	return out, nil
}

// given is the reader the entries that name n give it, "" for none, and an
// error when two give it two.
func (x extractor) given(n core.Named) (string, error) {
	reader, first := "", n.By[0]
	for _, i := range n.By {
		if r := x.by[i]; r != "" && r != reader {
			if reader != "" {
				return "", fmt.Errorf("image: files entries %s and %s both name %s, and readers: gives them %s and %s; give the file one reader", core.Quote(x.files.Entries[first].Clean), core.Quote(x.files.Entries[i].Clean), core.Quote(n.File), reader, r)
			}
			reader, first = r, i
		}
	}
	return reader, nil
}
