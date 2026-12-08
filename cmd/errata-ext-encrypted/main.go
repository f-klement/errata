// Command errata-ext-encrypted is errata's encrypted secrets extractor
// plugin: errata runs it once for each request of plugin protocol 1, with
// the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is
// internal/ext/encrypted's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/encrypted"
)

func main() { os.Exit(encrypted.Main(os.Stdin, os.Stdout, os.Stderr)) }
