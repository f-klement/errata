// Command errata-ext-devloop is errata's extractor plugin for dev loop
// configurations, Skaffold's, DevSpace's and Tilt's: errata runs it once for each request of plugin protocol 1, with the
// request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is internal/ext/devloop's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/devloop"
)

func main() { os.Exit(devloop.Main(os.Stdin, os.Stdout, os.Stderr)) }
