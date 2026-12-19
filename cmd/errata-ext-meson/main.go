// Command errata-ext-meson is errata's Meson extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/meson provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/meson"
)

func main() { os.Exit(meson.Main(os.Stdin, os.Stdout, os.Stderr)) }
