package prometheus

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// promYML is a configuration of three jobs: one that sets its own
// interval, one that takes global's, and one that finds its targets in a
// cluster.
const promYML = `global:
  scrape_interval: 30s
  evaluation_interval: 15s
  external_labels:
    cluster: prod
    region: ${REGION}
rule_files:
  - rules/*.yml
  - /etc/prometheus/extra.yml
scrape_configs:
  - job_name: node
    scrape_interval: 15s
    static_configs:
      - targets: ['node-1:9100', "node-2:9100"]
        labels:
          env: prod
  - job_name: api
    metrics_path: /stats
    static_configs:
      - targets: [api:8080]
  - job_name: pods
    kubernetes_sd_configs:
      - role: pod
`

// A job's values come at their lines, with the key they are set under; a
// selector of every job, or a key with [*], names each value's place.
// Planted breaks: walk's index step reading the item after; readJobs
// reading every job for a name.
func TestAJobsValuesComeAtTheirLines(t *testing.T) {
	f := accepttest.File("prometheus.yml", promYML)
	same(t, prom.ext().Extract(t, `{"job": "node", "key": "static_configs[*].targets[*]"}`, f),
		`prometheus.yml:14=node-1:9100 key targets when job "node", static_configs[0].targets[0]`,
		`prometheus.yml:14=node-2:9100 key targets when job "node", static_configs[0].targets[1]`)
	same(t, prom.ext().Extract(t, `{"job": "node", "key": "static_configs[0].labels.env"}`, f), "prometheus.yml:16=prod key env")
	same(t, prom.ext().Extract(t, `{"job": "node", "key": "static_configs[0].targets[0]"}`, f), "prometheus.yml:14=node-1:9100 key targets")
	same(t, prom.ext().Extract(t, `{"job": "*", "key": "metrics_path"}`, f), `prometheus.yml:18=/stats key metrics_path when job "api", metrics_path`)
	same(t, prom.ext().Extract(t, `{"job": "api", "key": "static_configs[1].targets[0]"}`, f), `no value: nothing in prometheus.yml matches job "api", key static_configs[1].targets[0]`)
	same(t, prom.ext().Extract(t, `{"names": "jobs"}`, f), "prometheus.yml:11=node key job_name", "prometheus.yml:17=api key job_name", "prometheus.yml:21=pods key job_name")
}

// A job that finds its targets by service discovery has none errata can
// list, and the reply says so; so does a configuration that reads more
// jobs from scrape_config_files. Planted break: hintDiscovery naming no
// discovery.
func TestAJobWithServiceDiscoveryHasNoTargetsToList(t *testing.T) {
	same(t, prom.ext().Extract(t, `{"job": "pods", "key": "static_configs[*].targets[*]"}`, accepttest.File("prometheus.yml", promYML)),
		`no value: nothing in prometheus.yml matches job "pods", key static_configs[*].targets[*]; job "pods" finds its targets with kubernetes_sd_configs when Prometheus runs, and errata lists only the targets of static_configs`)
	same(t, prom.ext().Extract(t, `{"job": "x", "key": "scrape_interval"}`, accepttest.File("prometheus.yml", "scrape_config_files: [jobs/*.yml]\n")),
		`no value: nothing in prometheus.yml matches job "x", key scrape_interval; the configuration reads more scrape configs from scrape_config_files, which this entry does not read`)
}

