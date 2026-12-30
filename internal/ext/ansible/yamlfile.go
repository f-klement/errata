package ansible

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// yamlDoc is a YAML file as Ansible's loader reads it: its one document,
// nil for a file that holds none, and what ParseNoted noted of each node.
type yamlDoc struct {
	file  string
	root  *core.Node
	notes map[*core.Node]note
}

// vaultHeader starts a file ansible-vault encrypted whole.
var vaultHeader = []byte("$ANSIBLE_VAULT")

// errVault is the error of a file ansible-vault encrypted whole, whose
// values errata never decrypts.
var errVault = errors.New("is encrypted with ansible-vault, and errata never decrypts it, so what it sets is unknown")

// docStart is a line that starts a document of its own: --- and nothing
// but white space or a comment after it.
var docStart = regexp.MustCompile(`(?m)^---(?:[ \t].*)?\r?$`)

// errMoreDocuments is the error of a file of more than one YAML document,
// which Ansible's loader refuses as it refuses a file that does not parse.
var errMoreDocuments = errors.New("holds more than one YAML document, which Ansible's loader refuses")

// parseYAML reads f as one YAML document, as the loader who names reads
// it, which takes the tags takes reports. A file encrypted whole, a file
// of more than one document, which the loader refuses where errata's
// reader would skip an empty one, a file errata's reader refuses (a
// repeated key among them, whose last value Ansible takes), and a file
// with a tag the loader refuses (foreignTag) are errors.
func parseYAML(f wire.File, takes func(string) bool, who string) (*yamlDoc, error) {
	if bytes.HasPrefix(f.Data, vaultHeader) {
		return nil, errVault
	}
	if moreDocuments(f.Data) {
		return nil, errMoreDocuments
	}
	d := &yamlDoc{file: f.Path, notes: map[*core.Node]note{}}
	docs, _, err := yaml.ParseNoted(f.Data, 0, func(n *core.Node, tag string, plain bool) { d.notes[n] = note{tag: tag, plain: plain} })
	if err != nil {
		return nil, err
	}
	if err := foreignTag(f.Data, takes, who); err != nil {
		return nil, err
	}
	if len(docs) == 1 {
		d.root = docs[0]
	}
	return d, nil
}

// loaderWho names Ansible's DataLoader in a tagError.
const loaderWho = "Ansible's loader"

// errUnreadJSON is the error of a file Python's json module reads, which
// Ansible's loader then takes as JSON, and errata cannot read as Ansible
// does.
var errUnreadJSON = errors.New("is JSON, which Ansible's loader reads with Python's json module")

// loadFile reads f as Ansible's DataLoader reads an inventory or a vars
// file (from_yaml): as JSON when Python's json.loads takes the text, else
// as YAML. errata's YAML reader reads a JSON file's structure and strings
// as json.loads does, or refuses it, as it refuses \/ and an escaped
// surrogate; a bare value of it is a JSON number, true, false or null,
// which jsonLiteral types. A mapping with the key __ansible_unsafe or
// __ansible_vault, which Ansible's JSON decoder turns into a value of its
// own, is refused.
func loadFile(f wire.File) (*yamlDoc, error) {
	if !pyJSON(f.Data) {
		return parseYAML(f, inventoryTag, loaderWho)
	}
	d, err := parseYAML(f, inventoryTag, loaderWho)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w, and errata's YAML reader refuses it: %w", errUnreadJSON, err)
	case d.root != nil && ansibleTagged(d.root):
		return nil, fmt.Errorf("%w, whose decoder turns a mapping with the key __ansible_unsafe or __ansible_vault into a value errata does not read", errUnreadJSON)
	}
	for n, nt := range d.notes {
		nt.json = true
		d.notes[n] = nt
	}
	return d, nil
}

// ansibleTagged reports whether n or a node inside it is a mapping with
// a key Ansible's JSON decoder reads as a tagged value.
func ansibleTagged(n *core.Node) bool {
	for i, k := range n.Keys {
		if k == "__ansible_unsafe" || k == "__ansible_vault" || ansibleTagged(n.Vals[i]) {
			return true
		}
	}
	return slices.ContainsFunc(n.Items, ansibleTagged)
}

