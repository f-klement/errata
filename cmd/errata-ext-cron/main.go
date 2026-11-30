// Command errata-ext-cron is errata's crontab extractor plugin, speaking plugin
// protocol 1 (docs/plugin-protocol.md) for the kind internal/ext/cron provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/cron"
)

func main() { os.Exit(cron.Main(os.Stdin, os.Stdout, os.Stderr)) }
