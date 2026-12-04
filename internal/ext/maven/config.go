package maven

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// configName is the file Maven reads arguments from, in the .mvn directory
// of the project's top directory.
const configName = ".mvn/maven.config"

// isConfig says whether the file at p, cleaned, is a maven.config.
func isConfig(p string) bool { return p == configName || strings.HasSuffix(p, "/"+configName) }

// config is the user properties one maven.config sets, which outrank a
// POM's own, and the directory of the project whose POMs it applies to.
type config struct {
	top   string
	props map[string]text
}

// parseConfig reads a maven.config as Maven 3.9 does: each line that is
// not empty and does not start with # is one argument. An argument -Dname
// or -Dname=value sets a user property, true when it has no value. Any
// other argument sets no property, but one that sets a property in a way
// errata does not read, --define or -D with a blank, a quote or nothing
// after it, is refused rather than read wrongly.
func parseConfig(file string, data []byte) (*config, error) {
	c := &config{top: path.Dir(path.Dir(file)), props: map[string]text{}}
	for n, line := range strings.Split(string(lineend.Fold(data)), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, err := define(line)
		if err != nil {
			return nil, fmt.Errorf("%s: line %d: %w", file, n+1, err)
		}
		if name != "" {
			c.props[name] = text{s: value, file: file, line: n + 1, set: true}
		}
	}
	return c, nil
}

// define is the property one argument sets, or "" when it sets none.
func define(arg string) (name, value string, err error) {
	trimmed := strings.TrimLeftFunc(arg, unicode.IsSpace)
	if strings.HasPrefix(trimmed, "--define") || strings.HasPrefix(trimmed, "-D") && trimmed != arg {
		return "", "", fmt.Errorf("%s sets a property in a form errata does not read; write -Dname=value at the start of the line", strconv.Quote(arg))
	}
	rest, ok := strings.CutPrefix(arg, "-D")
	if !ok {
		return "", "", nil
	}
	name, value, has := strings.Cut(rest, "=")
	if !has {
		value = "true"
	}
	if name == "" || strings.ContainsAny(rest, "\"'") || strings.IndexFunc(rest, unicode.IsSpace) >= 0 {
		return "", "", fmt.Errorf("%s sets a property in a form errata does not read; write -Dname=value with no blank or quote", strconv.Quote(arg))
	}
	return name, value, nil
}

// applies says whether c applies to the POM at file: one in c's project's
// top directory or below it.
func (c *config) applies(file string) bool {
	return c.top == "." || strings.HasPrefix(file, c.top+"/")
}
