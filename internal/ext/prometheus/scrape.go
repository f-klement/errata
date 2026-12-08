package prometheus

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// config is the one document of a configuration file, or an error naming
// the file when it holds more: the tools load the first document and
// ignore the rest, which a reader of the file would not expect.
func config(f wire.File, maxBytes int64) (*node, error) {
	docs, err := parseFile(f.Path, f.Data, maxBytes)
	switch {
	case err != nil:
		return nil, err
	case len(docs) > 1:
		return nil, fmt.Errorf("%s: holds more than one YAML document; the tool reads the first alone", f.Path)
	case len(docs) == 0:
		return &node{kind: mappingNode, line: 1, index: map[string]int{}}, nil
	}
	return docs[0], nil
}

// prometheusTop is the templates of a configuration read from its top: an
// external label may name an environment variable, which Prometheus
// expands with --enable-feature=expand-external-labels.
var prometheusTop = templates{below: func(name string) templates {
	if name == "global" {
		return under("$", "external_labels")
	}
	return templates{}
}}

// globalDefaults are the keys of global a key from the top may name that
// Prometheus fills in when the file sets none, with its default, which no
// line of the file holds.
var globalDefaults = map[string]string{"scrape_interval": "1m", "scrape_timeout": "10s", "evaluation_interval": "1m"}

// readTop adds the values s's key selects from the top of the
// configuration f.
func (s *promSpec) readTop(c *collector, f wire.File, maxBytes int64) error {
	cfg, err := config(f, maxBytes)
	if err != nil {
		return err
	}
	if err := c.walk(start{file: f.Path, fans: fans(s.key), tpl: prometheusTop}, cfg, s.key, walking{tpl: prometheusTop}); err != nil {
		return err
	}
	if len(s.key) == 2 && s.key[0] == nameStep("global") && globalDefaults[s.key[1].name] != "" && cfg.get("global").get(s.key[1].name) == nil {
		c.hint("global sets no " + s.key[1].name + ", so it is Prometheus's default, " + globalDefaults[s.key[1].name] + ", which no line holds")
	}
	return nil
}

// job is a scrape job of a configuration: its name and its mapping.
type job struct {
	name string
	n    *node
}

// jobs are the scrape jobs of cfg, in its order, refusing a job with no
// name and a name two jobs share, as Prometheus does.
func jobs(file string, cfg *node) ([]job, error) {
	items, err := listOf(file, cfg, "scrape_configs")
	if err != nil {
		return nil, err
	}
	var out []job
	seen := map[string]bool{}
	for _, j := range items {
		name := j.get("job_name")
		if j.kind != mappingNode || name == nil || name.kind != scalarNode {
			return nil, fmt.Errorf("%s:%d: a scrape config has no job_name, which Prometheus requires", file, j.line)
		}
		if seen[name.text] {
			return nil, fmt.Errorf("%s:%d: two scrape configs have the job_name %s, which Prometheus refuses", file, name.line, q(name.text))
		}
		seen[name.text] = true
		out = append(out, job{name.text, j})
	}
	return out, nil
}

// readJobs adds the values s's key selects in each job s names of the
// configuration f.
func (s *promSpec) readJobs(c *collector, f wire.File, maxBytes int64) error {
	cfg, err := config(f, maxBytes)
	if err != nil {
		return err
	}
	js, err := jobs(f.Path, cfg)
	if err != nil {
		return err
	}
	if cfg.get("scrape_config_files") != nil {
		c.hint("the configuration reads more scrape configs from scrape_config_files, which this entry does not read")
	}
	for _, j := range js {
		if *s.raw.Job != "*" && *s.raw.Job != j.name {
			continue
		}
		if err := s.readJob(c, f.Path, cfg, j); err != nil {
			return err
		}
	}
	return nil
}

// readJob adds the values s's key selects in the job j: the interval and
// the timeout the job scrapes at, which it takes from global when it sets
// none, or the key as the job writes it.
func (s *promSpec) readJob(c *collector, file string, cfg *node, j job) error {
	st := start{file: file, where: "job " + q(j.name), fans: *s.raw.Job == "*" || fans(s.key)}
	if k := pathText(s.key); k == "scrape_interval" || k == "scrape_timeout" {
		return s.readTimes(c, st, cfg, j, k)
	}
	before := len(c.values)
	if err := c.walk(st, j.n, s.key, walking{}); err != nil {
		return err
	}
	if len(c.values) == before {
		c.hintDiscovery(j)
	}
	return nil
}

// hintDiscovery says, when j finds its targets by service discovery, that
// errata lists none of them.
func (c *collector) hintDiscovery(j job) {
	for _, k := range j.n.keys {
		if strings.HasSuffix(k.text, "_sd_configs") {
			c.hint("job " + q(j.name) + " finds its targets with " + k.text + " when Prometheus runs, and errata lists only the targets of static_configs")
			return
		}
	}
}

