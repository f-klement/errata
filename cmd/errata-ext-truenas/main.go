// Command errata-ext-truenas is errata's TrueNAS provider plugin, speaking
// plugin protocol 4 (docs/plugin-protocol.md): its read asks a TrueNAS
// host's middleware for one read method's result over its JSON-RPC API,
// which internal/ext/truenas runs.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/truenas"
)

func main() { os.Exit(truenas.Main(os.Stdin, os.Stdout, os.Stderr)) }
