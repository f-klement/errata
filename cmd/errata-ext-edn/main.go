// Command errata-ext-edn is errata's EDN extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/edn
// provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/edn"
)

func main() { os.Exit(edn.Main(os.Stdin, os.Stdout, os.Stderr)) }
