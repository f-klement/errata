// Command errata-ext-make is errata's Makefile extractor plugin, speaking
// plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/makefile provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/makefile"
)

func main() { os.Exit(makefile.Main(os.Stdin, os.Stdout, os.Stderr)) }
