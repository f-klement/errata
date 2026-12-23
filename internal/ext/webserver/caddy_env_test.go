package webserver

import (
	"strings"
	"testing"
)

// An environment placeholder that starts a token, before a character
// Caddy reads as syntax at a token's start, makes the rule unknown: with
// the value empty, Caddy reads {$E}"a b" as one quoted token, where errata
// read {$E}"a and b". caddy 2.11.9 and caddyfile.Parse read it so in the
// differential of #399. The same placeholder inside a token or inside
// quotes, or before a placeholder Caddy replaces when it runs, moves
// nothing. A brace counts as alone before any blank Caddy's lexer ends a
// token at, a vertical tab or U+00A0 among them, and {} counts as syntax
// too: Caddy refuses one that ends a line. Planted break: emptyEnvMoves
// never reporting.
func TestCaddyEmptyEnvBeforeSyntax(t *testing.T) {
	r := func(word string) []string {
		return read(t, specOf("caddy", "site.r[*]", nil), files("Caddyfile", "x {\n\tr a "+word+"\n}\n")...)
	}
	for _, w := range []string{`{$E}"a b"`, "{$E}`a b`", `{$E}\"a b"`, "{$E}#c", "{$E}<<EOF\nb\nEOF", "{$E}{$F}\"a\"", "{$E:}\"a\"", "{$E}{\n\t}", "{$E}}", "{$E}{\v\n\t}", "{$E}{\u00a0\n\t}", "{$E}{}"} {
		wantContains(t, r(w), "error: Caddyfile:2: {$E", "starts a token before")
	}
	// A placeholder that ends the file has nothing after it to move.
	want(t, read(t, specOf("caddy", "site[0]", nil), files("Caddyfile", "x {$E}")...), "Caddyfile:1=x")
	for _, w := range []string{`a{$E}"b"`, `"{$E}"`, "{$E}{host}", "{$E}x", "{$E}{x"} {
		for _, cell := range r(w) {
			if strings.HasPrefix(cell, "error:") {
				t.Errorf("r a %s: %s, want it read", w, cell)
			}
		}
	}
}
