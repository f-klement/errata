package pythontool

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// pyrightBase is how pyright reads a file another names in extends: a
// .toml file by its [tool.pyright] table, any other as JSON with comments
// (_getExtendedConfigurations in service.ts).
func pyrightBase(name string) source {
	if strings.HasSuffix(name, ".toml") {
		return source{name: name, syntax: synTOML, tables: []string{"tool.pyright"}}
	}
	return source{name: name, syntax: synJSONC, tables: []string{""}}
}

// pyrightRefuse refuses a search whose answer differs between pyright's
// command line and its language server, or from the plugin's walk: a
// pyrightconfig.json above the directory, which the command line finds
// and the language server, looking in the project's root alone, does not;
// and a pyproject.toml taken while a pyrightconfig.json is above it, which
// the command line, looking up the whole tree for pyrightconfig.json
// before any pyproject.toml, would take instead. It refuses too a
// diagnostic rule that the mode would discard (pyrightModeRefuse), and a
// value pyright ignores (pyrightValueRefuse).
func pyrightRefuse(s spec, l lookup) error {
	if err := pyrightSearchRefuse(s, l); err != nil {
		return err
	}
	if err := pyrightModeRefuse(s, l); err != nil {
		return err
	}
	return pyrightValueRefuse(s, l)
}

// pyrightValueRefuse refuses the value the chain answers for s when
// initializeFromJson (configOptions.ts) does not take it: pyright logs an
// error, keeps what it had at the key, the default or a base's value, and
// runs on, so the value written is not the one in effect.
func pyrightValueRefuse(s spec, l lookup) error {
	for _, d := range l.chain {
		if found, _ := d.hits(s.path, false); len(found) > 0 {
			if n := found[0].n; !pyrightTakes(s.key, n) {
				return fmt.Errorf("%s:%d: pyright ignores this value of %s, which is not of a type or a choice it takes there, and keeps its default or a base's value", d.path, n.line, s.key)
			}
			return nil
		}
	}
	return nil
}

// pyrightTakes reports whether initializeFromJson takes n at key. A key
// it does not know it takes as written (errata answers it as written too).
func pyrightTakes(key string, n *node) bool {
	switch {
	case strings.HasPrefix(key, "report"):
		return jsonIs(n, tomlBool) || jsonOneOf(n, "error", "warning", "information", "none")
	case slices.Contains(pyrightBooleanRules, key):
		return jsonIs(n, tomlBool)
	}
	if take := pyrightTakers[key]; take != nil {
		return take(n)
	}
	return true
}

// pyrightTakers are, by key, what initializeFromJson takes there, for every
// key it reads but executionEnvironments, which is a list of tables, and
// defineConstant, a table; neither has a value to answer.
var pyrightTakers = map[string]func(n *node) bool{
	"typeCheckingMode":            func(n *node) bool { return jsonOneOf(n, "off", "basic", "standard", "strict") },
	"functionSignatureDisplay":    func(n *node) bool { return jsonOneOf(n, "compact", "formatted") },
	"pythonVersion":               func(n *node) bool { return jsonIs(n, tomlString) && pyrightVersion.MatchString(n.text) },
	"typeEvaluationTimeThreshold": func(n *node) bool { return jsonIs(n, tomlInt) || jsonIs(n, tomlOther) },
	"useLibraryCodeForTypes":      pyrightBool,
	"skipNativeLibraries":         pyrightBool,
	"verboseOutput":               pyrightBool,
	"autoImportCompletions":       pyrightBool,
	"indexing":                    pyrightBool,
	"logTypeEvaluationTime":       pyrightBool,
	"venvPath":                    pyrightString,
	"venv":                        pyrightString,
	"pythonPlatform":              pyrightString,
	"typeshedPath":                pyrightString,
	"typingsPath":                 pyrightString,
	"stubPath":                    pyrightString,
	"extends":                     pyrightString,
	"include":                     pyrightRelativePaths,
	"exclude":                     pyrightRelativePaths,
	"ignore":                      pyrightStrings,
	"strict":                      pyrightRelativePaths,
	"extraPaths":                  pyrightStrings,
}

func pyrightBool(n *node) bool   { return jsonIs(n, tomlBool) }
func pyrightString(n *node) bool { return jsonIs(n, tomlString) }

// pyrightStrings takes a list of strings: ignore and extraPaths take an
// absolute path as well as a relative one.
func pyrightStrings(n *node) bool { return n.shape == list && allStrings(n.items) }