// readTimes adds the scrape_interval or scrape_timeout, key, the job j
// scrapes at, or says it is Prometheus's default.
func (s *promSpec) readTimes(c *collector, st start, cfg *node, j job, key string) error {
	interval, timeout, err := scrapeTimes(st.file, cfg, j)
	if err != nil {
		return err
	}
	t := interval
	if key == "scrape_timeout" {
		t = timeout
	}
	if t.n == nil {
		c.hint("job " + q(j.name) + " and global set no " + key + ", so it is Prometheus's default, " + t.text + ", which no line holds")
		return nil
	}
	var cond *string
	if st.fans {
		text := st.where + ", " + key
		cond = &text
	}
	return c.add(st.file, t.n.line, t.n.text, !t.n.literal(), &key, cond)
}

// setting is a duration a job scrapes at: the node the file sets it with,
// or nil for Prometheus's default, and its text and length.
type setting struct {
	n    *node
	text string
	ms   int64
}

// durationOf is the setting the key name of the mapping n sets, and false
// when n sets none or sets 0, which Prometheus reads as none. A value that
// is no Prometheus duration is an error naming its line, as Prometheus
// refuses it.
func durationOf(file string, n *node, name string) (setting, bool, error) {
	v := n.get(name)
	if v == nil {
		return setting{}, false, nil
	}
	ms, ok := parseDuration(v.text)
	if !ok || v.kind != scalarNode {
		return setting{}, false, fmt.Errorf("%s:%d: %s is %s, which is no Prometheus duration, such as 15s or 1m30s", file, v.line, name, inMessage(v))
	}
	return setting{n: v, text: v.text, ms: ms}, ms > 0, nil
}

// scrapeTimes are the interval and the timeout the job j of cfg scrapes at, as
// Prometheus works them out: global's interval, or 1m; global's timeout,
// or 10s unless the interval is shorter, which is then the timeout; and a
// job's own interval and timeout, or else global's, but for a global
// timeout past the job's interval, which is then its timeout. A timeout
// past its interval is an error, as Prometheus refuses it.
func scrapeTimes(file string, cfg *node, j job) (setting, setting, error) {
	gi, gt, err := globalTimes(file, cfg)
	if err != nil {
		return setting{}, setting{}, err
	}
	interval, set, err := durationOf(file, j.n, "scrape_interval")
	if err != nil {
		return setting{}, setting{}, err
	}
	if !set {
		interval = gi
	}
	timeout, set, err := durationOf(file, j.n, "scrape_timeout")
	switch {
	case err != nil:
		return setting{}, setting{}, err
	case set && timeout.ms > interval.ms:
		return setting{}, setting{}, fmt.Errorf("%s:%d: job %s's scrape_timeout %s is longer than its scrape_interval %s, which Prometheus refuses", file, timeout.n.line, q(j.name), timeout.text, interval.text)
	case set:
		return interval, timeout, nil
	case gt.ms > interval.ms:
		return interval, interval, nil
	}
	return interval, gt, nil
}

// globalTimes are the interval and timeout of cfg's global, with
// Prometheus's defaults for those it leaves out.
func globalTimes(file string, cfg *node) (setting, setting, error) {
	global, err := mapOf(file, cfg, "global")
	if err != nil {
		return setting{}, setting{}, err
	}
	interval, set, err := durationOf(file, global, "scrape_interval")
	if err != nil {
		return setting{}, setting{}, err
	}
	if !set {
		interval = setting{text: "1m", ms: 60_000}
	}
	timeout, set, err := durationOf(file, global, "scrape_timeout")
	switch {
	case err != nil:
		return setting{}, setting{}, err
	case set && timeout.ms > interval.ms:
		return setting{}, setting{}, fmt.Errorf("%s:%d: global's scrape_timeout %s is longer than its scrape_interval %s, which Prometheus refuses", file, timeout.n.line, timeout.text, interval.text)
	case set:
		return interval, timeout, nil
	case interval.ms < 10_000:
		return interval, interval, nil
	}
	return interval, setting{text: "10s", ms: 10_000}, nil
}

// promDuration is Prometheus's duration: each unit at most once, in this
// order, or 0 (prometheus/common's model.ParseDuration).
var promDuration = regexp.MustCompile(`^(([0-9]+)y)?(([0-9]+)w)?(([0-9]+)d)?(([0-9]+)h)?(([0-9]+)m)?(([0-9]+)s)?(([0-9]+)ms)?$`)

// unitMS are the milliseconds of each unit, in promDuration's order.
var unitMS = []int64{365 * 24 * 3_600_000, 7 * 24 * 3_600_000, 24 * 3_600_000, 3_600_000, 60_000, 1_000, 1}

// parseDuration is the milliseconds of a Prometheus duration, and false
// for text that is none or that passes what 64 bits hold.
func parseDuration(text string) (int64, bool) {
	if text == "0" {
		return 0, true
	}
	m := promDuration.FindStringSubmatch(text)
	if m == nil || text == "" {
		return 0, false
	}
	var ms int64
	for i, unit := range unitMS {
		if m[2*i+2] == "" {
			continue
		}
		n, err := strconv.ParseInt(m[2*i+2], 10, 64)
		if err != nil || n > (1<<63-1-ms)/unit {
			return 0, false
		}
		ms += n * unit
	}
	return ms, true
}
