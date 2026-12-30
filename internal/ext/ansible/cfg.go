package ansible

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// cfgName is the configuration file ansible reads from the directory it
// runs in, the one place in a repository a setting can change what errata
// reads.
const cfgName = "ansible.cfg"

// cfgKeys are the settings of ansible.cfg that change how an inventory or
// its variables are read, by section: which inventory plugins run, which
// files of a directory they take, how a group's name is changed, which
// vars plugins run, where from and when, the playbook directory whose
// group_vars and host_vars ansible-inventory adds, and the order
// variables merge in. The plugin reads none of them, so an ansible.cfg
// that sets one makes the entry unknown.
var cfgKeys = map[string][]string{
	"defaults": {
		"precedence", "vars_plugins_enabled", "run_vars_plugins", "playbook_vars_root", "vars_plugins", "playbook_dir",
		"force_valid_group_names", "yaml_valid_extensions", "inventory_ignore_extensions", "inventory_ignore_patterns",
	},
	"inventory":                     {"enable_plugins", "ignore_extensions", "ignore_patterns", "host_pattern_mismatch"},
	"vars_host_group_vars":          nil,
	"inventory_plugin_yaml":         nil,
	"inventory_plugin_ini":          nil,
	"inventory_plugin_script":       nil,
	"inventory_plugin_toml":         nil,
	"inventory_plugins_constructed": nil,
}

// checkConfigs refuses a read when an ansible.cfg in a directory of the
// inventory's or playbook_dir's walk up to the root sets a setting of
// cfgKeys, or is a file configparser refuses, on which ansible stops.
// ansible reads the one in the directory it runs in, which errata cannot
// know, so it looks at each of them.
func checkConfigs(x *sent.Files, dirs ...string) error {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, d := range sent.Up(dir) {
			f, ok := x.File(path.Join(d, cfgName))
			if !ok {
				continue
			}
			line, key, fault := cfgSetting(f.Data)
			switch {
			case fault != "":
				return fmt.Errorf("%s:%d: %s, so ansible stops on the file", f.Path, line, fault)
			case key != "":
				return fmt.Errorf("%s:%d: sets %s, which changes how ansible reads an inventory or its variables, and errata reads it as ansible's default does", f.Path, line, key)
			}
		}
	}
	return nil
}

// cfgDefault is configparser's section whose options every other section
// holds too.
const cfgDefault = "DEFAULT"

// cfgReader reads ansible.cfg as ansible-core 2.21 does: Python 3.13's
// configparser.ConfigParser with inline_comment_prefixes (";",), over the
// file's text split at each newline. A line is blank once a comment is
// cut off it: a whole line whose first character past white space is #
// or ;, or from a ; at its start or after white space. A line indented
// deeper than the option before it continues that option's value, blank
// lines between them included. Any other line is a [section] header,
// whose name runs to the last ] on the line, or key = value or key: value,
// cut at the first = or :, its key's case folded. A key or a section
// given twice, a line before any header and a line that is neither are
// errors.
type cfgReader struct {
	section string // the section the lines read go to, "" before the first header
	option  bool   // an option of section was read, which a deeper line continues
	indent  int    // the indent of the last line that was no continuation
	seen    map[string]bool
	headers map[string]int            // each section's header line, DEFAULT left out
	options map[string]map[string]int // each section's keys and their lines
}

// cfgSetting is the line and name of the first setting of cfgKeys data
// sets, as cfgReader reads it, or the line and the fault configparser
// stops on. A setting of a section takes the DEFAULT section's keys too,
// once the section is there. A section whose keys are all of cfgKeys is
// named by its header.
func cfgSetting(data []byte) (line int, key, fault string) {
	r := &cfgReader{seen: map[string]bool{}, headers: map[string]int{}, options: map[string]map[string]int{}}
	n := 0
	for raw := range bytes.Lines(data) {
		n++
		if fault := r.line(n, string(raw)); fault != "" {
			return n, "", fault
		}
	}
	line, key = r.setting()
	return line, key, ""
}

