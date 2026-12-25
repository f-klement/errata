// Command errata-ext-js-deps is errata's plugin of JavaScript's other
// package managers, pnpm's catalogs, Bun and Deno, speaking plugin protocol
// 1 (docs/plugin-protocol.md) for the kind internal/ext/js-deps provides.
package main

import (
	"os"

	jsdeps "github.com/f-klement/errata/internal/ext/js-deps"
)

func main() { os.Exit(jsdeps.Main(os.Stdin, os.Stdout, os.Stderr)) }
