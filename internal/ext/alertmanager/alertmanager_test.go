package alertmanager

import (
	"bytes"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Main answers as the alertmanager plugin, at this package's Version,
// which the plugin's release sets, and exits 2 on a request it cannot
// answer. Planted break: Main passing prometheus.Version.
func TestMainDescribesTheAlertmanagerPluginAtItsVersion(t *testing.T) {
	was := Version
	Version = "1.2.3"
	t.Cleanup(func() { Version = was })
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "alertmanager" || d.Version != "1.2.3" {
		t.Fatalf("got %s, %v", stdout.Bytes(), err)
	}
	stdout.Reset()
	if code := Main(strings.NewReader(`{}`), &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-alertmanager: ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
