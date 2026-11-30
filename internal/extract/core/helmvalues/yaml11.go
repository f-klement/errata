package helmvalues

import (
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/extract/core/yaml11"
)

// mayRetype reports whether YAML 1.1, as go.yaml.in/yaml/v2 reads a plain
// scalar under sigs.k8s.io/yaml, may read text as anything but a string:
// its resolver gives a string to every text whose first byte its table
// does not mark, and the bytes it marks for words (y, n, t, f, o, ~ and
// <, in either case) lead to a word of at most five bytes, such as False
// or null. A text it passes over is kept, and no loader is asked of it.
//
// It passes over, too, every text holding a byte no resolver reads
// (resolverByte). Each word, number and timestamp the resolver types is
// made of those bytes, so such a text is a string in YAML 1.1, as it is in
// YAML 1.2, whose resolver types a superset of those numbers. And no text
// of those bytes opens a quote, a flow collection, an anchor, an alias, a
// tag or a comment, or holds a line break (libyaml counts NEL, LS and PS
// as breaks too), so each text gives one item of the sequence loaded
// writes for yaml.v3, never two, and never swallows the next text's item.
// Without the filter that batch would answer one text from another's
// item.
func mayRetype(text string) bool {
	if text == "" || strings.IndexFunc(text, func(r rune) bool { return !resolverByte(r) }) >= 0 {
		return false
	}
	switch c := text[0]; {
	case strings.IndexByte("+-.0123456789", c) >= 0:
		return true
	case strings.IndexByte("yYnNtTfFoO~<", c) >= 0:
		return len(text) <= 5
	}
	return false
}

// resolverByte reports whether YAML 1.1's resolver may read r in a text it
// types: a letter or digit, the signs, the point, the underscore it strips
// from a number, the colon and space of a timestamp and the comma
// time.Parse takes before its fraction, the tab, ~ and the < of the
// merge word <<. No text with < is retyped, since both loaders read << as
// an item as the string <<, so leaving < out would change no answer; it
// stays so the set is the resolver's whole alphabet.
func resolverByte(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune("+-._:, \t~<", r)
}

// retyped is, for each of texts, string parts of images in the tree,
// whether Helm reads it as other text than the tree holds: YAML 1.2, which
// the tree is read with, keeps it as written when it is plain (loaded),
// and YAML 1.1, which Helm reads values with, does not (yaml11.Kept), as
// it reads yes as true and 0b1 as 1. The tree does not say whether the
// file quoted a string, so a text YAML 1.2 keeps only when quoted, such as
// "8.0", was quoted, and Helm keeps it as well. The cost is one yaml.v3
// load of every distinct text, and one load of each through yaml11.Kept.
func retyped(texts []string) map[string]bool {
	texts = distinct(texts)
	out := make(map[string]bool, len(texts))
	if len(texts) == 0 {
		return out
	}
	plain := loaded(texts, yamlv3.Unmarshal)
	for _, t := range texts {
		out[t] = plain[t] && !yaml11.Kept(t)
	}
	return out
}

// loaded is, for each of texts, whether unmarshal, yaml.v3's, loads the
// plain scalar text as that string. It loads them all as the items of one sequence,
// which holds one item for each text only because mayRetype admits none
// that could give two or swallow the next; when that load fails, on a
// text that ends an item, it loads each half the same way, down to the
// one text that fails, which is not kept. Such a text is no plain scalar
// yaml.v3 reads, so the file quoted it, and Helm keeps it as written
// (retyped).
func loaded(texts []string, unmarshal func([]byte, any) error) map[string]bool {
	out := make(map[string]bool, len(texts))
	var load func(ts []string)
	load = func(ts []string) {
		var b strings.Builder
		for _, t := range ts {
			b.WriteString("- " + t + "\n")
		}
		var vs []any
		if unmarshal([]byte(b.String()), &vs) == nil && len(vs) == len(ts) {
			for i, t := range ts {
				s, ok := vs[i].(string)
				out[t] = ok && s == t
			}
			return
		}
		if len(ts) > 1 {
			load(ts[:len(ts)/2])
			load(ts[len(ts)/2:])
		}
	}
	load(texts)
	return out
}

// distinct is texts, each once, in the order first written.
func distinct(texts []string) []string {
	seen := make(map[string]bool, len(texts))
	var out []string
	for _, t := range texts {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
