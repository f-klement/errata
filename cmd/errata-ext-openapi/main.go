// Command errata-ext-openapi is errata's OpenAPI extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/openapi provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/openapi"
)

func main() { os.Exit(openapi.Main(os.Stdin, os.Stdout, os.Stderr)) }
