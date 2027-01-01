// Command errata-ext-aspnetcore is errata's ASP.NET Core extractor plugin,
// speaking plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/aspnetcore provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/aspnetcore"
)

func main() { os.Exit(aspnetcore.Main(os.Stdin, os.Stdout, os.Stderr)) }