// pyJSON reports whether Python's json.loads takes data as Ansible's
// loader hands it over: JSON, with the bare values NaN, Infinity and
// -Infinity it reads too, and a byte that is no UTF-8 decoded to a
// character of its own (surrogateescape), which a string may hold.
func pyJSON(data []byte) bool {
	data = bytes.ToValidUTF8(data, []byte("?"))
	if json.Valid(data) {
		return true
	}
	var b bytes.Buffer
	inString := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case inString && c == '\\' && i+1 < len(data):
			b.WriteByte(c)
			i++
			c = data[i]
		case c == '"':
			inString = !inString
		case !inString:
			if n := pyConstant(data[i:]); n > 0 {
				b.WriteString(" 0 ")
				i += n - 1
				continue
			}
		}
		b.WriteByte(c)
	}
	return json.Valid(b.Bytes())
}

// pyConstant is the length of the NaN, Infinity or -Infinity data starts
// with, or 0. Each stands as " 0 " for the check, so that no constant
// joins a number before or after it.
func pyConstant(data []byte) int {
	for _, w := range []string{"NaN", "Infinity", "-Infinity"} {
		if bytes.HasPrefix(data, []byte(w)) {
			return len(w)
		}
	}
	return 0
}

// moreDocuments reports whether data starts a document after a line that
// holds content: a --- line after the first line that is not blank, a
// comment, a directive or a --- line itself.
func moreDocuments(data []byte) bool {
	starts := docStart.FindAllIndex(data, -1)
	if len(starts) == 0 {
		return false
	}
	before := data[:starts[len(starts)-1][0]]
	for line := range bytes.Lines(before) {
		t := bytes.TrimSpace(line)
		if len(t) > 0 && t[0] != '#' && t[0] != '%' && !docStart.Match(bytes.TrimRight(line, "\r\n")) {
			return true
		}
	}
	return false
}

// value is the value n holds, as a layer of the document sets it.
func (d *yamlDoc) value(n *core.Node) value {
	line := n.Line
	if line == 0 {
		line = n.LineOfKey()
	}
	if n.Shape != core.Scalar {
		return value{file: d.file, line: line, notLiteral: true}
	}
	return value{text: n.Text, file: d.file, line: line, notLiteral: !scalarLiteral(n, d.notes[n]), scalar: true}
}

// str reports whether n is a scalar Ansible reads as a string.
func (d *yamlDoc) str(n *core.Node) bool {
	return n != nil && n.Shape == core.Scalar && isString(n, d.notes[n])
}

// null reports whether n is a null, as Ansible reads it: an empty plain
// scalar, ~ or null with no tag, or none at all.
func (d *yamlDoc) null(n *core.Node) bool {
	if n == nil {
		return true
	}
	nt := d.notes[n]
	return n.Shape == core.Scalar && nt.plain && (nt.tag == "" || nt.tag == "!!null") && typeOf(n.Text) == pyNull
}

// truthy reports whether Python reads the value n holds as true: a
// non-empty mapping, list or string, a number other than zero, and true.
// A scalar under a tag errata does not know is unknown, and so true.
func (d *yamlDoc) truthy(n *core.Node) bool {
	switch {
	case d.null(n):
		return false
	case n.Shape != core.Scalar:
		return len(n.Keys)+len(n.Items) > 0
	case d.str(n):
		return n.Text != ""
	}
	return !falsy[n.Text]
}

// falsy are the plain scalars YAML 1.1 reads as false or as a zero.
var falsy = map[string]bool{"no": true, "No": true, "NO": true, "false": true, "False": true, "FALSE": true, "off": true, "Off": true, "OFF": true, "0": true, "0.0": true, "-0": true, "+0": true, "0.": true, "-0.0": true}

// keyTyped reports whether YAML 1.1 may type the key k as no string, as it
// types the key 1 or yes when it is plain: errata's reader keeps a key's
// text and not whether it was quoted.
func keyTyped(k string) bool { return typeOf(k) != pyStr }

// where names line of the document for a message.
func (d *yamlDoc) where(line int) string { return fmt.Sprintf("%s:%d", d.file, line) }