// A job's interval and timeout are the ones Prometheus scrapes it at: its
// own, else global's, else the default, and a timeout past the interval
// the job ends up with is cut to it, as Prometheus cuts it. A default is
// no value, which the reply names. Planted breaks: scrapeTimes keeping
// global's timeout past the job's interval; globalTimes keeping the 10s
// default past a shorter interval; durationOf reading 0 as set.
func TestAJobsIntervalAndTimeoutComeFromGlobal(t *testing.T) {
	for _, c := range []struct {
		config, key string
		want        string
	}{
		{"global: {scrape_interval: 30s}\nscrape_configs:\n- job_name: a\n  scrape_interval: 15s\n", "scrape_interval", "p.yml:4=15s key scrape_interval"},
		{"global: {scrape_interval: 30s}\nscrape_configs:\n- job_name: a\n", "scrape_interval", "p.yml:1=30s key scrape_interval"},
		{"global: {scrape_interval: 30s}\nscrape_configs:\n- job_name: a\n  scrape_interval: 0s\n", "scrape_interval", "p.yml:1=30s key scrape_interval"},
		{"scrape_configs:\n- job_name: a\n", "scrape_interval", `no value: nothing in p.yml matches job "a", key scrape_interval; job "a" and global set no scrape_interval, so it is Prometheus's default, 1m, which no line holds`},
		{"scrape_configs:\n- job_name: a\n", "scrape_timeout", `no value: nothing in p.yml matches job "a", key scrape_timeout; job "a" and global set no scrape_timeout, so it is Prometheus's default, 10s, which no line holds`},
		{"global:\n  scrape_interval: 5s\nscrape_configs:\n- job_name: a\n", "scrape_timeout", "p.yml:2=5s key scrape_timeout"},
		{"global:\n  scrape_interval: 5s\nscrape_configs:\n- job_name: a\n  scrape_interval: 1m\n", "scrape_timeout", "p.yml:2=5s key scrape_timeout"},
		{"global:\n  scrape_timeout: 20s\nscrape_configs:\n- job_name: a\n  scrape_interval: 15s\n", "scrape_timeout", "p.yml:5=15s key scrape_timeout"},
		{"global:\n  scrape_timeout: 20s\nscrape_configs:\n- job_name: a\n  scrape_interval: 1m\n", "scrape_timeout", "p.yml:2=20s key scrape_timeout"},
		{"global:\n  scrape_timeout: 20s\nscrape_configs:\n- job_name: a\n  scrape_timeout: 5s\n", "scrape_timeout", "p.yml:5=5s key scrape_timeout"},
		{"global:\n  scrape_interval: 1m\n  scrape_timeout: 0\nscrape_configs:\n- job_name: a\n", "scrape_timeout", `no value: nothing in p.yml matches job "a", key scrape_timeout; job "a" and global set no scrape_timeout, so it is Prometheus's default, 10s, which no line holds`},
		{"global:\n  scrape_interval: 1m\nscrape_configs:\n- job_name: a\n  scrape_interval: 5s\n", "scrape_timeout", "p.yml:5=5s key scrape_timeout"},
		{"global:\n  scrape_interval: !!str 1m\nscrape_configs:\n- job_name: a\n", "scrape_interval", "p.yml:2=1m key scrape_interval"},
	} {
		got := prom.ext().Extract(t, `{"job": "a", "key": "`+c.key+`"}`, accepttest.File("p.yml", c.config))
		if g := strings.Join(shown(got), "\n"); g != c.want {
			t.Errorf("%q, %s:\ngot  %s\nwant %s", c.config, c.key, g, c.want)
		}
	}
	same(t, prom.ext().Extract(t, `{"job": "*", "key": "scrape_interval"}`, accepttest.File("prometheus.yml", promYML)),
		`prometheus.yml:12=15s key scrape_interval when job "node", scrape_interval`,
		`prometheus.yml:2=30s key scrape_interval when job "api", scrape_interval`,
		`prometheus.yml:2=30s key scrape_interval when job "pods", scrape_interval`)
}

