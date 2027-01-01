package gradle

import (
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values the spec selects in the request's first file, a
// script or a catalog, reading the files and the directories the search
// sent beside it, or the error that stops the read: a file errata cannot
// read as Gradle reads it, or more values or text than a reply may hold.
func (s spec) read(req wire.ExtractRequest) ([]wire.Value, error) {
	f, maxBytes := req.Files[0], req.MaxBytes
	x, err := sent.Request(req)
	if err != nil {
		return nil, err
	}
	isCatalog := strings.HasSuffix(f.Path, ".toml")
	dsl := gradlescan.DSLOf(f.Path)
	if !isCatalog && dsl == 0 {
		return nil, fmt.Errorf("%s: gradle reads a build or settings script, .gradle or .gradle.kts, or a version catalog, .toml", f.Path)
	}
	sel, err := s.classify(isCatalog)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	o := &out{s: s, maxBytes: maxBytes}
	if isCatalog {
		err = o.catalog(sel, f)
	} else {
		b := newBuild(x, path.Dir(path.Clean(f.Path)))
		err = o.script(sel, f, dsl, b)
	}
	if err != nil {
		return nil, err
	}
	return o.values, nil
}

// out gathers the values of a read, within a reply's bounds.
type out struct {
	s        spec
	maxBytes int64
	text     int64
	values   []wire.Value
}

// add appends v, not literal when sure is false, unless the values or
// their text pass a reply's bounds.
func (o *out) add(v val, sure bool) error {
	if len(o.values) == wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow path or where", v.file, v.line, wire.MaxValues)
	}
	cond := o.s.condition()
	// errata counts each value's key and condition toward max_bytes too.
	size := len(v.s) + len(o.s.path)
	if cond != nil {
		size += len(*cond)
	}
	if o.text += int64(size); o.text > o.maxBytes {
		return fmt.Errorf("%s:%d: the values' text passes the request's max_bytes, the most errata takes of a reply's values in all; narrow path or where, or raise max_bytes", v.file, v.line)
	}
	text, key := v.s, o.s.path
	o.values = append(o.values, wire.Value{Text: &text, File: v.file, Line: v.line, NotLiteral: !v.lit || !sure, Key: &key, Condition: cond})
	return nil
}

// pick adds the field sel reads of co, when co passes where. A field co
// does not declare adds nothing; co nil, a notation errata cannot read,
// adds unknown as the value of any field it is asked for.
func (o *out) pick(sel selector, co coords, unknown val, sure bool) error {
	if co == nil {
		return o.add(unknown, false)
	}
	for _, kv := range o.s.where {
		f, ok := co[kv.Key]
		if !ok || f.lit && f.s != kv.Value {
			return nil
		}
		sure = sure && f.lit
	}
	if v, ok := co[sel.field]; ok {
		return o.add(v, sure)
	}
	return nil
}

// catalog adds the values sel selects in the catalog f.
func (o *out) catalog(sel selector, f wire.File) error {
	c, err := parseCatalog(f.Path, f.Data)
	if err != nil {
		return err
	}
	table := map[selKind]string{selVersions: "versions", selLibraries: "libraries", selCatalogPlugins: "plugins"}[sel.kind]
	byName := c.tables[table]
	for _, key := range c.order[table] {
		e := byName[accessor(key)]
		if sel.name != nil && accessor(*sel.name) != accessor(key) {
			continue
		}
		var err error
		switch sel.kind {
		case selVersions:
			err = o.add(c.written(e.node), true)
		case selLibraries:
			err = o.pick(sel, c.libraryOf(e.node), val{}, true)
		default:
			err = o.pick(sel, c.pluginOf(e.node), val{}, true)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
