package pythontool

import "fmt"

// bytesPerToken is k: the files the plugin parses for one request may
// hold at most max_bytes/k tokens between them, counted before each is
// parsed. A token is a byte that may start a node the parsers build: a
// line end, a comma, an opening bracket or brace, an = or a :. The
// densest input measured, a TOML array of one digit items, allocated 363
// bytes a token and held 307, so at 16 bytes a token a request allocates
// at most about 23 times max_bytes, near the 25 the other readers hold.
// See docs/reference.md, python-tool, for the measurement.
const bytesPerToken = 16

// tokenLimit is the tokens a request may count, at least one.
func tokenLimit(maxBytes int64) int {
	if n := maxBytes / bytesPerToken; n < int64(^uint(0)>>1) {
		return max(int(n), 1)
	}
	return int(^uint(0) >> 1)
}

// tokens is how many of data's bytes may start a node.
func tokens(data []byte) int {
	n := 0
	for _, b := range data {
		switch b {
		case '\n', '\r', ',', '[', '{', '=', ':':
			n++
		}
	}
	return n
}

// count takes the tokens of the file at p from what the request has left,
// and refuses the file once they pass it.
func (l *lookup) count(p string, data []byte) error {
	if l.left -= tokens(data); l.left < 0 {
		return fmt.Errorf("%s: the files read for this entry may make more than %d tokens, the limit, one for every %d bytes of max_bytes; raise max_bytes to read files this dense", p, l.limit, bytesPerToken)
	}
	return nil
}
