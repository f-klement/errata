package prometheus

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of a kind, parsed: it writes itself out one way, says
// what it reads, and reads its values from a request's files, with the
// reasons it found none.
type spec interface {
	written() json.RawMessage
	what() string
	read(files []wire.File, maxBytes int64) ([]wire.Value, string, error)
}

// promRaw is a prometheus spec as a request carries it. A member left out
// is nil.
type promRaw struct {
	Job        *string `json:"job,omitempty"`
	Group      *string `json:"group,omitempty"`
	Alert      *string `json:"alert,omitempty"`
	Record     *string `json:"record,omitempty"`
	Key        *string `json:"key,omitempty"`
	Names      *string `json:"names,omitempty"`
	Annotation *string `json:"annotation,omitempty"`
}

// promSpec is an entry of the prometheus kind.
type promSpec struct {
	raw  promRaw
	key  []step
	rule string // "alert" or "record" when the entry selects rules by one, else ""
}

// promNames are what the prometheus kind's names field lists.
var promNames = []string{"jobs", "alerts", "records", "unmatched_rule_files"}

// parsePrometheus reads a prometheus spec as a build or an extract request
// carries it, and refuses one errata should not have sent or that does not
// say one thing to read. wire's strict decode refuses a member the kind
// does not declare, one in another case, and one written twice.
func parsePrometheus(raw json.RawMessage) (spec, error) {
	var r promRaw
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return nil, err
	}
	s := &promSpec{raw: r}
	if err := checkNames(selector{"job", r.Job}, selector{"group", r.Group}, selector{"alert", r.Alert}, selector{"record", r.Record}, selector{"annotation", r.Annotation}); err != nil {
		return nil, err
	}
	if r.Names != nil {
		return s, s.checkList()
	}
	if err := s.checkSelectors(); err != nil {
		return nil, err
	}
	if r.Key == nil {
		return nil, errors.New("key is required; name a key below what the entry selects, such as scrape_interval, or from the file's top, such as global.scrape_interval")
	}
	var err error
	s.key, err = parsePath(*r.Key)
	return s, err
}

// selector is a field that selects by name, and its value, nil when left
// out.
type selector struct {
	field string
	v     *string
}

// checkNames refuses a selector's name that is empty or holds a control
// character.
func checkNames(set ...selector) error {
	for _, f := range set {
		switch {
		case f.v == nil:
		case *f.v == "":
			return fmt.Errorf(`%s is ""; name one, or "*" for every one`, f.field)
		case strings.IndexFunc(*f.v, unicode.IsControl) >= 0:
			return fmt.Errorf("%s %s holds a control character", f.field, q(*f.v))
		}
	}
	return nil
}

// checkList refuses a names entry that sets anything but names, and
// annotation with alerts.
func (s *promSpec) checkList() error {
	r := s.raw
	if r.Job != nil || s.selectsRules() || r.Key != nil {
		return errors.New("names takes no job, group, alert, record or key")
	}
	if !slices.Contains(promNames, *r.Names) {
		return fmt.Errorf("names is %s; name one of %s", q(*r.Names), strings.Join(promNames, ", "))
	}
	if r.Annotation != nil && *r.Names != "alerts" {
		return errors.New("annotation takes names: alerts, the alerts it keeps to those that set the annotation")
	}
	return nil
}

// checkSelectors refuses selectors that do not go together: a job is in
// the configuration, a group and a rule in a rule file, and a rule is
// selected by its alert or its record.
func (s *promSpec) checkSelectors() error {
	r := s.raw
	switch {
	case r.Annotation != nil:
		return errors.New("annotation takes names: alerts")
	case r.Job != nil && s.selectsRules():
		return errors.New("job selects a scrape job of the configuration, and takes no group, alert or record, which select in a rule file")
	case r.Alert != nil && r.Record != nil:
		return errors.New("alert and record are both set; a rule is one or the other")
	}
	s.rule = ruleField(r)
	return nil
}

// selectsRules reports whether s sets a selector of a rule file: group,
// alert or record.
func (s *promSpec) selectsRules() bool {
	return s.raw.Group != nil || s.raw.Alert != nil || s.raw.Record != nil
}

// ruleField is the field r selects a rule by, alert or record, or "" when
// it selects none.
func ruleField(r promRaw) string {
	switch {
	case r.Alert != nil:
		return "alert"
	case r.Record != nil:
		return "record"
	}
	return ""
}

// every reports whether a selector is set to "*", every name.
func every(v *string) bool { return v != nil && *v == "*" }

// source is what s reads its values from: "jobs" for the names of a
// configuration's jobs, "job" for a configuration's jobs, "top" for a key
// from a file's top, and "rules" for the groups of a rule file or a
// manifest.
func (s *promSpec) source() string {
	r := s.raw
	switch {
	case r.Names != nil && *r.Names == "jobs":
		return "jobs"
	case r.Job != nil:
		return "job"
	case r.Names == nil && !s.selectsRules():
		return "top"
	}
	return "rules"
}

