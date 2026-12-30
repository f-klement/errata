package jvm

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the jvm kind.
type spec struct {
	tool *tool
	// key is what the entry asks for: a property's name for spring, a
	// logger's name for level and appenders, an appender's for file.
	key string
	// sel is what a logging tool's entry reads of its key: level,
	// appenders or file; "" for spring.
	sel string
	// profiles are the profiles the entry names as active, in order, and
	// given whether it names any list at all: with none named, the files'
	// own spring.profiles.active decides.
	profiles []string
	given    bool
	// dir is the class path directory the tool looks in, relative to the
	// root with / between names, "" for the root itself.
	dir string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Tool     *string   `json:"tool"`
	Key      *string   `json:"key"`
	Select   *string   `json:"select"`
	Profiles *[]string `json:"profiles"`
	Dir      *string   `json:"dir"`
}

// defaultDir is where a Maven or Gradle project keeps the files its build
// puts at the top of the class path.
const defaultDir = "src/main/resources"

// maxKey bounds a key's length, far past any property or logger name.
const maxKey = 512

// profileName is a profile's name as the plugin reads one: letters,
// digits, - and _. Spring Boot refuses a name with a space, and a file
// name made from one with another character is one the plugin does not
// claim to find as Spring does.
var profileName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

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
	s := spec{tool: t, key: *r.Key, dir: defaultDir}
	if err := s.checkKey(); err != nil {
		return spec{}, err
	}
	if err := s.readSelect(r.Select); err != nil {
		return spec{}, err
	}
	if err := s.readProfiles(r.Profiles); err != nil {
		return spec{}, err
	}
	err := s.readDir(r.Dir)
	return s, err
}

// readDir reads the dir field, the default when it is absent.
func (s *spec) readDir(dir *string) error {
	if dir == nil {
		return nil
	}
	d, err := cleanDir(*dir)
	s.dir = d
	return err
}

// checkKey refuses a key that is empty, too long or holds a control
// character, and one the tool's own check refuses.
func (s spec) checkKey() error {
	if s.key == "" || len(s.key) > maxKey || strings.ContainsFunc(s.key, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fmt.Errorf("key is %s; write a name of 1 to %d characters with no control character", strconv.Quote(s.key), maxKey)
	}
	if s.tool.checkKey != nil {
		return s.tool.checkKey(s.key)
	}
	return nil
}

// readSelect reads select, which a logging tool's entry needs and spring's
// takes none of.
func (s *spec) readSelect(sel *string) error {
	switch {
	case len(s.tool.selects) == 0 && sel != nil:
		return fmt.Errorf("select is for logback and log4j2; %s reads the property key names", s.tool.name)
	case len(s.tool.selects) == 0:
		return nil
	case sel == nil:
		return fmt.Errorf("select is required for %s; write one of %s", s.tool.name, strings.Join(s.tool.selects, ", "))
	case !slices.Contains(s.tool.selects, *sel):
		return fmt.Errorf("select is %s; write one of %s", strconv.Quote(*sel), strings.Join(s.tool.selects, ", "))
	}
	s.sel = *sel
	return nil
}

// readProfiles reads profiles, which only spring takes, refusing a name
// that is not a profile's.
func (s *spec) readProfiles(p *[]string) error {
	if p == nil {
		return nil
	}
	if !s.tool.profiles {
		return fmt.Errorf("profiles is for spring; %s reads no profile", s.tool.name)
	}
	for _, name := range *p {
		if !profileName.MatchString(name) {
			return fmt.Errorf("profiles holds %s; write each profile's name in letters, digits, - and _", strconv.Quote(name))
		}
		if !slices.Contains(s.profiles, name) {
			s.profiles = append(s.profiles, name)
		}
	}
	s.given = true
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
		return "", fmt.Errorf("dir is %s; write a directory below the root, such as src/main/resources, with / between names and no . or .. as a name", strconv.Quote(dir))
	}
	return d, nil
}

// written is the spec with every default written out, as a build reply
// carries it: dir "." for the root, and profiles only when the entry
// names them, since none named and an empty list read apart.
func (s spec) written() json.RawMessage {
	w := struct {
		Tool     string    `json:"tool"`
		Key      string    `json:"key"`
		Select   string    `json:"select,omitempty"`
		Profiles *[]string `json:"profiles,omitempty"`
		Dir      string    `json:"dir"`
	}{Tool: s.tool.name, Key: s.key, Select: s.sel, Dir: s.where()}
	if s.given {
		p := append([]string{}, s.profiles...)
		w.Profiles = &p
	}
	out, _ := json.Marshal(w)
	return out
}

// label is the kind as a message names it, with the tool.
func (s spec) label() string { return Name + ", " + s.tool.name }

// where is dir as the description and a message name it.
func (s spec) where() string {
	if s.dir == "" {
		return "."
	}
	return s.dir
}

// search is where the tool looks for its files: the names it tries in
// dir, and the patterns of the names it makes from a profile's.
func (s spec) search() wire.Search {
	dir := s.where()
	return wire.Search{Dir: &dir, Names: s.tool.names, Patterns: s.tool.patterns}
}

// in is name in dir, as errata sends the file.
func (s spec) in(name string) string {
	if s.dir == "" {
		return name
	}
	return s.dir + "/" + name
}

// first is the first of names the request holds in dir, as a tool that
// takes the first file it finds takes it; ok is false when it holds none.
func (s spec) first(files *sent.Files, names []string) (wire.File, bool) {
	for _, n := range names {
		if f, ok := files.File(s.in(n)); ok {
			return f, true
		}
	}
	return wire.File{}, false
}
