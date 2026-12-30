package bazel

import (
	"slices"

	"github.com/bazel-contrib/buildtools/v10/build"
)

// parse is the tree of data, the file at path. buildtools refuses a few
// files for their comments alone, where Starlark reads a comment as
// nothing: a comment line between an if's one line suite and its elif or
// else, as in "if a: b\n# c\nelif d: e\n". So when the file as written
// does not parse, parse reads a copy whose comments are spaces, byte for
// byte, which is the same program to Bazel; a value's place and its text
// as written stay the file's. When the copy does not parse either, the
// error is the file's own, and a file with no comment is not parsed again,
// since the copy would be the file.
func parse(path string, data []byte) (*build.File, error) {
	return parseWith(build.Parse, path, data)
}

// parseWith is parse with the parser of buildtools given: build.Parse,
// which takes the dialect from the file's name, for the bazel kind, and
// build.ParseDefault for Parse.
func parseWith(parser func(string, []byte) (*build.File, error), path string, data []byte) (*build.File, error) {
	parsed, err := parser(path, slices.Clip(data))
	if err == nil {
		return parsed, nil
	}
	if copied := uncommented(data); copied != nil {
		if again, againErr := parser(path, copied); againErr == nil {
			return again, nil
		}
	}
	return nil, err
}

// uncommented is a copy of data whose comments, each from its # to its
// line end, are spaces, or nil when data holds no comment. It skips
// strings as nestAt does, so a # inside a string, a line of a triple
// quoted one among them, stays as written.
func uncommented(data []byte) []byte {
	var out []byte
	for i := 0; i < len(data); {
		switch data[i] {
		case '#':
			if out == nil {
				out = slices.Clone(data)
			}
			end := skipLine(data, i)
			comment := out[i:end]
			for k := range comment {
				comment[k] = ' '
			}
			i = end
		case '"', '\'':
			i = skipString(data, i)
		default:
			i++
		}
	}
	return out
}
