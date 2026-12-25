package dependency

import (
	"errors"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/helmfilestate"
)

// readHelmfile reads the version each release of a Helmfile state file
// asks for its chart, when the chart is the package: the chart's last name,
// as in bitnami/nginx or oci://registry/charts/nginx. Helmfile hands the
// version to Helm as a constraint, so each is a range, literal only when it
// names one release (core.ChartRelease). A local chart, which Helm reads
// from its directory whatever the version says, gives none.
//
// It reads the one file, as the helmfile plugin reads it more fully, and
// refuses it where Helmfile refuses that file alone (helmfilestate): the
// order of its top keys, a key or a value Helmfile's types do not take,
// and two releases of one name, namespace and kube context. It leaves a
// version that something beyond the release may change not literal: one
// with a {{ }}, which Helmfile renders; every version of a release that
// inherits a release template, or of a state with defaultInherit, since a
// template may set what the release does not; every version of a state
// that overrides every release's chart with a top chart:, and of one whose
// releases two documents declare, since a later part replaces an earlier
// part's releases; and every version of a state where two releases may be
// one to Helmfile. A file that holds no releases adds none.
func readHelmfile(rd *reading, data []byte) error {
	if err := helmfilestate.CheckPolicy(strings.ReplaceAll(string(data), "\r\n", "\n")); err != nil {
		return core.LineError(1, "%v", err)
	}
	docs, err := gitOpsDocuments(rd, data)
	if err != nil {
		return err
	}
	unsure, err := helmfileUnsure(docs)
	if err != nil {
		return err
	}
	maybe, err := helmfileTwice(docs, unsure)
	if err != nil {
		return err
	}
	for _, d := range docs {
		for _, r := range members(d, "releases") {
			if err := helmfileRelease(rd, r, unsure || maybe); err != nil {
				return err
			}
		}
	}
	return nil
}

// helmfileUnsure reports whether something beyond a release of docs may
// change its version: defaultInherit, bases or a top chart: in any
// document, or releases in more than one. A document that is no mapping,
// or that Helmfile's types do not take, is refused.
func helmfileUnsure(docs []*core.Node) (bool, error) {
	declaring, unsure := 0, false
	for _, d := range docs {
		if null(d) {
			continue
		}
		if d.Shape != core.Mapping {
			return false, core.LineError(d.Line, "the document is no mapping of keys, as a Helmfile state is")
		}
		var shape *helmfilestate.ShapeError
		if errors.As(helmfilestate.CheckDocument(d, nil), &shape) {
			return false, core.LineError(shape.Line, "%s", shape.Text)
		}
		if len(members(d, "releases")) > 0 {
			declaring++
		}
		unsure = unsure || overridesReleases(d)
	}
	return unsure || declaring > 1, nil
}

// overridesReleases reports whether d, a document of a state, writes what
// may change a release's version: defaultInherit, bases or a top chart:.
func overridesReleases(d *core.Node) bool {
	return d.Member("defaultInherit") != nil || d.Member("bases") != nil || d.Member("chart") != nil
}

// helmfileTwice refuses two releases of docs, a state's documents that
// Helmfile's types take, that Helmfile takes for one, and reports whether
// two may be one. Each takes the top namespace: over its own, and its kube
// context as helmfilestate.Contexts gives it. A field a release does not
// set but may inherit from a template is unknown. Where unsure holds, a
// base or another part may change which releases there are, so a pair
// that looks sure only may be one.
func helmfileTwice(docs []*core.Node, unsure bool) (bool, error) {
	top := func(path ...string) helmfilestate.Field { return helmfileField(lastMember(docs, path...)) }
	ctx := helmfilestate.Contexts{Override: top("kubeContext"), Environment: top("environments", "default", "kubeContext"), Defaults: top("helmDefaults", "kubeContext")}
	namespace := top("namespace")
	defaults := lastMember(docs, "defaultInherit") != nil
	var ids []helmfilestate.Release
	var at []*core.Node
	for _, d := range docs {
		for _, r := range members(d, "releases") {
			inherits := defaults || r.Member("inherit") != nil
			own := func(key string) helmfilestate.Field { return inherited(helmfileField(r.Member(key)), inherits) }
			id := helmfilestate.Release{Name: own("name"), Namespace: own("namespace"), Context: ctx.Of(own("kubeContext"))}
			if namespace.Set {
				id.Namespace = namespace
			}
			ids = append(ids, id)
			at = append(at, r)
		}
	}
	i, maybe := helmfilestate.Twice(ids)
	if i >= 0 && !unsure {
		return false, core.LineError(at[i].Line, "the state declares the release %s twice in one namespace and kube context, which Helmfile refuses", core.Quote(strings.TrimSpace(ids[i].Name.Text)))
	}
	return maybe || i >= 0, nil
}

