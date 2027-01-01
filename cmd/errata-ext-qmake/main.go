// Command errata-ext-qmake is errata's qmake extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/qmake provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/qmake"
)

func main() { os.Exit(qmake.Main(os.Stdin, os.Stdout, os.Stderr)) }
