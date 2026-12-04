// Command errata-ext-jsonl is errata's JSON Lines extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/jsonl
// provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/jsonl"
)

func main() { os.Exit(jsonl.Main(os.Stdin, os.Stdout, os.Stderr)) }
