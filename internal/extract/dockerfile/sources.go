package dockerfile

import (
	"errors"
	"fmt"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/parser"

	"github.com/f-klement/errata/internal/extract/core"
)

// Source is a path a COPY or an ADD reads from the build context: the
// instruction, COPY or ADD; the path after BuildKit's expansion of the
// word, or the word as written when that is not literal; and the line the
// word starts on.
type Source struct {
	Instruction string
	Path        string
	Line        int
	Literal     bool
}

// Sources is each path a COPY or an ADD of the Dockerfile data reads from
// the build context, in the file's order, every stage's: each word of the
// instruction but its last, the destination, expanded against the ARG and
// ENV values of its stage as BuildKit expands it. A COPY or an ADD with
// --from reads a stage, an image or a named context, a word BuildKit reads
// as a heredoc names the text the instruction writes, and an ADD of an
// http or https URL fetches it, so none of these is a source. An ADD of any other word that holds ://
// or @, or starts with github.com/, may name a Git repository, which
// BuildKit tells by parsing it; such a word is a source, not literal. The
// file is read with the bounds a dockerfile entry of max_bytes holds it
// to, and refused as such an entry refuses it, with the line, or for an
// instruction of fewer than two words, which docker build refuses.
func Sources(data []byte, maxBytes int64) ([]Source, error) {
	sel := selection{sources: true, parseLimit: maxBytes / parseShare}
	var out []Source
	err := sel.read(data, core.NewMeter(len(data)), func(e *core.Entry) error {
		out = append(out, Source{Instruction: string(e.Key), Path: string(e.Value), Line: e.Line, Literal: !e.Computed})
		return nil
	})
	if errors.Is(err, core.ErrWork) {
		return nil, fmt.Errorf("reading the Dockerfile takes more than %d units of work for each of its bytes, the limit a dockerfile entry holds it to", core.WorkPerByte)
	}
	return out, err
}

// copied reads a COPY or an ADD, named name in lower case, for Sources.
func (r *reading) copied(name string, n *parser.Node) error {
	if hasFrom(n.Flags) {
		return nil
	}
	in := strings.ToUpper(name)
	words := wordsOf(n)
	if len(words) < 2 {
		return core.LineError(r.startLine(n), "%s takes one source or more and a destination, and docker build refuses this one", in)
	}
	at := r.positions(n)
	for _, word := range words[:len(words)-1] {
		line, err := r.lineOf(&at, word)
		if err != nil {
			return err
		}
		if err := r.source(in, word, line); err != nil {
			return err
		}
	}
	return nil
}

// source visits the source word of the instruction in at line, unless it
// names a heredoc or an ADD fetches it. BuildKit takes for a heredoc any
// source word MustParseHeredoc reads as one, whether or not the
// instruction has heredocs, as a word of the JSON form may be
// (instructions' parseSourcesAndDest).
func (r *reading) source(in, word string, line int) error {
	if parser.MustParseHeredoc(word) != nil {
		return nil
	}
	path, literal, err := r.expand(word, r.vars)
	if err != nil || in == "ADD" && fetched(path) {
		return err
	}
	r.e = core.Entry{Key: []byte(in), Value: []byte(path), Line: line, Computed: !literal || in == "ADD" && mayBeGit(path)}
	return r.visit(&r.e)
}

// hasFrom reports whether flags hold --from, which names where a COPY or
// an ADD reads from instead of the build context.
func hasFrom(flags []string) bool {
	for _, f := range flags {
		if name, _, _ := strings.Cut(f, "="); name == "--from" {
			return true
		}
	}
	return false
}

// fetched reports whether an ADD of path fetches it over http or https,
// as a file or as a Git repository, rather than reading the context.
func fetched(path string) bool {
	return strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://")
}

// mayBeGit reports whether an ADD of path may fetch a Git repository: a
// URL of another scheme, an scp-like address such as git@host:repo, or
// github.com/, which BuildKit reads as GitHub's.
func mayBeGit(path string) bool {
	return strings.Contains(path, "://") || strings.Contains(path, "@") || strings.HasPrefix(path, "github.com/")
}