// pyrightRelativePaths takes a list of strings none of which is an
// absolute path, which pyright ignores in include, exclude and strict.
func pyrightRelativePaths(n *node) bool {
	return n.shape == list && allStrings(n.items) && !slices.ContainsFunc(n.items, func(i *node) bool { return pyrightAbsolute.MatchString(i.text) })
}

var (
	// pyrightVersion is a pythonVersion PythonVersion.fromString reads as
	// written: it splits at dots and takes parseInt of each part, which
	// reads 3.010 as 3.10 and 3.12x as 3.12, so other text is refused.
	pyrightVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$`)
	// pyrightAbsolute is a path isAbsolute takes for absolute: a root, or
	// a drive letter's.
	pyrightAbsolute = regexp.MustCompile(`^([/\\]|[A-Za-z]:)`)
)

// jsonIs reports whether n is a scalar of kind.
func jsonIs(n *node, kind tomlKind) bool { return n.shape == scalar && n.kind == kind }

// jsonOneOf reports whether n is a string, one of choices.
func jsonOneOf(n *node, choices ...string) bool {
	return jsonIs(n, tomlString) && slices.Contains(choices, n.text)
}

func pyrightSearchRefuse(s spec, l lookup) error {
	chosen := l.chain[0]
	if chosen.src.name == "pyrightconfig.json" {
		if dir(chosen.path) != s.dir {
			return fmt.Errorf("pyright's command line takes this file, above %s, and its language server looks in the project's root alone; set dir to %s, or add a pyrightconfig.json to %s", s.where(), dirName(dir(chosen.path)), s.where())
		}
		return nil
	}
	for _, d := range s.dirs() {
		p := join(d, "pyrightconfig.json")
		if _, ok := l.files.File(p); ok {
			return fmt.Errorf("pyright's command line takes %s, which it looks for up the tree before any pyproject.toml, and its language server takes this file; the plugin does not say which", p)
		}
	}
	return nil
}

// dir is the directory of a file's path, "" for the root.
func dir(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func dirName(d string) string {
	if d == "" {
		return "."
	}
	return d
}

// pyrightBooleanRules are the diagnostic rules set by true or false,
// getBooleanDiagnosticRules(true) in configOptions.ts; every other rule
// is named report*.
var pyrightBooleanRules = []string{
	"strictListInference", "strictSetInference", "strictDictionaryInference", "analyzeUnannotatedFunctions",
	"strictParameterNoneValue", "enableExperimentalFeatures", "deprecateTypingAliases", "disableBytesTypePromotions",
	"enableTypeIgnoreComments", "enableReachabilityAnalysis",
}

// diagnosticRule reports whether key is one of pyright's diagnostic rules,
// which typeCheckingMode sets as a whole.
func diagnosticRule(key string) bool {
	return strings.HasPrefix(key, "report") || slices.Contains(pyrightBooleanRules, key)
}

// pyrightModeRefuse refuses a diagnostic rule that the chain leaves out up
// to a file that sets typeCheckingMode while a file it extends sets the
// rule. pyright applies the files from the last base to the file it reads
// (initializeFromJson for each), and a file's typeCheckingMode replaces
// every rule the files before it set, so the base's rule is not pyright's,
// and the mode's is in a table the plugin does not hold.
func pyrightModeRefuse(s spec, l lookup) error {
	if !diagnosticRule(s.key) {
		return nil
	}
	for i, d := range l.chain {
		if found, _ := d.hits(s.path, false); len(found) > 0 {
			return nil
		}
		mode, _ := d.hits([]string{"typeCheckingMode"}, false)
		if len(mode) == 0 {
			continue
		}
		for _, base := range l.chain[i+1:] {
			if found, _ := base.hits(s.path, false); len(found) > 0 {
				return fmt.Errorf("%s:%d sets typeCheckingMode, which replaces every diagnostic rule of the files it extends, so pyright does not read %s from %s:%d; it takes the rule from the mode, whose rules the plugin does not hold", d.path, mode[0].n.line, s.key, base.path, found[0].n.line)
			}
		}
		return nil
	}
	return nil
}

// pyrightUnset is where pyright takes a diagnostic rule from that no file
// sets: the rule set of typeCheckingMode, standard when no file sets it.
func pyrightUnset(s spec, _ []*doc) string {
	if diagnosticRule(s.key) {
		return "; pyright then takes it from the rules of typeCheckingMode, standard when no file sets it"
	}
	return ""
}
