// Command errata-ext-nix is errata's Nix extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/nix provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/nix"
)

func main() { os.Exit(nix.Main(os.Stdin, os.Stdout, os.Stderr)) }