// line reads the line n, raw as the file holds it, and is the fault
// configparser finds in it, or "".
func (r *cfgReader) line(n int, raw string) string {
	clean := cfgClean(raw)
	if clean == "" {
		return ""
	}
	indent := len([]rune(raw)) - len([]rune(strings.TrimLeftFunc(raw, pySpace)))
	if r.option && indent > r.indent {
		return ""
	}
	r.indent = indent
	if name, ok := cfgHeader(clean); ok {
		return r.header(n, name)
	}
	if r.section == "" {
		return "the line comes before any [section], which configparser refuses"
	}
	return r.setOption(n, clean)
}

// header starts the section name at line n.
func (r *cfgReader) header(n int, name string) string {
	if name != cfgDefault {
		if r.seen["["+name] {
			return "the section [" + name + "] is given twice, which configparser refuses"
		}
		r.seen["["+name] = true
		r.headers[name] = n
	}
	r.section, r.option = name, false
	return ""
}

// setOption reads clean, the line n with its comment cut off, as an
// option of the section.
func (r *cfgReader) setOption(n int, clean string) string {
	end := strings.IndexAny(clean, "=:")
	if end < 1 {
		return "the line is neither a [section] nor key = value, which configparser refuses"
	}
	key := strings.ToLower(strings.TrimRightFunc(clean[:end], pySpace))
	if r.seen[r.section+"\x00"+key] {
		return "the key " + key + " is given twice in [" + r.section + "], which configparser refuses"
	}
	r.seen[r.section+"\x00"+key] = true
	if r.options[r.section] == nil {
		r.options[r.section] = map[string]int{}
	}
	r.options[r.section][key] = n
	r.option = true
	return ""
}

// setting is the first line that sets a setting of cfgKeys, and its name,
// or 0 and "".
func (r *cfgReader) setting() (int, string) {
	first, name := 0, ""
	for section, keys := range cfgKeys {
		if line, what := r.sectionSetting(section, keys); line > 0 && (first == 0 || line < first) {
			first, name = line, what
		}
	}
	return first, name
}

// sectionSetting is the first line that sets a key of keys in section,
// the section's header when keys is nil, and its name; 0 and "" for a
// section the file does not have, or that sets none.
func (r *cfgReader) sectionSetting(section string, keys []string) (int, string) {
	at, ok := r.headers[section]
	switch {
	case !ok:
		return 0, ""
	case keys == nil:
		return at, "[" + section + "]"
	}
	first, name := 0, ""
	for _, k := range keys {
		line, from := r.options[section][k], section
		if line == 0 {
			line, from = r.options[cfgDefault][k], cfgDefault
		}
		if line > 0 && (first == 0 || line < first) {
			first, name = line, from+"."+k
		}
	}
	return first, name
}

// cfgClean is raw with a comment cut off and white space trimmed, as
// configparser's _Line.clean is: empty for a whole line comment.
func cfgClean(raw string) string {
	t := strings.TrimFunc(raw, pySpace)
	if strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
		return ""
	}
	prev := ' '
	for i, c := range raw {
		if c == ';' && pySpace(prev) {
			raw = raw[:i]
			break
		}
		prev = c
	}
	return strings.TrimFunc(raw, pySpace)
}

// cfgHeader is the section a header line, clean, names, as configparser's
// SECTCRE matches \[(?P<header>.+)\] at its start: the text after the [
// to the last ] on the line, at least one character.
func cfgHeader(clean string) (string, bool) {
	end := strings.LastIndexByte(clean, ']')
	if !strings.HasPrefix(clean, "[") || end < 2 {
		return "", false
	}
	return clean[1:end], true
}

// pySpace reports whether Python's str.isspace takes c, as \s and strip
// do: Go's white space and the separators U+001C to U+001F.
func pySpace(c rune) bool {
	return unicode.IsSpace(c) || c >= 0x1c && c <= 0x1f
}
