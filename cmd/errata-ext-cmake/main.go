// Command errata-ext-cmake is errata's CMake extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/cmake provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/cmake"
)

func main() { os.Exit(cmake.Main(os.Stdin, os.Stdout, os.Stderr)) }
