// Command baseline is what every plugin may link of the packages that reach
// out of a request, and no more: it reads stdin, decodes JSON, writes stdout
// and stderr and exits with os.Exit, as every plugin's main does through
// its package's Main. Plugin.HoldOffline builds it with the plugin and
// holds the plugin to the functions of those packages that it links, but
// for the rows of the plugin's testdata/beyond-offline.txt. The toolchain
// that builds the plugin builds it, so a Go release that changes what every
// program links changes both alike, and the test needs no edit on a
// toolchain bump. Add nothing here that a plugin does not do: what this
// program links, every plugin may link.
package main

import (
	"encoding/json"
	"io"
	"os"
)

func main() {
	b, _ := io.ReadAll(os.Stdin)
	var v any
	if json.Unmarshal(b, &v) != nil {
		// Write, not WriteString: a plugin links no WriteString, and Go
		// 1.26 links one for this call in a build without inlining.
		_, _ = os.Stderr.Write([]byte("not JSON\n"))
		os.Exit(1)
	}
	out, _ := json.Marshal(v)
	_, _ = os.Stdout.Write(out)
	os.Exit(0)
}
