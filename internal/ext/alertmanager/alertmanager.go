// Package alertmanager is the Alertmanager extractor plugin,
// errata-ext-alertmanager. Its kind, alertmanager, lives in
// internal/ext/prometheus beside the prometheus kind, whose YAML reader it
// shares; this package holds the plugin's release, which its release sets,
// and its main.
package alertmanager

import (
	"io"

	"github.com/f-klement/errata/internal/ext/prometheus"
)

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-alertmanager/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// Main answers the one request in stdin on stdout and returns the status
// to exit with, as prometheus.Alertmanager does, at Version.
func Main(stdin io.Reader, stdout, stderr io.Writer) int {
	return prometheus.Alertmanager(Version, stdin, stdout, stderr)
}
