package pyframework

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// celeryNewOf maps each old name of a Celery setting to its name.
var celeryNewOf = func() map[string]string {
	out := map[string]string{}
	for n, o := range celeryOld {
		if o != "" {
			out[o] = n
		}
	}
	return out
}()

// celeryNew is the setting name names, by itself or by its old name.
func celeryNew(name string) (string, bool) {
	if _, ok := celeryOld[name]; ok {
		return name, true
	}
	n, ok := celeryNewOf[name]
	return n, ok
}

// celeryRule is how Celery 5.7.0's Settings reads a setting that is a
// property, not a key: the variable it reads first, the keys it tries
// next, the first that is not None, and with or the first that is true,
// and then the property it falls back to (celery/app/utils.py).
type celeryRule struct {
	env  string
	keys []string
	or   bool
	then string
}

// celeryRules are the properties of Celery 5.7.0's Settings.
var celeryRules = map[string]celeryRule{
	"broker_url":               {env: "CELERY_BROKER_URL", keys: []string{"broker_url", "broker_host"}},
	"broker_read_url":          {env: "CELERY_BROKER_READ_URL", keys: []string{"broker_read_url"}, or: true, then: "broker_url"},
	"broker_write_url":         {env: "CELERY_BROKER_WRITE_URL", keys: []string{"broker_write_url"}, or: true, then: "broker_url"},
	"result_backend":           {env: "CELERY_RESULT_BACKEND", keys: []string{"result_backend", "CELERY_RESULT_BACKEND"}},
	"task_default_exchange":    {keys: []string{"task_default_exchange", "task_default_queue"}},
	"task_default_routing_key": {keys: []string{"task_default_routing_key", "task_default_queue"}},
	"timezone":                 {keys: []string{"timezone", "TIME_ZONE"}},
}

// celeryConf is the configuration a Celery app reads: the namespace of a
// config module, or of Django's settings under a prefix, of which Celery
// sees only the names in upper case.
type celeryConf struct {
	ns     *namespace
	prefix string
}

// visible reports whether Celery sees name in the configuration.
func (c celeryConf) visible(name string) bool { return c.prefix == "" || isUpper(name) }

// keys are the names Celery tries for key, in its order
// (ConfigurationView._to_keys): the prefixed name in the prefix's case,
// the key, and its name and old name.
func (c celeryConf) keys(key string) []string {
	var out []string
	if c.prefix != "" {
		p := key
		if !strings.HasPrefix(key, c.prefix) {
			p = c.prefix + key
		}
		if isUpper(c.prefix) {
			p = strings.ToUpper(p)
		} else {
			p = strings.ToLower(p)
		}
		out = append(out, p)
	}
	out = append(out, key)
	if n, ok := celeryNewOf[key]; ok {
		out = append(out, n)
	} else {
		out = append(out, key)
	}
	if o := celeryOld[key]; o != "" {
		out = append(out, o)
	} else {
		out = append(out, key)
	}
	return out
}

// get is the binding Celery takes for key from the configuration, found
// reporting whether it takes one from it rather than its default.
func (c celeryConf) get(key string) (binding, bool, error) {
	for _, k := range c.keys(key) {
		if !c.visible(k) {
			continue
		}
		if b, ok := c.ns.names[k]; ok {
			return b, true, nil
		}
	}
	for _, k := range c.keys(key) {
		if _, found, err := c.ns.lookup(k); err != nil || found {
			return binding{}, false, err
		}
	}
	return binding{}, false, nil
}

// celery is the value a Celery app takes for the setting from the module
// at p: a config module config_from_object reads, or with namespace,
// Django's settings it reads under the prefix.
func (s spec) celery(r *resolver, p string) ([]wire.Value, string, error) {
	c, err := s.celeryConf(r, p)
	if err != nil {
		return nil, "", err
	}
	name, _ := celeryNew(s.name)
	st, why, err := c.setting(name, nil)
	if err != nil || why != "" {
		return nil, why, err
	}
	st.name = s.name // the path names the setting as the spec does
	vs, err := st.values(s.parsed, r.limit)
	return vs, "", err
}

// celeryConf is the configuration Celery reads from the module at p: what
// the app's conf sets, which Celery reads above any source, when the
// module makes an app and the spec names no namespace; Django's settings
// under the namespace's prefix; else the config module, which must not
// mix new names with old ones.
func (s spec) celeryConf(r *resolver, p string) (celeryConf, error) {
	m, err := r.module(p)
	if err != nil {
		return celeryConf{}, err
	}
	if len(celeryApp.apps(m)) > 0 && s.namespace == "" {
		ns, err := r.written(m, celeryApp)
		return celeryConf{ns: ns}, err
	}
	ns, err := r.namespace(p)
	if err != nil {
		return celeryConf{}, err
	}
	c := celeryConf{ns: ns}
	if s.namespace != "" {
		c.prefix = strings.TrimRight(s.namespace, "_") + "_"
		return c, nil
	}
	return c, c.mixed()
}

