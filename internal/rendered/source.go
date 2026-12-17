package rendered

import (
	"context"
	"fmt"

	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
	"github.com/f-klement/errata/internal/provider"
)

// Source is the render an entry of a plugin's kind reads in place of the
// files it names (provider.RenderSource).
type Source = provider.RenderSource

// Cloned is s with its settings copied, for errata list.
func Cloned(s Source) Source {
	s.Settings = cloned(s.Settings)
	return s
}

// Renders is a Source checked for an entry of the kind key whose files are
// the sources of its render.
type Renders struct {
	tree
	src Source
}

// CheckSource checks src for an entry of the kind key whose files w names,
// as Build checks an entry of rendered: it names a provider and a dir, and
// w names the files the render reads with files, never file. The plugin
// host is handed it (plugin.Set.RenderThrough), since it cannot import
// this package.
func CheckSource(key string, src Source, w core.Where) (provider.Rendering, error) {
	if err := sourceRefusal(key, src, w); err != nil {
		return nil, err
	}
	t, err := checkTree(key, src.Dir, w)
	if err != nil {
		return nil, err
	}
	return &Renders{tree: t, src: src}, nil
}

// sourceRefusal is why an entry of the kind key that renders src, and
// whose files w names, does not load, or nil.
func sourceRefusal(key string, src Source, w core.Where) error {
	switch {
	case src.Provider == "":
		return fmt.Errorf("%s: provider names no plugin; write the provider that renders, such as kubernetes", key)
	case src.Dir == "":
		return fmt.Errorf("%s: dir names no directory; write the chart's or the kustomization's directory", key)
	case w.File != "" || len(w.Files) == 0:
		return fmt.Errorf("%s: write files, the globs of every file the render reads, such as [%s/**]", key, src.Dir)
	}
	return nil
}

// Render reads the entry's files under root as an entry of rendered reads
// them (tree.read), renders them through p, the provider the source names,
// and returns the objects as files (asFiles), nil when the globs match no
// file. A provider that cannot render, a render that fails, objects that
// name a file the render was not given, and objects that hold more than
// max_bytes together are errors.
func (r *Renders) Render(ctx context.Context, root string, p provider.Provider) (provider.Rendered, error) {
	if p == nil {
		return nil, fmt.Errorf("%s: no provider %s was loaded", r.key, r.src.Provider)
	}
	files, err := r.read(ctx, root)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	objs, err := render(ctx, r.key, p, provider.Source{Dir: r.src.Dir, Files: files, Settings: ordered(r.src.Settings), MaxBytes: r.limit})
	if err != nil {
		return nil, err
	}
	out := &Rendered{byFile: map[string][]provider.Object{}}
	if out.files, err = asFiles(r.key, objs); err != nil {
		return nil, err
	}
	if err := r.within(out.files); err != nil {
		return nil, err
	}
	for _, o := range objs {
		out.byFile[o.File] = append(out.byFile[o.File], o)
	}
	if out.substitutes, err = gitopsres.Substitutes(ctx, root, extract.Parsers().YAML); err != nil {
		return nil, err
	}
	return out, nil
}

// within refuses files, the objects of a render as files, when they hold
// more than max_bytes together: the plugin is sent them with max_bytes as
// the bound on its files.
func (r *Renders) within(files []provider.File) error {
	var n int64
	for _, f := range files {
		n += int64(len(f.Data))
	}
	if n > r.limit {
		return fmt.Errorf("%s: the objects %s rendered from %s hold %d bytes as the files errata sends the plugin, more than max_bytes, %d; set max_bytes higher", r.key, r.src.Provider, r.src.Dir, n, r.limit)
	}
	return nil
}

// Rendered is what a render returned, as an entry of a plugin's kind reads
// it: files, its objects as the files errata sends the plugin, one for
// each file an object came from, in the order asFiles writes them.
type Rendered struct {
	files       []provider.File
	byFile      map[string][]provider.Object
	substitutes bool
}

// Files are the render's objects as the files errata sends the plugin.
func (r *Rendered) Files() []provider.File { return r.files }

// NotLiteral reports whether a value whose text is text, which the plugin
// read on line of file, one of Files, is not literal for what the render
// says of it: its object holds a value the provider cannot vouch for
// (provider.Object.Varies, at the object's grain: the plugin's value names
// no path of the object), or, in a
// repository where Flux substitutes, the text holds a variable Flux
// replaces and the object does not turn substitution off, as for a value
// of the rendered kind (placed). Object i of a file is on line 2i+2
// (documents); a value on no object's line, such as one of line 0, which
// holds for the file as a whole, is judged by every object of its file.
func (r *Rendered) NotLiteral(file string, line int, text string) bool {
	flux := r.substitutes && gitopsres.FluxVariable(text)
	for _, o := range onLine(r.byFile[file], line) {
		if o.Varies() || flux && !gitopsres.SubstitutionOffIn(o.Doc) {
			return true
		}
	}
	return false
}

// onLine is the object of objs, a file's, on line, or all of them when
// none is on it.
func onLine(objs []provider.Object, line int) []provider.Object {
	if i := line/2 - 1; line%2 == 0 && i >= 0 && i < len(objs) {
		return objs[i : i+1]
	}
	return objs
}
