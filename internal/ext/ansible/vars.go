package ansible

import (
	"errors"
	"fmt"
	"path"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/sent"
)

// The host_group_vars vars plugin of ansible-core 2.21: for a group or a
// host it reads group_vars/<name> or host_vars/<name> in a directory, the
// first of the name with no extension, .yml, .yaml and .json that is
// there. A directory of that name is read whole, which errata cannot
// list, so the entry's search refuses it before the plugin runs. A file
// that holds no document, or a value Python reads as false, sets nothing;
// any other file that is no mapping, and one that does not parse, fails
// the run.

// varsExts are the names the plugin tries after the name itself, in
// order.
var varsExts = []string{"", ".yml", ".yaml", ".json"}

// varsFile is a group_vars or host_vars file as a layer reads it: its
// variables, or opaque when ansible-vault encrypted it whole, so any of
// them may be set.
type varsFile struct {
	path   string
	vars   vars
	opaque bool
}

// varsReader finds and reads the vars files of a request, each once.
type varsReader struct {
	files *sent.Files
	read  map[string]*varsFile
}

// lookup is the vars file of the group or host name in dir/sub, nil when
// the request holds none: the first of varsExts there.
func (r *varsReader) lookup(dir, sub, name string) (*varsFile, error) {
	for _, ext := range varsExts {
		p := path.Join(dir, sub, name+ext)
		if _, ok := r.files.File(p); ok {
			return r.load(p)
		}
	}
	return nil, nil
}

// load is the vars file at p, read once.
func (r *varsReader) load(p string) (*varsFile, error) {
	if vf := r.read[p]; vf != nil {
		return vf, nil
	}
	f, _ := r.files.File(p)
	vf := &varsFile{path: f.Path, vars: newVars()}
	d, err := loadFile(f)
	switch {
	case errors.Is(err, errVault):
		vf.opaque = true
	case err != nil:
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	default:
		if err := vf.fill(d); err != nil {
			return nil, err
		}
	}
	r.read[p] = vf
	return vf, nil
}

// fill reads d's variables into vf: none for a document Python reads as
// false, and an error for any other that is no mapping.
func (vf *varsFile) fill(d *yamlDoc) error {
	root := d.root
	if root == nil || !d.truthy(root) {
		return nil
	}
	if root.Shape != core.Mapping {
		return fmt.Errorf("%s: holds no mapping of variables, which ansible refuses", d.where(root.Line))
	}
	for i, k := range root.Keys {
		n := root.Vals[i]
		if keyTyped(k) {
			vf.vars.typed[k] = d.where(n.LineOfKey())
			continue
		}
		vf.vars.byName[k] = d.value(n)
	}
	return nil
}

// layer is one place a host's variable may come from, in Ansible's order
// of precedence: the inventory's own variables of a group or host, or a
// vars file.
type layer struct {
	what   string // the row of the precedence table and its group or host, for a message
	vars   vars
	opaque string // a file ansible-vault encrypted whole, which may set anything; "" for none
}

// find is the value of name in the layers, the last of them that sets it
// winning; an error when a layer above the winner may set it too (an
// encrypted file, or a key errata cannot tell from the string of its
// text), or the winner is no scalar; and found false when none sets it.
func find(layers []layer, name string) (v value, found bool, err error) {
	for i := len(layers) - 1; i >= 0; i-- {
		l := layers[i]
		if l.opaque != "" {
			return value{}, false, fmt.Errorf("%s, %s, is encrypted with ansible-vault, so it may set %s, and errata never decrypts it", l.opaque, l.what, strconv.Quote(name))
		}
		if where, ok := l.vars.typed[name]; ok {
			return value{}, false, fmt.Errorf("%s: %s writes the key %s, which YAML 1.1 reads as a string only when it is quoted, and errata cannot tell whether it is", where, l.what, strconv.Quote(name))
		}
		if v, ok := l.vars.byName[name]; ok {
			if !v.scalar {
				return value{}, false, fmt.Errorf("%s:%d: %s sets %s to a mapping or a list, and the kind reads a scalar", v.file, v.line, l.what, strconv.Quote(name))
			}
			return v, true, nil
		}
	}
	return value{}, false, nil
}
