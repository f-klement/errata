// Command errata-ext-turtle is errata's Turtle extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/turtle provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/turtle"
)

func main() { os.Exit(turtle.Main(os.Stdin, os.Stdout, os.Stderr)) }
