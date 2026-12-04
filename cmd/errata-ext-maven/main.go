// Command errata-ext-maven is errata's Maven extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/maven provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/maven"
)

func main() { os.Exit(maven.Main(os.Stdin, os.Stdout, os.Stderr)) }
