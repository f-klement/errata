package jvm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/properties"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// sdoc is one document of a file Spring Boot reads: a property source of
// its own, which a later document overrides.
type sdoc struct {
	file string
	// profile is the profile of an application-<profile> file, "" for an
	// application file.
	profile string
	entries []entry
}

// entry is one property of a document, flattened as Spring Boot flattens
// YAML: a.b for a key below a key, a[0] for an item.
type entry struct {
	key  string   // as the file writes it
	el   []string // its elements (elems), nil for an irregular name
	text string
	line int
	// restated is a YAML scalar whose value Spring reads as other text than
	// the file writes, such as yes, which is true.
	restated bool
}

func (d *sdoc) add(key, text string, line int, restated bool) {
	el, ok := elems(key)
	if !ok {
		el = nil
	}
	d.entries = append(d.entries, entry{key: key, el: el, text: text, line: line, restated: restated})
}

// readSpringFile is the documents of f, a properties or a YAML file by
// its name, in file order.
func readSpringFile(f wire.File, profile string) ([]*sdoc, error) {
	if strings.HasSuffix(f.Path, ".properties") {
		return readSpringProperties(f, profile)
	}
	return readSpringYAML(f, profile)
}

// readSpringProperties is the documents of a properties file, which Spring
// Boot's OriginTrackedPropertiesLoader reads as Properties.load does, in
// ISO 8859-1, and splits into documents at a separator line (separators).
func readSpringProperties(f wire.File, profile string) ([]*sdoc, error) {
	seps, err := separators(f.Data)
	if err != nil {
		return nil, fileError(f.Path, err)
	}
	docs := make([]*sdoc, len(seps)+1)
	for i := range docs {
		docs[i] = &sdoc{file: f.Path, profile: profile}
	}
	err = properties.Read(f.Data, "iso-8859-1", func(key, value string, line int) error {
		i, _ := slices.BinarySearch(seps, line)
		docs[i].add(key, value, line, false)
		return nil
	})
	if err != nil {
		return nil, fileError(f.Path, err)
	}
	return docs, nil
}

// A lineKind is what a physical line of a properties file is to
// Properties.load.
type lineKind uint8

const (
	blank lineKind = iota
	comment
	content   // a key's line, or one that continues a value
	separator // #--- or !--- that may end a document
)

// separators are the lines at which Spring Boot starts a new document of a
// properties file: #--- or !--- from the line's first column, with nothing
// after it but spaces, on a line that does not continue a value. The probes
// of oracle_test.go showed Spring reading such a line so beside a blank
// line, a key or the file's ends; and reading as a comment the same line
// with white space before it, or with anything but spaces after the ---.
// Beside a comment it read it as a comment too; the plugin does not claim
// which comments end it so, and refuses a separator next to one.
func separators(data []byte) ([]int, error) {
	kinds, err := kindsOf(physicalLines(data))
	if err != nil {
		return nil, err
	}
	var seps []int
	for i, k := range kinds {
		if k != separator {
			continue
		}
		if i > 0 && noted(kinds[i-1]) || i+1 < len(kinds) && noted(kinds[i+1]) {
			return nil, fmt.Errorf("line %d: a document separator next to a comment, which the plugin does not say Spring Boot reads as a separator", i+1)
		}
		seps = append(seps, i+1)
	}
	return seps, nil
}

// kindsOf is the kind of each physical line, a line that continues a
// value's being content whatever it holds.
func kindsOf(lines [][]byte) ([]lineKind, error) {
	kinds := make([]lineKind, len(lines))
	cont := false
	for i, l := range lines {
		k, err := kindOf(l, cont, i+1)
		if err != nil {
			return nil, err
		}
		kinds[i] = k
		cont = k == content && oddBackslashes(l)
	}
	return kinds, nil
}

// noted reports whether a line of kind k is a comment, a separator being
// one to Properties.load.
func noted(k lineKind) bool { return k == comment || k == separator }

// kindOf is what the physical line l, the n-th, is, cont saying whether it
// continues the value of the line before.
func kindOf(l []byte, cont bool, n int) (lineKind, error) {
	t := strings.TrimLeft(string(l), " \t\f")
	switch {
	case cont:
		return content, nil
	case t == "":
		return blank, nil
	case t[0] != '#' && t[0] != '!':
		return content, nil
	case len(t) != len(l) || !strings.HasPrefix(t[1:], "---"):
		return comment, nil
	}
	rest := t[4:]
	switch {
	case strings.Trim(rest, " ") == "":
		return separator, nil
	case strings.Trim(rest, " \t\f") == "":
		return 0, fmt.Errorf("line %d: a document separator with a tab or a form feed after it, which the plugin does not say Spring Boot reads as a separator", n)
	}
	return comment, nil
}

