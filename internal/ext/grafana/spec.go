package grafana

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// raw is a spec as a request carries it. A member left out is nil.
type raw struct {
	Datasource   *string `json:"datasource,omitempty"`
	Provider     *string `json:"provider,omitempty"`
	ContactPoint *string `json:"contact_point,omitempty"`
	Group        *string `json:"group,omitempty"`
	Dashboard    *string `json:"dashboard,omitempty"`
	Panel        *string `json:"panel,omitempty"`
	Variable     *string `json:"variable,omitempty"`
	Values       *string `json:"values,omitempty"`
	Key          *string `json:"key,omitempty"`
	Names        *string `json:"names,omitempty"`
}

// spec is an entry of the grafana kind, parsed.
type spec struct {
	raw raw
	key []step
}

// selector is a field that selects by name, and its value, nil when left
// out.
type selector struct {
	field string
	v     *string
}

// provisioners are the selectors of a provisioning file's items.
func (r raw) provisioners() []selector {
	return []selector{{"datasource", r.Datasource}, {"provider", r.Provider}, {"contact_point", r.ContactPoint}, {"group", r.Group}}
}

// dashboarders are the selectors of a dashboard's parts.
func (r raw) dashboarders() []selector {
	return []selector{{"dashboard", r.Dashboard}, {"panel", r.Panel}, {"variable", r.Variable}}
}

// set is the selectors of sel that are set.
func set(sel []selector) []selector {
	return slices.DeleteFunc(slices.Clone(sel), func(s selector) bool { return s.v == nil })
}

// provisionNames are what names lists from provisioning files, and
// dashboardNames what it lists from dashboards.
var (
	provisionNames = []string{"datasource_names", "datasource_uids"}
	dashboardNames = []string{"dashboard_uids", "panel_datasource_uids", "panel_datasource_names"}
)

// chartKeys are the keys of the Grafana chart's values that hold
// provisioning files, by the name of each file.
var chartKeys = []string{"datasources", "dashboardProviders", "alerting"}

// parse reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or that does not say one thing
// to read. wire's strict decode refuses a member the kind does not
// declare, one in another case, and one written twice.
func parse(in json.RawMessage) (spec, error) {
	var r raw
	if err := wire.DecodeSpec(in, &r); err != nil {
		return spec{}, err
	}
	s := spec{raw: r}
	if err := s.check(); err != nil {
		return spec{}, err
	}
	if r.Names != nil {
		return s, nil
	}
	if r.Key == nil {
		return spec{}, errors.New("key is required; name a key below what the entry selects, such as uid, or from the file's top, such as datasources[0].url")
	}
	var err error
	s.key, err = parsePath(*r.Key)
	return s, err
}

// check refuses selectors that do not go together.
func (s spec) check() error {
	r := s.raw
	prov, dash := set(r.provisioners()), set(r.dashboarders())
	if err := checkNames(append(slices.Clone(prov), dash...)); err != nil {
		return err
	}
	switch {
	case len(prov) > 1:
		return fmt.Errorf("%s and %s are both set; an entry selects one kind of item of a provisioning file", prov[0].field, prov[1].field)
	case len(prov) == 1 && len(dash) > 0:
		return fmt.Errorf("%s selects in a provisioning file and %s in a dashboard; an entry reads one or the other", prov[0].field, dash[0].field)
	case r.Panel != nil && r.Variable != nil:
		return errors.New("panel and variable are both set; an entry reads a panel or a variable of a dashboard")
	}
	if err := s.checkValues(); err != nil {
		return err
	}
	return s.checkList()
}

// checkValues refuses a values that names no key of the Grafana chart, or
// that goes with a dashboard selector.
func (s spec) checkValues() error {
	r := s.raw
	switch {
	case r.Values == nil:
		return nil
	case !slices.Contains(chartKeys, *r.Values):
		return fmt.Errorf("values is %s; name the key of the Grafana chart's values that holds the provisioning files: %s", q(*r.Values), strings.Join(chartKeys, ", "))
	case s.dashboards():
		return errors.New("values reads provisioning files in a Helm values file, and dashboards are not among them; read a dashboard a values file holds as a string with the yaml kind's embedded")
	}
	return nil
}

// checkList refuses a names entry that sets a selector or a key, or names
// what the kind does not list.
func (s spec) checkList() error {
	r := s.raw
	if r.Names == nil {
		return nil
	}
	if len(set(r.provisioners()))+len(set(r.dashboarders())) > 0 || r.Key != nil {
		return errors.New("names takes no selector and no key; it lists from every file")
	}
	if all := append(slices.Clone(provisionNames), dashboardNames...); !slices.Contains(all, *r.Names) {
		return fmt.Errorf("names is %s; name one of %s", q(*r.Names), strings.Join(all, ", "))
	}
	return nil
}

// checkNames refuses a selector's name that is empty or holds a control
// character.
func checkNames(sel []selector) error {
	for _, f := range sel {
		switch {
		case *f.v == "":
			return fmt.Errorf(`%s is ""; name one, or "*" for every one`, f.field)
		case strings.IndexFunc(*f.v, unicode.IsControl) >= 0:
			return fmt.Errorf("%s %s holds a control character", f.field, q(*f.v))
		}
	}
	return nil
}

// dashboards reports whether s reads dashboards, not provisioning files.
func (s spec) dashboards() bool {
	r := s.raw
	return len(set(r.dashboarders())) > 0 || r.Names != nil && slices.Contains(dashboardNames, *r.Names)
}

// written is the spec as a build reply carries it: its key written one
// way, so two entries that read one place are one place.
func (s spec) written() json.RawMessage {
	r := s.raw
	if s.key != nil {
		k := pathText(s.key)
		r.Key = &k
	}
	out, _ := json.Marshal(r)
	return out
}

// what is what s reads, as a message names it.
func (s spec) what() string {
	r := s.raw
	var parts []string
	sel := append([]selector{{"names", r.Names}, {"values", r.Values}}, r.provisioners()...)
	for _, f := range append(sel, r.dashboarders()...) {
		if f.v != nil {
			parts = append(parts, f.field+" "+q(*f.v))
		}
	}
	if s.key != nil {
		parts = append(parts, "key "+pathText(s.key))
	}
	return strings.Join(parts, ", ")
}

// every reports whether a selector is set to "*", every name.
func every(v *string) bool { return v != nil && *v == "*" }
