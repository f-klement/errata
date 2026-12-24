// Command errata-ext-cue is errata's CUE extractor plugin, speaking plugin
// protocol 3 (docs/plugin-protocol.md) for the kind internal/ext/cue
// provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/cue"
)

func main() { os.Exit(cue.Main(os.Stdin, os.Stdout, os.Stderr)) }
