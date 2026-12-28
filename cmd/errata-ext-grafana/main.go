// Command errata-ext-grafana is errata's Grafana extractor plugin: errata
// runs it once for each request of plugin protocol 1, with the request on
// stdin, and reads the reply from stdout (docs/plugin-protocol.md). The
// kind it provides is internal/ext/grafana's grafana.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/grafana"
)

func main() { os.Exit(grafana.Main(os.Stdin, os.Stdout, os.Stderr)) }
