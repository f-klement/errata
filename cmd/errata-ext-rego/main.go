// Command errata-ext-rego is errata's Rego extractor plugin, speaking plugin
// protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/rego provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/rego"
)

func main() { os.Exit(rego.Main(os.Stdin, os.Stdout, os.Stderr)) }
