package filestat

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// The words relative_to and type take. A path is read relative to the
// root by default, and a directory counts as there only with type: any.
const (
	RelativeToRoot = "root"
	RelativeToFile = "file"
	TypeFile       = "file"
	TypeAny        = "any"
)

// scheme starts a URL: a scheme, as RFC 3986 writes one, and ://.
var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// maxWhy is how many of the paths exists could not decide its message
// names; it counts the rest.
const maxWhy = 5

// buildPaths checks an exists spec of paths: no file beside it, and
// relative_to and type each one of their words.
func buildPaths(s ExistsSpec) (check.Extractor, error) {
	if s.File != "" {
		return nil, errors.New("exists: give file or paths, not both")
	}
	if s.RelativeTo != "" && s.RelativeTo != RelativeToRoot && s.RelativeTo != RelativeToFile {
		return nil, fmt.Errorf("exists: relative_to %s must be %s or %s", core.Quote(s.RelativeTo), RelativeToRoot, RelativeToFile)
	}
	if s.Type != "" && s.Type != TypeFile && s.Type != TypeAny {
		return nil, fmt.Errorf("exists: type %s must be %s or %s", core.Quote(s.Type), TypeFile, TypeAny)
	}
	return paths{name: s.Paths, fromFile: s.RelativeTo == RelativeToFile, dirs: s.Type == TypeAny}, nil
}

// paths is the exists extractor of the paths the values of the extractor
// name give, each relative to the file that names it with fromFile, where
// a directory counts as there with dirs.
type paths struct {
	name           string
	fromFile, dirs bool
}

// Extract refuses: the paths come from its rule.
func (e paths) Extract(context.Context, string) ([]check.Value, error) {
	return nil, fmt.Errorf("exists: paths are the values of extractor %q, which only its rule gives it", e.name)
}

// ExtractWith gives one value for each value of the extractor e names, at
// that value's location: "true" when what the path names is there and git
// tracks it, and "false" when nothing is there. A path it cannot decide
// gives no value, and the values it gave come in a check.Incomplete that
// names each such path, so the rule is unknown. That extractor having
// found no value, nothing is looked for, and allow_empty decides
// (check.NoValue).
func (e paths) ExtractWith(ctx context.Context, root string, values map[string][]check.Value) ([]check.Value, error) {
	each := values[e.name]
	if len(each) == 0 {
		return nil, &check.NoValue{Reason: fmt.Sprintf("extractor %q gave no path to look for", e.name)}
	}
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("exists: %w", err)
	}
	defer r.Close()
	tracked := core.NewTracked(ctx, root)
	var out []check.Value
	var why []string
	for _, v := range each {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		text, err := e.look(r, tracked, v)
		if err != nil {
			why = append(why, fmt.Sprintf("the path %s at %s: %v", core.Quote(v.Text), v.At, err))
			continue
		}
		out = append(out, check.Value{Text: text, At: v.At})
	}
	if len(why) > 0 {
		return out, &check.Incomplete{Values: out, Why: "exists cannot decide " + whyList(why)}
	}
	return out, nil
}

// whyList is the first maxWhy of why, joined, with a count of the rest.
func whyList(why []string) string {
	if len(why) <= maxWhy {
		return strings.Join(why, "; ")
	}
	return fmt.Sprintf("%s; and %d more", strings.Join(why[:maxWhy], "; "), len(why)-maxWhy)
}

// look is what is at the path v names: "true" or "false", or an error
// when exists cannot decide. A path that is empty, absolute, a URL, holds
// a glob character or leaves the repository is undecided, never false,
// since errata looks only inside the repository and a glob is no name. A
// path is read cleaned, as kustomize and Argo CD join and clean it, so
// a.yaml/ and a.yaml/x/.. name the file a.yaml. What is there must be a
// regular file, or with e.dirs a directory, and git must track it, a
// symlink on the way included: a clone lacks what git does not track, so
// a file only the working tree holds is undecided too.
func (e paths) look(r *core.Reader, tracked *core.Tracked, v check.Value) (string, error) {
	file, err := e.resolve(v)
	if err != nil {
		return "", err
	}
	info, err := r.Stat(core.Source{File: file})
	if errors.Is(err, fs.ErrNotExist) {
		return "false", nil
	}
	if err != nil {
		return "", err
	}
	if err := e.there(file, info); err != nil {
		return "", err
	}
	stray, untracked, err := tracked.UntrackedIn(r, file)
	if err != nil {
		return "", err
	}
	if untracked {
		return "", strayError(file, stray)
	}
	return "true", nil
}

// resolve is the path v names, relative to the root: v's text, or with
// e.fromFile its text read from the directory of v's file, cleaned, as
// kustomize reads ../base. It refuses what look leaves undecided before
// anything is looked at.
func (e paths) resolve(v check.Value) (string, error) {
	if err := noName(v); err != nil {
		return "", err
	}
	p := v.Text
	file := filepath.Clean(p)
	if e.fromFile {
		if v.At.File == "" || v.At.Missing {
			return "", errors.New("its value is at no file of the repository, so relative_to: file has no file to read it from")
		}
		file = filepath.Join(filepath.Dir(v.At.File), p)
	}
	if !filepath.IsLocal(file) {
		return "", fmt.Errorf("it leaves the repository, as %s", core.Quote(filepath.ToSlash(file)))
	}
	if _, err := core.CheckSource("exists", file, 0); err != nil {
		return "", err
	}
	return file, nil
}

// noName refuses a value that names no path in the repository whatever it
// is read from: one handed over whole, an empty one, an absolute one, a
// URL and one with a glob character. A URL is told by its scheme and ://
// (scheme), before the glob test, since a URL's query holds a ?.
// kustomize's remote form without a scheme, github.com/org/repo, is read
// as a path, as kustomize first reads it.
func noName(v check.Value) error {
	p := v.Text
	switch {
	case v.Data != nil:
		return errors.New("it is a value handed over whole, not a path")
	case p == "":
		return errors.New("it is empty")
	case filepath.IsAbs(p) || strings.HasPrefix(p, "/") || (check.Location{File: p}).OutsideOnWindows():
		return errors.New("it is absolute, and errata looks at nothing outside the repository")
	case scheme.MatchString(p):
		return errors.New("it is a URL, and errata looks at nothing outside the repository")
	case core.HasGlob(p):
		return errors.New("it holds *, ? or [, which errata reads as a glob, not as a name")
	}
	return nil
}

// there refuses what is at file and does not count as there: a directory
// without e.dirs, as exists on a file refuses it, and anything that is
// neither a regular file nor a directory.
func (e paths) there(file string, info fs.FileInfo) error {
	if info.IsDir() && e.dirs {
		return nil
	}
	if info.IsDir() {
		return fmt.Errorf("stat %s: %w; with type: %s a directory counts as there", file, core.ErrDirectory, TypeAny)
	}
	return fileThere(core.Source{File: file}, info)
}

// strayError says why the file at file is undecided: its read takes s.At,
// which git does not track, or which a sparse checkout leaves out, below
// s.Left, so git's index cannot say.
func strayError(file string, s core.Stray) error {
	what := core.Quote(filepath.ToSlash(file))
	if s.At != filepath.ToSlash(file) {
		what += ", which leads to " + core.Quote(s.At)
	}
	if s.Left != "" {
		return fmt.Errorf("%s is below %s, which a sparse checkout leaves out, so git's index cannot say whether git tracks it", what, core.Quote(s.Left))
	}
	return fmt.Errorf("%s is in the working tree but git does not track it, so a clone lacks it", what)
}
