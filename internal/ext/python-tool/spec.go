package pythontool

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the python-tool kind: the tool, the key of the
// setting, split at its dots, and the directory the tool runs in, relative
// to the root with / between names, "" for the root itself.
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

// part is one dotted part of a key: the letters, digits, - and _ every
// option name of the nine tools is written in.
var part = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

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
	s := spec{tool: t, key: *r.Key, path: strings.Split(*r.Key, ".")}
	if err := s.checkKey(); err != nil {
		return spec{}, err
	}
	var err error
	if r.Dir != nil {
		s.dir, err = cleanDir(*r.Dir)
	}
	return s, err
}

// checkKey refuses a key that is not dotted parts, or has more or fewer
// parts than the tool's settings: one for most tools, a section and an
// option for coverage, and any number for ruff's nested tables.
func (s spec) checkKey() error {
	for _, p := range s.path {
		if !part.MatchString(p) {
			return fmt.Errorf("key is %s; write the setting's name, its dotted parts each of letters, digits, - and _", strconv.Quote(s.key))
		}
	}
	if n := s.tool.parts; n > 0 && len(s.path) != n {
		return fmt.Errorf("key %s has %d parts, and a key of %s has %d: %s", strconv.Quote(s.key), len(s.path), s.tool.name, n, s.tool.keyHelp)
	}
	return nil
}

// cleanDir is dir relative to the root with / between names, "" for the
// root, refused when it is absolute, climbs out with .., or holds a
// backslash or an empty name.
func cleanDir(dir string) (string, error) {
	d := strings.TrimSuffix(dir, "/")
	if d == "." || d == "" {
		return "", nil
	}
	names := strings.Split(d, "/")
	if strings.HasPrefix(dir, "/") || strings.Contains(dir, `\`) || slices.ContainsFunc(names, func(n string) bool { return n == "" || n == "." || n == ".." }) {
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
	out, _ := json.Marshal(struct {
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
