package jsdeps

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	ej "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/jsonc"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// reading is the values of one extract request, over its files in order,
// with the request's pnpm workspaces, each keyed by its directory. Its
// counts hold the values together to wire.MaxValues and max_bytes.
type reading struct {
	s          spec
	limit      int64
	workspaces map[string]*workspace
	out        []wire.Value
	bytes      int64
	declared   *core.Node // the workspaces of the bun.lock being read
	bunV0      bool       // whether that bun.lock is of lockfileVersion 0
}

// found is one value before the reply holds it: the text the file writes
// at its line, its key and its condition, "" for none.
type found struct {
	file       string
	line       int
	text       string
	notLiteral bool
	key, cond  string
}

// readers are the files the kind reads, by base name, each with its read.
var readers = map[string]func(r *reading, f wire.File) error{
	"package.json":        (*reading).packageJSON,
	"pnpm-workspace.yaml": (*reading).workspaceFile,
	"bun.lock":            (*reading).bunLock,
	"bun.lockb":           (*reading).bunLockb,
	"deno.json":           (*reading).denoJSON,
	"deno.jsonc":          (*reading).denoJSON,
	"deno.lock":           (*reading).denoLock,
}

// known lists the names of readers, for a message.
const known = "package.json, pnpm-workspace.yaml, bun.lock, deno.json, deno.jsonc and deno.lock"

// newReading is a reading of s over req's files, with every
// pnpm-workspace.yaml among them read first: a package.json before its
// workspace file in the files' order still names its catalogs.
func newReading(s spec, req wire.ExtractRequest) (*reading, error) {
	r := &reading{s: s, limit: req.MaxBytes, workspaces: map[string]*workspace{}, out: []wire.Value{}}
	for _, f := range req.Files {
		if path.Base(f.Path) != workspaceName {
			continue
		}
		w, err := readWorkspace(f, req.MaxBytes)
		if err != nil {
			return nil, err
		}
		r.workspaces[path.Dir(f.Path)] = w
	}
	return r, nil
}

// all adds the package's values in each file, in the files' order.
func (r *reading) all(files []wire.File) error {
	for _, f := range files {
		read, ok := readers[path.Base(f.Path)]
		if !ok {
			return fmt.Errorf("%s: %s reads %s, and not this file", f.Path, Name, known)
		}
		if err := read(r, f); err != nil {
			return err
		}
	}
	return nil
}

// add adds v to the reply, and refuses the values past wire.MaxValues or
// max_bytes in all, counted as errata counts them: the bytes of the text,
// the key and the condition.
func (r *reading) add(v found) error {
	w := wire.Value{File: v.file, Line: v.line, Text: &v.text, NotLiteral: v.notLiteral}
	size := int64(len(v.text) + len(v.key) + len(v.cond))
	if v.key != "" {
		w.Key = &v.key
	}
	if v.cond != "" {
		w.Condition = &v.cond
	}
	if len(r.out) == wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values of %s, the limit", v.file, v.line, wire.MaxValues, r.s.name)
	}
	if r.bytes += size; r.bytes > r.limit {
		return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; set max_bytes: higher", v.file, v.line, r.limit)
	}
	r.out = append(r.out, w)
	return nil
}

// tree is the JSON or JSONC document of f, after the node limit; a byte
// order mark at its start is dropped, as npm, Bun and Deno drop it. A file
// that does not parse is refused, naming its line.
func tree(f wire.File, limit int64, parse func([]byte) (*core.Node, error)) (*core.Node, error) {
	t, err := core.Source{File: f.Path, Limit: limit}.ParseManifest(f.Data, path.Base(f.Path), core.JSONFormat, parse, true)
	if err != nil {
		return nil, placed(f.Path, err)
	}
	return t, nil
}

// jsonTree and jsoncTree are tree with the json and the jsonc kind's
// parsers.
func jsonTree(f wire.File, limit int64) (*core.Node, error)  { return tree(f, limit, ej.Parse) }
func jsoncTree(f wire.File, limit int64) (*core.Node, error) { return tree(f, limit, jsonc.ParseJSONC) }

// placed is err of the file named file, written file:line: when err names
// a line as core.LineError does, file: before it otherwise.
func placed(file string, err error) error {
	msg := err.Error()
	if rest, ok := strings.CutPrefix(msg, "line "); ok {
		if n, after, ok := strings.Cut(rest, ": "); ok {
			if _, e := strconv.Atoi(n); e == nil {
				return fmt.Errorf("%s:%s: %s", file, n, after)
			}
		}
	}
	return fmt.Errorf("%s: %s", file, msg)
}

// fail is the refusal of node n of the file named file.
func fail(file string, n *core.Node, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", file, n.Line, fmt.Sprintf(format, args...))
}

// str is n's text when it is a string, false for any other node: a number,
// a bool, null, a YAML timestamp, a mapping or a list.
func str(n *core.Node) (string, bool) {
	if n.Shape != core.Scalar || n.Type != core.TypeString || n.Form == core.FormDateTime {
		return "", false
	}
	return n.Text, true
}

// kindOf names what n is, for a message, as the dependency extractor
// names it.
func kindOf(n *core.Node) string {
	switch {
	case n.Shape == core.Mapping:
		return "a mapping"
	case n.Shape == core.Sequence:
		return "a list"
	case n.Type == core.TypeNumber:
		return "a number"
	case n.Type == core.TypeBool:
		return "a boolean"
	case n.Form == core.FormDateTime:
		return "a date or a time"
	case n.Type == core.TypeString:
		return "a string"
	}
	return "null"
}

// governing is the workspace of a package whose package.json is in dir:
// the one in dir or the nearest directory above it, as pnpm finds its
// workspace's root; nil when the files hold none there.
func (r *reading) governing(dir string) *workspace {
	for _, d := range sent.Up(dir) {
		if w := r.workspaces[d]; w != nil {
			return w
		}
	}
	return nil
}
