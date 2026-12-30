package toolconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the tool-config kind: the tool, the key of the
// setting, split into its parts, and the directory the tool runs in,
// relative to the root with / between names, "" for the root itself.
type spec struct {
	tool *tool
	key  string
	path []string
	dir  string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Tool *string `json:"tool"`
	Key  *string `json:"key"`
	Dir  *string `json:"dir"`
}

// maxKey is the longest key that loads, in bytes.
const maxKey = 1024

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Tool == nil || r.Key == nil {
		return spec{}, errors.New("tool and key are required")
	}
	t := toolNamed(*r.Tool)
	if t == nil {
		return spec{}, fmt.Errorf("tool is %s; write one of %s", strconv.Quote(*r.Tool), strings.Join(toolNames(), ", "))
	}
	s := spec{tool: t, key: *r.Key}
	parts, ok := splitDots(s.key)
	if !ok || len(s.key) > maxKey || strings.ContainsFunc(s.key, isControl) {
		return spec{}, fmt.Errorf("key is %s; write the setting's name, its parts joined by dots, a part that holds a dot in quotes: %s", strconv.Quote(s.key), t.keyHelp)
	}
	s.path = parts
	var err error
	if r.Dir != nil {
		s.dir, err = cleanDir(*r.Dir)
	}
	return s, err
}

// isControl reports whether c is a control character, which no key of
// the tools holds.
func isControl(c rune) bool { return c < 0x20 || c == 0x7f }

// cleanDir is dir relative to the root with / between names, "" for the
// root, refused when it is absolute, climbs out with .., or holds a
// backslash, a control character or an empty name.
func cleanDir(dir string) (string, error) {
	d := strings.TrimSuffix(dir, "/")
	if d == "." || d == "" {
		return "", nil
	}
	names := strings.Split(d, "/")
	if strings.HasPrefix(dir, "/") || strings.ContainsAny(dir, `\`) || strings.ContainsFunc(dir, isControl) ||
		slices.ContainsFunc(names, func(n string) bool { return n == "" || n == "." || n == ".." }) {
		return "", fmt.Errorf("dir is %s; write a directory below the root, such as services/api, with / between names and no . or .. as a name", strconv.Quote(dir))
	}
	return d, nil
}

// written is the spec with every default written out, as a build reply
// carries it: dir "." for the root, so that a dir left out and dir: "."
// are one place.
func (s spec) written() json.RawMessage {
	dir := s.dir
	if dir == "" {
		dir = "."
	}
	out, _ := json.Marshal(struct { //nolint:errchkjson // strings alone always marshal
		Tool string `json:"tool"`
		Key  string `json:"key"`
		Dir  string `json:"dir"`
	}{s.tool.name, s.key, dir})
	return out
}

// label is the kind as a message names it, with the tool.
func (s spec) label() string { return Name + ", " + s.tool.name }

// where is dir as a message names it.
func (s spec) where() string {
	if s.dir == "" {
		return "the root"
	}
	return s.dir
}

// start is dir as a search and sent.Up name it, "." for the root.
func (s spec) start() string {
	if s.dir == "" {
		return "."
	}
	return s.dir
}

// searches are the searches of s's entry: the names the tool tries in dir,
// and for a tool that walks, in each directory above it.
func (s spec) searches() []wire.Search {
	dir := s.start()
	return []wire.Search{{Dir: &dir, Names: slices.Clone(s.tool.names), Up: s.tool.walk}}
}
