// Command errata-ext-tool-config is errata's language toolchain
// configuration plugin: errata runs it once for each request of plugin
// protocol 3, with the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is internal/ext/tool-config's.
package main

import (
	"os"

	toolconfig "github.com/f-klement/errata/internal/ext/tool-config"
)

func main() { os.Exit(toolconfig.Main(os.Stdin, os.Stdout, os.Stderr)) }
