// Command errata-ext-gemspec is errata's gemspec extractor plugin: errata
// runs it once for each request of plugin protocol 1, with the request on
// stdin, and reads the reply from stdout (docs/plugin-protocol.md). The
// kind it provides is internal/ext/gemspec's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/gemspec"
)

func main() { os.Exit(gemspec.Main(os.Stdin, os.Stdout, os.Stderr)) }
