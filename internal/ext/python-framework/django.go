package pyframework

import (
	"fmt"

	"github.com/f-klement/errata/internal/extract/core"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// django is the value Django takes for the setting from the settings
// module at p: the module's namespace once its star imports are resolved.
// Django reads only its names in upper case, which the spec holds the
// setting's name to.
func (s spec) django(r *resolver, p string) ([]wire.Value, string, error) {
	ns, err := r.namespace(p)
	if err != nil {
		return nil, "", err
	}
	b, found, err := ns.lookup(s.name)
	if err != nil || !found {
		return nil, fmt.Sprintf("%s sets no %s, nor does a module it imports every name of, so Django takes its default from django.conf.global_settings", p, s.name), err
	}
	if err := refused(s.name, b); err != nil {
		return nil, "", err
	}
	vs, err := setting{b: b, name: s.name}.values(s.parsed, r.limit)
	return vs, "", err
}

// refused is the error Django stops on for the value b gives the setting
// name while the environment sets none of its variables: a value of one of
// tupleSettings that is no list or tuple, and a TIME_ZONE that is true and
// no string. nil when Django takes it.
func refused(name string, b binding) error {
	n := resolved(b, b.node, unset, map[string]envRead{})
	switch {
	case n.NotLiteral:
		return nil
	case tupleSettings[name] && n.Shape != core.Sequence:
		return b.mod.lineError(n.Line, "%s is %s, and Django refuses to start unless %s is a list or a tuple", name, n.Text, name)
	case name == "TIME_ZONE" && n.Type != core.TypeString && truthy(n):
		return b.mod.lineError(n.Line, "TIME_ZONE is %s, and Django stops on a TIME_ZONE that is set and is not a string", n.Text)
	}
	return nil
}

// truthy reports whether Python reads the literal n as true.
func truthy(n *core.Node) bool {
	switch {
	case n.Shape != core.Scalar:
		return len(n.Keys) > 0 || len(n.Items) > 0
	case n.Type == core.TypeNumber:
		return !zero(n.Text)
	case n.Type == core.TypeBool:
		return n.Text == "True"
	}
	return n.Type == core.TypeString && n.Text != ""
}

// tupleSettings are the settings Django's Settings refuses unless each is
// a list or a tuple (django/conf/__init__.py, 6.1.4).
var tupleSettings = map[string]bool{"ALLOWED_HOSTS": true, "INSTALLED_APPS": true, "TEMPLATE_DIRS": true, "LOCALE_PATHS": true, "SECRET_KEY_FALLBACKS": true}
