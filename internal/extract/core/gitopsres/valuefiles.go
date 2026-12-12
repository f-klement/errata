package gitopsres

import (
	"net/url"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// valueFiles reads each entry of helm.valueFiles of each source of the
// Application whose spec is at at, with the path Argo CD reads it at
// (source.valueFile). An Application synced from a source hydrator is an
// error, as sourceKey gives, and so is a spec.sources whose sources write
// one ref twice, which Argo CD refuses (GetRefSources in util/argo).
func valueFiles(at string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		srcs, hydrator, err := sources(obj, at)
		switch {
		case err != nil:
			return nil, err
		case hydrator != nil:
			return nil, core.LineError(hydrator.Line, "%s.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read", at)
		}
		refs, err := refSources(srcs, at)
		if err != nil {
			return nil, err
		}
		var out []Hit
		for _, s := range srcs {
			entries, err := list(nil, s.node, s.at, "helm.valueFiles")
			if err != nil {
				return nil, err
			}
			for _, h := range entries {
				out = append(out, s.valueFile(h, refs))
			}
		}
		return out, nil
	}
}

// refSources are the sources of spec.sources that write a ref, by the
// name a value file writes it as, $ and the ref. Argo CD builds them from
// spec.sources alone (GetRefSources), so spec.source gives none. A ref
// the file only computes is left out, so two sources that compute theirs
// alike are not refused as sharing one: the program that fills them may
// give each its own. A value file that names such a ref keeps its $, and
// is not literal.
func refSources(srcs []source, at string) (map[string]source, error) {
	refs := map[string]source{}
	for _, s := range srcs {
		r := member(s.node, "ref")
		if s.at == at+".source" || r == nil || r.Shape != core.Scalar || !filled(r) || Computed(r.Text) {
			continue
		}
		if _, twice := refs["$"+r.Text]; twice {
			return nil, core.LineError(r.Line, "%s.ref %s is the ref of another source too, and Argo CD refuses sources that share a ref", s.at, core.Quote(r.Text))
		}
		refs["$"+r.Text] = s
	}
	return refs, nil
}

// valueFile is h, an entry of s's helm.valueFiles, with the path Argo CD
// v3 reads it at (valueFileResolver.resolveRawPath in
// reposerver/repository): an entry $name/rest, whose $name is the ref of
// a source (refs), is rest from the top of that source's repository,
// whatever its path (resolveRefValueFile). Any other entry is read as
// pathutil.ResolveValueFilePathOrUrl reads it, relative to s's path, or
// from the top of s's repository when it starts with /. It is not literal
// (Hit.NotLiteral) when it is no path of a git repository errata can
// name: a URL, one holding a $ that Argo CD's env substitution may
// replace, an empty one, and one in a source errata cannot place
// (source.repository).
func (s source) valueFile(h Hit, refs map[string]source) Hit {
	text := h.Node.Text
	if name, rest, _ := strings.Cut(text, "/"); strings.HasPrefix(text, "$") {
		if ref, ok := refs[name]; ok {
			return ref.repository(h, "/"+rest)
		}
	}
	if remote(text) {
		h.NotLiteral, h.Why = true, urlWhy
		return h
	}
	if text == "" {
		h.NotLiteral = true
		return h
	}
	return s.repository(h, text)
}

// The causes of a value file errata cannot place, though the file writes
// it (Hit.Why).
const (
	urlWhy   = "it is a URL, and errata looks at nothing outside the repository"
	chartWhy = "the source it is read from names a chart, whose files Argo CD reads from the chart it pulls, and errata looks at nothing outside the repository"
)

// remote reports whether a value file is a URL, as
// ResolveValueFilePathOrUrl tells one: net/url parses it with a scheme.
// Argo CD fetches it, or refuses its scheme, and reads no file of a
// repository either way.
func remote(text string) bool {
	u, err := url.Parse(text)
	return err == nil && u.Scheme != ""
}

// repository is h with the repository of s and p's path from that
// repository's top (within), or h not literal where errata cannot place
// it: s names a chart, so p is in the chart Argo CD pulls; s's repoURL is
// not written, or computed; p holds a $; or p comes to the top itself,
// which Argo CD refuses as a value file. A path that climbs above the top
// keeps its ../, which a reader of the repository reads as leaving it.
func (s source) repository(h Hit, p string) Hit {
	if text(s.node, "chart") != "" {
		h.NotLiteral, h.Why = true, chartWhy
		return h
	}
	repo := member(s.node, "repoURL")
	full, ok := s.within(p)
	if !ok || !placed(repo) || strings.Contains(p, "$") || full == "." {
		h.NotLiteral = true
		return h
	}
	h.Repository, h.Path = repo.Text, full
	return h
}

// within is p's path from the top of s's repository: with a leading /,
// from the top, and otherwise from s's path, where Argo CD reads a
// relative value file (apppathutil.Path). It is not ok when p is
// relative and s's path is computed, or absolute, which Argo CD refuses.
// An empty path is the top, as filepath.Join reads it.
func (s source) within(p string) (string, bool) {
	if strings.HasPrefix(p, "/") {
		return path.Clean(strings.TrimLeft(p, "/")), true
	}
	dir := member(s.node, "path")
	if !present(dir) {
		return path.Clean(p), true
	}
	if dir.Shape != core.Scalar || dir.NotLiteral || Computed(dir.Text) || path.IsAbs(dir.Text) {
		return "", false
	}
	return path.Clean(path.Join(dir.Text, p)), true
}

// placed reports whether n, a source's repoURL or path, is a scalar the
// file writes, not empty, that neither a template nor Flux computes.
func placed(n *core.Node) bool {
	return n != nil && n.Shape == core.Scalar && filled(n) && !Computed(n.Text)
}
