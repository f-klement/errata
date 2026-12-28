package rustframework

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// rocketFile is the file Rocket reads, unless ROCKET_CONFIG names another:
// Config::figment() reads Toml::file(Env::var_or("ROCKET_CONFIG",
// "Rocket.toml")).nested() (rocket 0.5.4, core/lib/src/config/config.rs).
const rocketFile = "Rocket.toml"

// The profiles figment gives a meaning of its own: default, which every
// profile starts from, and global, which overrides every profile
// (figment 0.10.19, Figment::merged).
const (
	profileDefault = "default"
	profileGlobal  = "global"
)

func rocketNames(spec) []string { return []string{rocketFile} }

// readRocket reads the key from the Rocket.toml Rocket would read: figment's
// Toml::file searches the directory Rocket runs in and each directory
// above it, and reads the first it finds. Each top-level table is a
// profile, named in any case; the selected profile is merged over default,
// and global over both, as figment merges them.
func readRocket(s spec, x *sent.Files) ([]wire.Value, string, error) {
	f, ok := nearest(x, s.dir, rocketFile)
	if !ok {
		return nil, fmt.Sprintf("no %s in %s or any directory above it up to the root; Rocket searches on above the repository, or reads the file ROCKET_CONFIG names, and else uses its defaults", rocketFile, s.where()), nil
	}
	root, err := parse(f)
	if err != nil {
		return nil, "", err
	}
	profiles, err := rocketProfiles(root)
	if err != nil {
		return nil, "", err
	}
	conf := rocketMerged(profiles, s.profile)
	what := fmt.Sprintf("%s, its default, %s and global profiles merged,", f.Path, strconv.Quote(s.profile))
	if conf == nil {
		return nil, s.unset(what), nil
	}
	n, none, err := s.lookup(conf, what, noSpelling)
	if n == nil {
		return nil, none, err
	}
	vs, err := values(s.key, n)
	return vs, "", err
}

// rocketMerged is the profile named merged over default, with global
// merged over both, as figment merges them.
func rocketMerged(profiles map[string]*node, profile string) *node {
	var selected *node
	if profile != profileDefault && profile != profileGlobal {
		selected = profiles[profile]
	}
	return merged(merged(profiles[profileDefault], selected), profiles[profileGlobal])
}

// nearest is the file name in dir or the nearest directory above it that
// the request holds.
func nearest(x *sent.Files, dir, name string) (wire.File, bool) {
	for _, d := range sent.Up(dir) {
		if f, ok := x.File(path.Join(d, name)); ok {
			return f, true
		}
	}
	return wire.File{}, false
}

// asciiLower is s with its ASCII letters lower case, as the uncased crate
// compares figment's profile names: a letter beyond ASCII keeps its case.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// rocketProfiles are the profiles of a Rocket.toml by their names, ASCII
// lower case. figment reads the file as a map from profile to table, so a
// top-level key that holds anything but a table fails Rocket's load; two
// keys that name one profile in different cases are refused, since which
// of them figment keeps depends on its map's order.
func rocketProfiles(root *node) (map[string]*node, error) {
	out := make(map[string]*node, len(root.keys))
	for _, k := range root.keys {
		v := root.field[k]
		if v.date() {
			return nil, fmt.Errorf("%s: %s is a date, which the toml crate hands figment as a table of a key of its own, so Rocket reads a profile %s that errata does not follow", v.where(), strconv.Quote(k), strconv.Quote(k))
		}
		if v.shape != table {
			return nil, fmt.Errorf("%s: %s is %s, and Rocket reads each top-level key of %s as a profile's table, so it refuses the file", v.where(), strconv.Quote(k), v.what(), rocketFile)
		}
		p := asciiLower(k)
		if prev, ok := out[p]; ok {
			return nil, fmt.Errorf("%s and %s both name the profile %s, which figment reads in any case, and errata does not say which of them it keeps", prev.where(), v.where(), strconv.Quote(p))
		}
		out[p] = v
	}
	return out, nil
}