// written is the spec as a build reply carries it: its key written one
// way, so two entries that read one place are one place.
func (s *promSpec) written() json.RawMessage {
	r := s.raw
	if s.key != nil {
		k := pathText(s.key)
		r.Key = &k
	}
	out, _ := json.Marshal(r)
	return out
}

// what is what s reads, as a message names it.
func (s *promSpec) what() string {
	r := s.raw
	var parts []string
	for _, f := range []selector{{"names", r.Names}, {"annotation", r.Annotation}, {"job", r.Job}, {"group", r.Group}, {"alert", r.Alert}, {"record", r.Record}} {
		if f.v != nil {
			parts = append(parts, f.field+" "+q(*f.v))
		}
	}
	if s.key != nil {
		parts = append(parts, "key "+pathText(s.key))
	}
	return strings.Join(parts, ", ")
}

// amRaw is an alertmanager spec as a request carries it.
type amRaw struct {
	Receiver *string          `json:"receiver,omitempty"`
	Route    *[]wire.KeyValue `json:"route,omitempty"`
	Key      *string          `json:"key,omitempty"`
	Names    *string          `json:"names,omitempty"`
}

// amSpec is an entry of the alertmanager kind.
type amSpec struct {
	raw    amRaw
	key    []step
	labels map[string]string // the label set route names, nil without route
}

// amNames are what the alertmanager kind's names field lists.
var amNames = []string{"receivers", "route_receivers"}

// parseAlertmanager reads an alertmanager spec, as parsePrometheus reads a
// prometheus one.
func parseAlertmanager(raw json.RawMessage) (spec, error) {
	var r amRaw
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return nil, err
	}
	s := &amSpec{raw: r}
	if err := checkNames(selector{"receiver", r.Receiver}); err != nil {
		return nil, err
	}
	if r.Names != nil {
		return s, s.checkList()
	}
	if r.Receiver != nil && r.Route != nil {
		return nil, errors.New("receiver and route are both set; an entry reads a receiver by its name or the routes a label set reaches")
	}
	if err := s.setLabels(); err != nil {
		return nil, err
	}
	if r.Key == nil {
		return nil, errors.New("key is required; name a key below what the entry selects, such as receiver, or from the file's top, such as route.group_wait")
	}
	var err error
	s.key, err = parsePath(*r.Key)
	return s, err
}

// checkList refuses a names entry that sets anything but names.
func (s *amSpec) checkList() error {
	if s.raw.Receiver != nil || s.raw.Route != nil || s.raw.Key != nil {
		return errors.New("names takes no receiver, route or key")
	}
	if !slices.Contains(amNames, *s.raw.Names) {
		return fmt.Errorf("names is %s; name one of %s", q(*s.raw.Names), strings.Join(amNames, ", "))
	}
	return nil
}

// setLabels reads route's label set, refusing a label named twice or with
// no name, and sorts it, so a label set written in another order is the
// same place.
func (s *amSpec) setLabels() error {
	if s.raw.Route == nil {
		return nil
	}
	s.labels = map[string]string{}
	for _, kv := range *s.raw.Route {
		if _, twice := s.labels[kv.Key]; twice || kv.Key == "" {
			return fmt.Errorf("route names the label %s twice, or with no name; a label set holds each label once", q(kv.Key))
		}
		s.labels[kv.Key] = kv.Value
	}
	slices.SortFunc(*s.raw.Route, func(a, b wire.KeyValue) int { return strings.Compare(a.Key, b.Key) })
	return nil
}

// written is the spec as a build reply carries it.
func (s *amSpec) written() json.RawMessage {
	r := s.raw
	if s.key != nil {
		k := pathText(s.key)
		r.Key = &k
	}
	out, _ := json.Marshal(r)
	return out
}

// what is what s reads, as a message names it.
func (s *amSpec) what() string {
	r := s.raw
	var parts []string
	if r.Names != nil {
		parts = append(parts, "names "+q(*r.Names))
	}
	if r.Receiver != nil {
		parts = append(parts, "receiver "+q(*r.Receiver))
	}
	if r.Route != nil {
		parts = append(parts, "route "+labelsText(*r.Route))
	}
	if s.key != nil {
		parts = append(parts, "key "+pathText(s.key))
	}
	return strings.Join(parts, ", ")
}

// labelsText writes a label set as Alertmanager writes one, {a="b"}.
func labelsText(kvs []wire.KeyValue) string {
	parts := make([]string, len(kvs))
	for i, kv := range kvs {
		parts[i] = kv.Key + "=" + q(kv.Value)
	}
	return "{" + strings.Join(parts, ", ") + "}"
}