// members is the items of the list at key in d, none when d writes no
// list there.
func members(d *core.Node, key string) []*core.Node {
	if n := d.Member(key); n != nil {
		return n.Items
	}
	return nil
}

// lastMember is the value at path of the last document of docs that sets
// one, as a later document's top keys go over an earlier one's; nil for
// none.
func lastMember(docs []*core.Node, path ...string) *core.Node {
	var last *core.Node
	for _, d := range docs {
		if n := d.Member(path...); n != nil && !null(n) {
			last = n
		}
	}
	return last
}

// helmfileField is n, a field of a state, as helmfilestate compares it:
// unset when n is nil or empty, its text as the file writes it, which
// helmfilestate trims for a name and a namespace and not for a kube
// context, and literal unless the file computes it.
func helmfileField(n *core.Node) helmfilestate.Field {
	if n == nil || null(n) || n.Text == "" {
		return helmfilestate.Field{}
	}
	return helmfilestate.Field{Text: n.Text, Set: true, Literal: !computedText(n)}
}

// inherited is f, a release's own field, unknown when the release does not
// set it and inherits, since a template may set it.
func inherited(f helmfilestate.Field, inherits bool) helmfilestate.Field {
	if !f.Set && inherits {
		return helmfilestate.Unknown
	}
	return f
}

// helmfileRelease adds the version of r, a release, when its chart is the
// package's, and not local, or one the file computes.
func helmfileRelease(rd *reading, r *core.Node, unsure bool) error {
	chart, v := r.Member("chart"), r.Member("version")
	if !versioned(chart, v) {
		return nil
	}
	computed := computedText(chart)
	if !computed && (localChart(chart.Text) || !rd.is(chartName(chart.Text))) {
		return nil
	}
	s := strings.TrimSpace(v.Text)
	if s == "" {
		return nil
	}
	f := found{text: s, section: "release " + core.Quote(releaseName(r)), role: Range, line: v.Line}
	f.notLiteral = unsure || computed || releaseUnsure(r, v, s)
	return rd.add(f)
}

// localChart reports whether chart names a chart Helmfile reads from a
// directory, as its isLocalChart does: one that starts with ./ or ../, or
// that is no URL and is absolute or has other than two or three names
// between its slashes. Helm reads such a chart's version from the
// directory, whatever the release's version says.
func localChart(chart string) bool {
	chart = strings.TrimSpace(chart)
	switch {
	case strings.HasPrefix(chart, "./") || strings.HasPrefix(chart, "../"):
		return true
	case strings.Contains(chart, "://"):
		return false
	}
	names := strings.Count(chart, "/") + 1
	return strings.HasPrefix(chart, "/") || names != 2 && names != 3
}

// releaseUnsure reports whether the version v of r, s trimmed, is not one
// release as written: computed, inherited from a template, or a range.
func releaseUnsure(r, v *core.Node, s string) bool {
	return computedText(v) || r.Member("inherit") != nil || !core.ChartRelease(s)
}

// versioned reports whether a release writes a version and a chart, each
// a string once Helmfile's types took the document.
func versioned(chart, v *core.Node) bool {
	return v != nil && !null(v) && chart != nil && !null(chart)
}

// computedText reports whether n is a value the state computes: under a tag
// errata does not know, or with a {{ }} Helmfile renders.
func computedText(n *core.Node) bool {
	return n.NotLiteral || strings.Contains(n.Text, "{{")
}

// releaseName is the name a release writes, "" for none.
func releaseName(r *core.Node) string {
	if n := r.Member("name"); n != nil {
		return strings.TrimSpace(n.Text)
	}
	return ""
}

// chartName is the name of the chart a release's chart names: its last
// name, after a repository's name or an OCI reference's path.
func chartName(chart string) string {
	chart = strings.TrimSpace(chart)
	return chart[strings.LastIndexByte(chart, '/')+1:]
}
