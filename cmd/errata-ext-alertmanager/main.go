// Command errata-ext-alertmanager is errata's Alertmanager extractor plugin:
// errata runs it once for each request of plugin protocol 1, with the
// request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is internal/ext/prometheus's
// alertmanager, which shares the prometheus kind's YAML reader, and its
// release is internal/ext/alertmanager's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/alertmanager"
)

func main() { os.Exit(alertmanager.Main(os.Stdin, os.Stdout, os.Stderr)) }
