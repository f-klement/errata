package dependency

import (
	"strings"
	"testing"
)

// A Chart.yaml gives the version each dependency of the name asks for, as
// the file writes it, and a Chart.lock the version it records. A
// dependency of another name, under the package's name as its alias, or
// with no version, gives none, and so does a file whose first document,
// which Helm reads alone, is empty. A version that names no one release,
// a dependency of a chart of apiVersion v1, a plain version YAML 1.1
// reads as other text, and a version under a tag errata does not know or
// in an item with one are not literal, and so is one whose name sits
// under such a tag, whatever its text. Planted breaks: the lock read as a
// range; the name compared with the alias; every version read as one
// release; the apiVersion not looked at; a plain number refused; the first
// document that holds something read; a null first document read past;
// the tag's mark dropped; a computed name compared by its text.
func TestDependencyReadsHelmCharts(t *testing.T) {
	run(t, []readCase{
		{"Chart.yaml", "redis", "Chart.yaml", "apiVersion: v2\nname: api\nversion: 1.0.0\ndependencies:\n- name: redis\n  version: \">= 17.3, < 18\"\n  repository: https://charts.example.org\n- name: postgresql\n  alias: redis\n  version: 12.1.0\n- name: redis\n  version: 17.3.14\n",
			">= 17.3, < 18!@Chart.yaml:6 [Chart.yaml dependencies (range)]; 17.3.14@Chart.yaml:12 [Chart.yaml dependencies (range)]"},
		{"a dependency in a directory", "local", "Chart.yaml", "apiVersion: v2\ndependencies:\n- name: local\n  repository: file://../local\n- name: local\n  version: \"\"\n- name: local\n  version: ~\n- name: local\n  version: null\n", ""},
		{"no dependencies", "redis", "Chart.yaml", "apiVersion: v2\nname: redis\nversion: 1.0.0\n", ""},
		{"dependencies that are no list", "redis", "Chart.yaml", "apiVersion: v2\ndependencies: {redis: 1}\n", ""},
		{"an item with no name", "redis", "Chart.yaml", "apiVersion: v2\ndependencies:\n- version: 1.0.0\n- name: [redis]\n  version: 1.0.0\n", ""},
		{"one release or a range", "redis", "Chart.yaml", "apiVersion: v2\ndependencies:\n- name: redis\n  version: v1.2.3-rc.1\n- name: redis\n  version: \"1.2\"\n- name: redis\n  version: ~1.2.0\n- name: redis\n  version: 1.2.3+b\n- name: redis\n  version: 1.2.3-01\n",
			"v1.2.3-rc.1@Chart.yaml:4 [Chart.yaml dependencies (range)]; 1.2!@Chart.yaml:6 [Chart.yaml dependencies (range)]; ~1.2.0!@Chart.yaml:8 [Chart.yaml dependencies (range)]; 1.2.3+b!@Chart.yaml:10 [Chart.yaml dependencies (range)]; 1.2.3-01!@Chart.yaml:12 [Chart.yaml dependencies (range)]"},
		{"a chart of apiVersion v1", "redis", "Chart.yaml", "apiVersion: v1\ndependencies:\n- name: redis\n  version: 1.2.3\n",
			"1.2.3!@Chart.yaml:4 [Chart.yaml dependencies (range)]"},
		{"no apiVersion", "redis", "Chart.yaml", "dependencies:\n- name: redis\n  version: 1.2.3\n",
			"1.2.3!@Chart.yaml:3 [Chart.yaml dependencies (range)]"},
		{"Chart.lock", "redis", "Chart.lock", "dependencies:\n- name: redis\n  repository: https://charts.example.org\n  version: 17.3.14\ndigest: sha256:0\ngenerated: \"2026-11-27T00:00:00Z\"\n",
			"17.3.14@Chart.lock:4 [Chart.lock dependencies (resolved)]"},
		{"a lock that records a range", "redis", "Chart.lock", "dependencies:\n- name: redis\n  version: ^17.3.0\n",
			"^17.3.0!@Chart.lock:3 [Chart.lock dependencies (resolved)]"},
		{"a plain number", "redis", "Chart.yaml", "apiVersion: v2\ndependencies:\n- name: redis\n  version: 1.2\n- name: redis\n  version: true\n",
			"1.2!@Chart.yaml:4 [Chart.yaml dependencies (range)]; true!@Chart.yaml:6 [Chart.yaml dependencies (range)]"},
		{"an empty Chart.lock", "redis", "Chart.lock", "", ""},
		{"a version YAML 1.1 reads as other text", "redis", "Chart.lock", "dependencies:\n- name: redis\n  version: 1.10\n- name: redis\n  version: '1.10'\n",
			"1.10!@Chart.lock:3 [Chart.lock dependencies (resolved)]; 1.10!@Chart.lock:5 [Chart.lock dependencies (resolved)]"},
		{"an empty first document", "redis", "Chart.yaml", "---\n---\napiVersion: v2\ndependencies:\n- name: redis\n  version: 1.0.0\n", ""},
		{"a null first document", "redis", "Chart.yaml", "~\n---\napiVersion: v2\ndependencies:\n- name: redis\n  version: 1.0.0\n", ""},
		{"a first document --- null", "redis", "Chart.lock", "--- null\n---\ndependencies:\n- name: redis\n  version: 1.0.0\n", ""},
		{"a tag", "redis", "Chart.lock", "dependencies:\n- name: redis\n  version: !foo 1.0.0\n- !foo\n  name: redis\n  version: 1.0.1\n- name: !foo other\n  version: 1.0.2\n",
			"1.0.0!@Chart.lock:3 [Chart.lock dependencies (resolved)]; 1.0.1!@Chart.lock:6 [Chart.lock dependencies (resolved)]; 1.0.2!@Chart.lock:8 [Chart.lock dependencies (resolved)]"},
	})
}

