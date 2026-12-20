package editorconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The longest path and key the kind takes. A path is as long as errata's
// protocol lets one be; a key as long as the specification makes every
// core accept, past which editorconfig-core-c drops the pair.
const (
	maxPathLen = 4096
	maxKeyLen  = 1024
)

// spec is one entry of the editorconfig kind: the path whose setting it
// reads, relative to the root with / between names, and the key, lower
// case, as every core lowers a key it reads.
type spec struct {
	path string
	key  string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path *string `json:"path"`
	Key  *string `json:"key"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required: the file, from the root, whose setting EditorConfig gives")
	}
	if r.Key == nil {
		return spec{}, errors.New("key is required: the setting to read, such as indent_style")
	}
	if err := checkPath(*r.Path); err != nil {
		return spec{}, err
	}
	key, err := checkKey(*r.Key)
	if err != nil {
		return spec{}, err
	}
	return spec{path: *r.Path, key: key}, nil
}

// checkPath refuses a path that is not names joined by /, none of them
// empty, . or .., or that holds a \ or a control character: a core walks
// up from the path's directory, which such a path does not name. A control
// character is one of C0, DEL and C1, as wire.CheckPath has it: errata
// refuses a search whose dir holds one, and serve would refuse the entry
// with errata's reason alone, where this says what to write.
func checkPath(p string) error {
	q := strconv.Quote(p)
	if len(p) > maxPathLen {
		return fmt.Errorf("path is %d bytes, longer than %d", len(p), maxPathLen)
	}
	if strings.ContainsFunc(p, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return fmt.Errorf("path %s holds a \\ or a control character; write names joined by /", q)
	}
	for name := range strings.SplitSeq(p, "/") {
		if name == "" || name == "." || name == ".." {
			return fmt.Errorf("path %s is not names joined by / from the root, none of them empty, a . or a .. name", q)
		}
	}
	return nil
}

// checkKey returns k lower case, as the cores read a key, and refuses a
// key no pair can set as every core reads it: one with blanks at its ends,
// a byte that is not printable ASCII, which the cores lower each their own
// way, or a byte that ends or comments a key in one of them.
func checkKey(k string) (string, error) {
	q := strconv.Quote(k)
	switch {
	case k == "":
		return "", errors.New("key is empty")
	case len(k) > maxKeyLen:
		return "", fmt.Errorf("key is %d bytes, longer than the %d every core reads", len(k), maxKeyLen)
	case strings.TrimSpace(k) != k:
		return "", fmt.Errorf("key %s has blanks at an end, which every core trims", q)
	case strings.ContainsFunc(k, func(r rune) bool { return r < 0x20 || r > 0x7e }):
		return "", fmt.Errorf("key %s holds a byte that is not printable ASCII", q)
	case strings.ContainsAny(k, "=:;#") || k[0] == '[':
		return "", fmt.Errorf("key %s holds =, :, ; or #, or starts with [, which no pair's key holds as every core reads it", q)
	}
	k = strings.ToLower(k)
	if k == "root" {
		return "", errors.New("key root is no setting of a path: it ends the search for .editorconfig files, and a section's root is a pair the cores read as any other")
	}
	return k, nil
}

// written is the spec as a build reply carries it, with the key lower case.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path string `json:"path"`
		Key  string `json:"key"`
	}{s.path, s.key})
	return out
}

// label is the kind as a message names it.
func (s spec) label() string { return Name }
