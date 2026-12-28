package rustframework

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The longest key the kind takes, and the most parts it may have: a key
// deeper than errata's readers nest (core.MaxDepth) selects nothing.
const (
	maxKeyLen   = 1024
	maxKeyParts = 64
)

// spec is one entry of the rust-framework kind: the framework, the key of
// the setting split at its dots, the directory the framework starts in,
// relative to the root with / between names ("" for the root), and the
// framework's own choice: Rocket's profile, ASCII lower case as figment
// compares it, or Tauri's platform, "" for none.
type spec struct {
	fw       *framework
	key      string
	path     []string
	dir      string
	profile  string
	platform string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Framework *string `json:"framework"`
	Key       *string `json:"key"`
	Dir       *string `json:"dir"`
	Profile   *string `json:"profile"`
	Platform  *string `json:"platform"`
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
	if r.Framework == nil || r.Key == nil {
		return spec{}, errors.New("framework and key are required")
	}
	fw := frameworkNamed(*r.Framework)
	if fw == nil {
		return spec{}, fmt.Errorf("framework is %s; write one of %s", strconv.Quote(*r.Framework), strings.Join(frameworkNames(), ", "))
	}
	s := spec{fw: fw, key: *r.Key}
	var err error
	if s.path, err = splitKey(*r.Key); err != nil {
		return spec{}, err
	}
	if r.Dir != nil {
		if s.dir, err = cleanDir(*r.Dir); err != nil {
			return spec{}, err
		}
	}
	if err := s.choose(r.Profile, r.Platform); err != nil {
		return spec{}, err
	}
	return s, nil
}

// choose sets the profile or the platform, and refuses one the framework
// does not take, a profile Rocket needs and the entry leaves out, and a
// platform Tauri does not name.
func (s *spec) choose(profile, platform *string) error {
	if err := s.takes(profile, platform); err != nil {
		return err
	}
	switch {
	case s.fw == rocket && profile == nil:
		return errors.New("profile is required for Rocket: debug or release, as the build is, or the ROCKET_PROFILE it runs with")
	case profile != nil:
		p, err := checkProfile(*profile)
		s.profile = p
		return err
	case platform != nil:
		if !slices.Contains(platforms, *platform) {
			return fmt.Errorf("platform is %s; write one of %s", strconv.Quote(*platform), strings.Join(platforms, ", "))
		}
		s.platform = *platform
	}
	return nil
}

// takes refuses a profile for a framework other than Rocket and a
// platform for one other than Tauri.
func (s *spec) takes(profile, platform *string) error {
	if profile != nil && s.fw != rocket {
		return fmt.Errorf("profile is Rocket's; %s has no profiles", s.fw.title)
	}
	if platform != nil && s.fw != tauri {
		return fmt.Errorf("platform is Tauri's; %s reads no platform file", s.fw.title)
	}
	return nil
}

// checkProfile returns p with ASCII lower case, as figment compares
// profile names in any ASCII case, and refuses an empty name or one that holds a blank or a
// control character, which no Rocket.toml table names as a profile
// errata can tell apart.
func checkProfile(p string) (string, error) {
	if p == "" || len(p) > maxKeyLen || strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", fmt.Errorf("profile is %s; write a profile's name, such as release", strconv.Quote(p))
	}
	return asciiLower(p), nil
}

// splitKey is key split at its dots, as figment splits a path, and refuses
// a key with an empty part, a blank or control character, or more parts or
// bytes than the kind reads.
func splitKey(key string) ([]string, error) {
	q := strconv.Quote(key)
	if len(key) > maxKeyLen {
		return nil, fmt.Errorf("key is %d bytes, longer than %d", len(key), maxKeyLen)
	}
	parts := strings.Split(key, ".")
	switch {
	case len(parts) > maxKeyParts:
		return nil, fmt.Errorf("key %s has %d parts, more than %d", q, len(parts), maxKeyParts)
	case slices.Contains(parts, ""):
		return nil, fmt.Errorf("key is %s; write the setting's name, its parts joined by dots, none empty, such as limits.json", q)
	case strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return nil, fmt.Errorf("key %s holds a blank or a control character, which no setting's name holds", q)
	}
	return parts, nil
}

// cleanDir is dir relative to the root with / between names, "" for the
// root, refused when it is not names joined by / below the root.
func cleanDir(dir string) (string, error) {
	d := strings.TrimSuffix(dir, "/")
	if d == "." || d == "" {
		return "", nil
	}
	if err := wire.CheckPath(d); err != nil {
		return "", fmt.Errorf("dir is %s; write a directory below the root, such as src-tauri, with / between names and no . or .. as a name", strconv.Quote(dir))
	}
	return d, nil
}

// written is the spec with every default written out, as a build reply
// carries it: dir "." for the root, the profile lower case, and the
// platform only when the entry names one.
func (s spec) written() json.RawMessage {
	dir := s.dir
	if dir == "" {
		dir = "."
	}
	out, _ := json.Marshal(struct {
		Framework string `json:"framework"`
		Key       string `json:"key"`
		Dir       string `json:"dir"`
		Profile   string `json:"profile,omitempty"`
		Platform  string `json:"platform,omitempty"`
	}{s.fw.name, s.key, dir, s.profile, s.platform})
	return out
}

// label is the kind as a message names it, with the framework.
func (s spec) label() string { return Name + ", " + s.fw.name }

// where is dir as a message names it.
func (s spec) where() string {
	if s.dir == "" {
		return "the root"
	}
	return s.dir
}
