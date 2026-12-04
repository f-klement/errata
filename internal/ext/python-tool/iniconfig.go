package pythontool

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// parseIniconfig reads an INI file as iniconfig 2.3.1 reads it for pytest,
// which calls IniConfig(path) with strip_inline_comments=False
// (iniconfig/__init__.py:118, _pytest/config/findpaths.py:55):
// parse_ini_data, parse_lines and _parseline in iniconfig/_parse.py. A
// line whose first character past its blanks is # or ; is blank; a line
// that starts with [ is a header when it ends in ] once cut at its first #
// and its first ;, else a continuation; a line that starts with a blank
// continues the value above; any other line is name = value, split at its
// first = unless the name would hold a :, then at its first :. A name keeps
// its case, a value keeps a # or ; inside it, and an option's lines are
// joined with a line end, without the empty first one configparser keeps.
// It refuses what iniconfig refuses: a line with neither = nor :, a value
// before the first header, a continuation after a header, an empty header,
// and a section or a name written twice.
func parseIniconfig(data []byte) (*node, error) {
	if err := checkPythonText(data, false); err != nil {
		return nil, err
	}
	p := iniconfigParser{root: newTable(1)}
	starts := lineend.Starts(data)
	for i, start := range starts {
		end := len(data)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if err := p.line(strings.TrimRight(string(data[start:end]), "\r\n"), i+1); err != nil {
			return nil, err
		}
	}
	p.end()
	return p.root, nil
}

type iniconfigParser struct {
	root  *node
	sect  *node
	name  string
	last  *node    // the option the last value line set, nil after a header
	value []string // its lines
}

func (p *iniconfigParser) line(raw string, n int) error {
	if c := strings.TrimLeft(raw, " \t"); c == "" || c[0] == '#' || c[0] == ';' {
		return nil
	}
	line := strings.TrimRight(raw, " \t")
	switch line[0] {
	case '[':
		cut := line
		for _, c := range "#;" {
			cut, _, _ = strings.Cut(cut, string(c))
			cut = strings.TrimRight(cut, " \t")
		}
		if strings.HasSuffix(cut, "]") {
			return p.header(cut[1:len(cut)-1], n)
		}
		return p.continuation(strings.Trim(line, " \t"), n)
	case ' ', '\t':
		return p.continuation(strings.Trim(line, " \t"), n)
	}
	return p.option(line, n)
}

func (p *iniconfigParser) header(name string, n int) error {
	p.end()
	switch {
	case name == "":
		return fmt.Errorf("line %d: a section with an empty name, which iniconfig refuses", n)
	case p.root.field[name] != nil:
		return fmt.Errorf("line %d: the section %s is written twice, which iniconfig refuses", n, strconv.Quote(name))
	}
	p.sect, p.name, p.last = newTable(n), name, nil
	p.root.set(name, p.sect)
	return nil
}

func (p *iniconfigParser) option(line string, n int) error {
	name, value, ok := strings.Cut(line, "=")
	if !ok || strings.Contains(name, ":") {
		if name, value, ok = strings.Cut(line, ":"); !ok {
			return fmt.Errorf("line %d: %s is neither a section header nor name = value, which iniconfig refuses", n, strconv.Quote(line))
		}
	}
	p.end()
	name = strings.Trim(name, " \t")
	switch {
	case p.sect == nil:
		return fmt.Errorf("line %d: no section header comes before it, which iniconfig refuses", n)
	case p.sect.field[name] != nil:
		return fmt.Errorf("line %d: the name %s is written twice in [%s], which iniconfig refuses", n, strconv.Quote(name), p.name)
	}
	p.last, p.value = &node{shape: scalar, line: n}, nil
	if v := strings.Trim(value, " \t"); v != "" {
		p.value = []string{v}
	}
	p.sect.set(name, p.last)
	return nil
}

func (p *iniconfigParser) continuation(text string, n int) error {
	if p.last == nil {
		return fmt.Errorf("line %d: a continuation line with no name above it in its section, which iniconfig refuses", n)
	}
	p.value = append(p.value, text)
	return nil
}

// end joins the lines of the option being read.
func (p *iniconfigParser) end() {
	if p.last != nil {
		p.last.text = strings.Join(p.value, "\n")
	}
}
