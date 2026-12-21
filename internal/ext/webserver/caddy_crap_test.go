package webserver

import "testing"

// A named route &(name) is a directive of that name whose block holds its
// directives, with the snippets it imports spliced in at the import's
// line; an import it cannot read makes the rule unknown. Planted break:
// namedRoute leaving the block's imports unexpanded, which read import
// as a directive.
func TestCaddyNamedRoutes(t *testing.T) {
	conf := "(s) {\n\trespond {args[0]}\n}\n&(api) {\n\timport s hi\n\theader x\n}\nx {\n\tinvoke api\n}\n"
	fs := files("Caddyfile", conf)
	want(t, read(t, specOf("caddy", "api.respond", nil), fs...), "Caddyfile:5=hi")
	want(t, read(t, specOf("caddy", "api.header", nil), fs...), "Caddyfile:6=x")
	want(t, read(t, specOf("caddy", "site.invoke", nil), fs...), "Caddyfile:9=api")
	wantContains(t, read(t, specOf("caddy", "api.r", nil), files("Caddyfile", "&(api) {\n\timport nope\n}\n")...),
		"error: Caddyfile:2 reads nope, which the entry does not send")
	wantContains(t, read(t, specOf("caddy", "s.r", nil), files("Caddyfile", "(s) {\n\tr 1\n")...),
		"error: Caddyfile:2: syntax error: unexpected EOF, expecting '}'")
}

// A file import that starts with {block} drops it, and the token after it
// starts the imported file's first line. Planted break: substitute asking
// the last copied token whether the next starts a line, which panicked
// with none copied.
func TestCaddyImportStartingWithBlock(t *testing.T) {
	fs := files("Caddyfile", "import a.caddy\n", "a.caddy", "{block}\nx {\n\tr 1\n}\n")
	want(t, read(t, specOf("caddy", "site.r", []string{"a.caddy"}), fs...), "a.caddy:3=1")
}
