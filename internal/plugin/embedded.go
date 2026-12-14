package plugin

import (
	"context"
	"fmt"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// StringReader is the reader of an embedded step whose format is the kind
// of a plugin (ADR 0040): spec is the step, every key but format, decoded
// by that kind and sent in its build request. The step's strings reach the
// plugin as the files of one extract request, so the step takes none of
// errata's keys of an entry, file, files, max_bytes and render, since the
// strings are its files and the outer entry's max_bytes bounds them. A
// plugin that reads one file (where: file), that searches the repository
// for its tool's files, or whose entry reads other extractors' values is
// refused, since a step sends several strings, no repository and no
// values. A spec the plugin refused is refused; an entry whose plugin
// errata cannot run, or whose build failed, gives a reader that returns
// why, so the rule is unknown, as for an entry of the plugin's kind.
func StringReader(spec any) (core.StringReader, error) {
	s := spec.(*Spec)
	key := s.plugin.pin.Name
	switch {
	case !s.res.done && s.plugin.noKind == nil:
		return nil, fmt.Errorf("%s: the step was not sent to its plugin in a build request", key)
	case s.res.refused != nil:
		return nil, s.res.refused
	}
	if x, ok := s.cannotRun(); ok {
		return stringReader{s: s, cannot: x.(unusable).err}, nil
	}
	if err := s.stepRefusal(); err != nil {
		return nil, err
	}
	return stringReader{s: s}, nil
}

// stepRefusal is why s, an embedded step's entry the plugin built, cannot
// be read as a step, or nil.
func (s *Spec) stepRefusal() error {
	p := s.plugin
	switch {
	case s.where.File != "" || s.where.Files != nil || s.where.MaxBytes != 0 || s.render != nil:
		return fmt.Errorf("%s: an embedded step sends the strings as the plugin's files, under the outer entry's max_bytes, so it takes no file, files, max_bytes or %s; leave them out", p.pin.Name, wire.RenderField)
	case p.desc.Where != wire.WhereFiles:
		return fmt.Errorf("%s: plugin %s reads one file (where: file), and an embedded step sends it every string the step before it selects, each a file; only a plugin that reads a set of files (where: files) can read a step", p.pin.Name, p.exe.label)
	case len(s.res.searches) > 0:
		return fmt.Errorf("%s: plugin %s searches the repository for its tool's files, and an embedded step sends it only the strings; a step cannot name this entry", p.pin.Name, p.exe.label)
	case len(s.res.desc.Reads) > 0:
		return fmt.Errorf("%s: plugin %s reads the values of other extractors for this entry, and an embedded step sends it none; a step cannot name this entry", p.pin.Name, p.exe.label)
	}
	return nil
}

// stringReader reads an embedded step's strings with the plugin of s, or
// returns cannot, why errata cannot run it.
type stringReader struct {
	s      *Spec
	cannot error
}

// Describe is what the plugin's values are: its build reply's description
// of the step's entry, or for an entry errata could not build, flat values
// that may be not literal.
func (r stringReader) Describe() check.Description {
	d := r.s.describe()
	d.ReadsAny, d.MaxBytes = false, 0
	return d
}

// ReadStrings sends files in one extract request held to maxBytes, as an
// entry's own files are sent, and returns the values of the reply, checked
// as an entry's are: each in one of files, at one of its lines, and not
// literal only where the description allows. The plugin's error and an
// exit or a reply errata refuses make the rule unknown; no_value is
// check.NoValue, which allow_empty decides.
func (r stringReader) ReadStrings(ctx context.Context, files []core.StringFile, maxBytes int64) ([]check.Value, error) {
	if r.cannot != nil {
		return nil, r.cannot
	}
	x := &extractor{s: r.s, limit: maxBytes}
	sent := make([]wire.File, len(files))
	for i, f := range files {
		sent[i] = wire.File{Path: f.Path, Data: f.Data}
	}
	req := wire.ExtractRequest{Protocol: r.s.plugin.desc.Protocol, Op: wire.OpExtract, Spec: object(r.s.res.fields), Files: sent, Values: map[string][]wire.Value{}, MaxBytes: maxBytes}
	out, stderr, err := r.s.plugin.exe.run(ctx, req, limits{timeout: extractTimeout, stdout: x.stdoutBound(sent)})
	if err != nil {
		return nil, err
	}
	return x.answer(out, stderr, sent)
}
