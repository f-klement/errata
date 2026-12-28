package rustframework

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/extract/core"
	ej "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/jsonc"
	"github.com/f-klement/errata/internal/extract/toml"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// format is a syntax a framework's file is written in, read by errata's
// own reader of it.
type format uint8

const (
	formatTOML format = iota
	formatJSON
	formatJSON5
	formatYAML
)

// formatOf is the format a framework reads the file name in: its
// extension, as Trunk and Tauri choose, with tauri.conf.json read as JSON5,
// which Tauri tries before JSON and which reads every JSON file alike.
func formatOf(name string) format {
	switch path.Ext(name) {
	case ".json":
		if strings.HasPrefix(path.Base(name), "tauri.") {
			return formatJSON5
		}
		return formatJSON
	case ".json5":
		return formatJSON5
	case ".yaml":
		return formatYAML
	}
	return formatTOML
}

// parse is f read in its format as a node, or an error naming f.
func parse(f wire.File) (*node, error) {
	root, err := read(formatOf(f.Path), f.Data)
	if err == nil && formatOf(f.Path) != formatTOML && formatOf(f.Path) != formatYAML {
		err = finite(root)
	}
	if err == nil && formatOf(f.Path) == formatJSON5 {
		nonFiniteNull(root)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	return fromCore(f.Path, root), nil
}

// read is data parsed by errata's reader of its format.
func read(form format, data []byte) (*core.Node, error) {
	switch form {
	case formatJSON:
		return ej.Parse(data)
	case formatJSON5:
		return jsonc.ParseJSON5(data)
	case formatYAML:
		return parseYAML(data)
	case formatTOML:
	}
	return toml.Parse(data)
}

// nonFiniteNull turns each Infinity and NaN of a JSON5 file into a null:
// json5 reads them as floats, and the serde_json value Tauri parses into
// holds no such float and keeps a null, so a platform's file that writes
// one removes its key as a null does.
func nonFiniteNull(n *core.Node) {
	if n.Type == core.TypeNumber && strings.ContainsAny(n.Text, "IN") {
		*n = core.Node{Shape: n.Shape, Type: core.TypeNull, Text: "null", Line: n.Line}
	}
	for _, item := range n.Items {
		nonFiniteNull(item)
	}
	for _, k := range n.Keys {
		nonFiniteNull(n.Field[k])
	}
}

// finite refuses a number of n beyond the range of a 64-bit float, such as
// 1e400, which serde_json and json5, Tauri's and Trunk's readers of JSON,
// refuse where errata's reader keeps its text.
func finite(n *core.Node) error {
	if n.Type == core.TypeNumber {
		if _, err := strconv.ParseFloat(n.Text, 64); errors.Is(err, strconv.ErrRange) {
			return fmt.Errorf("line %d: %s is beyond the range of a 64-bit float, and serde_json and json5 refuse it", n.Line, n.Text)
		}
	}
	for _, item := range n.Items {
		if err := finite(item); err != nil {
			return err
		}
	}
	for _, k := range n.Keys {
		if err := finite(n.Field[k]); err != nil {
			return err
		}
	}
	return nil
}

// parseYAML is the one document of a YAML file. serde_yaml, which Trunk
// reads YAML with, refuses a file of more documents or of none, and reads
// a merge key << as a key of its own where errata's reader merges it, so a
// file that writes one is refused. A << elsewhere, in a comment, a string
// or a quoted key, is no merge key.
func parseYAML(data []byte) (*core.Node, error) {
	docs, err := yaml.Parse(data)
	if err != nil {
		return nil, err
	}
	if len(docs) != 1 {
		return nil, fmt.Errorf("the file holds %d documents, and serde_yaml, Trunk's reader, reads a file of exactly one", len(docs))
	}
	if line := mergeKeyLine(data); line > 0 {
		return nil, fmt.Errorf("line %d: a merge key <<, which errata's reader merges and serde_yaml, Trunk's, reads as a key of its own", line)
	}
	return docs[0], nil
}

// mergeKeyLine is the line of the first merge key in data, a YAML file of
// one document that parses, or 0 for none. A merge key is a plain << key,
// as errata's YAML reader tells one (isMerge in internal/extract/yaml).
func mergeKeyLine(data []byte) int {
	if !bytes.Contains(data, []byte("<<")) {
		return 0
	}
	var doc yamlv3.Node
	if yamlv3.Unmarshal(data, &doc) != nil {
		return 0
	}
	stack := []*yamlv3.Node{&doc}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if line := mergeKeyOf(n); line > 0 {
			return line
		}
		stack = append(stack, n.Content...)
	}
	return 0
}

// mergeKeyOf is the line of n's merge key, when n is a mapping that has
// one, or 0.
func mergeKeyOf(n *yamlv3.Node) int {
	if n.Kind != yamlv3.MappingNode {
		return 0
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i]; k.Kind == yamlv3.ScalarNode && k.Value == "<<" && (k.Tag == "" || k.Tag == "!" || k.Tag == "!!merge") {
			return k.Line
		}
	}
	return 0
}

// first is the first of names in dir that the request holds, or false
// when it holds none.
func first(x *sent.Files, dir string, names []string) (wire.File, bool) {
	for _, n := range names {
		if f, ok := x.File(path.Join(dir, n)); ok {
			return f, true
		}
	}
	return wire.File{}, false
}
