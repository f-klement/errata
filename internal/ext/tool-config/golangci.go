package toolconfig

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// golangciFormatters are the linters golangci-lint v2 moved to formatters,
// whose settings it reads from formatters.settings.
var golangciFormatters = []string{"gci", "gofmt", "gofumpt", "goimports", "golines", "swaggo"}

// golangciV1Only are the keys, by their first parts, that only v1's layout
// has: v2 dropped or moved each (the migration guide,
// https://golangci-lint.run/docs/product/migration-guide/).
var golangciV1Only = [][]string{
	{"linters-settings"}, {"linters", "enable-all"}, {"linters", "disable-all"}, {"linters", "presets"}, {"linters", "fast"},
	{"issues", "exclude"}, {"issues", "exclude-rules"}, {"issues", "exclude-use-default"}, {"issues", "exclude-case-sensitive"},
	{"issues", "exclude-dirs"}, {"issues", "exclude-dirs-use-default"}, {"issues", "exclude-files"}, {"issues", "exclude-generated"},
	{"issues", "exclude-generated-strict"}, {"issues", "include"}, {"run", "skip-dirs"}, {"run", "skip-files"},
	{"run", "skip-dirs-use-default"}, {"run", "show-stats"}, {"output", "format"}, {"output", "print-issued-lines"},
	{"output", "print-linter-name"}, {"output", "uniq-by-line"}, {"output", "sort-results"}, {"output", "sort-order"},
	{"severity", "default-severity"}, {"severity", "case-sensitive"},
}

// golangciV2Only are the keys, by their first parts, that only v2's layout
// has.
var golangciV2Only = [][]string{
	{"version"}, {"formatters"}, {"linters", "default"}, {"linters", "settings"}, {"linters", "exclusions"},
	{"severity", "default"},
}

// resolveGolangci reads the key from the configuration golangci-lint finds
// first, in the layout the file's version names: version "2" is v2's, and
// a file with no version is v1's, which golangci-lint v2 refuses and v1
// reads. golangci-lint reads keys through viper, in any case, so the
// plugin matches them in any case and refuses a mapping that holds a key
// twice in two cases. A key written in one layout is read in the other
// where the migration only moved it: linters-settings.<linter> is
// linters.settings.<linter> in v2, or formatters.settings.<linter> for a
// formatter. A key only the other layout has is refused. A .golangci.json
// found first is refused: the plugin reads YAML and TOML.
func resolveGolangci(l *lookup) (*node, string, error) {
	f, ok := l.nearest()
	if !ok {
		return nil, l.nowhere("the user's home directory, or its defaults"), nil
	}
	name := path.Clean(f.Path)
	parse := parseYAML
	switch path.Ext(name) {
	case ".json":
		return nil, "", fmt.Errorf("%s: golangci-lint reads this file first, and the plugin does not read JSON; write the configuration as .golangci.yml", name)
	case ".toml":
		parse = parseTOMLBudget
	}
	raw, err := l.read(f, parse)
	if err != nil {
		return nil, "", err
	}
	root, err := foldKeys(raw)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", name, err)
	}
	v2, err := golangciLayout(root)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", name, err)
	}
	key, err := golangciKey(lowered(l.s.path), v2)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", name, err)
	}
	if n := root.at(key...); n != nil {
		return n, "", nil
	}
	return nil, l.unset(name, "its default"), nil
}

// golangciLayout reports whether root is in v2's layout, and refuses a
// version golangci-lint does not read.
func golangciLayout(root *node) (bool, error) {
	v := root.field["version"]
	switch {
	case v == nil:
		return false, nil
	case v.shape == scalar && v.text == "2":
		return true, nil
	}
	return false, fmt.Errorf("line %d: version is not \"2\", and golangci-lint v2 refuses the file while v1 reads no version", v.line)
}

// golangciKey is key as the layout reads it, or an error for a key only
// the other layout has.
func golangciKey(key []string, v2 bool) ([]string, error) {
	if v2 {
		return golangciV2Key(key)
	}
	if len(key) > 3 && (key[0] == "linters" || key[0] == "formatters") && key[1] == "settings" {
		return append([]string{"linters-settings"}, key[2:]...), nil
	}
	if startsWithAny(key, golangciV2Only) {
		return nil, fmt.Errorf("the file is in v1's layout (no version), which has no %s; see golangci-lint's migration guide for the key v1 reads", strings.Join(key, "."))
	}
	return key, nil
}

// golangciV2Key is golangciKey for a file in v2's layout.
func golangciV2Key(key []string) ([]string, error) {
	switch {
	case len(key) > 2 && key[0] == "linters-settings":
		section := "linters"
		if slices.Contains(golangciFormatters, key[1]) {
			section = "formatters"
		}
		return append([]string{section, "settings"}, key[1:]...), nil
	case len(key) > 3 && key[0] == "linters" && key[1] == "settings" && slices.Contains(golangciFormatters, key[2]):
		return nil, fmt.Errorf("%s is a formatter in v2's layout, whose settings golangci-lint reads from formatters.settings.%s", key[2], key[2])
	case startsWithAny(key, golangciV1Only):
		return nil, fmt.Errorf("the file is in v2's layout (version \"2\"), which has no %s; see golangci-lint's migration guide for the key v2 reads", strings.Join(key, "."))
	}
	return key, nil
}

// startsWithAny reports whether key starts with one of prefixes.
func startsWithAny(key []string, prefixes [][]string) bool {
	return slices.ContainsFunc(prefixes, func(p []string) bool { return len(key) >= len(p) && slices.Equal(key[:len(p)], p) })
}

// lowered is key with every part in lower case, as viper reads keys.
func lowered(key []string) []string {
	out := make([]string, len(key))
	for i, k := range key {
		out[i] = strings.ToLower(k)
	}
	return out
}

// foldKeys is n with every key of every table in lower case, as viper
// reads them, refusing a table whose keys fold to one key twice.
func foldKeys(n *node) (*node, error) {
	switch n.shape {
	case table:
		out := newTable(n.line)
		out.file = n.file
		for _, k := range n.keys {
			low := strings.ToLower(k)
			if prev, ok := out.field[low]; ok {
				return nil, fmt.Errorf("line %d: the key %s, which golangci-lint reads as the key of line %d, in any case", n.field[k].line, quoted(k), prev.line)
			}
			v, err := foldKeys(n.field[k])
			if err != nil {
				return nil, err
			}
			out.set(low, v)
		}
		return out, nil
	case list:
		out := *n
		out.items = make([]*node, len(n.items))
		for i, item := range n.items {
			v, err := foldKeys(item)
			if err != nil {
				return nil, err
			}
			out.items[i] = v
		}
		return &out, nil
	default:
		return n, nil
	}
}