// physicalLines are data's lines, each without its line end: \n, \r\n or
// a lone \r, as Properties.load ends a line.
func physicalLines(data []byte) [][]byte {
	var out [][]byte
	start := 0
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '\n':
			out = append(out, data[start:i])
			start = i + 1
		case '\r':
			out = append(out, data[start:i])
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	return append(out, data[start:])
}

// oddBackslashes reports whether l ends in an odd number of backslashes,
// which joins the next line to it.
func oddBackslashes(l []byte) bool {
	n := 0
	for i := len(l) - 1; i >= 0 && l[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// yamlNote is what the YAML reader noted of a node: the tag the file wrote
// on it and whether it is a plain scalar.
type yamlNote struct {
	tag   string
	plain bool
}

// readSpringYAML is the documents of a YAML file, flattened as Spring
// Boot's YamlProcessor flattens each: a key below a key joined with a dot,
// or without one when it starts with [, an item with [i], and an empty
// mapping or sequence as the empty string. Each scalar is the text
// SnakeYAML's YAML 1.1 types give it (yaml11).
func readSpringYAML(f wire.File, profile string) ([]*sdoc, error) {
	notes := map[*core.Node]yamlNote{}
	trees, _, err := yaml.ParseNoted(f.Data, 0, func(n *core.Node, tag string, plain bool) {
		notes[n] = yamlNote{tag: tag, plain: plain}
	})
	if err != nil {
		return nil, fileError(f.Path, err)
	}
	var docs []*sdoc
	for _, t := range trees {
		if t.Shape != core.Mapping {
			return nil, fmt.Errorf("%s:%d: a document that is not a mapping, which Spring Boot reads under the key document", f.Path, t.Line)
		}
		d := &sdoc{file: f.Path, profile: profile}
		if err := d.flatten("", t, notes); err != nil {
			return nil, fmt.Errorf("%s:%w", f.Path, err)
		}
		docs = append(docs, d)
	}
	return docs, nil
}

// flatten adds n, at path, and every node below it.
func (d *sdoc) flatten(path string, n *core.Node, notes map[*core.Node]yamlNote) error {
	switch n.Shape {
	case core.Mapping:
		return d.flattenMap(path, n, notes)
	case core.Sequence:
		if len(n.Items) == 0 {
			d.add(path, "", n.Line, false)
		}
		for i, item := range n.Items {
			if err := d.flatten(path+"["+strconv.Itoa(i)+"]", item, notes); err != nil {
				return err
			}
		}
		return nil
	case core.Scalar:
	}
	return d.scalar(path, n, notes[n])
}

// flattenMap is flatten of a mapping: each key joined to path with a dot,
// or without one for a key that is an index, as [0].
func (d *sdoc) flattenMap(path string, n *core.Node, notes map[*core.Node]yamlNote) error {
	if len(n.Keys) == 0 && path != "" {
		d.add(path, "", n.Line, false)
	}
	for i, k := range n.Keys {
		if err := checkYAMLKey(k, n.Vals[i]); err != nil {
			return err
		}
		child := k
		switch {
		case path != "" && !strings.HasPrefix(k, "["):
			child = path + "." + k
		case path != "":
			child = path + k
		}
		if err := d.flatten(child, n.Vals[i], notes); err != nil {
			return err
		}
	}
	return nil
}

// scalar adds the scalar n at path: its text, restated when Spring reads
// it otherwise. A tag but !!str is refused, as SnakeYAML constructs it as
// the plugin does not.
func (d *sdoc) scalar(path string, n *core.Node, note yamlNote) error {
	switch {
	case n.NotLiteral || note.tag != "" && note.tag != "!!str":
		return fmt.Errorf("%d: %s holds a tag, %s, which the plugin does not read as Spring Boot's YAML loader does", n.Line, path, core.Quote(note.tag))
	case note.plain && note.tag == "" && n.Text == yamlMerge:
		return fmt.Errorf("%d: %s is a plain <<, which SnakeYAML types as a merge key and fails to load as a value, and Spring Boot with it", n.Line, path)
	case !note.plain || note.tag == "!!str":
		d.add(path, n.Text, n.Line, false)
		return nil
	}
	written, _ := yaml11(n.Text)
	d.add(path, n.Text, n.Line, !written)
	return nil
}

// checkYAMLKey refuses a key that YAML 1.1 types as other than the text
// the file writes, such as on, which SnakeYAML reads as true: errata's
// reader keeps the text and does not say whether the key was quoted.
func checkYAMLKey(k string, v *core.Node) error {
	if written, known := yaml11(k); !written || !known {
		line := int(v.KeyLine)
		if line == 0 {
			line = v.Line
		}
		return fmt.Errorf("%d: the key %s, which YAML 1.1 reads as other text when it is not quoted, and the plugin does not say which key Spring Boot reads", line, core.Quote(k))
	}
	return nil
}
