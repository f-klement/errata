package gradle

import (
	"slices"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
)

// declare records what d sets, read in sc: a by project delegate, an ext
// property, the version or the group. A script on the allowlist sets them
// at the top or in ext { } alone, once each time it runs.
func (r *resolver) declare(d gradlescan.Decl, sc scope) {
	if len(d.Path) == 0 {
		return
	}
	n := d.Path[len(d.Path)-1]
	if d.Kind == gradlescan.ByProject {
		r.byProject[n] = true
		return
	}
	if e, ok := setValue(d); ok {
		r.assign(d.Path, n, r.value(e, sc))
	}
}

// assign records the set at path of n, its last name, to v: ext.x, or the
// version or the group. On the allowlist a set of either is ext.x, a
// name of ext { }, or one at the top.
func (r *resolver) assign(path []string, n string, v val) {
	switch {
	case path[0] == "ext":
		r.ext[n] = v
	case slices.Contains(settable, n):
		r.project[n] = v
	}
}
