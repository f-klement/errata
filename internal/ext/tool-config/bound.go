package toolconfig

import (
	"bytes"
	"fmt"
	"path"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// bytesPerToken is how many bytes of max_bytes allow one token of the files
// one entry reads: a line end, a comma, an opening bracket or brace, an =
// or a :, each of which may start a node of a parsed file. A node costs a
// few hundred bytes, so the bound keeps a request to some tens of times
// max_bytes.
const bytesPerToken = 16

// tokens are the bytes that may start a node.
const tokens = "\n,[{=:"

// tokenLimit is the tokens the files of one entry may make in all.
func tokenLimit(maxBytes int64) int { return int(maxBytes / bytesPerToken) }

// charge counts f's tokens against what the entry's files may still make,
// and refuses f when they pass the limit.
func (l *lookup) charge(f wire.File) error {
	n := 0
	for _, c := range []byte(tokens) {
		n += bytes.Count(f.Data, []byte{c})
	}
	if l.left -= n; l.left < 0 {
		return fmt.Errorf("%s: the files the entry reads make more than %d tokens, one for every %d bytes of max_bytes; set max_bytes: higher to read files this dense",
			path.Clean(f.Path), l.limit, bytesPerToken)
	}
	return nil
}
