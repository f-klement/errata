package prometheus

import (
	"fmt"
	"path"
	"regexp"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s selects in files, in the files' order and each
// file's order, and why it found none.
func (s *promSpec) read(files []wire.File, maxBytes int64) ([]wire.Value, string, error) {
	c := newCollector(maxBytes)
	if s.raw.Names != nil && *s.raw.Names == "unmatched_rule_files" {
		if err := c.unmatchedRuleFiles(files, maxBytes); err != nil {
			return nil, "", err
		}
		return c.values, c.why(), nil
	}
	for _, f := range files {
		if err := s.readFile(c, f, maxBytes); err != nil {
			return nil, "", err
		}
	}
	return c.values, c.why(), nil
}

// readFile adds the values s selects in the file f: from a configuration's
// jobs or top, or from the rules of a rule file or a manifest.
func (s *promSpec) readFile(c *collector, f wire.File, maxBytes int64) error {
	switch s.source() {
	case "jobs":
		return c.jobNames(f, maxBytes)
	case "job":
		return s.readJobs(c, f, maxBytes)
	case "top":
		return s.readTop(c, f, maxBytes)
	}
	sets, err := ruleSets(f, maxBytes)
	if err != nil {
		return err
	}
	for _, rs := range sets {
		if err := s.readRules(c, f.Path, rs); err != nil {
			return err
		}
	}
	return nil
}

// ruleSet is the mapping that holds the groups of a rule file, its top, or
// the spec of one PrometheusRule object, which the Prometheus Operator
// writes out as a rule file: the same groups, read by one reader. where
// names the object, "" for a rule file.
type ruleSet struct {
	where  string
	groups *node
}

// ruleSets are the rule sets of the file f: the one document of a rule
// file, or each PrometheusRule object of a manifest of several documents.
// A document with a kind is an object, and one of another kind holds no
// rules. A rule file of several documents is an error, since Prometheus
// reads the first alone.
func ruleSets(f wire.File, maxBytes int64) ([]ruleSet, error) {
	docs, err := parseFile(f.Path, f.Data, maxBytes)
	if err != nil {
		return nil, err
	}
	var out []ruleSet
	for _, d := range docs {
		k := d.get("kind")
		switch {
		case k == nil && len(docs) > 1:
			return nil, fmt.Errorf("%s:%d: a document with no kind in a file of several; a rule file is one document, and a manifest's objects each have a kind", f.Path, d.line)
		case k == nil:
			out = append(out, ruleSet{groups: d})
		case k.text == "PrometheusRule" && k.literal():
			spec, err := mapOf(f.Path, d, "spec")
			if err != nil {
				return nil, err
			}
			out = append(out, ruleSet{where: "PrometheusRule " + q(d.get("metadata").get("name").textOr("")) + ", ", groups: spec})
		}
	}
	return out, nil
}

// textOr is n's text, or or when n is nil.
func (n *node) textOr(or string) string {
	if n == nil {
		return or
	}
	return n.text
}

// group is a rule group: its name and its mapping.
type group struct {
	name string
	n    *node
}

// groupsOf are the groups of rs, refusing one with no name and a name two
// groups share, as Prometheus does.
func groupsOf(file string, rs ruleSet) ([]group, error) {
	items, err := listOf(file, rs.groups, "groups")
	if err != nil {
		return nil, err
	}
	var out []group
	seen := map[string]bool{}
	for _, g := range items {
		name := g.get("name")
		if name == nil || name.kind != scalarNode {
			return nil, fmt.Errorf("%s:%d: a rule group has no name, which Prometheus requires", file, g.line)
		}
		if seen[name.text] {
			return nil, fmt.Errorf("%s:%d: two rule groups are named %s, which Prometheus refuses in one file", file, name.line, q(name.text))
		}
		seen[name.text] = true
		out = append(out, group{name.text, g})
	}
	return out, nil
}

// readRules adds the values s's key selects in the groups and rules s
// names of rs.
func (s *promSpec) readRules(c *collector, file string, rs ruleSet) error {
	gs, err := groupsOf(file, rs)
	if err != nil {
		return err
	}
	for _, g := range gs {
		if s.raw.Group != nil && !named(&node{text: g.name}, *s.raw.Group) {
			continue
		}
		where := rs.where + "group " + q(g.name)
		if err := s.readGroup(c, file, where, g); err != nil {
			return err
		}
	}
	return nil
}

// readGroup adds the values of the group g, or of each rule s names in it.
func (s *promSpec) readGroup(c *collector, file, where string, g group) error {
	switch {
	case s.raw.Names != nil:
		return c.ruleNames(file, g, *s.raw.Names, s.raw.Annotation)
	case s.rule == "":
		return s.readGroupKey(c, file, where, g)
	}
	return s.readGroupRules(c, file, where, g)
}

// readGroupKey adds the values s's key selects in the group g itself.
func (s *promSpec) readGroupKey(c *collector, file, where string, g group) error {
	st := start{file: file, where: where, fans: every(s.raw.Group) || fans(s.key)}
	if s.key[0] == nameStep("interval") && g.n.get("interval") == nil {
		c.hint("group " + q(g.name) + " sets no interval, so Prometheus evaluates it at the evaluation_interval of its configuration's global")
	}
	return c.walk(st, g.n, s.key, walking{})
}

// readGroupRules adds the values s's key selects in each rule of the group
// g that s names.
func (s *promSpec) readGroupRules(c *collector, file, where string, g group) error {
	rules, err := rulesOf(file, g)
	if err != nil {
		return err
	}
	name := s.ruleName()
	fan := name == "*" || every(s.raw.Group) || fans(s.key)
	for _, r := range rules {
		n := r.get(s.rule)
		if !named(n, name) {
			continue
		}
		st := start{file: file, where: where + ", " + s.rule + " " + q(n.text), fans: fan}
		if err := c.walk(st, r, s.key, walking{}); err != nil {
			return err
		}
	}
	return nil
}

// rulesOf are the rules of the group g, refusing one that is no mapping,
// as Prometheus does.
func rulesOf(file string, g group) ([]*node, error) {
	rules, err := listOf(file, g.n, "rules")
	for _, r := range rules {
		if r.kind != mappingNode {
			return nil, fmt.Errorf("%s:%d: a rule of group %s is %s, where Prometheus reads a mapping", file, r.line, q(g.name), shapes[r.kind])
		}
	}
	return rules, err
}

// named reports whether n, a rule's alert or record, is there and is
// name, or name is "*".
func named(n *node, name string) bool { return n != nil && (name == "*" || n.text == name) }

// ruleName is the name of the alert or the record s selects.
func (s *promSpec) ruleName() string {
	if s.rule == "alert" {
		return *s.raw.Alert
	}
	return *s.raw.Record
}

// ruleNames adds the name of each alerting or recording rule of g, names
// saying which; with annotation, only the alerts that set it. An
// annotation that is no scalar is an error naming its line, since
// Prometheus loads annotations as strings and refuses the file.
func (c *collector) ruleNames(file string, g group, names string, annotation *string) error {
	rules, err := rulesOf(file, g)
	if err != nil {
		return err
	}
	field := map[string]string{"alerts": "alert", "records": "record"}[names]
	for _, r := range rules {
		n := r.get(field)
		if n == nil {
			continue
		}
		if annotation != nil {
			annotations, err := mapOf(file, r, "annotations")
			if err != nil {
				return err
			}
			a := annotations.get(*annotation)
			if a == nil {
				continue
			}
			if a.kind != scalarNode {
				return fmt.Errorf("%s:%d: annotation %s is %s, where Prometheus reads a string", file, a.line, q(*annotation), shapes[a.kind])
			}
		}
		if err := c.add(file, n.line, n.text, !n.literal(), &field, nil); err != nil {
			return err
		}
	}
	return nil
}

// jobNames adds the job_name of each scrape job of the configuration f.
func (c *collector) jobNames(f wire.File, maxBytes int64) error {
	cfg, err := config(f, maxBytes)
	if err != nil {
		return err
	}
	js, err := jobs(f.Path, cfg)
	if err != nil {
		return err
	}
	key := "job_name"
	for _, j := range js {
		n := j.n.get(key)
		if err := c.add(f.Path, n.line, n.text, !n.literal(), &key, nil); err != nil {
			return err
		}
	}
	return nil
}

// unmatchedRuleFiles adds each pattern of rule_files that matches none of
// the entry's rule files. A configuration is a file whose top sets
// rule_files, and the rule files are the others, so neither the order of
// the entry's files nor a glob that takes in both changes the values, as
// core.PlaceFiles holds a reader to. Prometheus reads a relative pattern
// from the configuration's directory and matches it as Go's filepath.Glob
// does, a * never crossing a /. A pattern that names an absolute path
// names one where Prometheus runs, which the repository's paths do not
// show, so it is not literal.
func (c *collector) unmatchedRuleFiles(files []wire.File, maxBytes int64) error {
	var configs []wire.File
	var cfgs []*node
	var ruleFiles []wire.File
	for _, f := range files {
		cfg, err := ruleFilesConfig(f, maxBytes)
		switch {
		case err != nil:
			return err
		case cfg != nil:
			configs, cfgs = append(configs, f), append(cfgs, cfg)
		default:
			ruleFiles = append(ruleFiles, f)
		}
	}
	if len(files) > 0 && len(configs) == 0 {
		c.hint("no file of the entry sets rule_files, which a Prometheus configuration that loads rules sets")
	}
	for i, f := range configs {
		if err := c.unmatchedIn(f.Path, cfgs[i], ruleFiles); err != nil {
			return err
		}
	}
	return nil
}

// ruleFilesConfig is the configuration f holds when a document of it sets
// rule_files at its top, and nil when none does.
func ruleFilesConfig(f wire.File, maxBytes int64) (*node, error) {
	docs, err := parseFile(f.Path, f.Data, maxBytes)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if _, ok := d.index["rule_files"]; ok {
			return config(f, maxBytes)
		}
	}
	return nil, nil
}