// A version written plain that YAML 1.1 keeps as one release is literal,
// and one it reads as a number is not, since no number names one
// release. Planted break: every plain scalar marked.
func TestDependencyKeepsAPlainRelease(t *testing.T) {
	run(t, []readCase{
		{"a plain release", "redis", "Chart.lock", "dependencies:\n- name: redis\n  version: 1.2.3\n- name: redis\n  version: 1.0e3\n",
			"1.2.3@Chart.lock:3 [Chart.lock dependencies (resolved)]; 1.0e3!@Chart.lock:5 [Chart.lock dependencies (resolved)]"},
	})
}

// A version that no string field takes, which Helm refuses, is refused by
// its reason, and so is a file that is no mapping; a plain number is read,
// not literal (TestDependencyReadsHelmCharts). Planted break: the scalar
// check left out of chartText.
func TestDependencyRefusesAChartVersionThatIsNoString(t *testing.T) {
	got := refusal(t, map[string]string{"Chart.yaml": "apiVersion: v2\ndependencies:\n- name: redis\n  version: [1.2]\n"}, of("redis", "Chart.yaml"))
	if !strings.Contains(got, "Chart.yaml: line 4: version is a list, not a string") {
		t.Errorf("got %q", got)
	}
	got = refusal(t, map[string]string{"Chart.lock": "dependencies:\n- name: redis\n  version: 2026-01-01\n"}, of("redis", "Chart.lock"))
	if !strings.Contains(got, "Chart.lock: line 3: version is a date") {
		t.Errorf("got %q", got)
	}
	got = refusal(t, map[string]string{"Chart.lock": "- 1\n"}, of("redis", "Chart.lock"))
	if !strings.Contains(got, "the file is no mapping of keys, as Chart.lock is") {
		t.Errorf("got %q", got)
	}
}

// The first row that reads a Chart.yaml or a Chart.lock is its own, so a
// row added for every YAML file after them, as a reader of GitOps
// manifests adds, does not take them. Planted break: a row for every
// .yaml before Chart.yaml's.
func TestAChartsFilesAreReadByTheirOwnRows(t *testing.T) {
	for _, base := range []string{"Chart.yaml", "Chart.lock"} {
		if r := readerFor([]string{"."}, base); r == nil || r.name != base {
			t.Errorf("%s: read by %v, want its own row", base, r)
		}
	}
}
