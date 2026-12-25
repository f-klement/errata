// Command errata-ext-psd1 is errata's PowerShell data file plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/psd1 provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/psd1"
)

func main() { os.Exit(psd1.Main(os.Stdin, os.Stdout, os.Stderr)) }
