package terraform

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// tree is the files of one request as the spec's directory holds them.
// The spec's searches name every file the tools read there, so a name the
// request lacks is a file the directory lacks (ADR 0030).
type tree struct {
	s     spec
	files *sent.Files
	names []string // the names directly in the directory, sorted by their bytes
	under []string // every path below the directory, relative to it
}

// index is the request's files under s's directory. errata sends each
// file once under its clean name, so two names that clean to one are a
// request it would not send.
func index(s spec, files []wire.File) (*tree, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, err
	}
	t := &tree{s: s, files: x}
	prefix := ""
	if s.dir != "." {
		prefix = s.dir + "/"
	}
	for _, n := range x.Names() {
		rel, ok := strings.CutPrefix(n, prefix)
		if !ok {
			continue
		}
		t.under = append(t.under, rel)
		if !strings.Contains(rel, "/") {
			t.names = append(t.names, rel)
		}
	}
	slices.Sort(t.names)
	return t, nil
}

// file is the file name relative to the directory, and whether the
// request holds it.
func (t *tree) file(name string) (wire.File, bool) { return t.files.File(t.s.path(name)) }

// folded reports whether the directory holds a file whose path differs
// from name's in case alone. Terraform opens a tfvars file, a var file
// and the lock file by name, so on a file system that ignores case it
// opens that file in place of a name that is not there, and on one that
// does not it never does: errata cannot tell which the tool runs on, so
// what such a file could set is not literal.
func (t *tree) folded(name string) bool {
	return slices.ContainsFunc(t.under, func(rel string) bool { return rel != name && strings.EqualFold(rel, name) })
}

// moduleFiles are the files of the root module, primary and override,
// each in the order of their names, as the tool reads them: every .tf and
// .tf.json file whose name does not start with a dot, and for OpenTofu
// each .tofu and .tofu.json file too, in place of the .tf or .tf.json
// file of the same name. A directory with a .tofu file, which OpenTofu
// reads and Terraform does not, needs the entry to say which tool runs.
func (t *tree) moduleFiles() (primary, override []wire.File, err error) {
	tofu := t.s.tool == toolOpenTofu
	if t.s.tool == "" {
		if n := slices.IndexFunc(t.names, isTofu); n >= 0 {
			return nil, nil, fmt.Errorf("%s: OpenTofu reads it and Terraform does not; set tool to terraform or opentofu", t.s.path(t.names[n]))
		}
	}
	for _, n := range t.names {
		base, ok := configBase(n, tofu)
		if !ok || tofu && t.replaced(n) {
			continue
		}
		f, _ := t.file(n)
		if base == overrideStr || strings.HasSuffix(base, "_"+overrideStr) {
			override = append(override, f)
		} else {
			primary = append(primary, f)
		}
	}
	return primary, override, nil
}

// isTofu reports whether OpenTofu reads the file name as configuration
// and Terraform does not.
func isTofu(name string) bool {
	_, tofu := configBase(name, true)
	_, tf := configBase(name, false)
	return tofu && !tf
}

// configBase is name without its extension, and whether the tool reads
// it as configuration: a name that ends in .tf or .tf.json, or for
// OpenTofu in .tofu or .tofu.json too, and does not start with a dot,
// which Terraform takes for a hidden file and passes over.
func configBase(name string, tofu bool) (string, bool) {
	if strings.HasPrefix(name, ".") {
		return "", false
	}
	exts := []string{tfSuffix, tfJSON}
	if tofu {
		exts = append(exts, tofuSuffix, tofuJSON)
	}
	for _, ext := range exts {
		if base, ok := strings.CutSuffix(name, ext); ok {
			return base, true
		}
	}
	return "", false
}

// replaced reports whether OpenTofu passes over name, a .tf or .tf.json
// file, for the .tofu or .tofu.json file of the same name.
func (t *tree) replaced(name string) bool {
	if base, ok := strings.CutSuffix(name, tfJSON); ok {
		return t.has(base + tofuJSON)
	}
	if base, ok := strings.CutSuffix(name, tfSuffix); ok {
		return t.has(base + tofuSuffix)
	}
	return false
}

// has reports whether the directory holds the file name.
func (t *tree) has(name string) bool {
	_, ok := slices.BinarySearch(t.names, name)
	return ok
}

// autoFiles are the names of the *.auto.tfvars and *.auto.tfvars.json
// files of the directory, in the order of their bytes, as Terraform reads
// its directory and loads them.
func (t *tree) autoFiles() []string {
	var out []string
	for _, n := range t.names {
		if strings.HasSuffix(n, autoSuffix) || strings.HasSuffix(n, autoJSON) {
			out = append(out, n)
		}
	}
	return out
}
