// Command errata-ext-prometheus is errata's Prometheus extractor plugin:
// errata runs it once for each request of plugin protocol 1, with the
// request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is internal/ext/prometheus's
// prometheus.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/prometheus"
)

func main() { os.Exit(prometheus.Main(os.Stdin, os.Stdout, os.Stderr)) }
