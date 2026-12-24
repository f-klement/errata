// Command errata-ext-po is errata's Gettext PO extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/po
// provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/po"
)

func main() { os.Exit(po.Main(os.Stdin, os.Stdout, os.Stderr)) }
