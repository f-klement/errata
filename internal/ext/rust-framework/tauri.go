package rustframework

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// platforms are the targets Tauri reads a platform's file for, as its
// Target names them (tauri-utils 2.11.1, src/platform.rs).
var platforms = []string{"linux", "macos", "windows", "android", "ios"}

// tauriFiles are the names Tauri tries for its configuration, in its order
// (tauri-utils 2.11.1, config/parse.rs, do_parse): tauri.conf.json, then
// tauri.conf.json5, then Tauri.toml. tauriPlatformFiles are those of a
// platform's file, tried in the same order.
var tauriFiles = []string{"tauri.conf.json", "tauri.conf.json5", "Tauri.toml"}

func tauriPlatformFiles(p string) []string {
	return []string{"tauri." + p + ".conf.json", "tauri." + p + ".conf.json5", "Tauri." + p + ".toml"}
}

// tauriNames are the names Tauri tries in its directory: its own three,
// and those of the entry's platform, or of every platform when the entry
// names none, so the plugin can tell that no platform's file is there.
func tauriNames(s spec) []string {
	out := append([]string(nil), tauriFiles...)
	for _, p := range platforms {
		if s.platform == "" || s.platform == p {
			out = append(out, tauriPlatformFiles(p)...)
		}
	}
	return out
}

// withPlatform is root with the platform's file merged over it, and what
// names the two for a message; with no platform named, an error when a
// platform's file is there.
func withPlatform(s spec, x *sent.Files, root *node, what string) (*node, string, error) {
	if s.platform == "" {
		return root, what, noPlatformFile(s, x)
	}
	pf, ok := first(x, s.dir, tauriPlatformFiles(s.platform))
	if !ok {
		return root, what, nil
	}
	patch, err := parse(pf)
	if err != nil {
		return nil, "", err
	}
	return patched(root, patch), what + " with " + pf.Path + " merged over it", nil
}

// readTauri reads the key from the configuration Tauri would build: the
// first of its files in the entry's dir, with the platform's file, the
// first of its names there, merged over it as a JSON merge patch, as
// tauri-utils' read_from and the CLI's load_config merge them. With no
// platform named, a platform's file that is there makes the value depend
// on the platform, which is an error.
func readTauri(s spec, x *sent.Files) ([]wire.Value, string, error) {
	f, ok := first(x, s.dir, tauriFiles)
	if !ok {
		return nil, fmt.Sprintf("none of %s is in %s, so Tauri finds no configuration there and refuses to run", strings.Join(tauriFiles, ", "), s.where()), nil
	}
	root, err := parse(f)
	if err != nil {
		return nil, "", err
	}
	root, what, err := withPlatform(s, x, root, f.Path)
	if err != nil {
		return nil, "", err
	}
	n, none, err := s.lookup(root, what, tauriSpelling)
	if n == nil {
		return nil, none, err
	}
	vs, err := values(s.key, n)
	if err == nil && len(s.path) == 1 && s.path[0] == "version" {
		markVersion(vs)
	}
	return vs, "", err
}

// noPlatformFile refuses a request that holds a platform's file in the
// entry's dir, for an entry that names no platform.
func noPlatformFile(s spec, x *sent.Files) error {
	for _, p := range platforms {
		if pf, ok := first(x, s.dir, tauriPlatformFiles(p)); ok {
			return fmt.Errorf("%s is there, and Tauri merges it over its configuration when it builds for %s; name the platform the rule holds for with platform", pf.Path, p)
		}
	}
	return nil
}

// semver is a version as the semver crate parses it strictly: Tauri reads
// a version that is not one as a path to a JSON file whose version it
// takes (tauri-utils 2.11.1, config.rs, PackageVersion).
var semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)` +
	`(-(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?` +
	`(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

// markVersion marks not literal a top-level version that is no semantic
// version: Tauri reads it as the path of a package.json, relative to the
// directory it runs in, and takes that file's version. A path that happens
// to be a version too, such as a file named 1.2.3, is read as the path
// first; the plugin takes the version, since no repository names a file so.
func markVersion(vs []wire.Value) {
	for i := range vs {
		if !semver.MatchString(*vs[i].Text) {
			vs[i].NotLiteral = true
		}
	}
}

// tauriSpelling names, for a part that is not there, the other spelling
// of it Tauri's files use: its JSON names a setting in camelCase, and
// Tauri.toml in kebab-case, which Tauri's model accepts as an alias of
// most settings but not of a free key, such as a plugin's. The plugin
// reads neither as the other, and says so.
func tauriSpelling(_ []string, part string) (string, string) {
	if strings.Contains(part, "-") {
		return "", camel(part)
	}
	return "", kebab(part)
}

// camel is a kebab-case name in camelCase, "" when it holds no -.
func camel(part string) string {
	words := strings.Split(part, "-")
	for i := 1; i < len(words); i++ {
		if words[i] != "" {
			words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
		}
	}
	return strings.Join(words, "")
}

// kebab is a camelCase name in kebab-case, "" when it holds no upper case
// letter.
func kebab(part string) string {
	if !strings.ContainsFunc(part, unicode.IsUpper) {
		return ""
	}
	var b strings.Builder
	for i, r := range part {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
