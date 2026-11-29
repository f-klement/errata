// Command errata-ext-hcl is errata's HCL extractor plugin, speaking plugin
// protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/hcl provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/hcl"
)

func main() { os.Exit(hcl.Main(os.Stdin, os.Stdout, os.Stderr)) }