// setting is the value Celery takes for name, a setting's name, from the
// configuration, under the environment variables envs its properties read
// before it; or why it takes its default.
func (c celeryConf) setting(name string, envs []string) (setting, string, error) {
	rule, ok := celeryRules[name]
	if !ok {
		rule = celeryRule{keys: []string{name}}
	}
	if rule.env != "" {
		envs = append(envs, rule.env)
	}
	b, found, err := c.first(rule)
	if err != nil || found {
		return setting{b: b, name: name, env: envs}, "", err
	}
	if rule.then != "" {
		return c.setting(rule.then, envs)
	}
	why := fmt.Sprintf("%s sets no %s, so Celery takes its default", c.ns.mod.path, c.names(name))
	if c.prefix != "" {
		why += ", or for a key Django sets itself, such as TIME_ZONE, Django's"
	}
	return setting{}, why, nil
}

// first is the binding of the first of rule's keys the configuration sets
// whose value Celery does not pass over, not literal where whether it
// does depends on the environment, and whether one is. The last key's
// value is taken as it is when the rule has no setting to fall back to.
func (c celeryConf) first(rule celeryRule) (binding, bool, error) {
	for i, k := range rule.keys {
		b, found, err := c.get(k)
		if err != nil {
			return binding{}, false, err
		}
		if !found {
			continue
		}
		if i == len(rule.keys)-1 && rule.then == "" {
			return b, true, nil
		}
		switch passed(b, rule.or) {
		case passedOver:
			continue
		case passedMaybe:
			b = binding{node: computed(k, b.node.Line), mod: b.mod}
		}
		return b, true, nil
	}
	return binding{}, false, nil
}

// names is how a message names the keys Celery reads name under.
func (c celeryConf) names(name string) string {
	var out []string
	for _, k := range c.keys(name) {
		if c.visible(k) && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return strings.Join(out, " or ")
}

// Whether Celery passes over a key's value for the next key.
const (
	keptValue = iota
	passedOver
	passedMaybe // in one environment and not another, or errata cannot tell
)

// passed is whether Celery passes over b's value for the next key. An
// environment read with a default that is not None is never passed over
// where the rule takes the first value that is not None, since a variable
// set is a string; where it takes the first true value, an empty variable
// is passed over, so whether Celery does depends on the environment.
func passed(b binding, or bool) int {
	if plain(b) {
		if skipped(b, or) {
			return passedOver
		}
		return keptValue
	}
	u := resolved(b, b.node, unset, map[string]envRead{})
	if or || u.NotLiteral || u.Shape == core.Scalar && u.Type == core.TypeNull || hasCall(b, u) {
		return passedMaybe
	}
	return keptValue
}

// skipped reports whether Celery passes over b's literal value for the
// next key: None, and where the rule takes the first true value, any
// value Python reads as false, as False, 0, "" or an empty list.
func skipped(b binding, or bool) bool {
	n := b.node
	if scalarOf(n, core.TypeNull) {
		return true
	}
	return or && !truthy(n)
}

// zero reports whether a number Python writes is zero.
func zero(text string) bool {
	return strings.Trim(strings.ToLower(text), "0._+-xobje") == "" && !strings.ContainsAny(text, "123456789")
}

// plain reports whether b's value is literal data the file wrote, with no
// call in it, such as an environment read, so a fallback can tell whether
// Celery passes over it.
func plain(b binding) bool { return !b.node.NotLiteral && !hasCall(b, b.node) }

// mixed refuses a config module that mixes Celery's new names with old
// ones, as detect_settings does: the names of the side with fewer names,
// unless the module also sets each one's other name.
func (c celeryConf) mixed() error {
	if c.ns.open != "" {
		return fmt.Errorf("%s, so errata cannot tell whether Celery reads its new names or its old ones", c.ns.open)
	}
	var inNew, inOld []string
	for _, k := range c.ns.keys {
		if _, ok := celeryOld[k]; ok {
			inNew = append(inNew, k)
		}
		if _, ok := celeryNewOf[k]; ok {
			inOld = append(inOld, k)
		}
	}
	left, convert := inOld, celeryNewOf
	if len(inOld) > len(inNew) {
		left, convert = inNew, celeryOld
	}
	var bad []string
	for _, k := range left {
		if _, ok := c.ns.names[convert[k]]; !ok {
			bad = append(bad, k+" -> "+convert[k])
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return fmt.Errorf("%s mixes Celery's new setting names with its old ones, which Celery refuses to load; rename %s", c.ns.mod.path, strings.Join(bad, ", "))
	}
	return nil
}
