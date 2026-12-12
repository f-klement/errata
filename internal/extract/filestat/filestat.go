// Package filestat is the exists and size extractors: whether a file is at
// a name, or at each path another extractor's values name, and how many
// bytes a file holds, from core's Stat. Neither opens a file or reads a
// byte of it.
package filestat

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec names the one file a size extractor looks at.
type Spec struct {
	File string `json:"file"`
}

// Bound is 0, the default (core.Bounded): exists and size read no byte,
// and their values are a word or a number.
func (Spec) Bound() int64 { return 0 }

// ExistsSpec names what an exists extractor looks at: the one file File, or
// each path the values of the extractor Paths name, read relative to the
// root or to the file that names it (RelativeTo), where Type says whether a
// directory counts as there.
type ExistsSpec struct {
	File       string `json:"file,omitempty"`
	Paths      string `json:"paths,omitempty"`
	RelativeTo string `json:"relative_to,omitempty"`
	Type       string `json:"type,omitempty"`
}

// Bound is 0, as Spec's is.
func (ExistsSpec) Bound() int64 { return 0 }

// ExistsKind and SizeKind are the exists and size kinds, which a rule
// writes under the keys exists and size. Neither has a max_bytes, since
// neither reads a byte, so a place cleans the file and nothing else.
var (
	ExistsKind = core.Kind[ExistsSpec]{Key: "exists", Place: PlaceExists, Resolve: ResolveExists, Describe: DescribeExists}
	SizeKind   = core.Kind[Spec]{Key: "size", Place: Place, Resolve: Resolve, Describe: func(Spec) check.Description { return check.Description{Label: "size"} }}
)

// Place is s with its file cleaned.
func Place(s Spec) Spec { return Spec{File: filepath.Clean(s.File)} }

// Resolve is s: size has no default to write out.
func Resolve(s Spec) Spec { return s }

// PlaceExists is s with its file cleaned, or for paths with relative_to and
// type written as left out where they are the defaults, root and file.
func PlaceExists(s ExistsSpec) ExistsSpec {
	if s.Paths == "" {
		return ExistsSpec{File: filepath.Clean(s.File)}
	}
	if s.RelativeTo == RelativeToRoot {
		s.RelativeTo = ""
	}
	if s.Type == TypeFile {
		s.Type = ""
	}
	return s
}

// ResolveExists is s, and for paths with relative_to and type written out
// where it leaves them out, for errata list.
func ResolveExists(s ExistsSpec) ExistsSpec {
	if s.Paths == "" {
		return s
	}
	if s.RelativeTo == "" {
		s.RelativeTo = RelativeToRoot
	}
	if s.Type == "" {
		s.Type = TypeFile
	}
	return s
}

// DescribeExists is what s's extractor returns: literal values, flat, and
// for paths that extractor's name in Reads, so its rule runs it first and
// hands its values over, and with relative_to: file PathsFromFile, so the
// rule refuses it over values that are paths from the root.
func DescribeExists(s ExistsSpec) check.Description {
	d := check.Description{Label: "exists", PathsFromFile: s.RelativeTo == RelativeToFile}
	if s.Paths != "" {
		d.Reads = []string{s.Paths}
	}
	return d
}

// BuildExists checks s and returns the exists extractor. For a file its one
// value is "true" when a regular file is at the name once its symlinks are
// followed, and "false" when nothing is there or a link there dangles
// inside the repository, at a location marked Missing. A directory,
// anything else that is there, a link that leads out, and a name errata
// cannot look up are errors. For paths it is the extractor of
// buildPaths.
func BuildExists(s ExistsSpec) (check.Extractor, error) {
	if s.Paths != "" {
		return buildPaths(s)
	}
	if s.RelativeTo != "" || s.Type != "" {
		return nil, errors.New("exists: relative_to and type go with paths; a file is read relative to the root, and is a file")
	}
	src, err := checkSpec("exists", Spec{File: s.File})
	if err != nil {
		return nil, err
	}
	return exists{src}, nil
}

// BuildSize checks s and returns the size extractor. Its one value is the
// size in bytes of the regular file at the name once its symlinks are
// followed, in decimal. No file there, a directory, anything else and a link
// that leads out are errors.
func BuildSize(s Spec) (check.Extractor, error) {
	src, err := checkSpec("size", s)
	if err != nil {
		return nil, err
	}
	return size{src}, nil
}

// checkSpec refuses what any file refuses, and a glob: a files: entry
// reads *, ? and [ as one, and a glob read here as a name would be no file,
// so a rule that a file stays removed would hold over any file the glob
// matched. No size limit applies, since nothing is read.
func checkSpec(kind string, s Spec) (core.Source, error) {
	if kind == "exists" && s.File == "" {
		return core.Source{}, errors.New("exists: file or paths is required")
	}
	src, err := core.CheckSource(kind, s.File, 0)
	if err != nil {
		return core.Source{}, err
	}
	if core.HasGlob(s.File) {
		return core.Source{}, fmt.Errorf("%s: file %s holds *, ? or [, which errata reads as a glob; %s reads the one file it names", kind, core.Quote(s.File), kind)
	}
	return src, nil
}

type exists struct{ src core.Source }

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e exists) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

func (e exists) Extract(ctx context.Context, root string) ([]check.Value, error) {
	info, err := e.src.Stat(ctx, root)
	if errors.Is(err, fs.ErrNotExist) {
		return e.value("false"), nil
	}
	if err != nil {
		return nil, err
	}
	if err := fileThere(e.src, info); err != nil {
		return nil, err
	}
	return e.value("true"), nil
}

// value is the one value text, at the file. A false one marks the
// location Missing, since no file is there.
func (e exists) value(text string) []check.Value {
	return []check.Value{{Text: text, At: check.Location{File: e.src.File, Missing: text == "false"}}}
}

type size struct{ src core.Source }

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e size) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

func (e size) Extract(ctx context.Context, root string) ([]check.Value, error) {
	info, err := e.src.Stat(ctx, root)
	if err != nil {
		return nil, err
	}
	if err := fileThere(e.src, info); err != nil {
		return nil, err
	}
	return []check.Value{{Text: strconv.FormatInt(info.Size(), 10), At: check.Location{File: e.src.File}}}, nil
}

// fileThere refuses what is at the name and is no regular file, as a reader
// refuses it: a directory, which a consumer such as kustomize may read in
// the file's place, so neither true nor false is safe for it, and a FIFO, a
// socket or a device, which git never checks out.
func fileThere(src core.Source, info fs.FileInfo) error {
	if info.IsDir() {
		return fmt.Errorf("stat %s: %w", src.File, core.ErrDirectory)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("stat %s: it is not a regular file", src.File)
	}
	return nil
}
