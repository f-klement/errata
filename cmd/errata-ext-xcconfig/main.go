// Command errata-ext-xcconfig is errata's Xcode build settings file
// extractor plugin, speaking plugin protocol 3 (docs/plugin-protocol.md)
// for the kind internal/ext/xcconfig provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/xcconfig"
)

func main() { os.Exit(xcconfig.Main(os.Stdin, os.Stdout, os.Stderr)) }
