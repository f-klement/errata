package gradle

import (
	"strings"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
)

// coordFields are the fields of a dependency notation, in its order.
var coordFields = []string{"group", "name", "version"}

// dependency is the coordinates the notation e declares, read in sc, nil
// when errata cannot read them: a string or a template group:name:version,
// with a classifier and an @extension after it or not; Groovy's map or
// Kotlin's named arguments; a catalog library; or one of these in
// platform() or enforcedPlatform().
func (r *resolver) dependency(e *gradlescan.Expr, sc scope) coords {
	switch e.Kind {
	case gradlescan.Literal, gradlescan.Template:
		return r.notation(e, sc)
	case gradlescan.Map:
		out := coords{}
		for _, a := range e.Args {
			out[a.Name] = r.value(a.Value, sc)
		}
		return out
	case gradlescan.Chain:
		return r.dependencyChain(e, sc)
	default:
		return nil
	}
}

// dependencyChain is the coordinates a catalog library or a platform
// declares.
func (r *resolver) dependencyChain(e *gradlescan.Expr, sc scope) coords {
	if arg := platformArg(e.Steps); arg != nil {
		return r.dependency(arg, sc)
	}
	ref, ok := gradlescan.RefOf(e)
	c := r.b.catalog()
	if !ok || ref.Kind != gradlescan.RefCatalog || !ref.Provider || sc == scopeOther || c == nil {
		return nil
	}
	lib, _ := c.library(ref.Name)
	return lib
}

// platformArg is the notation platform() or enforcedPlatform() passes,
// nil for steps that are no such call.
func platformArg(steps []gradlescan.Step) *gradlescan.Expr {
	if len(steps) != 2 || steps[0].Name != "platform" && steps[0].Name != "enforcedPlatform" {
		return nil
	}
	if call := steps[1]; call.Kind == gradlescan.StepCall && len(call.Args) == 1 && call.Args[0].Name == "" && !call.Closure {
		return call.Args[0].Value
	}
	return nil
}

// piece is a part of a template's text, from start to end, and the value
// it reads.
type piece struct {
	start, end int
	v          val
	code       bool
}

// notation is the coordinates a string or a template writes. A field that
// is one reference of the template alone is where that reference's value
// is written; a field the template computes otherwise is at the
// template's line. A part errata cannot read hides where the fields after
// it start, so it and every field from its own on are not literal.
func (r *resolver) notation(e *gradlescan.Expr, sc scope) coords {
	pieces, text, known := r.pieces(e, sc)
	before, _, _ := strings.Cut(text, "@")
	if !known {
		before = text
	}
	out := coords{}
	start := 0
	for i, part := range strings.SplitN(before, ":", 4) {
		end := start + len(part)
		complete := known || end < len(text)
		if i < len(coordFields) {
			out[coordFields[i]] = r.field(e, pieces, part, start, end, complete)
		}
		if !complete {
			for _, f := range coordFields[i+1:] {
				out[f] = r.written(e)
			}
			break
		}
		start = end + 1
	}
	return out
}

// field is the field text from start to end of a template's pieces.
func (r *resolver) field(e *gradlescan.Expr, pieces []piece, text string, start, end int, complete bool) val {
	if !complete {
		return r.written(e)
	}
	for _, p := range pieces {
		if p.code && p.start == start && p.end == end {
			return p.v
		}
	}
	return val{s: text, lit: true, file: r.file, line: e.Line}
}

// pieces are the parts of e, a string or a template, read in sc, up to
// the first that errata cannot read, with the text they make and whether
// every part was read.
func (r *resolver) pieces(e *gradlescan.Expr, sc scope) ([]piece, string, bool) {
	if e.Kind == gradlescan.Literal {
		return nil, e.Value, true
	}
	var b strings.Builder
	var out []piece
	for _, p := range e.Parts {
		v := val{s: p.Text, lit: true}
		if p.Code != nil {
			v = r.value(p.Code, sc)
		}
		if !v.lit {
			return out, b.String(), false
		}
		out = append(out, piece{start: b.Len(), end: b.Len() + len(v.s), v: v, code: p.Code != nil})
		b.WriteString(v.s)
	}
	return out, b.String(), true
}

// pluginRequest is the id and the version a plugin request d declares:
// id("x") and Groovy's id 'x', Kotlin's kotlin("x"), a core plugin's
// accessor, or a catalog alias, with the version d writes in place of the
// alias's.
func (r *resolver) pluginRequest(d gradlescan.Decl, sc scope) coords {
	out := coords{}
	switch d.Via {
	case "alias":
		out = r.pluginAlias(d.Value, sc)
	case "kotlin":
		v := r.value(d.Value, sc)
		if v.lit {
			v.s = "org.jetbrains.kotlin." + v.s
		}
		out["id"] = v
	default:
		out["id"] = r.value(d.Value, sc)
	}
	if d.Version != nil {
		out["version"] = r.value(d.Version, sc)
	}
	return out
}

// pluginAlias is the id and version of the catalog alias e names, or e
// as written for both when errata cannot read it.
func (r *resolver) pluginAlias(e *gradlescan.Expr, sc scope) coords {
	ref, ok := gradlescan.RefOf(e)
	c := r.b.catalog()
	if ok && ref.Kind == gradlescan.RefCatalog && sc != scopeOther && c != nil {
		if alias, ok := strings.CutPrefix(ref.Name, "plugins."); ok {
			if p, ok := c.plugin(alias); ok {
				return p
			}
		}
	}
	return coords{"id": r.written(e), "version": r.written(e)}
}
