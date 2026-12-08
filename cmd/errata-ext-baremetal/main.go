// Command errata-ext-baremetal is errata's bare metal provider plugin,
// speaking plugin protocol 4 (docs/plugin-protocol.md): its read reaches a
// host over the system's ssh, which internal/ext/baremetal runs.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/baremetal"
)

func main() { os.Exit(baremetal.Main(os.Stdin, os.Stdout, os.Stderr)) }
