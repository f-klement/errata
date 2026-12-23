package webserver

import "testing"

// A variable whose name starts with a dot is one HAProxy sets itself, and
// parse_line refuses any but .LINE, .FILE and .SECTION: HAProxy 3.3.20
// stops on "$." and "$.X" in double quotes with "forbidden first char in
// environment variable name" (found by the differential of #399). In
// single quotes nothing is a variable. Planted break: haVarName without
// the haDotVars check, which read "$." as a word.
func TestHAProxyDotVariables(t *testing.T) {
	p := specOf("haproxy", "global.x[*]", nil)
	want(t, read(t, p, files("h.cfg", "global\n  x \"$.LINE\" \"${.FILE}\" \"a$.SECTION\"\n")...),
		`h.cfg:2="$.LINE" (not literal)`, `h.cfg:2="${.FILE}" (not literal)`, `h.cfg:2="a$.SECTION" (not literal)`)
	for _, w := range []string{`"$."`, `"$.X"`, `"${.line}"`, `"a$./"`} {
		wantContains(t, read(t, p, files("h.cfg", "global\n  x "+w+"\n")...), "error: ", "HAProxy knows no variable")
	}
	want(t, read(t, p, files("h.cfg", "global\n  x '$.'\n")...), "h.cfg:2=$.")
}
