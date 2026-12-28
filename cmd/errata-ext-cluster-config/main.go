// Command errata-ext-cluster-config is errata's cluster config extractor
// plugin: errata runs it once for each request of plugin protocol 3, with
// the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is
// internal/ext/cluster-config's.
package main

import (
	"os"

	clusterconfig "github.com/f-klement/errata/internal/ext/cluster-config"
)

func main() { os.Exit(clusterconfig.Main(os.Stdin, os.Stdout, os.Stderr)) }
