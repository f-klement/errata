package bazel

import (
	"github.com/bazel-contrib/buildtools/v10/build"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Parse is f parsed as buildtools reads a Starlark file of no Bazel kind,
// held first to the bounds the bazel kind holds each file to: UTF-8, the
// tokens it may make for maxBytes, and the depth it nests (reader.bounded).
// It retries a file buildtools refuses for a comment as the bazel kind
// does (parse), so a comment line between an if's one line suite and its
// elif is read as nothing, as Starlark reads it. Beside the tree it
// returns line, the line of a byte of f as errata counts lines. It checks
// nothing of Bazel's dialect, so another reader of Starlark, such as the
// devloop kind's of a Tiltfile, holds the tree to its own interpreter's
// rules. An error names f and the line of what it refuses.
func Parse(f wire.File, maxBytes int64) (*build.File, func(off int) int, error) {
	r := &reader{f: f}
	if err := r.bounded(maxBytes); err != nil {
		return nil, nil, err
	}
	parsed, err := parseWith(build.ParseDefault, f.Path, f.Data)
	if err != nil {
		return nil, nil, r.parseError(err)
	}
	return parsed, r.line, nil
}
