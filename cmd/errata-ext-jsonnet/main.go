// Command errata-ext-jsonnet is errata's Jsonnet extractor plugin, speaking
// plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/jsonnet provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/jsonnet"
)

func main() { os.Exit(jsonnet.Main(os.Stdin, os.Stdout, os.Stderr)) }
