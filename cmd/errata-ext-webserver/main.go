// Command errata-ext-webserver is errata's web server configuration
// extractor plugin, speaking plugin protocol 3 (docs/plugin-protocol.md)
// for the kind internal/ext/webserver provides: the arguments of nginx,
// Caddyfile and HAProxy directives.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/webserver"
)

func main() { os.Exit(webserver.Main(os.Stdin, os.Stdout, os.Stderr)) }