// unmatchedIn adds each pattern of rule_files in the configuration cfg of
// file that matches none of ruleFiles.
func (c *collector) unmatchedIn(file string, cfg *node, ruleFiles []wire.File) error {
	patterns, err := listOf(file, cfg, "rule_files")
	if err != nil {
		return err
	}
	dir, key := path.Dir(file), "rule_files"
	for _, p := range patterns {
		matched, err := matchesAny(file, p, dir, ruleFiles)
		if err != nil {
			return err
		}
		if !matched {
			if err := c.add(file, p.line, p.text, !p.literal() || path.IsAbs(p.text), &key, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// patRulePath is the shape Prometheus's config.go holds every pattern of
// rule_files to before it loads the file: a * only in the last part of the
// path. Prometheus refuses any other as an invalid rule file path, though
// Go's matcher would read it.
var patRulePath = regexp.MustCompile(`^[^*]*(\*[^/]*)?$`)

// matchesAny reports whether the pattern p of rule_files, read from dir,
// matches one of files, refusing a pattern Prometheus refuses: one with a
// * before its last /, or one Go's matcher refuses.
func matchesAny(file string, p *node, dir string, files []wire.File) (bool, error) {
	if p.kind != scalarNode || p.null {
		return false, fmt.Errorf("%s:%d: an item of rule_files is no path", file, p.line)
	}
	if !patRulePath.MatchString(p.text) {
		return false, fmt.Errorf("%s:%d: the rule_files pattern %s has a * before its last /, which Prometheus refuses as an invalid rule file path", file, p.line, q(p.text))
	}
	if path.IsAbs(p.text) {
		return false, nil
	}
	pattern := path.Join(dir, p.text)
	if _, err := path.Match(pattern, ""); err != nil {
		return false, fmt.Errorf("%s:%d: the rule_files pattern %s does not parse: %w", file, p.line, q(p.text), err)
	}
	for _, f := range files {
		if ok, _ := path.Match(pattern, path.Clean(f.Path)); ok {
			return true, nil
		}
	}
	return false, nil
}
