// Command baseline is what the istio plugin may link of the packages that
// reach out of a request, and no more: it reads stdin, decodes JSON, writes
// stdout and stderr, exits with os.Exit, and cleans a file name and turns
// its separators to slashes with path/filepath, as core does to tell a
// template by its name (core.FileParts): both read a string and open
// nothing. TestTheExecutableLinksNothingThatReachesOut builds it with the
// plugin and holds the two to the same functions of those packages. It is
// built by the toolchain that builds the plugin, so a Go release that
// changes what every program links changes both alike, and the test needs
// no edit on a toolchain bump. Add nothing here that the plugin does not
// do: what this program links, the plugin may link.
package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

func main() {
	b, _ := io.ReadAll(os.Stdin)
	var v any
	if json.Unmarshal(b, &v) != nil {
		// Write, not WriteString: the plugin links no WriteString, and
		// Go 1.26 links one for this call in a build without inlining.
		_, _ = os.Stderr.Write([]byte("not JSON\n"))
		os.Exit(1)
	}
	out, _ := json.Marshal(v)
	_, _ = os.Stdout.Write([]byte(filepath.ToSlash(filepath.Clean(string(out)))))
	os.Exit(0)
}