// A timeout past its interval, and a duration that is none, are errors
// naming the line, as Prometheus refuses them. Planted breaks: scrapeTimes
// passing a timeout past the job's interval; parseDuration reading 1.5m.
func TestATimeoutPastItsIntervalIsRefused(t *testing.T) {
	for config, want := range map[string]string{
		"scrape_configs:\n- job_name: a\n  scrape_interval: 5s\n  scrape_timeout: 6s\n":          `p.yml:4: job "a"'s scrape_timeout 6s is longer than its scrape_interval 5s, which Prometheus refuses`,
		"global:\n  scrape_interval: 5s\n  scrape_timeout: 6s\nscrape_configs:\n- job_name: a\n": `p.yml:3: global's scrape_timeout 6s is longer than its scrape_interval 5s, which Prometheus refuses`,
		"global:\n  scrape_interval: 1.5m\nscrape_configs:\n- job_name: a\n":                     `p.yml:2: scrape_interval is "1.5m", which is no Prometheus duration`,
		"scrape_configs:\n- job_name: a\n  scrape_interval: [1m]\n":                              `p.yml:3: scrape_interval is a list, which is no Prometheus duration`,
		"scrape_configs:\n- job_name: a\n  scrape_timeout: 1x\n":                                 `p.yml:3: scrape_timeout is "1x"`,
		"global:\n  scrape_timeout: 1x\nscrape_configs:\n- job_name: a\n":                        `p.yml:2: scrape_timeout is "1x"`,
		"scrape_configs:\n- {job_name: a}\n- {job_name: a}\n":                                    `p.yml:3: two scrape configs have the job_name "a", which Prometheus refuses`,
		"scrape_configs:\n- {metrics_path: /m}\n":                                                `p.yml:2: a scrape config has no job_name`,
		"scrape_configs:\n- job_name: [a]\n":                                                     `p.yml:2: a scrape config has no job_name`,
		"a: 1\n---\nb: 2\n":                                                                      "p.yml: holds more than one YAML document; the tool reads the first alone",
	} {
		failsWith(t, prom.ext().Extract(t, `{"job": "a", "key": "scrape_timeout"}`, accepttest.File("p.yml", config)), want)
	}
}

// Prometheus's durations are read as prometheus/common reads them: each
// unit once, largest first, or 0, and nothing past 64 bits. Planted
// breaks: unitMS's minute of 6000 ms; parseDuration passing an overflow.
func TestParseDurationReadsPrometheusDurations(t *testing.T) {
	for text, want := range map[string]int64{"0": 0, "0s": 0, "90s": 90_000, "1h30m": 5_400_000, "1d": 86_400_000, "1w": 604_800_000, "1y": 31_536_000_000, "15ms": 15, "1m30s500ms": 90_500} {
		if got, ok := parseDuration(text); !ok || got != want {
			t.Errorf("%q: got %d, %v, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "1.5m", "30m1h", "1h1h", "-1s", "1", "s", "300000000y", "9223372036854775807ms1y"} {
		if got, ok := parseDuration(text); ok {
			t.Errorf("%q: read as %d", text, got)
		}
	}
}

// A key from the top of the configuration reads it as written; an external
// label with $ may be expanded from the environment and is not literal,
// and a key of global the file leaves out names Prometheus's default.
// Planted breaks: prometheusTop marking nothing; readTop naming no default.
func TestAKeyFromTheTopReadsTheConfiguration(t *testing.T) {
	f := accepttest.File("prometheus.yml", promYML)
	same(t, prom.ext().Extract(t, `{"key": "global.external_labels[*]"}`, f),
		"prometheus.yml:5=prod key cluster when global.external_labels.cluster",
		"prometheus.yml:6=${REGION} (not literal) key region when global.external_labels.region")
	same(t, prom.ext().Extract(t, `{"key": "rule_files[0]"}`, f), "prometheus.yml:8=rules/*.yml key rule_files")
	same(t, prom.ext().Extract(t, `{"key": "global.scrape_timeout"}`, f), "no value: nothing in prometheus.yml matches key global.scrape_timeout; global sets no scrape_timeout, so it is Prometheus's default, 10s, which no line holds")
	same(t, prom.ext().Extract(t, `{"key": "global.query_log_file"}`, f), "no value: nothing in prometheus.yml matches key global.query_log_file")
	same(t, prom.ext().Extract(t, `{"key": "alerting.alertmanagers[0]"}`, accepttest.File("p.yml", "")), "no value: nothing in p.yml matches key alerting.alertmanagers[0]")
	failsWith(t, prom.ext().Extract(t, `{"key": "global"}`, f), "prometheus.yml:2: global selects a mapping, which holds no value to compare; name one of its keys, or [*] for each")
	failsWith(t, prom.ext().Extract(t, `{"key": "rule_files"}`, f), "prometheus.yml:8: rule_files selects a list, which holds no value to compare")
}
