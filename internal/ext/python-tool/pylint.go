package pythontool

import (
	"fmt"
	"strings"
)

// badPercent reports whether text, a value of an INI file read with
// configparser's BasicInterpolation, holds a % that is not one of %%,
// which the interpolation reads as a reference or refuses. A reference,
// %(name)s, is refused too, which is wider than configparser.
func badPercent(text string) bool {
	return strings.Contains(strings.ReplaceAll(text, "%%", ""), "%")
}

// pylintCheck refuses an INI file pylint drops for one value: one whose
// interpolation configparser refuses in a section pylint reads, or in
// DEFAULT beside one. _ConfigurationFileParser.parse_config_file
// (config_file_parser.py:118-125) catches the error, reports
// config-parse-error and uses no setting of the file.
func pylintCheck(d *doc) error {
	var tables []named
	for _, p := range d.src.prefixes {
		tables = append(tables, d.below(p)...)
	}
	if def := d.root.field[iniDefault]; len(tables) > 0 && def != nil {
		tables = append(tables, named{node: def})
	}
	for _, t := range tables {
		for _, k := range t.node.keys {
			if n := t.node.field[k]; badPercent(n.text) {
				return fmt.Errorf("line %d: pylint drops the file, and uses none of its settings, for the %% in %s, which configparser's interpolation refuses unless written %%%%", n.line, k)
			}
		}
	}
	return nil
}
