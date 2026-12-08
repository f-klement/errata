// Command errata-ext-istio is errata's Istio routing extractor plugin:
// errata runs it once for each request of plugin protocol 1, with the
// request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is internal/ext/istio's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/istio"
)

func main() { os.Exit(istio.Main(os.Stdin, os.Stdout, os.Stderr)) }
