// Command errata-ext-editorconfig is errata's EditorConfig extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/editorconfig provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/editorconfig"
)

func main() { os.Exit(editorconfig.Main(os.Stdin, os.Stdout, os.Stderr)) }
