package devloop

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read adds what s selects in f, one of the request's files all, to out:
// a Tiltfile through the Starlark reader, a skaffold.yaml or a
// devspace.yaml through its tool's effective configuration. A file whose
// tool the spec cannot read is an error.
func (s spec) read(f wire.File, all []wire.File, out *output) error {
	tool, err := s.toolOf(f.Path)
	if err != nil {
		return err
	}
	if err := s.fits(tool, f.Path); err != nil {
		return err
	}
	if tool == tilt {
		return s.readTilt(f, all, out)
	}
	docs, err := s.effective(tool, f)
	if err != nil {
		return err
	}
	return s.readDocs(tool, f, docs, out)
}

// fits refuses a spec that cannot read the file name of tool: a key,
// profiles or a profiles list for a Tiltfile, and a call for a YAML file.
func (s spec) fits(tool, name string) error {
	switch {
	case tool == tilt && s.keyText != "":
		return fmt.Errorf("%s is a Tiltfile, which has no key path; read it with call and arg", name)
	case tool == tilt && s.profiles != nil:
		return fmt.Errorf("%s is a Tiltfile, which has no profiles", name)
	case tool == tilt && s.list == listProfiles:
		return fmt.Errorf("%s is a Tiltfile, which has no profiles to list", name)
	case tool != tilt && s.call != "":
		return fmt.Errorf("%s is a %s file; call reads a Tiltfile, read this one with key", name, tool)
	}
	return nil
}

// toolOf is the tool whose file name is: the spec's tool when it names
// one, else the tool its name says. Skaffold's file is skaffold.yaml, or
// any name that starts with skaffold and ends in .yaml or .yml; DevSpace's
// likewise with devspace; Tilt's is Tiltfile, a name that starts with
// Tiltfile. or ends with .Tiltfile or .tiltfile, and a .star file, which a
// Tiltfile loads.
func (s spec) toolOf(name string) (string, error) {
	if s.tool != "" {
		return s.tool, nil
	}
	base := path.Base(name)
	yamlExt := strings.HasSuffix(base, ".yaml") || strings.HasSuffix(base, ".yml")
	switch {
	case yamlExt && strings.HasPrefix(base, skaffold):
		return skaffold, nil
	case yamlExt && strings.HasPrefix(base, devspace):
		return devspace, nil
	case tiltName(base):
		return tilt, nil
	}
	return "", fmt.Errorf("%s: no Skaffold, DevSpace or Tilt file by its name; name its tool with tool", name)
}

// tiltName reports whether base is the name of a Tiltfile, or of a .star
// file a Tiltfile loads.
func tiltName(base string) bool {
	return base == "Tiltfile" || strings.HasPrefix(base, "Tiltfile.") || strings.HasSuffix(base, ".Tiltfile") ||
		strings.HasSuffix(base, ".tiltfile") || strings.HasSuffix(base, ".star")
}

// effective is the documents of a YAML tool's file f as its tool holds
// them once the spec's profiles are applied, each node at the line of f it
// came from. A value the plugin cannot say the tool holds as written is
// marked not literal there.
func (s spec) effective(tool string, f wire.File) ([]*core.Node, error) {
	if tool == skaffold {
		return skaffoldConfigs(f, s.profiles, s.list == listProfiles)
	}
	return devspaceConfig(f, s.profiles, s.list == listProfiles)
}

// listPaths are the paths, by tool, list reads in each document.
var listPaths = map[string]map[string]string{
	skaffold: {listImages: "build.artifacts[*].image", listProfiles: "profiles[*].name"},
	devspace: {listImages: "images[*].image", listProfiles: "profiles[*].name"},
}

// readDocs adds what s selects in docs, the documents of f, a file of
// tool: the key, or the path list reads.
func (s spec) readDocs(tool string, f wire.File, docs []*core.Node, out *output) error {
	p := s.key
	if s.list != "" {
		p, _ = core.CheckPath(Name, listPaths[tool][s.list])
	}
	src := core.Source{File: f.Path, Limit: out.limit}
	spent := &core.Spent{}
	vs, err := src.EmbeddedValues(p, core.Embedding{}, core.Reading{Last: core.LastLine(f.Data)}, spent, docs...)
	if err != nil {
		return spent.SharedAliases(err)
	}
	for i := range vs {
		vs[i].NotLiteral = vs[i].NotLiteral || computes(tool, vs[i].Text)
	}
	return out.addAll(vs, "")
}

// computes reports whether a tool reads text as more than the string it
// is: Skaffold expands a Go template in the fields it templates, and
// DevSpace a variable, a $ before a name in braces, or a command,
// wherever it stands.
func computes(tool, text string) bool {
	if tool == skaffold {
		return strings.Contains(text, "{{")
	}
	return strings.Contains(text, "$")
}

// nothing says why the spec selects nothing in files.
func (s spec) nothing(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path + " gives no value of " + s.what()
	}
	return "the " + strconv.Itoa(len(files)) + " files give no value of " + s.what()
}

// output is the values of one reply, held together to wire.MaxValues and
// max_bytes as errata counts them: each value, and the bytes of its text,
// key and condition.
type output struct {
	limit  int64
	values []wire.Value
	bytes  int64
}

// addAll adds each of vs, each with condition when it is not empty.
func (o *output) addAll(vs []check.Value, condition string) error {
	for _, v := range vs {
		w := wire.Value{File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral}
		if v.HasKey || v.Key != "" {
			key := v.Key
			w.Key = &key
		}
		if err := o.add(w, v.Text, condition); err != nil {
			return err
		}
	}
	return nil
}

// add adds w with text and, when it is not empty, condition, or refuses
// the value past wire.MaxValues or max_bytes in all.
func (o *output) add(w wire.Value, text, condition string) error {
	w.Text = &text
	size := int64(len(text))
	if w.Key != nil {
		size += int64(len(*w.Key))
	}
	if condition != "" {
		w.Condition = &condition
		size += int64(len(condition))
	}
	if len(o.values) >= wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the entry or the files", w.File, w.Line, wire.MaxValues)
	}
	if o.bytes += size; o.bytes > o.limit {
		return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; narrow the entry or the files, or set max_bytes: higher", w.File, w.Line, o.limit)
	}
	o.values = append(o.values, w)
	return nil
}
