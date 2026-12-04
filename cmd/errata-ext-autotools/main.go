// Command errata-ext-autotools is errata's Autotools extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/autotools provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/autotools"
)

func main() { os.Exit(autotools.Main(os.Stdin, os.Stdout, os.Stderr)) }
