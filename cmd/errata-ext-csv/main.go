// Command errata-ext-csv is errata's CSV extractor plugin, speaking plugin
// protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/csv provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/csv"
)

func main() { os.Exit(csv.Main(os.Stdin, os.Stdout, os.Stderr)) }
