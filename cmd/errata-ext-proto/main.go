// Command errata-ext-proto is errata's Protocol Buffers extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/proto provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/proto"
)

func main() { os.Exit(proto.Main(os.Stdin, os.Stdout, os.Stderr)) }
